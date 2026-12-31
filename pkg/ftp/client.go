package ftp

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Client is a thread-safe native FTP/FTPS client. Control-channel operations
// are serialized internally so concurrent callers remain safe.
type Client struct {
	mu       sync.Mutex
	cfg      Config
	tlsMode  TLSMode
	addr     string
	dialHost string
	conn     net.Conn
	tp       *textproto.Conn
	tlsCfg   *tls.Config
	closed   bool

	// Negotiated server capabilities from FEAT.
	hasMLSD bool
	hasUTF8 bool
	hasSIZE bool
	hasMDTM bool
	hasREST bool
	hasEPSV bool

	fingerprint string
}

// ProbeCertificate connects to an FTPS (Explicit or Implicit) server without
// authenticating, captures its leaf X.509 certificate SHA-256 fingerprint, and
// closes the session cleanly.
func ProbeCertificate(ctx context.Context, addr string, mode TLSMode, serverName string, dial func(ctx context.Context, network, addr string) (net.Conn, error)) (string, error) {
	if mode == TLSNone {
		return "", errors.New("ftp: plain FTP has no TLS certificate")
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("ftp: invalid address %q: %w", addr, err)
	}
	if serverName == "" {
		serverName = host
	}
	if dial == nil {
		d := &net.Dialer{Timeout: 10 * time.Second}
		dial = d.DialContext
	}
	rawConn, err := dial(ctx, "tcp", addr)
	if err != nil {
		return "", err
	}
	defer rawConn.Close()
	stop := context.AfterFunc(ctx, func() { _ = rawConn.SetDeadline(time.Now()) })
	defer stop()

	var observed string
	tlsCfg := &tls.Config{
		ServerName:         serverName,
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, // Certificate trust is explicitly pinned by SHA-256 fingerprint (TOFU).
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("ftp: server presented no TLS certificate")
			}
			observed = CertificateFingerprint(cs.PeerCertificates[0].Raw)
			return nil
		},
	}

	var conn net.Conn = rawConn
	if mode == TLSImplicit {
		tc := tls.Client(rawConn, tlsCfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			return "", err
		}
		conn = tc
	} else {
		tp := textproto.NewConn(rawConn)
		code, msg, err := tp.ReadResponse(220)
		if err != nil {
			return "", protoOrErr(code, msg, err)
		}
		if _, err := tp.Cmd("AUTH TLS"); err != nil {
			return "", err
		}
		code, msg, err = tp.ReadResponse(234)
		if err != nil {
			return "", protoOrErr(code, msg, err)
		}
		tc := tls.Client(rawConn, tlsCfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			return "", err
		}
		conn = tc
	}
	if observed == "" {
		return "", errors.New("ftp: failed to observe server TLS certificate")
	}
	_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
	_, _ = io.WriteString(conn, "QUIT\r\n")
	return observed, nil
}

// ProbeAuto connects without authenticating and automatically determines
// whether the server speaks Implicit FTPS (port 990), Explicit FTPS (AUTH TLS),
// or plain FTP. For FTPS servers it returns the leaf TLS certificate's SHA-256
// fingerprint; for plain FTP it returns (TLSNone, "", nil).
func ProbeAuto(ctx context.Context, addr string, serverName string, dial func(ctx context.Context, network, addr string) (net.Conn, error)) (TLSMode, string, error) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return TLSNone, "", fmt.Errorf("ftp: invalid address %q: %w", addr, err)
	}
	if portStr == "990" {
		fp, err := ProbeCertificate(ctx, addr, TLSImplicit, serverName, dial)
		if err != nil {
			return TLSNone, "", err
		}
		return TLSImplicit, fp, nil
	}
	if serverName == "" {
		serverName = host
	}
	if dial == nil {
		d := &net.Dialer{Timeout: 10 * time.Second}
		dial = d.DialContext
	}
	rawConn, err := dial(ctx, "tcp", addr)
	if err != nil {
		return TLSNone, "", err
	}
	defer rawConn.Close()
	stop := context.AfterFunc(ctx, func() { _ = rawConn.SetDeadline(time.Now()) })
	defer stop()

	tp := textproto.NewConn(rawConn)
	code, msg, err := tp.ReadResponse(220)
	if err != nil {
		return TLSNone, "", protoOrErr(code, msg, err)
	}
	if _, err := tp.Cmd("AUTH TLS"); err != nil {
		return TLSNone, "", err
	}
	code, _, err = tp.ReadResponse(0)
	if err != nil && code < 400 {
		return TLSNone, "", err
	}
	if code != 234 {
		// Server rejected AUTH TLS -> plain FTP.
		_ = rawConn.SetWriteDeadline(time.Now().Add(time.Second))
		_, _ = io.WriteString(rawConn, "QUIT\r\n")
		return TLSNone, "", nil
	}

	var observed string
	tlsCfg := &tls.Config{
		ServerName:         serverName,
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, // Certificate trust is explicitly pinned by SHA-256 fingerprint (TOFU).
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("ftp: server presented no TLS certificate")
			}
			observed = CertificateFingerprint(cs.PeerCertificates[0].Raw)
			return nil
		},
	}
	tc := tls.Client(rawConn, tlsCfg)
	if err := tc.HandshakeContext(ctx); err != nil {
		return TLSNone, "", err
	}
	if observed == "" {
		return TLSNone, "", errors.New("ftp: failed to observe server TLS certificate")
	}
	_ = tc.SetWriteDeadline(time.Now().Add(time.Second))
	_, _ = io.WriteString(tc, "QUIT\r\n")
	return TLSExplicit, observed, nil
}

