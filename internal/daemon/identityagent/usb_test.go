package identityagent

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// The fixture signs the same bytes a U2F authenticator signs. It is only
// reachable from tests, so production always needs an attested device.
type usbFixture struct {
	*fakeBackend
	flags byte
}

func (b *usbFixture) call(ctx context.Context, c command) (reply, error) {
	if c.Action == "list" {
		r, e := b.fakeBackend.call(ctx, c)
		r.Keys[0].Application = usbApplication
		r.Keys[0].Authentication = "touch"
		return r, e
	}
	if c.Action != "sign" {
		return reply{}, denied
	}
	digest := sha256.Sum256(c.Data)
	rp := sha256.Sum256([]byte(usbApplication))
	auth := append(append([]byte{}, rp[:]...), b.flags, 0, 0, 0, 7)
	raw := append(append([]byte{}, auth...), digest[:]...)
	signed := sha256.Sum256(raw)
	der, err := ecdsa.SignASN1(rand.Reader, b.private, signed[:])
	if err != nil {
		return reply{}, err
	}
	encoded := append([]byte{0x58, 37}, auth...)
	return usbAssertion(strings.Join([]string{b64(digest[:]), usbApplication, b64(encoded), b64(der)}, "\n"), digest)
}
func TestUSBWireSignatureRequiresDevicePresence(t *testing.T) {
	for _, flags := range []byte{1, 0, 9} {
		backend := &usbFixture{newFakeBackend(t), flags}
		_, path := startFake(t, backend)
		client, _ := agentClient(t, path)
		keys, err := client.List()
		if err != nil || len(keys) != 1 || keys[0].Format != ssh.KeyAlgoSKECDSA256 {
			t.Fatal(keys, err)
		}
		pub, err := ssh.ParsePublicKey(keys[0].Blob)
		if err != nil {
			t.Fatal(err)
		}
		message := []byte("synthetic SSH request")
		sig, err := client.Sign(pub, message)
		if flags != 1 {
			if err == nil {
				t.Fatalf("accepted flags %x", flags)
			}
			continue
		}
		if err != nil || pub.Verify(message, sig) != nil || pub.Verify([]byte("changed"), sig) == nil {
			t.Fatal("invalid signature or payload", err)
		}
	}
}
func TestUSBRecordsAndMissingDeviceFailClosed(t *testing.T) {
	b := &usbBackend{file: filepath.Join(t.TempDir(), "handles"), gate: make(chan struct{}, 1),
		proof: func([]byte) ([]byte, error) { return make([]byte, 32), nil }, tools: func() (usbTools, error) { return usbTools{}, missingUSBTools }}
	ctx := context.Background()
	if r, e := b.call(ctx, command{Action: "list"}); e != nil || r.Supported || len(r.Keys) != 0 {
		t.Fatal(r, e)
	}
	for _, policy := range []string{"touch", "none", "presence"} {
		if _, e := b.call(ctx, command{Action: "create", Name: "example", Authentication: policy}); e == nil {
			t.Fatal("created without hardware")
		}
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rec := usbRecord{nativeKey{ID: "synthetic", Name: "offline", Public: elliptic.Marshal(k.Curve, k.X, k.Y), Application: usbApplication, Authentication: "touch"}, []byte("synthetic-handle")}
	aead, _, err := b.records()
	if err != nil {
		t.Fatal(err)
	}
	if err = b.save(aead, []usbRecord{rec}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(b.file)
	if err != nil || bytes.Contains(raw, rec.Handle) {
		t.Fatal("unsealed credential handle", err)
	}
	if r, e := b.call(ctx, command{Action: "list"}); e != nil || len(r.Keys) != 1 {
		t.Fatal(r, e)
	}
	if _, e := b.call(ctx, command{Action: "sign", Key: rec.Key.ID}); e == nil {
		t.Fatal("signed with absent device")
	}
	raw[len(raw)-1] ^= 1
	if err = os.WriteFile(b.file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, e := b.call(ctx, command{Action: "list"}); e == nil {
		t.Fatal("accepted modified record")
	}
}
func TestUSBManufacturerAnchors(t *testing.T) {
	count := 0
	for rest := usbRoots; len(bytes.TrimSpace(rest)) != 0; {
		block, tail := pem.Decode(rest)
		if block == nil {
			t.Fatal("malformed manufacturer certificate bundle")
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil || !cert.IsCA || !strings.Contains(cert.Subject.CommonName, "FIDO") && !strings.Contains(cert.Subject.CommonName, "U2F") {
			t.Fatal("unexpected device issuer", err)
		}
		rest = tail
		count++
	}
	if count != 5 {
		t.Fatalf("expected five FIDO trust anchors, got %d", count)
	}
}

func TestUSBRejectsSelfAttestation(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	var challenge [32]byte
	rand.Read(challenge[:])
	fields := []string{b64(challenge[:]), usbApplication, "fido-u2f", "AA==", "AA==", "AA==", b64(cert)}
	if _, err := attestedUSBID(strings.Join(fields, "\n"), challenge); err == nil {
		t.Fatal("accepted a self-issued hardware identity")
	}
}
