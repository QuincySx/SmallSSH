package rfb

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math/big"
	"net"
	"sync"
	"testing"
	"time"
)

type mockRFBServer struct {
	t           *testing.T
	protoVer    string
	desktopName string
	extraSec    []uint8
	secType     uint8
	password    string
	tlsCert     *tls.Certificate
	width       uint16
	height      uint16
	mu          sync.Mutex
	keys        []uint32
	extKeys     [][2]uint32
	pointers    [][3]uint16
	resizes     [][2]uint16
	clipboards  []string
	onReady     func(conn net.Conn)
	clientReady chan struct{}
}

func (s *mockRFBServer) start(t *testing.T) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.clientReady = make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		s.serve(conn)
	}()
	return ln.Addr().String(), func() {
		_ = ln.Close()
		wg.Wait()
	}
}

func (s *mockRFBServer) serve(conn net.Conn) {
	verStr := s.protoVer
	if verStr == "" {
		verStr = "RFB 003.008\n"
	}
	_, _ = conn.Write([]byte(verStr))
	var ver [12]byte
	if _, err := io.ReadFull(conn, ver[:]); err != nil {
		return
	}
	// Security negotiation.
	secList := append([]uint8{s.secType}, s.extraSec...)
	_, _ = conn.Write(append([]byte{byte(len(secList))}, secList...))
	var chosen [1]byte
	if _, err := io.ReadFull(conn, chosen[:]); err != nil {
		return
	}
	switch s.secType {
	case SecNone:
		_ = binary.Write(conn, binary.BigEndian, uint32(0))
	case SecVNCAuth:
		challenge := []byte("0123456789abcdef")
		_, _ = conn.Write(challenge)
		var resp [16]byte
		if _, err := io.ReadFull(conn, resp[:]); err != nil {
			return
		}
		want, _ := vncDESResponse(s.password, challenge)
		if resp != want {
			_ = binary.Write(conn, binary.BigEndian, uint32(1))
			msg := "wrong password"
			_ = binary.Write(conn, binary.BigEndian, uint32(len(msg)))
			_, _ = conn.Write([]byte(msg))
			return
		}
		_ = binary.Write(conn, binary.BigEndian, uint32(0))
	case SecVeNCrypt:
		_, _ = conn.Write([]byte{0, 2})
		var cver [2]byte
		if _, err := io.ReadFull(conn, cver[:]); err != nil {
			return
		}
		_, _ = conn.Write([]byte{0}) // version ok
		_, _ = conn.Write([]byte{1})
		_ = binary.Write(conn, binary.BigEndian, VeNCryptX509Vnc)
		var sub uint32
		if err := binary.Read(conn, binary.BigEndian, &sub); err != nil {
			return
		}
		_, _ = conn.Write([]byte{1}) // subtype ack
		tconn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{*s.tlsCert}})
		if err := tconn.Handshake(); err != nil {
			return
		}
		conn = tconn
		challenge := []byte("fedcba9876543210")
		_, _ = conn.Write(challenge)
		var resp [16]byte
		if _, err := io.ReadFull(conn, resp[:]); err != nil {
			return
		}
		want, _ := vncDESResponse(s.password, challenge)
		if resp != want {
			_ = binary.Write(conn, binary.BigEndian, uint32(1))
			return
		}
		_ = binary.Write(conn, binary.BigEndian, uint32(0))
	}

	var shared [1]byte
	if _, err := io.ReadFull(conn, shared[:]); err != nil {
		return
	}
	// ServerInit.
	var init [24]byte
	binary.BigEndian.PutUint16(init[0:2], s.width)
	binary.BigEndian.PutUint16(init[2:4], s.height)
	init[4] = 32
	init[5] = 24
	init[7] = 1
	binary.BigEndian.PutUint16(init[8:10], 255)
	binary.BigEndian.PutUint16(init[10:12], 255)
	binary.BigEndian.PutUint16(init[12:14], 255)
	init[14], init[15], init[16] = 0, 8, 16
	name := s.desktopName
	if name == "" {
		name = "MockRFB"
	}
	binary.BigEndian.PutUint32(init[20:24], uint32(len(name)))
	_, _ = conn.Write(init[:])
	_, _ = conn.Write([]byte(name))

	// Read SetPixelFormat, SetEncodings, initial FBUR.
	close(s.clientReady)
	sentInitial := false
	for {
		var mt [1]byte
		if _, err := io.ReadFull(conn, mt[:]); err != nil {
			return
		}
		switch mt[0] {
		case msgSetPixelFormat:
			var rest [19]byte
			if _, err := io.ReadFull(conn, rest[:]); err != nil {
				return
			}
		case msgSetEncodings:
			var hdr [3]byte
			if _, err := io.ReadFull(conn, hdr[:]); err != nil {
				return
			}
			n := int(binary.BigEndian.Uint16(hdr[1:3]))
			if _, err := io.CopyN(io.Discard, conn, int64(n)*4); err != nil {
				return
			}
		case msgFramebufferUpdateRequest:
			var rest [9]byte
			if _, err := io.ReadFull(conn, rest[:]); err != nil {
				return
			}
			if !sentInitial && s.onReady != nil {
				sentInitial = true
				s.onReady(conn)
			}
		case msgKeyEvent:
			var rest [7]byte
			if _, err := io.ReadFull(conn, rest[:]); err != nil {
				return
			}
			if rest[0] == 1 {
				ks := binary.BigEndian.Uint32(rest[3:7])
				s.mu.Lock()
				s.keys = append(s.keys, ks)
				s.mu.Unlock()
			}
		case msgQEMUClientMessage:
			var rest [11]byte
			if _, err := io.ReadFull(conn, rest[:]); err != nil {
				return
			}
			if binary.BigEndian.Uint16(rest[1:3]) == 1 {
				ks := binary.BigEndian.Uint32(rest[3:7])
				xt := binary.BigEndian.Uint32(rest[7:11])
				s.mu.Lock()
				s.extKeys = append(s.extKeys, [2]uint32{ks, xt})
				s.mu.Unlock()
			}
		case msgPointerEvent:
			var rest [5]byte
			if _, err := io.ReadFull(conn, rest[:]); err != nil {
				return
			}
			s.mu.Lock()
			s.pointers = append(s.pointers, [3]uint16{uint16(rest[0]), binary.BigEndian.Uint16(rest[1:3]), binary.BigEndian.Uint16(rest[3:5])})
			s.mu.Unlock()
		case msgSetDesktopSize:
			var hdr [7]byte
			if _, err := io.ReadFull(conn, hdr[:]); err != nil {
				return
			}
			w := binary.BigEndian.Uint16(hdr[1:3])
			h := binary.BigEndian.Uint16(hdr[3:5])
			n := int(hdr[5])
			if _, err := io.CopyN(io.Discard, conn, int64(n)*16); err != nil {
				return
			}
			s.mu.Lock()
			s.resizes = append(s.resizes, [2]uint16{w, h})
			s.mu.Unlock()
		case msgClientCutText:
			var hdr [7]byte
			if _, err := io.ReadFull(conn, hdr[:]); err != nil {
				return
			}
			rawLen := int32(binary.BigEndian.Uint32(hdr[3:7]))
			if rawLen < 0 {
				payload := make([]byte, -rawLen)
				if _, err := io.ReadFull(conn, payload); err != nil {
					return
				}
				flags := binary.BigEndian.Uint32(payload[0:4])
				if flags&clipActionProvide != 0 && len(payload) > 4 {
					zr, err := zlib.NewReader(bytes.NewReader(payload[4:]))
					if err == nil {
						raw, _ := io.ReadAll(zr)
						_ = zr.Close()
						if len(raw) >= 4 {
							tl := int(binary.BigEndian.Uint32(raw[0:4]))
							if 4+tl <= len(raw) {
								text := string(bytes.TrimRight(raw[4:4+tl], "\x00"))
								s.mu.Lock()
								s.clipboards = append(s.clipboards, text)
								s.mu.Unlock()
							}
						}
					}
				}
			} else {
				data := make([]byte, rawLen)
				if _, err := io.ReadFull(conn, data); err != nil {
					return
				}
				s.mu.Lock()
				s.clipboards = append(s.clipboards, string(data))
				s.mu.Unlock()
			}
		case msgEnableContinuousUpdates:
			var rest [9]byte
			_, _ = io.ReadFull(conn, rest[:])
		case msgClientFence:
			var hdr [8]byte
			if _, err := io.ReadFull(conn, hdr[:]); err != nil {
				return
			}
			_, _ = io.CopyN(io.Discard, conn, int64(hdr[7]))
		default:
			return
		}
	}
}

