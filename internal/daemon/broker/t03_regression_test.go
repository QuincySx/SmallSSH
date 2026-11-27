package broker

import (
	"bytes"
	"context"
	"encoding/base64"
	"sync/atomic"
	"testing"
	"time"

	"sshclient/internal/core/accesspolicy"
	"sshclient/internal/core/approval"
	"sshclient/internal/core/vault"
	"sshclient/internal/daemon/sshconn"
	"sshclient/internal/shared/connectcfg"
	"sshclient/internal/shared/monitor"
	"sshclient/internal/shared/protocol"
	"sshclient/internal/testkit/testserver"
)

// A second terminal opening status on a server whose only other terminal hid
// it must not wait on probe loops parked for an absent viewer.
func TestSharedMonitorWakesForANewVisibleSubscriber(t *testing.T) {
	var counters atomic.Int32
	fixture := testserver.NewWithExec(t, func(command string) (string, string, int) {
		switch command {
		case monitor.Command:
			return sharedCounterFixture(counters.Add(1)), "", 0
		case monitor.InventoryCommand:
			return "@@OS\nShared Linux\n", "", 0
		case monitor.DockerStatsCommand:
			return "@@DOCKER_STATUS\nmissing\n", "", 0
		}
		return "", "", 1
	})
	server := newSharedMonitorTestServer(t)
	dial := func() (context.Context, *sshconn.Client) {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		client, err := sshconn.Dial(ctx, fixture.Profile())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { client.Close() })
		return ctx, client
	}
	profile := fixture.Profile()
	firstCtx, firstClient := dial()
	collector, first, err := server.subscribeMonitor(firstCtx, firstClient, profile.ID, profile.Fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	sharedMonitorUpdate(t, first)
	server.activateMonitor(collector, first, false)
	time.Sleep(monitorCounterInterval + 600*time.Millisecond)
	settled := counters.Load()

	secondCtx, secondClient := dial()
	shared, second, err := server.subscribeMonitor(secondCtx, secondClient, profile.ID, profile.Fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	if shared != collector {
		t.Fatal("the second terminal did not join the shared collector")
	}
	select {
	case <-second.updates: // the cached sample from before the panel was hidden
	default:
	}
	waitMonitorCondition(t, func() bool { return counters.Load() > settled })
	sharedMonitorUpdate(t, second)
}

func t03Server(t *testing.T, profiles ...vault.Profile) *Server {
	t.Helper()
	dir := t.TempDir()
	owner, err := vault.New([]byte("synthetic t03 owner password"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.Close)
	for _, p := range profiles {
		if err = owner.Put(p); err != nil {
			t.Fatal(err)
		}
	}
	if err = vault.Save(VaultPath(dir), owner, true); err != nil {
		t.Fatal(err)
	}
	log, err := openAudit(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.close() })
	return &Server{ctx: context.Background(), dir: dir, store: workspaceStore{vault: owner}, telemetry: telemetryHub{audit: log}, auth: authGate{approvals: approval.New(owner.Proof)}}
}

func t03Profiles(t *testing.T) (jump, target, other vault.Profile) {
	t.Helper()
	base := testserver.New(t).Profile()
	jump, target, other = base, base, base
	jump.ID, jump.Name = "jump", "Synthetic jump"
	target.ID, target.Name = "target", "Synthetic target"
	target.Network = connectcfg.Network{Relay: jump.ID}
	other.ID, other.Name = "other", "Synthetic other"
	return jump, target, other
}

func t03External(t *testing.T, s *Server, host string) approval.Request {
	t.Helper()
	r, _, err := s.auth.approvals.CreateFrom(approval.Operation{Host: host, Kind: "exec", Command: "true", Client: "synthetic AI"}, time.Minute, "pid:"+host)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func t03Owner(t *testing.T, s *Server, op approval.Operation) approval.Request {
	t.Helper()
	op.Client = "所有者"
	r, ticket, err := s.auth.approvals.CreateOwner(op)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := approval.DecisionProof(r, true, s.store.vault.Proof)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.auth.approvals.Decide(r.ID, true, proof); err != nil {
		t.Fatal(err)
	}
	_, _, cancel, err := s.auth.approvals.Start(context.Background(), r.ID, ticket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cancel)
	return r
}

func t03Alive(t *testing.T, s *Server, stage string, live map[string]approval.Request, gone ...approval.Request) {
	t.Helper()
	for name, r := range live {
		if _, err := s.auth.approvals.Get(r.ID); err != nil {
			t.Fatalf("%s: %s lost its authority", stage, name)
		}
	}
	for _, r := range gone {
		if _, err := s.auth.approvals.Get(r.ID); err == nil {
			t.Fatalf("%s: request on %s kept its authority", stage, r.Operation.Host)
		}
	}
}

func t03Apply(t *testing.T, s *Server, change protocol.WorkspaceChange) {
	t.Helper()
	action, err := s.prepareWorkspaceWrite(context.Background(), &change, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = action.apply(); err != nil {
		t.Fatal(err)
	}
}

func TestHostTrustChangeRevokesHostsRelayedThroughIt(t *testing.T) {
	jump, target, other := t03Profiles(t)
	s := t03Server(t, jump, target, other)
	relayed, unrelated := t03External(t, s, target.ID), t03External(t, s, other.ID)
	fingerprint := "SHA256:" + base64.RawStdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	trust := vault.HostTrustChange{ID: jump.ID, Host: jump.Host, Port: jump.Port, Previous: jump.Fingerprint, Fingerprint: fingerprint}
	t03Apply(t, s, protocol.WorkspaceChange{Kind: "host-trust", HostTrust: &trust})
	t03Alive(t, s, "jump host re-trusted", map[string]approval.Request{"unrelated host": unrelated}, relayed)
}

func TestRouteChangesRevokeHostsThatUseTheRoute(t *testing.T) {
	jump, routed, other := t03Profiles(t)
	routed.ID, routed.Network = "routed", connectcfg.Network{}
	s := t03Server(t, jump, other)
	file := VaultPath(s.dir)
	route := vault.SavedRoute{ID: "route-a", Name: "Synthetic route", Relay: jump.ID}
	if err := s.store.vault.SaveRoute(file, route, false, false); err != nil {
		t.Fatal(err)
	}
	routed.Network.RouteID = route.ID
	if err := s.store.vault.SaveProfile(file, routed); err != nil {
		t.Fatal(err)
	}
	direct := t03Owner(t, s, approval.Operation{Host: jump.ID, Kind: "shell"})

	byDefault := t03External(t, s, routed.ID)
	renamed := route
	renamed.Name = "Synthetic route renamed"
	t03Apply(t, s, protocol.WorkspaceChange{Kind: "route-save", Route: &renamed, KeepRoutePassword: true})
	t03Alive(t, s, "route renamed", map[string]approval.Request{"default route user": byDefault, "direct owner session": direct})

	moved := renamed
	moved.Relay = other.ID
	t03Apply(t, s, protocol.WorkspaceChange{Kind: "route-save", Route: &moved, KeepRoutePassword: true})
	t03Alive(t, s, "route relay changed", map[string]approval.Request{"direct owner session": direct}, byDefault)

	routed.Network = connectcfg.Network{}
	if err := s.store.vault.SaveProfile(file, routed); err != nil {
		t.Fatal(err)
	}
	selected := t03Owner(t, s, approval.Operation{Host: other.ID, Kind: "shell", Route: connectcfg.RouteSelection{Mode: "saved", ID: route.ID}})
	unrelated := t03External(t, s, other.ID)
	t03Apply(t, s, protocol.WorkspaceChange{Kind: "route-delete", Route: &moved})
	t03Alive(t, s, "route deleted", map[string]approval.Request{"direct owner session": direct, "owner stream on the route": selected, "unrelated grant": unrelated})
}

func TestProfileEditsRevokeOnlyWhatTheyChange(t *testing.T) {
	jump, target, _ := t03Profiles(t)
	s := t03Server(t, jump, target)
	owner := t03Owner(t, s, approval.Operation{Host: jump.ID, Kind: "shell"})
	relayed := t03External(t, s, target.ID)
	external := t03External(t, s, jump.ID)

	renamed := jump
	renamed.Name, renamed.Group = "Renamed jump", "Synthetic group"
	s.invalidateProfile(jump, true, renamed)
	t03Alive(t, s, "renamed", map[string]approval.Request{"owner terminal": owner}, external, relayed)
	if r, _ := s.auth.approvals.Get(owner.ID); r.Status != "running" {
		t.Fatal("renaming interrupted the owner terminal", r.Status)
	}

	relayed, external = t03External(t, s, target.ID), t03External(t, s, jump.ID)
	restricted := renamed
	restricted.Policy = accesspolicy.Policy{Disabled: true}
	s.invalidateProfile(renamed, true, restricted)
	t03Alive(t, s, "policy changed", map[string]approval.Request{"owner terminal": owner, "relayed host": relayed}, external)

	moved := restricted
	moved.Port++
	s.invalidateProfile(restricted, true, moved)
	t03Alive(t, s, "endpoint changed", nil, owner, relayed)
}