// Dial connects, negotiates TLS (when configured), authenticates, and probes
// server capabilities (FEAT, UTF-8, TYPE I).
func Dial(ctx context.Context, addr string, cfg Config) (*Client, error) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("ftp: invalid address %q: %w", addr, err)
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Second
	}
	if cfg.ServerName == "" {
		cfg.ServerName = host
	}
	if cfg.DialContext == nil {
		d := &net.Dialer{Timeout: cfg.Timeout, KeepAlive: 30 * time.Second}
		cfg.DialContext = d.DialContext
	}

	effectiveMode := cfg.TLSMode
	if effectiveMode == TLSAuto && portStr == "990" {
		effectiveMode = TLSImplicit
	}
	c := &Client{
		cfg:      cfg,
		tlsMode:  effectiveMode,
		addr:     addr,
		dialHost: host,
		hasEPSV:  true, // Try EPSV first; automatically fall back to PASV on 5xx.
	}
	if effectiveMode != TLSNone {
		c.tlsCfg = c.buildTLSConfig()
	}

	rawConn, err := cfg.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	c.conn = rawConn
	if err := c.initSession(ctx); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

func (c *Client) buildTLSConfig() *tls.Config {
	customTrust := c.cfg.TLSFingerprint != "" || c.cfg.OnVerifyCertificate != nil
	return &tls.Config{
		ServerName:         c.cfg.ServerName,
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: customTrust, // System PKI verification when no fingerprint/callback is provided.
		ClientSessionCache: tls.NewLRUClientSessionCache(16),
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("ftp: server presented no TLS certificate")
			}
			fp := CertificateFingerprint(cs.PeerCertificates[0].Raw)
			expected := c.cfg.TLSFingerprint
			if expected == "" && c.fingerprint != "" {
				// Pin passive data channels strictly to the already-verified control channel cert.
				expected = c.fingerprint
			}
			if expected != "" {
				if fp != expected {
					return fmt.Errorf("%w: expected %s, got %s", ErrFingerprintMismatch, expected, fp)
				}
				c.fingerprint = fp
				return nil
			}
			if c.cfg.OnVerifyCertificate != nil {
				if err := c.cfg.OnVerifyCertificate(fp); err != nil {
					return err
				}
			}
			c.fingerprint = fp
			return nil
		},
	}
}

