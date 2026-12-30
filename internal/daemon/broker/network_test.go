package broker_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"sshclient/internal/core/approval"
	"sshclient/internal/core/vault"
	"sshclient/internal/daemon/broker"
	"sshclient/internal/daemon/sshconn"
	"sshclient/internal/model/connectcfg"
	"sshclient/internal/shared/client"
	"sshclient/internal/testkit/testserver"
)

func networkBroker(t *testing.T, profiles ...vault.Profile) (client.Client, *broker.Server) {
	t.Helper()
	dir, e := os.MkdirTemp("", "network-broker-")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	owner, e := vault.New(pass)
	if e != nil {
		t.Fatal(e)
	}
	for _, p := range profiles {
		if e = owner.Put(p); e != nil {
			owner.Close()
			t.Fatal(e)
		}
	}
	if e = vault.Save(broker.VaultPath(dir), owner, true); e != nil {
		owner.Close()
		t.Fatal(e)
	}
	server, e := broker.OpenSession(dir, owner)
	if e != nil {
		owner.Close()
		t.Fatal(e)
	}
	t.Cleanup(server.Close)
	return client.Client{Dir: dir, Owner: server.OwnerVault()}, server
}
func networkEcho(t *testing.T) string {
	t.Helper()
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			c, e := listener.Accept()
			if e != nil {
				return
			}
			go func() { defer c.Close(); c.SetDeadline(time.Now().Add(3 * time.Second)); io.Copy(c, c) }()
		}
	}()
	return listener.Addr().String()
}
func TestBrokerTunnelRevocationClosesListenerAndEstablishedConnections(t *testing.T) {
	fixture := testserver.NewWithForwarding(t)
	c, server := networkBroker(t, fixture.Profile())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	spec := connectcfg.Tunnel{Kind: "local", Listen: "127.0.0.1:0", Target: networkEcho(t)}
	stream, e := c.StartWithOwner(ctx, approval.Operation{Host: "fixture", Kind: "tunnel", Tunnel: spec}, server.OwnerVault())
	if e != nil {
		t.Fatal(e)
	}
	defer stream.Close()
	connection, e := net.DialTimeout("tcp", stream.ListenAddress, time.Second)
	if e != nil {
		t.Fatal(e)
	}
	defer connection.Close()
	connection.SetDeadline(time.Now().Add(3 * time.Second))
	io.WriteString(connection, "approved tunnel")
	data := make([]byte, len("approved tunnel"))
	if _, e = io.ReadFull(connection, data); e != nil || string(data) != "approved tunnel" {
		t.Fatal(string(data), e)
	}
	if e = c.DecideWithOwner(ctx, stream.RequestID, false, true, server.OwnerVault()); e != nil {
		t.Fatal(e)
	}
	if n, e := connection.Read(data); e == nil || n != 0 {
		t.Fatal("revoked tunnel retained a live connection", n, e)
	}
	if next, e := net.DialTimeout("tcp", stream.ListenAddress, 100*time.Millisecond); e == nil {
		next.Close()
		t.Fatal("revoked tunnel retained its listener")
	}
}
func TestTunnelEndAcknowledgesReleasedListener(t *testing.T) {
	fixture := testserver.NewWithForwarding(t)
	c, server := networkBroker(t, fixture.Profile())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	spec := connectcfg.Tunnel{Kind: "local", Listen: "127.0.0.1:0", Target: networkEcho(t)}
	stream, err := c.StartWithOwner(ctx, approval.Operation{Host: "fixture", Kind: "tunnel", Tunnel: spec}, server.OwnerVault())
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	conn, err := net.DialTimeout("tcp", stream.ListenAddress, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := conn.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	var echo [1]byte
	if _, err := io.ReadFull(conn, echo[:]); err != nil || echo[0] != 'x' {
		t.Fatal("forward never opened", err)
	}
	if err := stream.End(); err != nil {
		t.Fatal(err)
	}
	if response, err := stream.Receive(); err != nil || response.Action != "done" {
		t.Fatal("no stop confirmation", response.Action, err)
	}
	// No eventual retry here. A stopped port must be reusable immediately.
	reused, err := net.Listen("tcp", stream.ListenAddress)
	if err != nil {
		t.Fatal("stop acknowledged before the listener was closed", err)
	}
	defer reused.Close()
	if n, err := conn.Read(echo[:]); err == nil || n != 0 || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("connected socket outlived stop", n, err)
	}
}

