package ftp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type mockFTPFile struct {
	data  []byte
	isDir bool
	mode  os.FileMode
	mod   time.Time
}

type mockFTPServer struct {
	t           *testing.T
	tlsMode     TLSMode
	tlsCert     *tls.Certificate
	disableMLSD bool
	disableEPSV bool
	user        string
	pass        string
	mu          sync.Mutex
	files       map[string]*mockFTPFile
}

func newMockFTPServer(t *testing.T, mode TLSMode, user, pass string) (*mockFTPServer, string, string, func()) {
	t.Helper()
	s := &mockFTPServer{
		t:       t,
		tlsMode: mode,
		user:    user,
		pass:    pass,
		files: map[string]*mockFTPFile{
			"/":           {isDir: true, mode: 0o755, mod: time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)},
			"/hello.txt":  {data: []byte("hello ftp world!"), mode: 0o644, mod: time.Date(2026, 12, 30, 10, 1, 0, 0, time.UTC)},
			"/docs":       {isDir: true, mode: 0o755, mod: time.Date(2026, 12, 30, 10, 2, 0, 0, time.UTC)},
			"/docs/a.txt": {data: []byte("nested content"), mode: 0o640, mod: time.Date(2026, 12, 30, 10, 3, 0, 0, time.UTC)},
		},
	}
	var fp string
	if mode != TLSNone {
		cert, certFP := makeTestCert(t)
		s.tlsCert = &cert
		fp = certFP
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer c.Close()
				s.serveConn(c)
			}(conn)
		}
	}()
	return s, ln.Addr().String(), fp, func() {
		_ = ln.Close()
		wg.Wait()
	}
}

func makeTestCert(t *testing.T) (tls.Certificate, string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}, CertificateFingerprint(der)
}

func (s *mockFTPServer) tlsConfig() *tls.Config {
	return &tls.Config{Certificates: []tls.Certificate{*s.tlsCert}, MinVersion: tls.VersionTLS12}
}