func (c *Client) initSession(ctx context.Context) error {
	stop := context.AfterFunc(ctx, func() { _ = c.conn.SetDeadline(time.Now()) })
	defer func() {
		stop()
		_ = c.conn.SetDeadline(time.Time{})
	}()

	if c.tlsMode == TLSImplicit {
		tc := tls.Client(c.conn, c.tlsCfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			return err
		}
		c.conn = tc
	}
	c.tp = textproto.NewConn(c.conn)

	code, msg, err := c.tp.ReadResponse(220)
	if err != nil {
		return protoOrErr(code, msg, err)
	}

	switch c.tlsMode {
	case TLSExplicit:
		if _, _, err := c.cmdLocked(234, "AUTH TLS"); err != nil {
			return err
		}
		tc := tls.Client(c.conn, c.tlsCfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			return err
		}
		c.conn = tc
		c.tp = textproto.NewConn(c.conn)
	case TLSAuto:
		code, msg, err := c.rawCmdLocked("AUTH TLS")
		if err != nil {
			return err
		}
		if code == 234 {
			tc := tls.Client(c.conn, c.tlsCfg)
			if err := tc.HandshakeContext(ctx); err != nil {
				return err
			}
			c.conn = tc
			c.tp = textproto.NewConn(c.conn)
			c.tlsMode = TLSExplicit
		} else {
			if c.cfg.TLSFingerprint != "" {
				return &ProtoError{Code: code, Message: msg}
			}
			c.tlsMode = TLSNone
			c.tlsCfg = nil
		}
	}

	user := c.cfg.Username
	pass := c.cfg.Password
	if user == "" {
		user = "anonymous"
		if pass == "" {
			pass = "smallssh@local"
		}
	}
	if err := checkArg(user); err != nil {
		return err
	}
	if err := checkArg(pass); err != nil {
		return err
	}
	code, msg, err = c.rawCmdLocked("USER %s", user)
	if err != nil {
		return err
	}
	switch code {
	case 230:
		// Logged in without password.
	case 331:
		if _, _, err := c.cmdLocked(230, "PASS %s", pass); err != nil {
			return err
		}
	default:
		return &ProtoError{Code: code, Message: msg}
	}

	if c.tlsMode != TLSNone {
		if _, _, err := c.cmdLocked(200, "PBSZ 0"); err != nil {
			return err
		}
		if _, _, err := c.cmdLocked(200, "PROT P"); err != nil {
			return err
		}
	}

	c.probeFeaturesLocked()
	if c.hasUTF8 {
		_, _, _ = c.rawCmdLocked("OPTS UTF8 ON")
	}
	if _, _, err := c.cmdLocked(200, "TYPE I"); err != nil {
		return err
	}
	return nil
}

func (c *Client) probeFeaturesLocked() {
	code, msg, err := c.rawCmdLocked("FEAT")
	if err != nil || code != 211 {
		return
	}
	for _, line := range strings.Split(msg, "\n") {
		f := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(f, "MLST") || f == "MLSD":
			c.hasMLSD = true
		case f == "UTF8":
			c.hasUTF8 = true
		case f == "SIZE":
			c.hasSIZE = true
		case f == "MDTM":
			c.hasMDTM = true
		case strings.HasPrefix(f, "REST STREAM"):
			c.hasREST = true
		case f == "EPSV":
			c.hasEPSV = true
		}
	}
}

// NegotiatedTLSMode returns the actual TLS mode in use after connection setup.
func (c *Client) NegotiatedTLSMode() TLSMode {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.tlsMode
}

// Fingerprint returns the verified server TLS certificate fingerprint (empty for plain FTP).
func (c *Client) Fingerprint() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.fingerprint
}

// Closed reports whether Close has been called.
func (c *Client) Closed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

// Close sends a best-effort QUIT and closes the control connection.
func (c *Client) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	conn := c.conn
	c.mu.Unlock()
	if conn != nil {
		_ = conn.SetWriteDeadline(time.Now().Add(300 * time.Millisecond))
		_, _ = io.WriteString(conn, "QUIT\r\n")
		return conn.Close()
	}
	return nil
}

// NoOp sends an FTP NOOP command to verify the control connection is alive.
func (c *Client) NoOp(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return net.ErrClosed
	}
	release := c.bindLocked(ctx)
	defer release()
	_, _, err := c.cmdLocked(200, "NOOP")
	return err
}

// List lists entries in remote directory dir using MLSD when supported, falling
// back to LIST (Unix and Windows/DOS formats) automatically.
func (c *Client) List(ctx context.Context, dir string) ([]Entry, error) {
	dir, err := cleanPath(dir)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, net.ErrClosed
	}
	release := c.bindLocked(ctx)
	defer release()

	if c.hasMLSD {
		entries, err := c.listMLSDLocked(ctx, dir)
		if err == nil {
			return entries, nil
		}
		var pe *ProtoError
		if errors.As(err, &pe) && (pe.Code == 500 || pe.Code == 501 || pe.Code == 502) {
			c.hasMLSD = false
		} else {
			return nil, err
		}
	}
	return c.listClassicLocked(ctx, dir)
}

