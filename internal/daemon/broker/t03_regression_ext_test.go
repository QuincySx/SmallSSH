package broker_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"sshclient/internal/core/accesspolicy"
	"sshclient/internal/core/approval"
	"sshclient/internal/daemon/broker"
	"sshclient/internal/platform/localipc"
	"sshclient/internal/shared/client"
)

// External grants are approved only with the root owner proof, so a managed
// owner session may add review to them but never take it away.
func TestManagedOwnerCannotRelaxExternalGrantPolicy(t *testing.T) {
	fixture := newManagedSessionsFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	profile := fixture.profile
	profile.Policy = accesspolicy.Policy{Unrestricted: true}
	if err := fixture.server.OwnerVault().SaveProfile(broker.VaultPath(fixture.dir), profile); err != nil {
		t.Fatal(err)
	}
	foreign := client.Client{Dir: fixture.dir, BrokerKey: fixture.server.PublicKeyPin()}
	grant, d, err := foreign.RequestSession(ctx, profile.ID, "synthetic external AI", "guarded", 15*time.Minute, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	root := client.Client{Dir: fixture.dir, BrokerKey: fixture.server.PublicKeyPin(), Owner: fixture.server.OwnerVault()}
	if err = root.DecideReviewedWithOwner(ctx, grant, true, false, fixture.server.OwnerVault()); err != nil {
		t.Fatal(err)
	}
	current := func() approval.Request {
		t.Helper()
		r, err := fixture.server.ApprovalManager().Get(grant.ID)
		if err != nil || r.Activity == nil {
			t.Fatal("approved grant unavailable", err)
		}
		return r
	}
	nonce := current().Nonce
	off, on := false, true
	for name, change := range map[string]approval.GrantPolicyChange{
		"skip medium review": {ID: grant.ID, Nonce: nonce, MediumReview: &off},
		"disable idle":       {ID: grant.ID, Nonce: nonce, IdleSeconds: 0},
		"longer idle":        {ID: grant.ID, Nonce: nonce, IdleSeconds: 600},
	} {
		if err = fixture.cli.SetGrantPolicy(ctx, change, fixture.signer); err == nil || !strings.Contains(err.Error(), approval.ErrDenied.Error()) {
			t.Fatalf("managed session could %s on an external grant: %v", name, err)
		}
	}
	if r := current(); !r.ConfirmsMediumReview() || r.Activity.IdleSeconds != 300 {
		t.Fatalf("refused changes altered the grant: review=%v idle=%d", r.ConfirmsMediumReview(), r.Activity.IdleSeconds)
	}

	if err = fixture.cli.SetGrantPolicy(ctx, approval.GrantPolicyChange{ID: grant.ID, Nonce: nonce, IdleSeconds: 120}, fixture.signer); err != nil {
		t.Fatal("managed session could not shorten idle expiry", err)
	}
	if err = fixture.cli.SetGrantPolicy(ctx, approval.GrantPolicyChange{ID: grant.ID, Nonce: nonce, MediumReview: &on}, fixture.signer); err != nil {
		t.Fatal("managed session could not keep medium review on", err)
	}
	if r := current(); r.Activity.IdleSeconds != 120 {
		t.Fatal("tightened idle expiry not applied", r.Activity.IdleSeconds)
	}
	if err = root.SetGrantPolicy(ctx, approval.GrantPolicyChange{ID: grant.ID, Nonce: nonce, MediumReview: &off}, fixture.server.OwnerVault()); err != nil {
		t.Fatal("root owner proof could not relax the grant", err)
	}
	if current().ConfirmsMediumReview() {
		t.Fatal("root relaxation not applied")
	}
}

// probeHost must not read the wire itself: on a kept operation channel the
// next message belongs to the handler loop.
func TestProbeOnOperationChannelLeavesTheWireToItsReader(t *testing.T) {
	h := newRenewalHarness(t)
	w, err := localipc.ConnectVerified(h.ctx, h.dir, h.s.PublicKeyPin())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if opened := wireCall(t, w, broker.Message{Action: "openOperation"}); opened.Error != "" || opened.Channel == "" {
		t.Fatal("operation channel unavailable", opened.Error)
	}
	p, err := h.s.OwnerVault().Profile("fixture")
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		challenge := wireCall(t, w, broker.Message{Action: "profileChallenge"})
		if challenge.ID == "" {
			t.Fatal("challenge missing after probe", challenge.Error)
		}
		q := broker.Message{Action: "probeHost", Target: p.Host, Port: p.Port, Challenge: challenge.ID}
		if q.Proof, err = broker.OwnerQueryProof(q.Challenge, q, h.s.OwnerVault().Proof); err != nil {
			t.Fatal(err)
		}
		if probe := wireCall(t, w, q); probe.Error != "" || probe.HostIdentity == nil {
			t.Fatal("probe failed on the operation channel", probe.Error)
		}
	}
}