func (s *mockFTPServer) serveConn(raw net.Conn) {
	conn := raw
	if s.tlsMode == TLSImplicit {
		tc := tls.Server(conn, s.tlsConfig())
		if err := tc.Handshake(); err != nil {
			return
		}
		conn = tc
	}
	writeLine := func(line string) {
		_, _ = io.WriteString(conn, line+"\r\n")
	}
	writeLine("220 MockFTP Ready")
	r := bufio.NewReader(conn)

	var (
		authed   bool
		gotUser  string
		dataLn   net.Listener
		useTLS   = s.tlsMode == TLSImplicit
		restOff  int64
		rnfrPath string
	)
	closeDataLn := func() {
		if dataLn != nil {
			_ = dataLn.Close()
			dataLn = nil
		}
	}
	defer closeDataLn()

	acceptData := func() (net.Conn, error) {
		if dataLn == nil {
			return nil, errors.New("no passive listener")
		}
		dc, err := dataLn.Accept()
		closeDataLn()
		if err != nil {
			return nil, err
		}
		if useTLS {
			tc := tls.Server(dc, s.tlsConfig())
			if err := tc.Handshake(); err != nil {
				_ = dc.Close()
				return nil, err
			}
			return tc, nil
		}
		return dc, nil
	}

	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		cmd, arg, _ := strings.Cut(line, " ")
		cmd = strings.ToUpper(strings.TrimSpace(cmd))

		switch cmd {
		case "QUIT":
			writeLine("221 Bye")
			return
		case "AUTH":
			if s.tlsMode == TLSExplicit && strings.EqualFold(arg, "TLS") {
				writeLine("234 Proceed with TLS")
				tc := tls.Server(conn, s.tlsConfig())
				if err := tc.Handshake(); err != nil {
					return
				}
				conn = tc
				r = bufio.NewReader(conn)
				useTLS = true
			} else {
				writeLine("504 Not supported")
			}
		case "USER":
			gotUser = arg
			writeLine("331 Password required")
		case "PASS":
			if gotUser == s.user && (s.pass == "" || arg == s.pass) {
				authed = true
				writeLine("230 Logged in")
			} else {
				writeLine("530 Login incorrect")
			}
		case "PBSZ":
			writeLine("200 PBSZ=0")
		case "PROT":
			writeLine("200 Protection level set")
		case "FEAT":
			writeLine("211-Features:")
			if !s.disableMLSD {
				writeLine(" MLST type*;size*;modify*;unix.mode*;")
				writeLine(" MLSD")
			}
			writeLine(" UTF8")
			writeLine(" SIZE")
			writeLine(" MDTM")
			writeLine(" REST STREAM")
			if !s.disableEPSV {
				writeLine(" EPSV")
			}
			writeLine("211 End")
		case "OPTS":
			writeLine("200 OK")
		case "TYPE":
			writeLine("200 Type set to I")
		case "NOOP":
			writeLine("200 OK")
		case "EPSV":
			if s.disableEPSV {
				writeLine("502 EPSV disabled")
				continue
			}
			closeDataLn()
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				writeLine("425 Failed")
				continue
			}
			dataLn = ln
			port := ln.Addr().(*net.TCPAddr).Port
			writeLine(fmt.Sprintf("229 Entering Extended Passive Mode (|||%d|)", port))
		case "PASV":
			closeDataLn()
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				writeLine("425 Failed")
				continue
			}
			dataLn = ln
			port := ln.Addr().(*net.TCPAddr).Port
			writeLine(fmt.Sprintf("227 Entering Passive Mode (127,0,0,1,%d,%d)", port/256, port%256))
		case "REST":
			off, _ := strconv.ParseInt(strings.TrimSpace(arg), 10, 64)
			restOff = off
			writeLine("350 Restarting at " + strconv.FormatInt(off, 10))
		case "MLST":
			if !authed || s.disableMLSD {
				writeLine("502 Unsupported")
				continue
			}
			p := path.Clean("/" + arg)
			s.mu.Lock()
			f := s.files[p]
			s.mu.Unlock()
			if f == nil {
				writeLine("550 Not found")
				continue
			}
			writeLine("250-Listing " + p)
			writeLine(" " + s.mlsdLine(path.Base(p), f))
			writeLine("250 End")
		case "MLSD":
			if !authed || s.disableMLSD {
				writeLine("502 Unsupported")
				continue
			}
			dir := path.Clean("/" + arg)
			writeLine("150 Opening MLSD")
			dc, err := acceptData()
			if err != nil {
				writeLine("425 Data error")
				continue
			}
			for _, name := range s.children(dir) {
				s.mu.Lock()
				f := s.files[path.Join(dir, name)]
				s.mu.Unlock()
				_, _ = io.WriteString(dc, s.mlsdLine(name, f)+"\r\n")
			}
			_ = dc.Close()
			writeLine("226 Transfer complete")
		case "LIST":
			if !authed {
				writeLine("530 Not logged in")
				continue
			}
			dir := path.Clean("/" + arg)
			writeLine("150 Opening LIST")
			dc, err := acceptData()
			if err != nil {
				writeLine("425 Data error")
				continue
			}
			for _, name := range s.children(dir) {
				s.mu.Lock()
				f := s.files[path.Join(dir, name)]
				s.mu.Unlock()
				kind := "-"
				if f.isDir {
					kind = "d"
				}
				_, _ = fmt.Fprintf(dc, "%srwxr-xr-x 1 root root %d Dec 30 10:00 %s\r\n", kind, len(f.data), name)
			}
			_ = dc.Close()
			writeLine("226 Transfer complete")
		case "RETR":
			p := path.Clean("/" + arg)
			s.mu.Lock()
			f := s.files[p]
			var payload []byte
			if f != nil && !f.isDir {
				payload = append([]byte(nil), f.data...)
			}
			s.mu.Unlock()
			if f == nil || f.isDir {
				restOff = 0
				writeLine("550 Not found")
				continue
			}
			if restOff > int64(len(payload)) {
				restOff = int64(len(payload))
			}
			payload = payload[restOff:]
			restOff = 0
			writeLine("150 Opening RETR")
			dc, err := acceptData()
			if err != nil {
				writeLine("425 Data error")
				continue
			}
			_, _ = dc.Write(payload)
			_ = dc.Close()
			writeLine("226 Transfer complete")
		case "STOR", "APPE":
			p := path.Clean("/" + arg)
			off := restOff
			restOff = 0
			writeLine("150 Opening STOR")
			dc, err := acceptData()
			if err != nil {
				writeLine("425 Data error")
				continue
			}
			incoming, _ := io.ReadAll(dc)
			_ = dc.Close()
			s.mu.Lock()
			existing := s.files[p]
			var merged []byte
			if cmd == "APPE" && existing != nil {
				merged = append(append([]byte(nil), existing.data...), incoming...)
			} else if off > 0 && existing != nil {
				base := existing.data
				if int(off) < len(base) {
					base = base[:off]
				}
				merged = append(append([]byte(nil), base...), incoming...)
			} else {
				merged = incoming
			}
			s.files[p] = &mockFTPFile{data: merged, mode: 0o644, mod: time.Now().UTC()}
			s.mu.Unlock()
			writeLine("226 Transfer complete")
		case "MKD":
			p := path.Clean("/" + arg)
			s.mu.Lock()
			s.files[p] = &mockFTPFile{isDir: true, mode: 0o755, mod: time.Now().UTC()}
			s.mu.Unlock()
			writeLine("257 Created")
		case "DELE":
			p := path.Clean("/" + arg)
			s.mu.Lock()
			f := s.files[p]
			if f == nil || f.isDir {
				s.mu.Unlock()
				writeLine("550 Not found")
				continue
			}
			delete(s.files, p)
			s.mu.Unlock()
			writeLine("250 Deleted")
		case "RMD":
			p := path.Clean("/" + arg)
			s.mu.Lock()
			f := s.files[p]
			if f == nil || !f.isDir {
				s.mu.Unlock()
				writeLine("550 Not found")
				continue
			}
			delete(s.files, p)
			s.mu.Unlock()
			writeLine("250 Removed")
		case "RNFR":
			rnfrPath = path.Clean("/" + arg)
			writeLine("350 Ready for RNTO")
		case "RNTO":
			to := path.Clean("/" + arg)
			s.mu.Lock()
			if f, ok := s.files[rnfrPath]; ok {
				s.files[to] = f
				delete(s.files, rnfrPath)
				s.mu.Unlock()
				writeLine("250 Renamed")
			} else {
				s.mu.Unlock()
				writeLine("550 Not found")
			}
		case "SITE":
			parts := strings.SplitN(arg, " ", 3)
			if len(parts) == 3 && strings.EqualFold(parts[0], "CHMOD") {
				perm, _ := strconv.ParseUint(parts[1], 8, 32)
				p := path.Clean("/" + parts[2])
				s.mu.Lock()
				if f := s.files[p]; f != nil {
					f.mode = os.FileMode(perm)
					s.mu.Unlock()
					writeLine("200 CHMOD ok")
					continue
				}
				s.mu.Unlock()
			}
			writeLine("550 Failed")
		default:
			writeLine("502 Unknown command")
		}
	}
}

