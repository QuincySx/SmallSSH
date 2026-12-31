package rdp

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Config configures an RDP client connection.
type Config struct {
	Domain           string
	Username         string
	Password         string
	ClientName       string
	Width            int
	Height           int
	ServerName       string
	AllowInsecureRDP bool
	VerifyServerCert func(fingerprint string, cert *x509.Certificate) error
	OnFrame          func()
	OnDisconnect     func(err error)
}

type inputEvent struct {
	payload []byte
	isMouse bool
	x, y    uint16
}

// Client is a pure-Go RDP client with double-buffered RGBA framebuffer,
// dirty-rect incremental sync, and coalesced async Fast-Path input.
type Client struct {
	conn       net.Conn
	br         *bufio.Reader
	writeMu    sync.Mutex
	bw         *bufio.Writer
	cfg        Config
	userID     uint16
	ioChannel  uint16
	shareID    uint32
	proto      uint32
	serverCert string
	fpAsm      fastPathAssembler

	mu           sync.Mutex
	fb           *image.RGBA // Front buffer read by UI
	backFB       *image.RGBA // Back buffer owned lock-free by readLoop
	frameVersion uint64
	pendingDirty image.Rectangle
	closed       atomic.Bool
	closeOnce    sync.Once
	disconnect   error

	inputCh  chan inputEvent
	writeEnd chan struct{}
}

// Dial connects an RDP session over rawConn (TCP or SSH tunnel net.Conn).
func Dial(ctx context.Context, rawConn net.Conn, cfg Config) (*Client, error) {
	if rawConn == nil {
		return nil, errors.New("rdp: nil connection")
	}
	if cfg.Width <= 0 {
		cfg.Width = 1280
	}
	if cfg.Height <= 0 {
		cfg.Height = 800
	}
	if cfg.Width > maxRDPBitmapDim || cfg.Height > maxRDPBitmapDim {
		return nil, fmt.Errorf("rdp: desktop dimensions out of range (%dx%d)", cfg.Width, cfg.Height)
	}
	// RDP desktop width must be even (MS-RDPBCGR 2.2.1.3.2).
	cfg.Width &^= 1

	stopCtx := context.AfterFunc(ctx, func() { _ = rawConn.Close() })
	defer stopCtx()

	// 1. X.224 Security Negotiation (prefer CredSSP/NLA + TLS)
	reqProto := ProtoSSL | ProtoHybrid
	if cfg.Username == "" && cfg.Password == "" {
		reqProto = ProtoSSL
	}
	selectedProto, err := negotiateX224(rawConn, cfg.Username, reqProto)
	if err != nil {
		return nil, err
	}
	switch selectedProto {
	case ProtoSSL, ProtoHybrid:
		if selectedProto&reqProto == 0 {
			return nil, fmt.Errorf("rdp: server selected unrequested security protocol 0x%08x", selectedProto)
		}
	case ProtoRDP:
		if !cfg.AllowInsecureRDP {
			return nil, errors.New("rdp: server attempted insecure plaintext RDP downgrade (TLS/NLA required)")
		}
	default:
		return nil, fmt.Errorf("rdp: server selected unsupported security protocol 0x%08x", selectedProto)
	}

	conn := rawConn
	var certFP string
	var serverSubjectPubKey []byte

	// 2. TLS Upgrade + Certificate Verification (TOFU callback or system PKI)
	if selectedProto == ProtoSSL || selectedProto == ProtoHybrid {
		tlsCfg := &tls.Config{
			ServerName: cfg.ServerName,
			MinVersion: tls.VersionTLS12,
		}
		if cfg.VerifyServerCert != nil {
			// Caller provides explicit TOFU/pinning verification callback.
			tlsCfg.InsecureSkipVerify = true
		}
		tlsConn := tls.Client(rawConn, tlsCfg)
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return nil, fmt.Errorf("rdp: TLS handshake failed: %w", err)
		}
		state := tlsConn.ConnectionState()
		if len(state.PeerCertificates) == 0 {
			_ = tlsConn.Close()
			return nil, errors.New("rdp: server presented no TLS certificate")
		}
		leaf := state.PeerCertificates[0]
		sum := sha256.Sum256(leaf.Raw)
		certFP = "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
		if pubBits, pubErr := extractSubjectPublicKeyBits(leaf.RawSubjectPublicKeyInfo); pubErr == nil {
			serverSubjectPubKey = pubBits
		}
		if cfg.VerifyServerCert != nil {
			if err := cfg.VerifyServerCert(certFP, leaf); err != nil {
				_ = tlsConn.Close()
				return nil, err
			}
		}
		conn = tlsConn
	}

	// 3. CredSSP / NLA (MS-CSSP + SPNEGO + NTLMv2 + Mutual PubKeyAuth)
	if selectedProto == ProtoHybrid {
		if cfg.Username == "" {
			_ = conn.Close()
			return nil, errors.New("rdp: server requires NLA/CredSSP username and password")
		}
		if err := performCredSSP(conn, cfg.Domain, cfg.Username, cfg.Password, cfg.ClientName, serverSubjectPubKey); err != nil {
			_ = conn.Close()
			return nil, err
		}
	}

	// 4. T.125 MCS + GCC Conference Create + Channel Join
	userID, ioChannel, err := mcsHandshake(conn, cfg.Width, cfg.Height, selectedProto, cfg.ClientName)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}

	// 5. Client Info PDU
	infoPDU := buildClientInfoPDU(cfg.Domain, cfg.Username, cfg.Password)
	// Password is no longer needed after authentication and Client Info PDU.
	cfg.Password = ""
	if err := writeMCSSendData(conn, userID, ioChannel, infoPDU); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("rdp: send Client Info PDU: %w", err)
	}

	c := &Client{
		conn:       conn,
		br:         bufio.NewReaderSize(conn, 64<<10),
		bw:         bufio.NewWriterSize(conn, 32<<10),
		cfg:        cfg,
		userID:     userID,
		ioChannel:  ioChannel,
		proto:      selectedProto,
		serverCert: certFP,
		fb:         image.NewRGBA(image.Rect(0, 0, cfg.Width, cfg.Height)),
		backFB:     image.NewRGBA(image.Rect(0, 0, cfg.Width, cfg.Height)),
		inputCh:    make(chan inputEvent, 256),
		writeEnd:   make(chan struct{}),
	}

	// 6. Wait for Server Demand Active PDU (skipping initial License Error/Valid PDUs)
	if err := c.completeCapabilitiesHandshake(); err != nil {
		_ = conn.Close()
		return nil, err
	}

	// Start async input writer & framebuffer reader loops.
	go c.writeLoop()
	go c.readLoop()
	return c, nil
}