func makeSelfSignedCert(t *testing.T) (tls.Certificate, string) {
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
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}, sha256Fingerprint(der)
}

func writeRectHeader(buf *bytes.Buffer, x, y, w, h uint16, enc int32) {
	_ = binary.Write(buf, binary.BigEndian, x)
	_ = binary.Write(buf, binary.BigEndian, y)
	_ = binary.Write(buf, binary.BigEndian, w)
	_ = binary.Write(buf, binary.BigEndian, h)
	_ = binary.Write(buf, binary.BigEndian, uint32(enc))
}

func TestVNCAuthEncodingsClipboardResizeAndKeys(t *testing.T) {
	frameDone := make(chan struct{}, 1)
	clipDone := make(chan string, 2)
	resizeDone := make(chan [2]int, 2)
	cursorDone := make(chan CursorShape, 1)

	srv := &mockRFBServer{
		t:        t,
		secType:  SecVNCAuth,
		password: "secret",
		width:    64,
		height:   32,
	}
	srv.onReady = func(conn net.Conn) {
		var out bytes.Buffer
		// FramebufferUpdate with 9 rects covering:
		// ExtendedDesktopSize, QEMUExtendedKeyEvent, Raw, CopyRect, RRE, Hextile, ZRLE, Tight(Fill+JPEG), Cursor.
		out.Write([]byte{srvFramebufferUpdate, 0})
		_ = binary.Write(&out, binary.BigEndian, uint16(10))

		// 1. ExtendedDesktopSize (advertise client resize support).
		writeRectHeader(&out, 0, 0, 64, 32, EncExtendedDesktopSize)
		out.Write([]byte{1, 0, 0, 0})
		_ = binary.Write(&out, binary.BigEndian, uint32(1))
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, uint16(64))
		_ = binary.Write(&out, binary.BigEndian, uint16(32))
		_ = binary.Write(&out, binary.BigEndian, uint32(0))

		// 2. QEMUExtendedKeyEvent advertisement.
		writeRectHeader(&out, 0, 0, 0, 0, EncQEMUExtendedKeyEvent)

		// 3. Raw: 4x4 red at (0,0).
		writeRectHeader(&out, 0, 0, 4, 4, EncRaw)
		for i := 0; i < 16; i++ {
			out.Write([]byte{255, 0, 0, 0})
		}

		// 4. CopyRect: copy (0,0) -> (4,0).
		writeRectHeader(&out, 4, 0, 4, 4, EncCopyRect)
		_ = binary.Write(&out, binary.BigEndian, uint16(0))
		_ = binary.Write(&out, binary.BigEndian, uint16(0))

		// 5. RRE: 8x8 green bg with 2x2 blue subrect at (8,0).
		writeRectHeader(&out, 8, 0, 8, 8, EncRRE)
		_ = binary.Write(&out, binary.BigEndian, uint32(1))
		out.Write([]byte{0, 200, 0, 0})
		out.Write([]byte{0, 0, 250, 0})
		_ = binary.Write(&out, binary.BigEndian, uint16(1))
		_ = binary.Write(&out, binary.BigEndian, uint16(1))
		_ = binary.Write(&out, binary.BigEndian, uint16(2))
		_ = binary.Write(&out, binary.BigEndian, uint16(2))

		// 6. Hextile: 16x16 yellow at (16,0).
		writeRectHeader(&out, 16, 0, 16, 16, EncHextile)
		out.WriteByte(2) // BackgroundSpecified
		out.Write([]byte{240, 220, 10, 0})

		// 7. ZRLE: 16x16 cyan solid at (32,0).
		writeRectHeader(&out, 32, 0, 16, 16, EncZRLE)
		var zb bytes.Buffer
		zw := zlib.NewWriter(&zb)
		_, _ = zw.Write([]byte{1, 0, 180, 220}) // sub=1 solid CPIXEL
		_ = zw.Close()
		_ = binary.Write(&out, binary.BigEndian, uint32(zb.Len()))
		out.Write(zb.Bytes())

		// 8. Tight Fill: 16x16 purple at (48,0).
		writeRectHeader(&out, 48, 0, 16, 16, EncTight)
		out.WriteByte(8 << 4)
		out.Write([]byte{120, 40, 200})

		// 9. Tight JPEG: 16x16 solid orange at (0,16).
		writeRectHeader(&out, 0, 16, 16, 16, EncTight)
		out.WriteByte(9 << 4)
		jimg := image.NewRGBA(image.Rect(0, 0, 16, 16))
		for y := 0; y < 16; y++ {
			for x := 0; x < 16; x++ {
				jimg.SetRGBA(x, y, color.RGBA{R: 250, G: 120, B: 20, A: 255})
			}
		}
		var jb bytes.Buffer
		_ = jpeg.Encode(&jb, jimg, &jpeg.Options{Quality: 95})
		// Compact length (for < 16384).
		jl := jb.Len()
		if jl < 128 {
			out.WriteByte(byte(jl))
		} else {
			out.WriteByte(byte(jl&0x7f) | 0x80)
			out.WriteByte(byte(jl >> 7))
		}
		out.Write(jb.Bytes())

		// 10. Cursor: 2x2 white with mask.
		writeRectHeader(&out, 1, 1, 2, 2, EncCursor)
		for i := 0; i < 4; i++ {
			out.Write([]byte{255, 255, 255, 0})
		}
		out.Write([]byte{0xc0, 0x80})

		_, _ = conn.Write(out.Bytes())

		// Advertise ExtendedClipboard CAPS then send UTF-8 Chinese PROVIDE.
		var caps [16]byte
		caps[0] = srvServerCutText
		capsNeg := int32(-8)
		binary.BigEndian.PutUint32(caps[4:8], uint32(capsNeg))
		binary.BigEndian.PutUint32(caps[8:12], clipActionCaps|clipActionProvide|clipFormatText)
		binary.BigEndian.PutUint32(caps[12:16], maxClipboardBytes)
		_, _ = conn.Write(caps[:])

		chinese := "你好 SmallSSH 原生 VNC"
		rawClip := make([]byte, 4+len(chinese)+1)
		binary.BigEndian.PutUint32(rawClip[0:4], uint32(len(chinese)+1))
		copy(rawClip[4:], chinese)
		var cz bytes.Buffer
		czw := zlib.NewWriter(&cz)
		_, _ = czw.Write(rawClip)
		_ = czw.Close()
		prov := make([]byte, 12+cz.Len())
		prov[0] = srvServerCutText
		binary.BigEndian.PutUint32(prov[4:8], uint32(int32(-(4 + cz.Len()))))
		binary.BigEndian.PutUint32(prov[8:12], clipActionProvide|clipFormatText)
		copy(prov[12:], cz.Bytes())
		_, _ = conn.Write(prov)
	}

	addr, stop := srv.start(t)
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := Dial(ctx, addr, Config{
		Shared: true,
		OnCredentials: func(ctx context.Context, req CredentialRequest) (Credentials, error) {
			return Credentials{Password: "secret"}, nil
		},
		OnFrame: func(dirty image.Rectangle) {
			select {
			case frameDone <- struct{}{}:
			default:
			}
		},
		OnResize: func(w, h int, canResize bool) {
			if canResize {
				select {
				case resizeDone <- [2]int{w, h}:
				default:
				}
			}
		},
		OnCursor: func(cur CursorShape) {
			select {
			case cursorDone <- cur:
			default:
			}
		},
		OnClipboard: func(text string) {
			clipDone <- text
		},
	})
	if err != nil {
		t.Fatalf("Dial failed: %v", err)
	}
	defer client.Close()

	select {
	case <-frameDone:
	case <-ctx.Done():
		t.Fatal("timed out waiting for frame")
	}

	fb, w, h := client.CopyFramebuffer(nil)
	if w != 64 || h != 32 {
		t.Fatalf("unexpected size %dx%d", w, h)
	}
	if client.IsBlankBlack() {
		t.Fatal("expected non-blank framebuffer")
	}
	expectPixel := func(x, y int, r, g, b uint8, tol int) {
		t.Helper()
		p := fb.RGBAAt(x, y)
		diff := func(a, b uint8) int {
			if a > b {
				return int(a - b)
			}
			return int(b - a)
		}
		if diff(p.R, r) > tol || diff(p.G, g) > tol || diff(p.B, b) > tol || p.A != 255 {
			t.Fatalf("pixel (%d,%d) = %+v, want (%d,%d,%d)", x, y, p, r, g, b)
		}
	}
	expectPixel(1, 1, 255, 0, 0, 0)      // Raw
	expectPixel(5, 1, 255, 0, 0, 0)      // CopyRect
	expectPixel(8, 0, 0, 200, 0, 0)      // RRE bg
	expectPixel(9, 1, 0, 0, 250, 0)      // RRE subrect
	expectPixel(20, 4, 240, 220, 10, 0)  // Hextile
	expectPixel(35, 4, 0, 180, 220, 0)   // ZRLE
	expectPixel(50, 4, 120, 40, 200, 0)  // Tight Fill
	expectPixel(8, 20, 250, 120, 20, 15) // Tight JPEG

	select {
	case cur := <-cursorDone:
		if cur.HotX != 1 || cur.HotY != 1 || cur.Image.RGBAAt(0, 0).A != 255 || cur.Image.RGBAAt(1, 1).A != 0 {
			t.Fatalf("unexpected cursor: %+v", cur)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for cursor")
	}

	select {
	case got := <-clipDone:
		if got != "你好 SmallSSH 原生 VNC" {
			t.Fatalf("clipboard = %q", got)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for UTF-8 clipboard")
	}

	select {
	case sz := <-resizeDone:
		if sz != [2]int{64, 32} || !client.SupportsResize() {
			t.Fatalf("unexpected resize capability: %v", sz)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for ExtendedDesktopSize")
	}

	// Send client-to-server events: pointer, extended key, clipboard, resize.
	if err := client.SendPointer(ButtonLeft, 12, 18); err != nil {
		t.Fatal(err)
	}
	if err := client.SendExtendedKey('a', 0x1e, true); err != nil {
		t.Fatal(err)
	}
	if err := client.SendClipboard("来自 macOS 的中文剪贴板"); err != nil {
		t.Fatal(err)
	}
	if err := client.RequestDesktopSize(1280, 800); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		srv.mu.Lock()
		ok := len(srv.pointers) > 0 && len(srv.extKeys) > 0 && len(srv.clipboards) > 0 && len(srv.resizes) > 0
		srv.mu.Unlock()
		if ok {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if len(srv.pointers) == 0 || srv.pointers[0] != [3]uint16{uint16(ButtonLeft), 12, 18} {
		t.Fatalf("pointers = %v", srv.pointers)
	}
	if len(srv.extKeys) == 0 || srv.extKeys[0] != [2]uint32{'a', 0x1e} {
		t.Fatalf("extKeys = %v", srv.extKeys)
	}
	if len(srv.clipboards) == 0 || srv.clipboards[0] != "来自 macOS 的中文剪贴板" {
		t.Fatalf("clipboards = %v", srv.clipboards)
	}
	if len(srv.resizes) == 0 || srv.resizes[0] != [2]uint16{1280, 800} {
		t.Fatalf("resizes = %v", srv.resizes)
	}
}

func TestVeNCryptTLSFingerprintVerification(t *testing.T) {
	cert, wantFP := makeSelfSignedCert(t)
	srv := &mockRFBServer{
		t:        t,
		secType:  SecVeNCrypt,
		password: "tls-pass",
		tlsCert:  &cert,
		width:    32,
		height:   32,
	}
	addr, stop := srv.start(t)
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	gotFP := ""
	client, err := Dial(ctx, addr, Config{
		Shared: true,
		OnVerifyCertificate: func(ctx context.Context, fp string) error {
			gotFP = fp
			return nil
		},
		OnCredentials: func(ctx context.Context, req CredentialRequest) (Credentials, error) {
			return Credentials{Password: "tls-pass"}, nil
		},
	})
	if err != nil {
		t.Fatalf("VeNCrypt Dial failed: %v", err)
	}
	defer client.Close()
	if gotFP != wantFP {
		t.Fatalf("fingerprint = %q, want %q", gotFP, wantFP)
	}
	if !client.IsBlankBlack() {
		t.Fatal("fresh blank framebuffer should report IsBlankBlack=true")
	}
}

func TestPersistentZlibAndTightBasicStreamsAcrossMultipleRects(t *testing.T) {
	// Verify persistent zlib streams survive multiple consecutive Z_SYNC_FLUSH
	// rectangles for Zlib, ZRLE, and Tight Basic (CopyFilter + PaletteFilter).
	fb := imageRGBA(32, 16)
	c := &Client{}

	// 1. Two consecutive Zlib rectangles sharing one persistent zlib stream.
	var zb bytes.Buffer
	zw := zlib.NewWriter(&zb)
	makeRect := func(r, g, b byte) []byte {
		raw := make([]byte, 4*4*4)
		for i := 0; i < len(raw); i += 4 {
			raw[i], raw[i+1], raw[i+2], raw[i+3] = r, g, b, 255
		}
		zb.Reset()
		_, _ = zw.Write(raw)
		_ = zw.Flush()
		chunk := append([]byte(nil), zb.Bytes()...)
		var msg bytes.Buffer
		_ = binary.Write(&msg, binary.BigEndian, uint32(len(chunk)))
		msg.Write(chunk)
		return msg.Bytes()
	}
	if err := c.decodeZlib(bytes.NewReader(makeRect(10, 20, 30)), fb, 0, 0, 4, 4); err != nil {
		t.Fatalf("zlib rect 1: %v", err)
	}
	if err := c.decodeZlib(bytes.NewReader(makeRect(40, 50, 60)), fb, 4, 0, 4, 4); err != nil {
		t.Fatalf("zlib rect 2: %v", err)
	}
	if got := fb.RGBAAt(1, 1); got != (color.RGBA{10, 20, 30, 255}) {
		t.Fatalf("zlib rect 1 pixel = %+v", got)
	}
	if got := fb.RGBAAt(5, 1); got != (color.RGBA{40, 50, 60, 255}) {
		t.Fatalf("zlib rect 2 pixel = %+v", got)
	}

	// 2. Two consecutive Tight Basic CopyFilter rects on stream 0.
	var tb bytes.Buffer
	tw := zlib.NewWriter(&tb)
	makeTightBasic := func(r, g, b byte) []byte {
		raw := make([]byte, 4*4*3) // 48 bytes >= 12 -> zlib compressed
		for i := 0; i < len(raw); i += 3 {
			raw[i], raw[i+1], raw[i+2] = r, g, b
		}
		tb.Reset()
		_, _ = tw.Write(raw)
		_ = tw.Flush()
		chunk := append([]byte(nil), tb.Bytes()...)
		var msg bytes.Buffer
		msg.WriteByte(0x00) // basic, stream 0, no filter byte (CopyFilter)
		msg.WriteByte(byte(len(chunk)))
		msg.Write(chunk)
		return msg.Bytes()
	}
	if err := c.decodeTight(bytes.NewReader(makeTightBasic(90, 80, 70)), fb, 8, 0, 4, 4, false); err != nil {
		t.Fatalf("tight rect 1: %v", err)
	}
	if err := c.decodeTight(bytes.NewReader(makeTightBasic(11, 22, 33)), fb, 12, 0, 4, 4, false); err != nil {
		t.Fatalf("tight rect 2: %v", err)
	}
	if got := fb.RGBAAt(9, 1); got != (color.RGBA{90, 80, 70, 255}) {
		t.Fatalf("tight rect 1 pixel = %+v", got)
	}
	if got := fb.RGBAAt(13, 1); got != (color.RGBA{11, 22, 33, 255}) {
		t.Fatalf("tight rect 2 pixel = %+v", got)
	}
}

func TestDetectRemoteOS(t *testing.T) {
	cases := []struct {
		minor int
		sec   []uint8
		name  string
		want  RemoteOS
	}{
		{889, []uint8{SecVNCAuth}, "Quincy's Studio", RemoteOSMacOS},
		{8, []uint8{30, SecVNCAuth}, "MyMachine", RemoteOSMacOS},
		{8, []uint8{35, SecNone}, "Workstation", RemoteOSMacOS},
		{8, []uint8{SecVNCAuth}, "MacBook-Pro", RemoteOSMacOS},
		{8, []uint8{SecVNCAuth}, "debian:0", RemoteOSLinux},
		{8, []uint8{SecVNCAuth}, "ubuntu:2 (root)", RemoteOSLinux},
		{8, []uint8{SecVNCAuth}, "server:1 - TigerVNC", RemoteOSLinux},
		{8, []uint8{SecVNCAuth}, "DESKTOP-9A8B7C", RemoteOSWindows},
		{8, []uint8{SecVNCAuth}, "Windows 11 Pro", RemoteOSWindows},
		{8, []uint8{SecVNCAuth}, "GenericHost", RemoteOSUnknown},
		{8, []uint8{SecVNCAuth}, "12:30:45", RemoteOSUnknown},
		{8, []uint8{SecVNCAuth}, "12:30", RemoteOSUnknown},
		{8, []uint8{SecVNCAuth}, "::1", RemoteOSUnknown},
	}
	for _, tc := range cases {
		if got := DetectRemoteOS(tc.minor, tc.sec, tc.name); got != tc.want {
			t.Fatalf("DetectRemoteOS(%d, %v, %q) = %v, want %v", tc.minor, tc.sec, tc.name, got, tc.want)
		}
	}

	// Verify live handshake detection of Apple RFB 003.889.
	srv := &mockRFBServer{
		t:        t,
		protoVer: "RFB 003.889\n",
		secType:  SecNone,
		extraSec: []uint8{30},
		width:    16,
		height:   16,
	}
	addr, stop := srv.start(t)
	defer stop()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, err := Dial(ctx, addr, Config{Shared: true})
	if err != nil {
		t.Fatalf("Dial Apple 3.889 mock: %v", err)
	}
	defer client.Close()
	if client.RemoteOS() != RemoteOSMacOS {
		t.Fatalf("expected RemoteOSMacOS, got %v", client.RemoteOS())
	}
	if client.ServerProtoMinor() != 889 {
		t.Fatalf("expected ServerProtoMinor 889, got %d", client.ServerProtoMinor())
	}
}

func TestPointerCoalescingAndDirtyCopyAndGradientZeroAlloc(t *testing.T) {
	// 1. Verify GradientFilter zero-alloc decoder matches exact pixel values.
	c := &Client{}
	fb := imageRGBA(4, 4)
	// Build a 4x4 gradient payload where every residual is (10, 20, 30) -> uncompressed 48 bytes >= 12.
	var raw [4 * 4 * 3]byte
	for i := 0; i < len(raw); i += 3 {
		raw[i], raw[i+1], raw[i+2] = 10, 20, 30
	}
	var zb bytes.Buffer
	zw := zlib.NewWriter(&zb)
	_, _ = zw.Write(raw[:])
	_ = zw.Close()
	var msg bytes.Buffer
	msg.WriteByte(0x40) // basic, stream 0, read-filter-id=1
	msg.WriteByte(2)    // GradientFilter
	msg.WriteByte(byte(zb.Len()))
	msg.Write(zb.Bytes())
	if err := c.decodeTight(bytes.NewReader(msg.Bytes()), fb, 0, 0, 4, 4, false); err != nil {
		t.Fatalf("decodeTight GradientFilter: %v", err)
	}
	if got := fb.RGBAAt(0, 0); got != (color.RGBA{10, 20, 30, 255}) {
		t.Fatalf("gradient (0,0) = %+v", got)
	}
	if got := fb.RGBAAt(1, 0); got != (color.RGBA{20, 40, 60, 255}) {
		t.Fatalf("gradient (1,0) = %+v", got)
	}
	if got := fb.RGBAAt(0, 1); got != (color.RGBA{20, 40, 60, 255}) {
		t.Fatalf("gradient (0,1) = %+v", got)
	}
	// (1,1): est = left(20) + up(20) - upLeft(10) = 30; +10 = 40
	if got := fb.RGBAAt(1, 1); got != (color.RGBA{40, 80, 120, 255}) {
		t.Fatalf("gradient (1,1) = %+v", got)
	}

	// 2. Verify live pointer deduplication/coalescing and CopyDirtyFramebuffer.
	srv := &mockRFBServer{t: t, secType: SecNone, width: 32, height: 32}
	srv.onReady = func(conn net.Conn) {
		var out bytes.Buffer
		out.Write([]byte{srvFramebufferUpdate, 0})
		_ = binary.Write(&out, binary.BigEndian, uint16(1))
		writeRectHeader(&out, 4, 4, 4, 4, EncRaw)
		for i := 0; i < 16; i++ {
			out.Write([]byte{100, 150, 200, 0})
		}
		_, _ = conn.Write(out.Bytes())
	}
	addr, stop := srv.start(t)
	defer stop()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	frameCh := make(chan image.Rectangle, 4)
	client, err := Dial(ctx, addr, Config{
		Shared: true,
		OnFrame: func(dirty image.Rectangle) {
			select {
			case frameCh <- dirty:
			default:
			}
		},
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()
	select {
	case <-frameCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for frame")
	}
	dst, dirty, ver := client.CopyDirtyFramebuffer(nil, 0)
	if dirty != image.Rect(0, 0, 32, 32) || ver == 0 || dst.RGBAAt(5, 5) != (color.RGBA{100, 150, 200, 255}) {
		t.Fatalf("initial CopyDirtyFramebuffer = dirty=%v ver=%d px=%+v", dirty, ver, dst.RGBAAt(5, 5))
	}
	// Repeat call at same version must be a zero-work no-op.
	_, dirty2, ver2 := client.CopyDirtyFramebuffer(dst, ver)
	if !dirty2.Empty() || ver2 != ver {
		t.Fatalf("expected empty dirty on unchanged ver, got %v %d", dirty2, ver2)
	}

	// Burst 100 rapid pointer moves: must coalesce dramatically and deliver final position.
	for i := 0; i < 100; i++ {
		_ = client.SendPointer(0, uint16(i), uint16(i))
	}
	// Button press must flush immediately in order.
	_ = client.SendPointer(ButtonLeft, 99, 99)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		srv.mu.Lock()
		n := len(srv.pointers)
		var last [3]uint16
		if n > 0 {
			last = srv.pointers[n-1]
		}
		srv.mu.Unlock()
		if n > 0 && last == [3]uint16{uint16(ButtonLeft), 99, 99} {
			if n >= 50 {
				t.Fatalf("expected pointer coalescing (<50 packets for 101 events), got %d", n)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for coalesced pointer click")
}

func TestTightPNGRejectsOversizedHeaderAndVeNCryptBlocksPlainByDefault(t *testing.T) {
	// 1. Craft a minimal PNG signature + IHDR claiming 32768x32768 inside a 1x1 TightPNG rect.
	var fakePNG bytes.Buffer
	fakePNG.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	_ = binary.Write(&fakePNG, binary.BigEndian, uint32(13)) // IHDR length
	fakePNG.WriteString("IHDR")
	_ = binary.Write(&fakePNG, binary.BigEndian, uint32(32768)) // width
	_ = binary.Write(&fakePNG, binary.BigEndian, uint32(32768)) // height
	fakePNG.Write([]byte{8, 2, 0, 0, 0})                        // depth=8, truecolor
	fakePNG.Write([]byte{0, 0, 0, 0})                           // CRC placeholder

	var msg bytes.Buffer
	msg.WriteByte(10 << 4) // TightPNG
	msg.WriteByte(byte(fakePNG.Len()))
	msg.Write(fakePNG.Bytes())

	c := &Client{}
	fb := imageRGBA(4, 4)
	if err := c.decodeTight(bytes.NewReader(msg.Bytes()), fb, 0, 0, 1, 1, true); err == nil {
		t.Fatal("expected TightPNG 32768x32768 header bomb to be rejected before decoding")
	}

	// 2. Unencrypted VeNCryptPlain must not be selected unless explicitly opted in.
	if _, ok := pickVeNCryptSubtype([]uint32{VeNCryptPlain}, false); ok {
		t.Fatal("expected VeNCryptPlain to be rejected by default")
	}
	if chosen, ok := pickVeNCryptSubtype([]uint32{VeNCryptPlain}, true); !ok || chosen != VeNCryptPlain {
		t.Fatalf("expected VeNCryptPlain when opted in, got %d %v", chosen, ok)
	}
}
