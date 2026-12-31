package rdp

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"image"
	"net"
	"testing"
	"time"
)

func TestMD4KnownVectorSPNEGOAndNTLMWithMICAndUnseal(t *testing.T) {
	// RFC 1320 MD4("abc") = a448017aaf21d8525fc10ae87aa6729d
	sum := md4Sum([]byte("abc"))
	if got := hex.EncodeToString(sum[:]); got != "a448017aaf21d8525fc10ae87aa6729d" {
		t.Fatalf("md4(abc) = %s", got)
	}
	sess := &ntlmSession{domain: "CORP", user: "alice", password: "synthetic-password"}
	neg := sess.negotiateMessage()
	if len(neg) != 40 || !bytes.Equal(neg[:8], []byte("NTLMSSP\x00")) {
		t.Fatalf("invalid NTLM negotiate message len=%d", len(neg))
	}
	spnegoInit, err := wrapSPNEGOInit(neg)
	if err != nil || len(spnegoInit) < len(neg) || spnegoInit[0] != 0x60 {
		t.Fatalf("invalid SPNEGO NegTokenInit: err=%v", err)
	}

	// Construct a synthetic NTLM Type 2 challenge with MsvAvTimestamp.
	ti := make([]byte, 16)
	binary.LittleEndian.PutUint16(ti[0:2], avIDTimestamp)
	binary.LittleEndian.PutUint16(ti[2:4], 8)
	binary.LittleEndian.PutUint64(ti[4:12], 133800000000000000)
	chal := make([]byte, 48+len(ti))
	copy(chal[0:8], "NTLMSSP\x00")
	binary.LittleEndian.PutUint32(chal[8:12], 2)
	binary.LittleEndian.PutUint32(chal[20:24], ntlmFlagUnicode|ntlmFlagNTLM|ntlmFlagExtSec|ntlmFlagKeyExch|ntlmFlagTargetInfo)
	copy(chal[24:32], []byte{1, 2, 3, 4, 5, 6, 7, 8})
	binary.LittleEndian.PutUint16(chal[40:42], uint16(len(ti)))
	binary.LittleEndian.PutUint16(chal[42:44], uint16(len(ti)))
	binary.LittleEndian.PutUint32(chal[44:48], 48)
	copy(chal[48:], ti)

	wrappedChal, err := wrapSPNEGOResp(chal)
	if err != nil {
		t.Fatal(err)
	}
	unwrapped, usedSPNEGO, err := unwrapSPNEGOToken(wrappedChal)
	if err != nil || !usedSPNEGO || !bytes.Equal(unwrapped, chal) {
		t.Fatalf("SPNEGO unwrap mismatch: used=%v err=%v", usedSPNEGO, err)
	}

	auth, err := sess.processChallenge(unwrapped)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(auth[:8], []byte("NTLMSSP\x00")) || binary.LittleEndian.Uint32(auth[8:12]) != 3 || len(auth) < 88 {
		t.Fatalf("invalid NTLM Type 3 authenticate message")
	}
	// Verify MIC bytes at 72..88 are non-zero.
	if bytes.Equal(auth[72:88], make([]byte, 16)) {
		t.Fatal("NTLMv2 MIC at offset 72..88 was zero")
	}
	sealed := sess.seal([]byte("hello credssp"))
	if len(sealed) != 16+len("hello credssp") {
		t.Fatalf("unexpected sealed length: %d", len(sealed))
	}

	// Verify extractSubjectPublicKeyBits extracts inner BIT STRING (shorter than SPKI).
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	spki, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	bits, err := extractSubjectPublicKeyBits(spki)
	if err != nil || len(bits) == 0 || len(bits) >= len(spki) {
		t.Fatalf("extractSubjectPublicKeyBits failed: len=%d spki=%d err=%v", len(bits), len(spki), err)
	}
}