func TestSSHRelayChangeRevokesDependentAuthority(t *testing.T) {
	relay, target := testserver.NewWithForwarding(t), testserver.NewWithForwarding(t)
	first, last := relay.Profile(), target.Profile()
	first.ID = "relay"
	last.ID = "destination"
	last.Network.Relay = first.ID
	c, server := networkBroker(t, first, last)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	spec := connectcfg.Tunnel{Kind: "local", Listen: "127.0.0.1:0", Target: networkEcho(t)}
	stream, e := c.StartWithOwner(ctx, approval.Operation{Host: last.ID, Kind: "tunnel", Tunnel: spec}, server.OwnerVault())
	if e != nil {
		t.Fatal(e)
	}
	defer stream.Close()
	first.Name = "changed relay configuration"
	if e = c.SaveConnection(ctx, vault.ProfileChange{Profile: first}, server.OwnerVault()); e != nil {
		t.Fatal(e)
	}
	r, e := server.ApprovalManager().Get(stream.RequestID)
	if e != nil && !errors.Is(e, approval.ErrDenied) || e == nil && r.Status != "revoked" && r.Status != "finished" {
		t.Fatal("relay update left dependent authority valid", r.Status, e)
	}
	done := make(chan error, 1)
	go func() { _, e := stream.Receive(); done <- e }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("relay update did not interrupt its dependent tunnel")
	}
}
func TestProtectedAutomationRejectsTunnelBeforeSSHAuthentication(t *testing.T) {
	fixture := testserver.NewWithForwarding(t)
	p := fixture.Profile()
	p.Policy.Unrestricted = false
	c, _ := networkBroker(t, p)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, e := c.Request(ctx, approval.Operation{Host: p.ID, Client: "synthetic external caller", Kind: "tunnel", Tunnel: connectcfg.Tunnel{Kind: "socks5", Listen: "127.0.0.1:0"}}, time.Minute)
	if e == nil {
		t.Fatal("protected automation allowed an arbitrary network tunnel")
	}
	if fixture.Auths.Load() != 0 {
		t.Fatal("rejected tunnel reached SSH authentication")
	}
}

func TestRouteMeasurementRPCRequiresOwnerAndAuditsRelayAuthentication(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	alternate, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	relay, target := testserver.NewWithForwarding(t), testserver.NewWithAdditionalHostKey(t, alternate)
	first, last := relay.Profile(), target.Profile()
	first.ID = "relay"
	last.ID = "target"
	last.Network.Relay = first.ID
	last.HostKeyAlgorithm = target.Host.PublicKey().Type()
	observed, err := sshconn.ProbeHost(context.Background(), last.Host, last.Port)
	if err != nil || observed.Fingerprint != ssh.FingerprintSHA256(alternate.PublicKey()) {
		t.Fatal("default probe should select alternate key", observed, err)
	}
	c, server := networkBroker(t, first, last)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	query := broker.Message{Action: "measureRoutes", ID: last.ID, Target: last.Host, Port: last.Port, Network: &last.Network, ExpectedFingerprint: last.Fingerprint}
	untrusted := c
	untrusted.Owner = nil
	if _, e := untrusted.Call(ctx, query); e == nil {
		t.Fatal("unverified caller could measure and authenticate through a saved relay")
	}
	if relay.Auths.Load() != 0 {
		t.Fatal("unverified measurement reached relay authentication")
	}
	result, e := c.CallWithOwner(ctx, query, server.OwnerVault())
	if e != nil || len(result.RouteMeasurements) != 2 {
		t.Fatal(result, e)
	}
	for _, r := range result.RouteMeasurements {
		if !r.Available {
			t.Fatalf("measurement rejected pinned key: %+v", r)
		}
	}
	if target.Auths.Load() != 0 {
		t.Fatal("measurement authenticated to the destination")
	}
	log, e := os.ReadFile(filepath.Join(c.Dir, "audit.jsonl"))
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(string(log), "route-probe") || !strings.Contains(string(log), `"event":"ended"`) {
		t.Fatal("authenticated relay probe omitted its audit completion")
	}
	if strings.Contains(string(log), first.Password) || strings.Contains(string(log), last.Password) {
		t.Fatal("route audit leaked a credential")
	}
	// Older editors send no algorithm when renaming the connection. The
	// saved key must still be selected on the next authenticated handshake.
	edit := vault.ProfileChange{Profile: last, KeepCredential: true}
	edit.Profile.Name = "renamed target"
	edit.Profile.HostKeyAlgorithm = ""
	edit.Profile.Password = ""
	if err := c.SaveConnection(ctx, edit, server.OwnerVault()); err != nil {
		t.Fatal(err)
	}
	stream, err := c.StartWithOwner(ctx, approval.Operation{Kind: "exec", Host: last.ID, Command: "fixture"}, server.OwnerVault())
	if err != nil {
		t.Fatal("reconnect after rename", err)
	}
	defer stream.Close()
	if _, _, err := stream.Copy(io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	challenge, e := untrusted.Call(ctx, broker.Message{Action: "profileChallenge"})
	if e != nil {
		t.Fatal(e)
	}
	query.Challenge = challenge.ID
	query.Proof, e = broker.OwnerQueryProof(challenge.ID, query, server.OwnerVault().Proof)
	if e != nil {
		t.Fatal(e)
	}
	query.ExpectedFingerprint = "SHA256:tampered"
	if _, e = untrusted.Call(ctx, query); e == nil {
		t.Fatal("changed measurement fingerprint bypassed the signed owner query")
	}
}
