package vault

import (
	"bytes"
	"testing"

	"golang.org/x/crypto/argon2"
)

func TestProductionKDFParametersAndRoundTrip(t *testing.T) {
	if kdfTime != 3 || kdfMemory != 64*1024 || kdfThreads != 1 || kdfKeyLen != 32 {
		t.Fatalf("unexpected production Argon2id parameters: t=%d m=%d p=%d len=%d", kdfTime, kdfMemory, kdfThreads, kdfKeyLen)
	}
	salt := []byte("0123456789abcdef")
	pass := []byte("production kdf round trip passphrase")
	want := argon2.IDKey(pass, salt, 3, 64*1024, 1, 32)
	if got := productionDerive(pass, salt); !bytes.Equal(got, want) {
		t.Fatal("productionDerive diverged from expected Argon2id(3, 64MiB, 1, 32)")
	}

	original := derive
	derive = productionDerive
	defer func() { derive = original }()

	s, err := New(pass)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	data, err := s.Seal()
	if err != nil {
		t.Fatal(err)
	}
	opened, err := Open(data, pass)
	if err != nil {
		t.Fatal(err)
	}
	opened.Close()
	if _, err := Open(data, []byte("wrong production passphrase")); err == nil {
		t.Fatal("wrong passphrase opened production-KDF vault")
	}
}
