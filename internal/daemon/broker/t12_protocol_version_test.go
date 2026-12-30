package broker_test

import (
	"context"
	"os"
	"testing"
	"time"

	"sshclient/internal/core/vault"
	"sshclient/internal/daemon/broker"
	"sshclient/internal/platform/localipc"
	"sshclient/internal/shared/protocol"
)

func openVersionTestBroker(t *testing.T) (string, *broker.Server) {
	t.Helper()
	dir, err := os.MkdirTemp("", "ssh-client-version-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if err = localipc.Prepare(dir); err != nil {
		t.Fatal(err)
	}
	v, err := vault.New(pass)
	if err != nil {
		t.Fatal(err)
	}
	if err = vault.Save(broker.VaultPath(dir), v, true); err != nil {
		t.Fatal(err)
	}
	v.Close()
	s, err := broker.Open(dir, pass)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return dir, s
}

func exchange(t *testing.T, dir, pin string, q protocol.Message) protocol.Message {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wire, err := localipc.ConnectVerified(ctx, dir, pin)
	if err != nil {
		t.Fatal(err)
	}
	defer wire.Close()
	wire.Conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err = wire.Send(q); err != nil {
		t.Fatal(err)
	}
	var r protocol.Message
	if err = wire.Receive(&r); err != nil {
		t.Fatal(err)
	}
	return r
}

// A revision the broker does not know is refused by name, so a newer frontend
// cannot have its request misread by an older background service. Senders from
// before the field existed (0) and the current revision are served.
func TestBrokerRefusesNewerProtocolRevisions(t *testing.T) {
	dir, s := openVersionTestBroker(t)
	pin := s.PublicKeyPin()
	if challenge := exchange(t, dir, pin, protocol.Message{Action: "profileChallenge"}); challenge.Version != protocol.Version || challenge.ID == "" {
		t.Fatalf("missing signing schema on challenge: %+v", challenge)
	}
	newer := exchange(t, dir, pin, protocol.Message{Version: protocol.Version + 1, Action: "hosts"})
	if newer.ErrorCode != protocol.ErrorUnsupportedVersion {
		t.Fatalf("newer revision reply = %+v", newer)
	}
	for _, version := range []int{0, protocol.Version} {
		reply := exchange(t, dir, pin, protocol.Message{Version: version, Action: "hosts"})
		if reply.ErrorCode != "" || reply.Error != "" {
			t.Fatalf("revision %d refused: %+v", version, reply)
		}
	}
}
