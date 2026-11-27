package vault

import (
	"path/filepath"
	"testing"
)

const (
	first  = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	second = "SHA256:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBA"
)

func TestHostTrustStoresAndReplacesKeyAlgorithm(t *testing.T) {
	s, err := New(testPass)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p := profile()
	p.Fingerprint = ""
	file := filepath.Join(t.TempDir(), "vault")
	if err = s.SaveProfile(file, p); err != nil {
		t.Fatal(err)
	}
	trust := HostTrustChange{ID: p.ID, Host: p.Host, Port: p.Port, Fingerprint: first, Algorithm: "ssh-ed25519"}
	if err = s.SaveHostTrust(file, trust); err != nil {
		t.Fatal(err)
	}
	loaded, err := Read(file, testPass)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := loaded.Profile(p.ID)
	loaded.Close()
	if got.HostKeyAlgorithm != "ssh-ed25519" {
		t.Fatalf("algorithm after save = %q", got.HostKeyAlgorithm)
	}
	if summaries := s.Summaries(); len(summaries) != 1 || summaries[0].HostKeyAlgorithm != "ssh-ed25519" {
		t.Fatalf("summary lost the algorithm: %+v", summaries)
	}
	// A frontend that predates the field must not leave the previous key's type behind.
	legacy := HostTrustChange{ID: p.ID, Host: p.Host, Port: p.Port, Previous: first, Fingerprint: second}
	if err = s.SaveHostTrust(file, legacy); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.Profile(p.ID); got.HostKeyAlgorithm != "" {
		t.Fatalf("stale algorithm kept: %q", got.HostKeyAlgorithm)
	}
}

func TestHostTrustRejectsMalformedKeyAlgorithm(t *testing.T) {
	s, err := New(testPass)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p := profile()
	p.Fingerprint = ""
	file := filepath.Join(t.TempDir(), "vault")
	if err = s.SaveProfile(file, p); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ssh ed25519", "SSH-ED25519", "a\nb", string(make([]byte, 65))} {
		trust := HostTrustChange{ID: p.ID, Host: p.Host, Port: p.Port, Fingerprint: first, Algorithm: name}
		if s.SaveHostTrust(file, trust) == nil {
			t.Fatalf("%q accepted", name)
		}
	}
}

func TestDetailsFingerprintChangeReplacesKeyAlgorithm(t *testing.T) {
	s, err := New(testPass)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p := profile()
	p.Fingerprint, p.HostKeyAlgorithm = first, "ssh-ed25519"
	file := filepath.Join(t.TempDir(), "vault")
	if err = s.SaveProfile(file, p); err != nil {
		t.Fatal(err)
	}
	details := s.Summaries()[0]
	details.Name, details.HostKeyAlgorithm = "renamed", ""
	if err = s.SaveDetails(file, details); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Profile(p.ID); got.HostKeyAlgorithm != "ssh-ed25519" {
		t.Fatalf("an unrelated edit dropped the key type: %q", got.HostKeyAlgorithm)
	}
	details.Fingerprint = second
	if err = s.SaveDetails(file, details); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Profile(p.ID); got.HostKeyAlgorithm != "" {
		t.Fatalf("the old key type survived a fingerprint change: %q", got.HostKeyAlgorithm)
	}
	p.HostKeyAlgorithm = "not valid"
	if ValidateStored(p) == nil {
		t.Fatal("a malformed stored key type passed validation")
	}
}