func (c *Client) listMLSDLocked(ctx context.Context, dir string) ([]Entry, error) {
	dc, err := c.openDataLocked(ctx, "MLSD %s", dir)
	if err != nil {
		return nil, err
	}
	var entries []Entry
	scanner := bufio.NewScanner(dc)
	scanner.Buffer(make([]byte, 0, 16*1024), 1<<20)
	for scanner.Scan() {
		if e, ok := parseMLSDLine(scanner.Text()); ok {
			if e.Name != "." && e.Name != ".." {
				entries = append(entries, e)
			}
		}
	}
	scanErr := scanner.Err()
	_ = dc.Close()
	_, _, replyErr := c.readTransferCompleteLocked()
	if scanErr != nil {
		return nil, scanErr
	}
	if replyErr != nil {
		return nil, replyErr
	}
	return entries, nil
}

func (c *Client) listClassicLocked(ctx context.Context, dir string) ([]Entry, error) {
	dc, err := c.openDataLocked(ctx, "LIST %s", dir)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	var entries []Entry
	scanner := bufio.NewScanner(dc)
	scanner.Buffer(make([]byte, 0, 16*1024), 1<<20)
	for scanner.Scan() {
		if e, ok := parseLISTLine(scanner.Text(), now); ok {
			if e.Name != "." && e.Name != ".." {
				entries = append(entries, e)
			}
		}
	}
	scanErr := scanner.Err()
	_ = dc.Close()
	_, _, replyErr := c.readTransferCompleteLocked()
	if scanErr != nil {
		return nil, scanErr
	}
	if replyErr != nil {
		return nil, replyErr
	}
	return entries, nil
}

// Stat retrieves metadata for a remote file or directory.
func (c *Client) Stat(ctx context.Context, p string) (Entry, error) {
	p, err := cleanPath(p)
	if err != nil {
		return Entry{}, err
	}
	if p == "/" {
		return Entry{Name: "/", IsDir: true, Mode: 0o755 | (1 << 31)}, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return Entry{}, net.ErrClosed
	}
	release := c.bindLocked(ctx)
	defer release()

	if c.hasMLSD {
		code, msg, err := c.rawCmdLocked("MLST %s", p)
		if err == nil && code == 250 {
			for _, line := range strings.Split(msg, "\n") {
				if e, ok := parseMLSDLine(line); ok {
					e.Name = path.Base(p)
					return e, nil
				}
			}
		} else if err == nil && code == 550 {
			return Entry{}, &ProtoError{Code: code, Message: msg}
		}
	}

	// Fallback: inspect parent directory listing for accurate mode/dir/symlink info.
	parent := path.Dir(p)
	base := path.Base(p)
	var entries []Entry
	if c.hasMLSD {
		entries, _ = c.listMLSDLocked(ctx, parent)
	}
	if entries == nil {
		entries, _ = c.listClassicLocked(ctx, parent)
	}
	for _, e := range entries {
		if e.Name == base {
			return e, nil
		}
	}

	// Last-resort probe via SIZE + MDTM for files or CWD for directories.
	if sz, err := c.sizeLocked(p); err == nil {
		e := Entry{Name: base, Size: sz, Mode: 0o644}
		if t, ok := c.mdtmLocked(p); ok {
			e.ModTime = t
		}
		return e, nil
	}
	if code, _, err := c.rawCmdLocked("CWD %s", p); err == nil && code == 250 {
		_, _, _ = c.rawCmdLocked("CWD /")
		return Entry{Name: base, IsDir: true, Mode: 0o755 | (1 << 31)}, nil
	}
	return Entry{}, ErrNotFound
}

func (c *Client) sizeLocked(p string) (int64, error) {
	code, msg, err := c.rawCmdLocked("SIZE %s", p)
	if err != nil {
		return 0, err
	}
	if code != 213 {
		return 0, &ProtoError{Code: code, Message: msg}
	}
	return strconv.ParseInt(strings.TrimSpace(msg), 10, 64)
}

func (c *Client) mdtmLocked(p string) (time.Time, bool) {
	code, msg, err := c.rawCmdLocked("MDTM %s", p)
	if err != nil || code != 213 {
		return time.Time{}, false
	}
	return parseFTPTime(strings.TrimSpace(msg))
}

// Retr downloads remote file p starting at byte offset into w.
func (c *Client) Retr(ctx context.Context, p string, offset int64, w io.Writer) error {
	p, err := cleanPath(p)
	if err != nil {
		return err
	}
	if offset < 0 {
		return errors.New("ftp: negative offset")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return net.ErrClosed
	}
	release := c.bindLocked(ctx)
	defer release()

	if offset > 0 {
		if _, _, err := c.cmdLocked(350, "REST %d", offset); err != nil {
			return err
		}
	}
	dc, err := c.openDataLocked(ctx, "RETR %s", p)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(w, dc)
	_ = dc.Close()
	_, _, replyErr := c.readTransferCompleteLocked()
	if copyErr != nil {
		return copyErr
	}
	return replyErr
}

