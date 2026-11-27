package client

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"sshclient/internal/core/approval"
	"sshclient/internal/core/ownercap"
	"sshclient/internal/core/vault"
	"sshclient/internal/daemon/broker"
	"sshclient/internal/platform/localipc"
	"sshclient/internal/shared/protocol"
	"sshclient/internal/shared/sshdata"
	"sshclient/internal/testkit/testserver"
)

const t05Epoch = "0123456789abcdef0123456789abcdef"

// t05OwnerSession runs an owner session against a scripted control peer that
// answers deposits in order, tagging each reply with its sequence number.
func t05OwnerSession(t *testing.T, hold <-chan struct{}) (*OwnerSession, *atomic.Int32) {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	signer, err := ownercap.NewSigner()
	if err != nil {
		t.Fatal(err)
	}
	info := ownercap.SessionInfo{ID: "0123456789abcdef0123456789abcdef", Epoch: t05Epoch, Expires: time.Now().Add(time.Hour)}
	session, err := newOwnerSession(&localipc.Wire{Conn: clientConn}, signer, info, "sha256:t05", 2, 1, "binding")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	var received atomic.Int32
	server := &localipc.Wire{Conn: serverConn}
	go func() {
		defer serverConn.Close()
		for {
			var request protocol.ServiceMessage
			if server.Receive(&request) != nil {
				return
			}
			n := received.Add(1)
			if n == 1 && hold != nil {
				<-hold
			}
			reply := protocol.ServiceMessage{
				Action: "quickUnlockDeposited", Major: protocol.ServiceProtocolMajor, Minor: 2, Epoch: t05Epoch, Generation: 1,
				QuickUnlockState: &protocol.QuickUnlockState{Available: true, Expires: time.Unix(int64(n), 0).UTC()},
			}
			if server.Send(reply) != nil {
				return
			}
		}
	}()
	return session, &received
}

func t05RequireOpen(t *testing.T, session *OwnerSession) {
	t.Helper()
	select {
	case <-session.Done():
		t.Fatal("a cancelled ordinary request closed the owner control session")
	default:
	}
}

func TestT05OwnerSessionSurvivesCancelledOrdinaryRequests(t *testing.T) {
	hold := make(chan struct{})
	session, received := t05OwnerSession(t, hold)

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := session.DepositQuickUnlock(cancelled, []byte("envelope")); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-cancelled deposit err = %v, want context.Canceled", err)
	}
	t05RequireOpen(t, session)

	short, cancelShort := context.WithTimeout(context.Background(), 50*time.Millisecond)
	_, err := session.DepositQuickUnlock(short, []byte("envelope"))
	cancelShort()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timed-out deposit err = %v, want context.DeadlineExceeded", err)
	}
	t05RequireOpen(t, session)
	if got := received.Load(); got != 1 {
		t.Fatalf("control peer received %d requests, want only the timed-out one", got)
	}

	result := make(chan error, 1)
	var state protocol.QuickUnlockState
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var err error
		state, err = session.DepositQuickUnlock(ctx, []byte("envelope"))
		result <- err
	}()
	time.Sleep(20 * time.Millisecond)
	close(hold)
	if err := <-result; err != nil {
		t.Fatalf("request after a timed-out one failed: %v", err)
	}
	if !state.Expires.Equal(time.Unix(2, 0)) {
		t.Fatalf("next request read reply %v; the late reply to the abandoned request leaked into it", state.Expires.Unix())
	}
	t05RequireOpen(t, session)
}

func TestT05StreamCopyUpdatesTransferMetaFromDone(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	s := &Stream{wire: &localipc.Wire{Conn: clientConn}, stop: func() bool { return true }, Meta: &sshdata.TransferMeta{Size: 1}}
	defer s.Close()
	final := sshdata.TransferMeta{Size: 5, Hash: "final-hash"}
	go func() {
		server := &localipc.Wire{Conn: serverConn}
		_ = server.Send(protocol.Message{Action: "stdout", Data: []byte("hello")})
		_ = server.Send(protocol.Message{Action: "done", Transfer: &final})
	}()
	var out bytes.Buffer
	if _, _, err := s.Copy(&out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if out.String() != "hello" || s.Meta == nil || *s.Meta != final {
		t.Fatalf("Copy left Meta = %+v, output %q", s.Meta, out.String())
	}
}

type t05CountingOwner struct {
	sign   func([]byte) ([]byte, error)
	proofs atomic.Int32
}

func (o *t05CountingOwner) Proof(payload []byte) ([]byte, error) {
	o.proofs.Add(1)
	return o.sign(payload)
}

// StartWithOwner signs the request it just received instead of fetching it
// again: one proof for the request, one for the decision, and no status query.
func TestT05StartWithOwnerDecidesTheReturnedRequestWithoutRefetching(t *testing.T) {
	fixture := testserver.New(t)
	dir, err := os.MkdirTemp("", "t05-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if err = os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err = localipc.Prepare(dir); err != nil {
		t.Fatal(err)
	}
	pass := []byte("t05 synthetic owner password")
	profile := fixture.Profile()
	owner, err := vault.New(pass)
	if err != nil {
		t.Fatal(err)
	}
	if err = owner.Put(profile); err != nil {
		owner.Close()
		t.Fatal(err)
	}
	if err = vault.Save(broker.VaultPath(dir), owner, true); err != nil {
		owner.Close()
		t.Fatal(err)
	}
	owner.Close()
	server, err := broker.Open(dir, pass)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	pin, err := localipc.ReadBrokerTrust(dir)
	if err != nil {
		t.Fatal(err)
	}

	counting := &t05CountingOwner{sign: server.OwnerVault().Proof}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cli := Client{Dir: dir, BrokerKey: pin}
	stream, err := cli.StartWithOwner(ctx, approval.Operation{Host: profile.ID, Kind: "list", Path: "/"}, counting)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if got := counting.proofs.Load(); got != 2 {
		t.Fatalf("StartWithOwner signed %d owner proofs, want 2 (request and decision, no status re-fetch)", got)
	}
	if _, _, err := stream.Copy(io.Discard, io.Discard); err != nil {
		t.Fatalf("approved stream did not run: %v", err)
	}
}
