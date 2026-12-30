package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"testing"
	"time"

	"sshclient/internal/core/vault"
	"sshclient/internal/platform/localipc"
	"sshclient/internal/shared/protocol"
)

func TestHostTrustProofMatchesPeerSchema(t *testing.T) {
	owner, err := vault.New([]byte("synthetic signing fixture"))
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	dir := b03bClientTestDir(t)
	listener, err := localipc.Listen(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	config, pin, err := localipc.ServerTLS()
	if err != nil {
		t.Fatal(err)
	}
	defer localipc.DestroyServerTLS(config)
	cli := Client{Dir: dir, BrokerKey: pin}

	// Serve each exchange with the version advertised by the peer; v0 omits it.
	exchange := func(reply protocol.Message) protocol.Message {
		t.Helper()
		raw, err := listener.Accept()
		if err != nil {
			t.Fatal(err)
		}
		defer raw.Close()
		if err := raw.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
		wire := localipc.Wire{Conn: tls.Server(raw, config)}
		var q protocol.Message
		if err := wire.Receive(&q); err != nil {
			t.Fatal(err)
		}
		if err := wire.Send(reply); err != nil {
			t.Fatal(err)
		}
		return q
	}
	for _, previous := range []string{"", "old-pin"} {
		for _, version := range []int{0, protocol.Version} {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			stop := context.AfterFunc(ctx, func() { listener.Close() })
			trust := vault.HostTrustChange{ID: "id", Host: "host", Port: 22, Previous: previous, Fingerprint: "pin", Algorithm: "ssh-ed25519"}
			done := make(chan error, 1)
			go func() { done <- cli.SaveHostTrust(ctx, trust, owner) }()
			challenge := exchange(protocol.Message{ID: "challenge", Version: version})
			if challenge.Action != "profileChallenge" {
				t.Fatal(challenge.Action)
			}
			sent := exchange(protocol.Message{Action: "ok"})
			err := <-done
			stop()
			cancel()
			if err != nil {
				t.Fatal(err)
			}
			extra := ""
			expectedTrust := trust
			if version == 0 {
				expectedTrust.Algorithm = ""
			} else {
				extra = `,"algorithm":"ssh-ed25519"`
			}
			if sent.Action != "workspaceWrite" || sent.Challenge != "challenge" || sent.WorkspaceChange == nil || sent.WorkspaceChange.Kind != "host-trust" || sent.WorkspaceChange.HostTrust == nil || *sent.WorkspaceChange.HostTrust != expectedTrust {
				t.Fatalf("wrong trust request for version %d", version)
			}
			// Freeze the JSON the peer reconstructs, including v0's field order.
			want := "ssh-client/owner-query/v1\x00challenge\x00" + fmt.Sprintf(`{"Action":"workspaceWrite","ID":"","Target":"","After":"","Port":0,"Limit":0,"Network":null,"KeepProxyCredential":false,"ExpectedFingerprint":"","WorkspaceChange":{"hostTrust":{"id":"id","host":"host","port":22,"previous":%q,"fingerprint":"pin"%s},"kind":"host-trust"}}`, previous, extra)
			proof, err := owner.Proof([]byte(want))
			if err != nil || !bytes.Equal(sent.Proof, proof) {
				t.Fatalf("peer version %d rejected trust proof: %v", version, err)
			}
		}
	}
}
