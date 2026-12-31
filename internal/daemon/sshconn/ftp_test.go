package sshconn

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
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

	"sshclient/internal/core/vault"
	"sshclient/internal/model/fileattrs"
	"sshclient/internal/model/sshdata"
	"sshclient/pkg/ftp"
)

type testFTPNode struct {
	data  []byte
	isDir bool
	mode  os.FileMode
}

func startTestFTPS(t *testing.T, mode ftp.TLSMode, user, pass string) (host string, port int, fp string, stop func()) {
	t.Helper()
	var tlsCert *tls.Certificate
	if mode != ftp.TLSNone {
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
		c := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}
		tlsCert = &c
		fp = ftp.CertificateFingerprint(der)
	}

	var mu sync.Mutex
	files := map[string]*testFTPNode{
		"/":          {isDir: true, mode: 0o755},
		"/hello.txt": {data: []byte("initial-content"), mode: 0o644},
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
				serveTestFTPConn(c, mode, tlsCert, user, pass, &mu, files)
			}(conn)
		}
	}()

	tcpAddr := ln.Addr().(*net.TCPAddr)
	return tcpAddr.IP.String(), tcpAddr.Port, fp, func() {
		_ = ln.Close()
		wg.Wait()
	}
}

func serveTestFTPConn(raw net.Conn, mode ftp.TLSMode, cert *tls.Certificate, user, pass string, mu *sync.Mutex, files map[string]*testFTPNode) {
	tlsCfg := func() *tls.Config {
		return &tls.Config{Certificates: []tls.Certificate{*cert}, MinVersion: tls.VersionTLS12}
	}
	conn := raw
	useTLS := mode == ftp.TLSImplicit
	if useTLS {
		tc := tls.Server(conn, tlsCfg())
		if err := tc.Handshake(); err != nil {
			return
		}
		conn = tc
	}
	write := func(s string) { _, _ = io.WriteString(conn, s+"\r\n") }
	write("220 TestFTP")
	r := bufio.NewReader(conn)
	var dataLn net.Listener
	var gotUser, rnfr string
	var rest int64
	defer func() {
		if dataLn != nil {
			_ = dataLn.Close()
		}
	}()
	acceptData := func() (net.Conn, error) {
		dc, err := dataLn.Accept()
		_ = dataLn.Close()
		dataLn = nil
		if err != nil {
			return nil, err
		}
		if useTLS {
			tc := tls.Server(dc, tlsCfg())
			if err := tc.Handshake(); err != nil {
				_ = dc.Close()
				return nil, err
			}
			return tc, nil
		}
		return dc, nil
	}
	mlsdLine := func(name string, n *testFTPNode) string {
		k := "file"
		if n.isDir {
			k = "dir"
		}
		return fmt.Sprintf("type=%s;size=%d;modify=20261231120000;unix.mode=%04o; %s", k, len(n.data), n.mode.Perm(), name)
	}
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd, arg, _ := strings.Cut(strings.TrimRight(line, "\r\n"), " ")
		switch strings.ToUpper(cmd) {
		case "QUIT":
			write("221 Bye")
			return
		case "AUTH":
			if mode == ftp.TLSExplicit && strings.EqualFold(arg, "TLS") {
				write("234 TLS")
				tc := tls.Server(conn, tlsCfg())
				if err := tc.Handshake(); err != nil {
					return
				}
				conn = tc
				r = bufio.NewReader(conn)
				useTLS = true
			} else {
				write("504 No")
			}
		case "USER":
			gotUser = arg
			write("331 Pass")
		case "PASS":
			if gotUser == user && (pass == "" || arg == pass) {
				write("230 OK")
			} else {
				write("530 Bad")
			}
		case "PBSZ", "PROT", "OPTS", "TYPE", "NOOP":
			write("200 OK")
		case "FEAT":
			write("211-Features:")
			write(" MLST type*;size*;modify*;unix.mode*;")
			write(" MLSD")
			write(" UTF8")
			write(" REST STREAM")
			write("211 End")
		case "EPSV":
			if dataLn != nil {
				_ = dataLn.Close()
			}
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				write("425 Err")
				continue
			}
			dataLn = ln
			write(fmt.Sprintf("229 EPSV (|||%d|)", ln.Addr().(*net.TCPAddr).Port))
		case "REST":
			rest, _ = strconv.ParseInt(strings.TrimSpace(arg), 10, 64)
			write("350 REST")
		case "MLST":
			p := path.Clean("/" + arg)
			mu.Lock()
			f := files[p]
			mu.Unlock()
			if f == nil {
				write("550 Missing")
				continue
			}
			write("250-MLST")
			write(" " + mlsdLine(path.Base(p), f))
			write("250 End")
		case "MLSD":
			dir := path.Clean("/" + arg)
			write("150 MLSD")
			dc, err := acceptData()
			if err != nil {
				write("425 Err")
				continue
			}
			mu.Lock()
			var names []string
			for p := range files {
				if p != "/" && path.Dir(p) == dir {
					names = append(names, path.Base(p))
				}
			}
			sort.Strings(names)
			for _, name := range names {
				_, _ = io.WriteString(dc, mlsdLine(name, files[path.Join(dir, name)])+"\r\n")
			}
			mu.Unlock()
			_ = dc.Close()
			write("226 Done")
		case "RETR":
			p := path.Clean("/" + arg)
			mu.Lock()
			f := files[p]
			var payload []byte
			if f != nil && !f.isDir {
				payload = append([]byte(nil), f.data...)
			}
			mu.Unlock()
			if f == nil || f.isDir {
				rest = 0
				write("550 Missing")
				continue
			}
			if rest > int64(len(payload)) {
				rest = int64(len(payload))
			}
			payload = payload[rest:]
			rest = 0
			write("150 RETR")
			dc, err := acceptData()
			if err != nil {
				write("425 Err")
				continue
			}
			_, _ = dc.Write(payload)
			_ = dc.Close()
			write("226 Done")
		case "STOR", "APPE":
			p := path.Clean("/" + arg)
			off := rest
			rest = 0
			write("150 STOR")
			dc, err := acceptData()
			if err != nil {
				write("425 Err")
				continue
			}
			data, _ := io.ReadAll(dc)
			_ = dc.Close()
			mu.Lock()
			prev := files[p]
			if cmd == "APPE" && prev != nil {
				data = append(append([]byte(nil), prev.data...), data...)
			} else if off > 0 && prev != nil {
				base := prev.data
				if int(off) < len(base) {
					base = base[:off]
				}
				data = append(append([]byte(nil), base...), data...)
			}
			files[p] = &testFTPNode{data: data, mode: 0o644}
			mu.Unlock()
			write("226 Done")
		case "MKD":
			mu.Lock()
			files[path.Clean("/"+arg)] = &testFTPNode{isDir: true, mode: 0o755}
			mu.Unlock()
			write("257 Created")
		case "DELE":
			p := path.Clean("/" + arg)
			mu.Lock()
			if f := files[p]; f != nil && !f.isDir {
				delete(files, p)
				mu.Unlock()
				write("250 Deleted")
			} else {
				mu.Unlock()
				write("550 Missing")
			}
		case "RMD":
			p := path.Clean("/" + arg)
			mu.Lock()
			if f := files[p]; f != nil && f.isDir {
				delete(files, p)
				mu.Unlock()
				write("250 Removed")
			} else {
				mu.Unlock()
				write("550 Missing")
			}
		case "RNFR":
			rnfr = path.Clean("/" + arg)
			write("350 RNFR")
		case "RNTO":
			to := path.Clean("/" + arg)
			mu.Lock()
			if f := files[rnfr]; f != nil {
				files[to] = f
				delete(files, rnfr)
				mu.Unlock()
				write("250 Renamed")
			} else {
				mu.Unlock()
				write("550 Missing")
			}
		case "SITE":
			parts := strings.SplitN(arg, " ", 3)
			if len(parts) == 3 && strings.EqualFold(parts[0], "CHMOD") {
				perm, _ := strconv.ParseUint(parts[1], 8, 32)
				p := path.Clean("/" + parts[2])
				mu.Lock()
				if f := files[p]; f != nil {
					f.mode = os.FileMode(perm)
					mu.Unlock()
					write("200 OK")
					continue
				}
				mu.Unlock()
			}
			write("550 Failed")
		default:
			write("502 Unknown")
		}
	}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestSSHConnFTPSFullFileWorkflow(t *testing.T) {
	host, port, fp, stop := startTestFTPS(t, ftp.TLSExplicit, "ftpuser", "ftppass")
	defer stop()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Probe FTPS certificate fingerprint.
	ident, err := ProbeRouteForProtocol(ctx, "ftpes", host, port, vault.Profile{}.Network, nil)
	if err != nil || ident.Fingerprint != fp {
		t.Fatalf("ProbeRouteForProtocol = %+v err=%v want %q", ident, err, fp)
	}

	// 2. Reject mismatched fingerprint with ErrHostKeyMismatch.
	badProfile := vault.Profile{
		ID: "ftp1", Name: "NAS", Protocol: "ftpes", Host: host, Port: port,
		User: "ftpuser", Auth: "password", Password: "ftppass", Fingerprint: "SHA256:mismatch",
	}
	if _, err := Dial(ctx, badProfile); !errors.Is(err, sshdata.ErrHostKeyMismatch) {
		t.Fatalf("expected ErrHostKeyMismatch, got %v", err)
	}

	// 3. Connect and verify full seamless file manager contract.
	profile := badProfile
	profile.Fingerprint = fp
	c, err := Dial(ctx, profile)
	if err != nil {
		t.Fatalf("Dial FTPS: %v", err)
	}
	defer c.Close()

	if !c.Alive() {
		t.Fatal("FTPS client should report Alive()")
	}
	if _, err := c.Exec(ctx, "id"); !errors.Is(err, errFTPNotSupported) {
		t.Fatalf("Exec on FTP should return errFTPNotSupported, got %v", err)
	}

	files, err := c.List(ctx, "/")
	if err != nil || len(files) != 1 || files[0].Name != "hello.txt" {
		t.Fatalf("List(/) = %+v err=%v", files, err)
	}

	// Replace (online editor safe save).
	backup, err := c.Replace(ctx, "/hello.txt", strings.NewReader("updated-content"), sha256Hex("updated-content"), sha256Hex("initial-content"))
	if err != nil || backup == "" {
		t.Fatalf("Replace = %q err=%v", backup, err)
	}
	var got bytes.Buffer
	if err := c.Download(ctx, "/hello.txt", &got); err != nil || got.String() != "updated-content" {
		t.Fatalf("Download after replace = %q err=%v", got.String(), err)
	}

	// Resumable upload & resumable download.
	payload := "0123456789abcdef"
	up, err := c.PrepareNewUpload(ctx, "/resumed.txt", "AbCdEfGhIjKlMnOpQrStUvWx", sha256Hex(payload), int64(len(payload)))
	if err != nil {
		t.Fatalf("PrepareNewUpload: %v", err)
	}
	if err := up.Finish(strings.NewReader(payload)); err != nil {
		t.Fatalf("UploadSession.Finish: %v", err)
	}
	down, err := c.PrepareDownload(ctx, "/resumed.txt", 4, sha256Hex("0123"), sha256Hex(payload), false)
	if err != nil {
		t.Fatalf("PrepareDownload: %v", err)
	}
	got.Reset()
	if err := down.Copy(&got); err != nil || got.String() != "456789abcdef" {
		t.Fatalf("DownloadSession.Copy = %q err=%v", got.String(), err)
	}

	// File attributes + chmod + mkdir + rename + remove.
	info, err := c.FileInfo(ctx, "/resumed.txt")
	if err != nil || !info.Valid {
		t.Fatalf("FileInfo = %+v err=%v", info, err)
	}
	updated, err := c.SetFileAttributes(ctx, "/resumed.txt", fileattrs.Change{Expected: info.Snapshot, SetMode: true, Mode: 0o600})
	if err != nil || updated.Mode != 0o600 {
		t.Fatalf("SetFileAttributes = %+v err=%v", updated, err)
	}
	if err := c.Mutate(ctx, "mkdir", "/sub", "", 0); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := c.Mutate(ctx, "rename", "/resumed.txt", "/sub/moved.txt", 0); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if err := c.Mutate(ctx, "remove", "/sub/moved.txt", "", 0); err != nil {
		t.Fatalf("remove file: %v", err)
	}
	if err := c.Mutate(ctx, "remove", "/sub", "", 0); err != nil {
		t.Fatalf("remove dir: %v", err)
	}
}