// Stor uploads r to remote path p, overwriting any existing file.
func (c *Client) Stor(ctx context.Context, p string, r io.Reader) error {
	return c.StorFrom(ctx, p, 0, r)
}

// StorFrom uploads r to remote path p starting at offset (0 for full upload;
// >0 uses REST + STOR, falling back to APPE when REST is unsupported).
func (c *Client) StorFrom(ctx context.Context, p string, offset int64, r io.Reader) error {
	p, err := cleanPath(p)
	if err != nil {
		return err
	}
	if offset < 0 {
		return errors.New("ftp: negative offset")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return net.ErrClosed
	}
	release := c.bindLocked(ctx)
	defer release()

	cmd := "STOR %s"
	if offset > 0 {
		code, _, err := c.rawCmdLocked("REST %d", offset)
		if err != nil {
			return err
		}
		if code != 350 {
			cmd = "APPE %s"
		}
	}
	dc, err := c.openDataLocked(ctx, cmd, p)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(dc, r)
	closeErr := dc.Close()
	_, _, replyErr := c.readTransferCompleteLocked()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	return replyErr
}

// MakeDir creates a remote directory.
func (c *Client) MakeDir(ctx context.Context, p string) error {
	p, err := cleanPath(p)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return net.ErrClosed
	}
	release := c.bindLocked(ctx)
	defer release()
	_, _, err = c.cmdLocked(257, "MKD %s", p)
	return err
}

// RemoveFile deletes a remote file.
func (c *Client) RemoveFile(ctx context.Context, p string) error {
	p, err := cleanPath(p)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return net.ErrClosed
	}
	release := c.bindLocked(ctx)
	defer release()
	_, _, err = c.cmdLocked(250, "DELE %s", p)
	return err
}

// RemoveDir deletes an empty remote directory.
func (c *Client) RemoveDir(ctx context.Context, p string) error {
	p, err := cleanPath(p)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return net.ErrClosed
	}
	release := c.bindLocked(ctx)
	defer release()
	_, _, err = c.cmdLocked(250, "RMD %s", p)
	return err
}

// Rename renames or moves a remote file or directory.
func (c *Client) Rename(ctx context.Context, from, to string) error {
	from, err := cleanPath(from)
	if err != nil {
		return err
	}
	to, err = cleanPath(to)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return net.ErrClosed
	}
	release := c.bindLocked(ctx)
	defer release()
	if _, _, err := c.cmdLocked(350, "RNFR %s", from); err != nil {
		return err
	}
	_, _, err = c.cmdLocked(250, "RNTO %s", to)
	return err
}

// Chmod updates POSIX permissions via SITE CHMOD (returns ErrNotSupported when
// the server does not implement SITE CHMOD).
func (c *Client) Chmod(ctx context.Context, p string, mode uint32) error {
	p, err := cleanPath(p)
	if err != nil {
		return err
	}
	if mode > 0o7777 {
		return errors.New("ftp: invalid file mode")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return net.ErrClosed
	}
	release := c.bindLocked(ctx)
	defer release()
	_, _, err = c.cmdLocked(200, "SITE CHMOD %04o %s", mode, p)
	return err
}

func (c *Client) openDataLocked(ctx context.Context, format string, args ...any) (net.Conn, error) {
	port, err := c.enterPassiveLocked()
	if err != nil {
		return nil, err
	}
	dataAddr := net.JoinHostPort(c.dialHost, strconv.Itoa(port))
	dc, err := c.cfg.DialContext(ctx, "tcp", dataAddr)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = dc.SetDeadline(time.Now()) })

	// Send the transfer command on the control channel.
	code, msg, err := c.rawCmdLocked(format, args...)
	if err != nil {
		stop()
		_ = dc.Close()
		return nil, err
	}
	if code != 150 && code != 125 {
		stop()
		_ = dc.Close()
		return nil, &ProtoError{Code: code, Message: msg}
	}

	if c.tlsMode != TLSNone {
		tc := tls.Client(dc, c.tlsCfg.Clone())
		if err := tc.HandshakeContext(ctx); err != nil {
			stop()
			_ = dc.Close()
			_, _, _ = c.readTransferCompleteLocked()
			return nil, err
		}
		dc = tc
	}
	return &boundConn{Conn: dc, stop: stop}, nil
}

type boundConn struct {
	net.Conn
	stop func() bool
}