func (s *mockFTPServer) mlsdLine(name string, f *mockFTPFile) string {
	kind := "file"
	if f.isDir {
		kind = "dir"
	}
	return fmt.Sprintf("type=%s;size=%d;modify=%s;unix.mode=%04o; %s",
		kind, len(f.data), f.mod.UTC().Format("20060102150405"), f.mode.Perm(), name)
}

func (s *mockFTPServer) children(dir string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for p := range s.files {
		if p != "/" && path.Dir(p) == dir {
			out = append(out, path.Base(p))
		}
	}
	sort.Strings(out)
	return out
}

func TestFTPModesAndOperations(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode TLSMode
	}{
		{"plain", TLSNone},
		{"explicit-ftps", TLSExplicit},
		{"implicit-ftps", TLSImplicit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, addr, fp, stop := newMockFTPServer(t, tc.mode, "alice", "secret")
			defer stop()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			if tc.mode != TLSNone {
				probed, err := ProbeCertificate(ctx, addr, tc.mode, "", nil)
				if err != nil {
					t.Fatalf("ProbeCertificate: %v", err)
				}
				if probed != fp {
					t.Fatalf("probed fingerprint = %q, want %q", probed, fp)
				}
				if _, err := Dial(ctx, addr, Config{TLSMode: tc.mode, Username: "alice", Password: "secret", TLSFingerprint: "SHA256:wrong"}); !errors.Is(err, ErrFingerprintMismatch) {
					t.Fatalf("expected ErrFingerprintMismatch, got %v", err)
				}
			}

			c, err := Dial(ctx, addr, Config{TLSMode: tc.mode, Username: "alice", Password: "secret", TLSFingerprint: fp})
			if err != nil {
				t.Fatalf("Dial: %v", err)
			}
			defer c.Close()

			if err := c.NoOp(ctx); err != nil {
				t.Fatalf("NoOp: %v", err)
			}
			entries, err := c.List(ctx, "/")
			if err != nil || len(entries) != 2 {
				t.Fatalf("List(/): entries=%+v err=%v", entries, err)
			}
			st, err := c.Stat(ctx, "/hello.txt")
			if err != nil || st.Size != 16 || st.IsDir {
				t.Fatalf("Stat(/hello.txt): %+v err=%v", st, err)
			}

			// Full download + resumed download.
			var buf bytes.Buffer
			if err := c.Retr(ctx, "/hello.txt", 0, &buf); err != nil || buf.String() != "hello ftp world!" {
				t.Fatalf("Retr full = %q err=%v", buf.String(), err)
			}
			buf.Reset()
			if err := c.Retr(ctx, "/hello.txt", 6, &buf); err != nil || buf.String() != "ftp world!" {
				t.Fatalf("Retr resumed = %q err=%v", buf.String(), err)
			}

			// Upload + resumed upload + rename + chmod + delete + mkdir + rmdir.
			if err := c.Stor(ctx, "/up.bin", strings.NewReader("part1-")); err != nil {
				t.Fatalf("Stor: %v", err)
			}
			if err := c.StorFrom(ctx, "/up.bin", 6, strings.NewReader("part2")); err != nil {
				t.Fatalf("StorFrom: %v", err)
			}
			buf.Reset()
			if err := c.Retr(ctx, "/up.bin", 0, &buf); err != nil || buf.String() != "part1-part2" {
				t.Fatalf("Retr merged = %q err=%v", buf.String(), err)
			}
			if err := c.Rename(ctx, "/up.bin", "/moved.bin"); err != nil {
				t.Fatalf("Rename: %v", err)
			}
			if err := c.Chmod(ctx, "/moved.bin", 0o600); err != nil {
				t.Fatalf("Chmod: %v", err)
			}
			if st, err := c.Stat(ctx, "/moved.bin"); err != nil || st.Mode.Perm() != 0o600 {
				t.Fatalf("Stat after chmod = %+v err=%v", st, err)
			}
			if err := c.RemoveFile(ctx, "/moved.bin"); err != nil {
				t.Fatalf("RemoveFile: %v", err)
			}
			if err := c.MakeDir(ctx, "/newdir"); err != nil {
				t.Fatalf("MakeDir: %v", err)
			}
			if err := c.RemoveDir(ctx, "/newdir"); err != nil {
				t.Fatalf("RemoveDir: %v", err)
			}
		})
	}
}

