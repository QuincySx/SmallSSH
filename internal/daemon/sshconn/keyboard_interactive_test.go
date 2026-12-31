package sshconn

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"net"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"sshclient/internal/core/vault"
	"sshclient/internal/model/sshdata"
)

func startKbdInteractiveSSHServer(t *testing.T, requirePubKey bool, cb func(conn ssh.ConnMetadata, client ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error)) (addr, fp string, clientPrivPEM string) {
	t.Helper()
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}

	clientPub, clientPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientSSHPub, err := ssh.NewPublicKey(clientPub)
	if err != nil {
		t.Fatal(err)
	}
	privBlock, err := ssh.MarshalPrivateKey(clientPriv, "")
	if err != nil {
		t.Fatal(err)
	}

	cfg := &ssh.ServerConfig{
		KeyboardInteractiveCallback: cb,
	}
	if requirePubKey {
		cfg.PublicKeyCallback = func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if ssh.FingerprintSHA256(key) == ssh.FingerprintSHA256(clientSSHPub) {
				return nil, &ssh.PartialSuccessError{Next: ssh.ServerAuthCallbacks{KeyboardInteractiveCallback: cb}}
			}
			return nil, errors.New("unknown key")
		}
		cfg.KeyboardInteractiveCallback = nil
	}
	cfg.AddHostKey(hostSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(nc net.Conn) {
				defer nc.Close()
				sc, chans, reqs, err := ssh.NewServerConn(nc, cfg)
				if err != nil {
					return
				}
				defer sc.Close()
				go ssh.DiscardRequests(reqs)
				for ch := range chans {
					_ = ch.Reject(ssh.UnknownChannelType, "unused")
				}
			}(c)
		}
	}()
	return ln.Addr().String(), ssh.FingerprintSHA256(hostSigner.PublicKey()), string(pem.EncodeToMemory(privBlock))
}

func TestDialSupportsPAMPasswordAndInteractiveMFA(t *testing.T) {
	// Case 1: PAM password-over-keyboard-interactive auto-answers stored password.
	addr1, fp1, _ := startKbdInteractiveSSHServer(t, false, func(conn ssh.ConnMetadata, challenge ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
		ans, err := challenge("", "", []string{"Password: "}, []bool{false})
		if err != nil || len(ans) != 1 || ans[0] != "synthetic-pam-secret" {
			return nil, errors.New("bad password")
		}
		return &ssh.Permissions{}, nil
	})
	host1, portStr1, _ := net.SplitHostPort(addr1)
	var port1 int
	for _, r := range portStr1 {
		port1 = port1*10 + int(r-'0')
	}
	c1, err := Dial(context.Background(), vault.Profile{
		ID: "pam", Name: "PAM", Host: host1, Port: port1, User: "ops",
		Auth: "password", Password: "synthetic-pam-secret", Fingerprint: fp1,
	})
	if err != nil {
		t.Fatalf("PAM password over keyboard-interactive failed: %v", err)
	}
	c1.Close()

	// Case 2: PublicKey + MFA OTP (PartialSuccessError -> keyboard-interactive).
	addr2, fp2, privPEM := startKbdInteractiveSSHServer(t, true, func(conn ssh.ConnMetadata, challenge ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
		ans, err := challenge("Duo 2FA", "Enter authenticator code", []string{"Verification code: "}, []bool{false})
		if err != nil || len(ans) != 1 || ans[0] != "654321" {
			return nil, errors.New("bad otp")
		}
		return &ssh.Permissions{}, nil
	})
	host2, portStr2, _ := net.SplitHostPort(addr2)
	var port2 int
	for _, r := range portStr2 {
		port2 = port2*10 + int(r-'0')
	}
	prof2 := vault.Profile{
		ID: "mfa", Name: "MFA", Host: host2, Port: port2, User: "ops",
		Auth: "key", PrivateKey: privPEM, Fingerprint: fp2,
	}

	// Without interactive handler, MFA must fail cleanly.
	if c, err := Dial(context.Background(), prof2); err == nil {
		c.Close()
		t.Fatal("expected MFA connection without handler to fail")
	}

	// With interactive handler, MFA succeeds and passes the exact challenge text.
	var gotChallenge sshdata.AuthChallenge
	ctx := WithKeyboardInteractive(context.Background(), func(_ context.Context, ch sshdata.AuthChallenge) ([]string, error) {
		gotChallenge = ch
		return []string{"654321"}, nil
	})
	c2, err := Dial(ctx, prof2)
	if err != nil {
		t.Fatalf("publickey + MFA dial failed: %v", err)
	}
	c2.Close()
	if gotChallenge.Name != "Duo 2FA" || len(gotChallenge.Questions) != 1 || !strings.Contains(gotChallenge.Questions[0], "Verification code") {
		t.Fatalf("unexpected MFA challenge delivered: %+v", gotChallenge)
	}
}