func (b *boundConn) Close() error {
	if b.stop != nil {
		b.stop()
	}
	return b.Conn.Close()
}

func (c *Client) enterPassiveLocked() (int, error) {
	if c.hasEPSV {
		code, msg, err := c.rawCmdLocked("EPSV")
		if err != nil {
			return 0, err
		}
		if code == 229 {
			if port, ok := parseEPSVPort(msg); ok {
				return port, nil
			}
			return 0, fmt.Errorf("ftp: invalid EPSV response %q", msg)
		}
		if code == 500 || code == 502 || code == 504 || code == 522 {
			c.hasEPSV = false
		} else {
			return 0, &ProtoError{Code: code, Message: msg}
		}
	}
	code, msg, err := c.rawCmdLocked("PASV")
	if err != nil {
		return 0, err
	}
	if code != 227 {
		return 0, &ProtoError{Code: code, Message: msg}
	}
	port, ok := parsePASVPort(msg)
	if !ok {
		return 0, fmt.Errorf("ftp: invalid PASV response %q", msg)
	}
	return port, nil
}

func parseEPSVPort(msg string) (int, bool) {
	start := strings.IndexByte(msg, '(')
	end := strings.LastIndexByte(msg, ')')
	if start < 0 || end <= start+4 {
		return 0, false
	}
	inner := msg[start+1 : end]
	delim := inner[0]
	parts := strings.Split(inner, string(delim))
	if len(parts) != 5 {
		return 0, false
	}
	port, err := strconv.Atoi(parts[3])
	if err != nil || port < 1 || port > 65535 {
		return 0, false
	}
	return port, true
}

func parsePASVPort(msg string) (int, bool) {
	start := strings.IndexByte(msg, '(')
	end := strings.LastIndexByte(msg, ')')
	if start < 0 || end <= start+1 {
		return 0, false
	}
	parts := strings.Split(msg[start+1:end], ",")
	if len(parts) != 6 {
		return 0, false
	}
	p1, err1 := strconv.Atoi(strings.TrimSpace(parts[4]))
	p2, err2 := strconv.Atoi(strings.TrimSpace(parts[5]))
	if err1 != nil || err2 != nil || p1 < 0 || p1 > 255 || p2 < 0 || p2 > 255 {
		return 0, false
	}
	port := p1*256 + p2
	if port < 1 || port > 65535 {
		return 0, false
	}
	return port, true
}

func (c *Client) readTransferCompleteLocked() (int, string, error) {
	code, msg, err := c.tp.ReadResponse(0)
	if err != nil {
		return code, msg, protoOrErr(code, msg, err)
	}
	if code != 226 && code != 250 {
		return code, msg, &ProtoError{Code: code, Message: msg}
	}
	return code, msg, nil
}

func (c *Client) cmdLocked(expectCode int, format string, args ...any) (int, string, error) {
	code, msg, err := c.rawCmdLocked(format, args...)
	if err != nil {
		return code, msg, err
	}
	if expectCode > 0 && code != expectCode {
		return code, msg, &ProtoError{Code: code, Message: msg}
	}
	return code, msg, nil
}

func (c *Client) rawCmdLocked(format string, args ...any) (int, string, error) {
	if _, err := c.tp.Cmd(format, args...); err != nil {
		return 0, "", err
	}
	code, msg, err := c.tp.ReadResponse(0)
	if err != nil {
		return code, msg, protoOrErr(code, msg, err)
	}
	return code, msg, nil
}

func (c *Client) bindLocked(ctx context.Context) func() {
	stop := context.AfterFunc(ctx, func() { _ = c.conn.SetDeadline(time.Now()) })
	if dl, ok := ctx.Deadline(); ok {
		_ = c.conn.SetDeadline(dl)
	} else {
		_ = c.conn.SetDeadline(time.Time{})
	}
	return func() {
		stop()
		_ = c.conn.SetDeadline(time.Time{})
	}
}

func checkArg(s string) error {
	if strings.ContainsAny(s, "\r\n\x00") {
		return errors.New("ftp: control character in command argument")
	}
	return nil
}

func cleanPath(p string) (string, error) {
	if err := checkArg(p); err != nil {
		return "", err
	}
	if p == "" {
		return "/", nil
	}
	cleaned := path.Clean("/" + strings.TrimLeft(p, "/"))
	return cleaned, nil
}

func protoOrErr(code int, msg string, err error) error {
	if code >= 400 {
		return &ProtoError{Code: code, Message: msg}
	}
	return err
}