func TestFTPClassicListAndPASVFallback(t *testing.T) {
	srv, addr, _, stop := newMockFTPServer(t, TLSNone, "anonymous", "")
	defer stop()
	srv.disableMLSD = true
	srv.disableEPSV = true

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Dial(ctx, addr, Config{TLSMode: TLSNone})
	if err != nil {
		t.Fatalf("Dial anonymous fallback: %v", err)
	}
	defer c.Close()

	entries, err := c.List(ctx, "/")
	if err != nil || len(entries) != 2 {
		t.Fatalf("LIST fallback = %+v err=%v", entries, err)
	}
	st, err := c.Stat(ctx, "/docs")
	if err != nil || !st.IsDir {
		t.Fatalf("Stat dir via LIST = %+v err=%v", st, err)
	}
}

func TestParsersUnixAndDOS(t *testing.T) {
	now := time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC)
	if e, ok := parseLISTLine("drwxr-xr-x 2 alice staff 4096 Dec 30 12:34 My Folder", now); !ok || !e.IsDir || e.Name != "My Folder" || e.Mode.Perm() != 0o755 {
		t.Fatalf("unix dir parse = %+v ok=%v", e, ok)
	}
	if e, ok := parseLISTLine("lrwxrwxrwx 1 root root 11 Jan 02 2025 link.txt -> target.txt", now); !ok || !e.IsSymlink || e.Name != "link.txt" || e.Target != "target.txt" {
		t.Fatalf("unix symlink parse = %+v ok=%v", e, ok)
	}
	if e, ok := parseLISTLine("12-30-26  03:45PM       <DIR>          Windows Folder", now); !ok || !e.IsDir || e.Name != "Windows Folder" {
		t.Fatalf("dos dir parse = %+v ok=%v", e, ok)
	}
	if e, ok := parseLISTLine("12-30-26  03:45PM                12345 report final.pdf", now); !ok || e.IsDir || e.Size != 12345 || e.Name != "report final.pdf" {
		t.Fatalf("dos file parse = %+v ok=%v", e, ok)
	}
}