func TestFastPathFragmentReassembly(t *testing.T) {
	// Build a single 2x2 24bpp bitmap update payload and split across FIRST/NEXT/LAST fragments.
	raw24 := []byte{0, 0, 255, 0, 0, 255, 0, 255, 0, 0, 255, 0}
	var payload bytes.Buffer
	_ = binary.Write(&payload, binary.LittleEndian, uint16(updateBitmap))
	_ = binary.Write(&payload, binary.LittleEndian, uint16(1))
	_ = binary.Write(&payload, binary.LittleEndian, uint16(0)) // left
	_ = binary.Write(&payload, binary.LittleEndian, uint16(0)) // top
	_ = binary.Write(&payload, binary.LittleEndian, uint16(1)) // right
	_ = binary.Write(&payload, binary.LittleEndian, uint16(1)) // bottom
	_ = binary.Write(&payload, binary.LittleEndian, uint16(2)) // width
	_ = binary.Write(&payload, binary.LittleEndian, uint16(2)) // height
	_ = binary.Write(&payload, binary.LittleEndian, uint16(24))
	_ = binary.Write(&payload, binary.LittleEndian, uint16(0))
	_ = binary.Write(&payload, binary.LittleEndian, uint16(len(raw24)))
	payload.Write(raw24)
	full := payload.Bytes()

	makeFP := func(frag byte, chunk []byte) []byte {
		var b bytes.Buffer
		b.WriteByte((frag << 4) | fpUpdateBitmap)
		_ = binary.Write(&b, binary.LittleEndian, uint16(len(chunk)))
		b.Write(chunk)
		return b.Bytes()
	}

	var asm fastPathAssembler
	if rects, err := asm.parse(makeFP(2, full[:10])); err != nil || len(rects) != 0 {
		t.Fatalf("FIRST fragment unexpected: rects=%d err=%v", len(rects), err)
	}
	if rects, err := asm.parse(makeFP(3, full[10:20])); err != nil || len(rects) != 0 {
		t.Fatalf("NEXT fragment unexpected: rects=%d err=%v", len(rects), err)
	}
	rects, err := asm.parse(makeFP(1, full[20:]))
	if err != nil || len(rects) != 1 || rects[0].Width != 2 || rects[0].Height != 2 {
		t.Fatalf("LAST fragment reassembly failed: rects=%+v err=%v", rects, err)
	}
}

func TestBitmapRawAndRLEDecoding(t *testing.T) {
	dst := image.NewRGBA(image.Rect(0, 0, 4, 4))
	raw24 := []byte{
		0, 0, 255, 0, 0, 255,
		0, 255, 0, 0, 255, 0,
	}
	dirty := drawBitmapRect(dst, bitmapRect{
		Left: 1, Top: 1, Right: 2, Bottom: 2,
		Width: 2, Height: 2, BPP: 24, Flags: 0, Data: raw24,
	})
	if dirty != image.Rect(1, 1, 3, 3) {
		t.Fatalf("unexpected dirty rect: %v", dirty)
	}
	topPixel := dst.RGBAAt(1, 1)
	botPixel := dst.RGBAAt(1, 2)
	if topPixel.G != 255 || topPixel.R != 0 || botPixel.R != 255 || botPixel.G != 0 {
		t.Fatalf("bottom-up 24bpp flip wrong: top=%+v bot=%+v", topPixel, botPixel)
	}

	rle := []byte{0x64, 0x1F, 0x00}
	dst2 := image.NewRGBA(image.Rect(0, 0, 4, 1))
	dirty2 := drawBitmapRect(dst2, bitmapRect{
		Left: 0, Top: 0, Right: 3, Bottom: 0,
		Width: 4, Height: 1, BPP: 16, Flags: bitmapFlagCompressed | bitmapFlagNoCompHdr, Data: rle,
	})
	if dirty2 != image.Rect(0, 0, 4, 1) {
		t.Fatalf("unexpected RLE dirty rect: %v", dirty2)
	}
	p := dst2.RGBAAt(2, 0)
	if p.B != 255 || p.R != 0 || p.G != 0 {
		t.Fatalf("RLE 16bpp color wrong: %+v", p)
	}
}

