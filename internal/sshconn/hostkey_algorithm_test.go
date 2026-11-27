package sshconn

import (
	"slices"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestPreferHostKeyAlgorithmReordersWithoutNarrowing(t *testing.T) {
	if preferHostKeyAlgorithm("") != nil || preferHostKeyAlgorithm("not-a-real-key") != nil {
		t.Fatal("unknown or empty type must keep the library order")
	}
	all := append(ssh.SupportedAlgorithms().HostKeys, ssh.InsecureAlgorithms().HostKeys...)
	for _, tc := range []struct{ stored, first string }{
		{"ssh-ed25519", "ssh-ed25519"},
		{"ecdsa-sha2-nistp256", "ecdsa-sha2-nistp256"},
		{"ssh-rsa", ssh.KeyAlgoRSASHA512},
	} {
		got := preferHostKeyAlgorithm(tc.stored)
		if len(got) == 0 || got[0] != tc.first {
			t.Fatalf("%s order = %v", tc.stored, got)
		}
		if len(got) != len(all) {
			t.Fatalf("%s narrowed %d to %d algorithms", tc.stored, len(all), len(got))
		}
		for _, name := range all {
			if !slices.Contains(got, name) {
				t.Fatalf("%s dropped %s", tc.stored, name)
			}
		}
	}
	// A server the default-configured probe could read with SHA-1 "ssh-rsa" must
	// stay reachable, after every SHA-2 choice.
	rsa := preferHostKeyAlgorithm(ssh.KeyAlgoRSA)
	if i := slices.Index(rsa, ssh.KeyAlgoRSA); i < 0 || i < slices.Index(rsa, ssh.KeyAlgoRSASHA256) {
		t.Fatalf("ssh-rsa order = %v", rsa)
	}
	if cert := preferHostKeyAlgorithm(ssh.CertAlgoRSAv01); cert[0] != ssh.CertAlgoRSASHA512v01 {
		t.Fatalf("rsa certificate order = %v", cert)
	}
}