func TestFTPAutoNegotiatesExplicitTLSOrPlain(t *testing.T) {
	// 1. Server supports Explicit FTPS -> ProbeAuto & Dial(TLSAuto) upgrade automatically.
	_, ftpesAddr, fp, stopFTPES := newMockFTPServer(t, TLSExplicit, "alice", "secret")
	defer stopFTPES()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	mode, probedFP, err := ProbeAuto(ctx, ftpesAddr, "", nil)
	if err != nil || mode != TLSExplicit || probedFP != fp {
		t.Fatalf("ProbeAuto(FTPES) = (%v, %q, %v), want (TLSExplicit, %q, nil)", mode, probedFP, err, fp)
	}
	cTLS, err := Dial(ctx, ftpesAddr, Config{TLSMode: TLSAuto, Username: "alice", Password: "secret", TLSFingerprint: fp})
	if err != nil {
		t.Fatalf("Dial(TLSAuto -> FTPES): %v", err)
	}
	defer cTLS.Close()
	if cTLS.NegotiatedTLSMode() != TLSExplicit {
		t.Fatalf("expected NegotiatedTLSMode TLSExplicit, got %v", cTLS.NegotiatedTLSMode())
	}

	// 2. Server is plain FTP only -> ProbeAuto returns TLSNone & Dial(TLSAuto) falls back cleanly.
	_, plainAddr, _, stopPlain := newMockFTPServer(t, TLSNone, "alice", "secret")
	defer stopPlain()

	mode, probedFP, err = ProbeAuto(ctx, plainAddr, "", nil)
	if err != nil || mode != TLSNone || probedFP != "" {
		t.Fatalf("ProbeAuto(Plain) = (%v, %q, %v), want (TLSNone, \"\", nil)", mode, probedFP, err)
	}
	cPlain, err := Dial(ctx, plainAddr, Config{TLSMode: TLSAuto, Username: "alice", Password: "secret"})
	if err != nil {
		t.Fatalf("Dial(TLSAuto -> Plain): %v", err)
	}
	defer cPlain.Close()
	if cPlain.NegotiatedTLSMode() != TLSNone {
		t.Fatalf("expected NegotiatedTLSMode TLSNone, got %v", cPlain.NegotiatedTLSMode())
	}
	if entries, err := cPlain.List(ctx, "/"); err != nil || len(entries) != 2 {
		t.Fatalf("List over auto-negotiated plain FTP = %+v err=%v", entries, err)
	}
}