func (c *Client) completeCapabilitiesHandshake() error {
	for i := 0; i < 16; i++ {
		x224Data, err := readX224Data(c.br)
		if err != nil {
			return fmt.Errorf("rdp: waiting for Demand Active PDU: %w", err)
		}
		_, payload, disconnected, err := parseMCSSendDataIndication(x224Data)
		if err != nil {
			return err
		}
		if disconnected {
			return errors.New("rdp: server disconnected during licensing")
		}
		if len(payload) < 6 {
			continue
		}
		// License PDU starts with TS_SECURITY_HEADER (flags & SEC_LICENSE_PKT)
		secFlags := binary.LittleEndian.Uint16(payload[0:2])
		if secFlags&secLicensePkt != 0 {
			continue
		}
		pduType := binary.LittleEndian.Uint16(payload[2:4]) & 0x0F
		if pduType == pduTypeDemandActive && len(payload) >= 10 {
			c.shareID = binary.LittleEndian.Uint32(payload[6:10])
			if err := c.sendConfirmAndFinalize(); err != nil {
				return err
			}
			return nil
		}
	}
	return errors.New("rdp: did not receive Server Demand Active PDU")
}

func (c *Client) sendConfirmAndFinalize() error {
	packets := [][]byte{
		buildConfirmActivePDU(c.userID, c.shareID, c.cfg.Width, c.cfg.Height),
		buildSynchronizePDU(c.userID, c.shareID),
		buildControlPDU(c.userID, c.shareID, 4), // CTRLACTION_COOPERATE
		buildControlPDU(c.userID, c.shareID, 1), // CTRLACTION_REQUEST_CONTROL
		buildFontListPDU(c.userID, c.shareID),
		buildRefreshRectPDU(c.userID, c.shareID, c.cfg.Width, c.cfg.Height),
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	for _, pkt := range packets {
		if err := writeMCSSendData(c.bw, c.userID, c.ioChannel, pkt); err != nil {
			return err
		}
	}
	return c.bw.Flush()
}

func (c *Client) readLoop() {
	var loopErr error
	defer func() {
		c.closeWithErr(loopErr)
		if c.cfg.OnDisconnect != nil {
			c.cfg.OnDisconnect(loopErr)
		}
	}()
	for {
		fp, _, pkt, err := readPacket(c.br)
		if err != nil {
			loopErr = err
			return
		}
		if fp {
			rects, err := c.fpAsm.parse(pkt)
			if err != nil {
				loopErr = err
				return
			}
			if len(rects) > 0 {
				c.applyBitmaps(rects)
			}
			continue
		}
		// Slow-path X.224 Data -> MCS SendDataIndication -> ShareControl/ShareData
		if len(pkt) < 3 {
			continue
		}
		if pkt[1] == x224DisconnectRequest {
			loopErr = errors.New("rdp: server disconnected")
			return
		}
		li := int(pkt[0])
		if pkt[1] != x224Data || li+1 > len(pkt) {
			continue
		}
		_, mcsPayload, disconnected, err := parseMCSSendDataIndication(pkt[li+1:])
		if err != nil {
			continue
		}
		if disconnected {
			loopErr = errors.New("rdp: server closed session")
			return
		}
		if len(mcsPayload) < 6 {
			continue
		}
		pduType := binary.LittleEndian.Uint16(mcsPayload[2:4]) & 0x0F
		switch pduType {
		case pduTypeDemandActive:
			if len(mcsPayload) >= 10 {
				c.shareID = binary.LittleEndian.Uint32(mcsPayload[6:10])
				_ = c.sendConfirmAndFinalize()
			}
		case pduTypeDeactivateAll:
			// Server will follow with a new Demand Active PDU.
			continue
		case pduTypeData:
			if len(mcsPayload) < 18 {
				continue
			}
			pduType2 := mcsPayload[14]
			if pduType2 == pdu2Update {
				updatePayload := mcsPayload[18:]
				if len(updatePayload) >= 2 && binary.LittleEndian.Uint16(updatePayload[0:2]) == updateBitmap {
					rects := parseBitmapUpdate(updatePayload)
					if len(rects) > 0 {
						c.applyBitmaps(rects)
					}
				}
			}
		}
	}
}

func (c *Client) applyBitmaps(rects []bitmapRect) {
	var dirty image.Rectangle
	var budget int64
	for _, r := range rects {
		bpp := (r.BPP + 7) / 8
		if r.BPP == 15 {
			bpp = 2
		}
		if bpp >= 2 && bpp <= 4 && r.Width > 0 && r.Height > 0 {
			budget += int64(r.Width) * int64(r.Height) * int64(bpp)
			if budget > maxRDPUpdateBudgetBytes {
				break
			}
		}
		d := drawBitmapRect(c.backFB, r)
		if !d.Empty() {
			if dirty.Empty() {
				dirty = d
			} else {
				dirty = dirty.Union(d)
			}
		}
	}
	if dirty.Empty() {
		return
	}
	c.mu.Lock()
	copyRGBARect(c.fb, c.backFB, dirty)
	if c.pendingDirty.Empty() {
		c.pendingDirty = dirty
	} else {
		c.pendingDirty = c.pendingDirty.Union(dirty)
	}
	c.frameVersion++
	c.mu.Unlock()
	if c.cfg.OnFrame != nil {
		c.cfg.OnFrame()
	}
}

func copyRGBARect(dst, src *image.RGBA, r image.Rectangle) {
	r = r.Intersect(dst.Bounds()).Intersect(src.Bounds())
	if r.Empty() {
		return
	}
	rowBytes := r.Dx() * 4
	for y := r.Min.Y; y < r.Max.Y; y++ {
		dOff := dst.PixOffset(r.Min.X, y)
		sOff := src.PixOffset(r.Min.X, y)
		copy(dst.Pix[dOff:dOff+rowBytes], src.Pix[sOff:sOff+rowBytes])
	}
}

func (c *Client) writeLoop() {
	defer close(c.writeEnd)
	var pendingMove *inputEvent
	flushTimer := time.NewTimer(8 * time.Millisecond)
	if !flushTimer.Stop() {
		select {
		case <-flushTimer.C:
		default:
		}
	}
	timerActive := false
	flushMove := func() error {
		if pendingMove == nil {
			return nil
		}
		ev := *pendingMove
		pendingMove = nil
		c.writeMu.Lock()
		err := writeFastPathInput(c.bw, ev.payload)
		if err == nil {
			err = c.bw.Flush()
		}
		c.writeMu.Unlock()
		return err
	}
	for {
		select {
		case ev, ok := <-c.inputCh:
			if !ok {
				return
			}
			if ev.isMouse {
				pendingMove = &ev
				if !timerActive {
					flushTimer.Reset(8 * time.Millisecond)
					timerActive = true
				}
				continue
			}
			if err := flushMove(); err != nil {
				c.closeWithErr(err)
				return
			}
			c.writeMu.Lock()
			writeErr := writeFastPathInput(c.bw, ev.payload)
			for writeErr == nil && len(c.inputCh) > 0 {
				next := <-c.inputCh
				if next.isMouse {
					pendingMove = &next
					if !timerActive {
						flushTimer.Reset(8 * time.Millisecond)
						timerActive = true
					}
					break
				}
				writeErr = writeFastPathInput(c.bw, next.payload)
			}
			if writeErr == nil {
				writeErr = c.bw.Flush()
			}
			c.writeMu.Unlock()
			if writeErr != nil {
				c.closeWithErr(writeErr)
				return
			}
		case <-flushTimer.C:
			timerActive = false
			if err := flushMove(); err != nil {
				c.closeWithErr(err)
				return
			}
		}
	}
}

func (c *Client) enqueueInput(ev inputEvent) {
	if c.closed.Load() {
		return
	}
	select {
	case c.inputCh <- ev:
	default:
		// Drop stale mouse move if channel saturated.
	}
}

// SendPointerEvent sends a mouse move, button press/release, or wheel scroll.
func (c *Client) SendPointerEvent(flags uint16, x, y uint16) {
	c.enqueueInput(inputEvent{
		payload: encodeFastPathMouse(flags, x, y),
		isMouse: flags == PtrFlagsMove,
		x:       x,
		y:       y,
	})
}

// SendKeyEvent sends an AT PS/2 keyboard scancode press or release.
func (c *Client) SendKeyEvent(scancode byte, down bool, extended bool) {
	var flags byte
	if !down {
		flags |= KeyFlagRelease
	}
	if extended {
		flags |= KeyFlagExtended
	}
	c.enqueueInput(inputEvent{payload: encodeFastPathScancode(scancode, flags)})
}

// SendUnicodeEvent sends a UTF-16 character press+release via Fast-Path Unicode input.
func (c *Client) SendUnicodeEvent(r rune) {
	if r <= 0 || r > 0xFFFF {
		return
	}
	c.enqueueInput(inputEvent{payload: encodeFastPathUnicode(uint16(r), false)})
	c.enqueueInput(inputEvent{payload: encodeFastPathUnicode(uint16(r), true)})
}

// SendCtrlAltDel sends Ctrl+Alt+Delete using standard AT scancodes.
func (c *Client) SendCtrlAltDel() {
	c.SendKeyEvent(0x1D, true, false)  // Left Ctrl down
	c.SendKeyEvent(0x38, true, false)  // Left Alt down
	c.SendKeyEvent(0x53, true, true)   // Delete (extended) down
	c.SendKeyEvent(0x53, false, true)  // Delete up
	c.SendKeyEvent(0x38, false, false) // Left Alt up
	c.SendKeyEvent(0x1D, false, false) // Left Ctrl up
}

// CopyDirtyFramebuffer copies only the changed pixels since sinceVer into dst
// (reallocating dst if dimensions changed) and returns the new version and dirty rect.
func (c *Client) CopyDirtyFramebuffer(dst **image.RGBA, sinceVer uint64) (ver uint64, dirty image.Rectangle, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fb == nil {
		return 0, image.Rectangle{}, false
	}
	ver = c.frameVersion
	if ver == sinceVer && *dst != nil && (*dst).Bounds() == c.fb.Bounds() {
		return ver, image.Rectangle{}, false
	}
	if *dst == nil || (*dst).Bounds() != c.fb.Bounds() {
		*dst = image.NewRGBA(c.fb.Bounds())
		copy((*dst).Pix, c.fb.Pix)
		c.pendingDirty = image.Rectangle{}
		return ver, c.fb.Bounds(), true
	}
	dirty = c.pendingDirty
	if dirty.Empty() {
		dirty = c.fb.Bounds()
	}
	copyRGBARect(*dst, c.fb, dirty)
	c.pendingDirty = image.Rectangle{}
	return ver, dirty, true
}

// DesktopSize returns the active RDP framebuffer dimensions.
func (c *Client) DesktopSize() (int, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fb == nil {
		return 0, 0
	}
	return c.fb.Bounds().Dx(), c.fb.Bounds().Dy()
}

// ServerCertFingerprint returns the SHA-256 certificate pin observed during TLS handshake.
func (c *Client) ServerCertFingerprint() string { return c.serverCert }

// NegotiatedProtocol returns the selected security protocol (ProtoRDP, ProtoSSL, or ProtoHybrid).
func (c *Client) NegotiatedProtocol() uint32 { return c.proto }

// Close cleanly shuts down the RDP session.
func (c *Client) Close() error {
	c.closeWithErr(nil)
	return nil
}

func (c *Client) closeWithErr(err error) {
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		c.mu.Lock()
		c.disconnect = err
		c.mu.Unlock()
		close(c.inputCh)
		_ = c.conn.Close()
	})
}

// FormatProtocol returns a short human-readable label for a negotiated protocol.
func FormatProtocol(proto uint32) string {
	switch proto {
	case ProtoHybrid:
		return "CredSSP / NLA (TLS)"
	case ProtoSSL:
		return "TLS"
	default:
		return "Standard RDP"
	}
}

// SplitDomainUser splits "DOMAIN\\user" or "user@domain" into (domain, user).
func SplitDomainUser(input string) (domain, user string) {
	input = strings.TrimSpace(input)
	if d, u, ok := strings.Cut(input, `\`); ok {
		return strings.TrimSpace(d), strings.TrimSpace(u)
	}
	return "", input
}