func TestSplitDomainUser(t *testing.T) {
	d, u := SplitDomainUser(`CORP\admin`)
	if d != "CORP" || u != "admin" {
		t.Fatalf("SplitDomainUser = (%q, %q)", d, u)
	}
	d2, u2 := SplitDomainUser("Administrator")
	if d2 != "" || u2 != "Administrator" {
		t.Fatalf("SplitDomainUser = (%q, %q)", d2, u2)
	}
}

func TestBitmapRejectsOversizedRLEAllocation(t *testing.T) {
	dst := image.NewRGBA(image.Rect(0, 0, 16, 16))
	dirty := drawBitmapRect(dst, bitmapRect{
		Left: 0, Top: 0, Right: 65534, Bottom: 65534,
		Width: 65535, Height: 65535, BPP: 32,
		Flags: bitmapFlagCompressed | bitmapFlagNoCompHdr,
		Data:  []byte{0x00},
	})
	if !dirty.Empty() {
		t.Fatalf("expected oversized RLE bitmap rect to be rejected, got dirty=%v", dirty)
	}
}

func TestDialRejectsNonAllowlistedX224ProtocolWithoutLeakingPassword(t *testing.T) {
	for _, bogusProto := range []uint32{ProtoRDP, ProtoSSL | ProtoHybrid, 0x00000004, 0x00000008} {
		clientConn, serverConn := net.Pipe()
		leaked := make(chan bool, 1)
		go func() {
			defer serverConn.Close()
			_, _, _, err := readPacket(serverConn)
			if err != nil {
				leaked <- false
				return
			}
			// Reply with X.224 CC containing bogus selectedProto.
			cc := make([]byte, 15)
			cc[0] = 14
			cc[1] = x224ConnectionConfirm
			cc[7] = negTypeRsp
			binary.LittleEndian.PutUint16(cc[9:11], 8)
			binary.LittleEndian.PutUint32(cc[11:15], bogusProto)
			_ = writeTPKT(serverConn, cc)
			// Ensure client does not write any further cleartext bytes (e.g. Client Info PDU).
			_ = serverConn.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
			var extra [64]byte
			n, _ := serverConn.Read(extra[:])
			leaked <- n > 0
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, err := Dial(ctx, clientConn, Config{
			Username: "alice",
			Password: "synthetic-secret-password",
		})
		cancel()
		_ = clientConn.Close()
		if err == nil {
			t.Fatalf("Dial succeeded for bogus X.224 protocol 0x%08x", bogusProto)
		}
		if <-leaked {
			t.Fatalf("client sent extra bytes after bogus X.224 protocol 0x%08x", bogusProto)
		}
	}
}

func TestNTLMChallengeRejectsMissingExtSecAndOverflowOffset(t *testing.T) {
	sess := &ntlmSession{domain: "CORP", user: "alice", password: "synthetic-password"}
	chal := make([]byte, 48)
	copy(chal[0:8], "NTLMSSP\x00")
	binary.LittleEndian.PutUint32(chal[8:12], 2)
	// Missing ntlmFlagExtSec must be rejected.
	binary.LittleEndian.PutUint32(chal[20:24], ntlmFlagUnicode|ntlmFlagNTLM)
	if _, err := sess.processChallenge(chal); err == nil {
		t.Fatal("expected missing ntlmFlagExtSec to fail")
	}
	// Overflowing tiOff = 0xFFFFFFFF must not panic.
	binary.LittleEndian.PutUint32(chal[20:24], ntlmFlagUnicode|ntlmFlagNTLM|ntlmFlagExtSec|ntlmFlagTargetInfo)
	binary.LittleEndian.PutUint16(chal[40:42], 4)
	binary.LittleEndian.PutUint32(chal[44:48], 0xFFFFFFFF)
	if _, err := sess.processChallenge(chal); err != nil {
		t.Fatalf("unexpected error on safe bounds skip: %v", err)
	}
}
