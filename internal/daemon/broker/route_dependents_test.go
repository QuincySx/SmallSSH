package broker

import (
	"context"
	"testing"

	"sshclient/internal/core/approval"
	"sshclient/internal/core/vault"
	"sshclient/internal/shared/connectcfg"
)

// Editing a saved route changes the path of every connection that reaches its
// target through a jump host using that route, not only the jump host itself.
func TestRouteEditRevokesAutomationThroughDependentJumpHosts(t *testing.T) {
	jump, target, other := t03Profiles(t)
	dir := t.TempDir()
	owner, err := vault.New([]byte("synthetic route owner password"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.Close)
	route := vault.SavedRoute{ID: "shared", Name: "Shared proxy", Proxy: connectcfg.Proxy{Mode: "http", Address: "127.0.0.1:1"}}
	if err = owner.SaveRoute(VaultPath(dir), route, false, false); err != nil {
		t.Fatal(err)
	}
	jump.Network = connectcfg.Network{RouteID: route.ID}
	for _, p := range []vault.Profile{jump, target, other} {
		if err = owner.Put(p); err != nil {
			t.Fatal(err)
		}
	}
	log, err := openAudit(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.close() })
	s := &Server{ctx: context.Background(), dir: dir, store: workspaceStore{vault: owner}, telemetry: telemetryHub{audit: log}, auth: authGate{approvals: approval.New(owner.Proof)}}

	jumpGrant, targetGrant, otherGrant := t03External(t, s, jump.ID), t03External(t, s, target.ID), t03External(t, s, other.ID)
	ownerTarget := t03Owner(t, s, approval.Operation{Host: target.ID, Kind: "shell"})
	s.invalidateRouteDependents(route.ID)
	for _, revoked := range []approval.Request{jumpGrant, targetGrant} {
		if _, err := s.auth.approvals.Get(revoked.ID); err == nil {
			t.Fatalf("automation on %s survived the route edit", revoked.Operation.Host)
		}
	}
	if _, err := s.auth.approvals.Get(otherGrant.ID); err != nil {
		t.Fatal("an unrelated connection lost its grant", err)
	}
	if _, err := s.auth.approvals.Get(ownerTarget.ID); err != nil {
		t.Fatal("the owner's session through the jump host was closed", err)
	}
}
