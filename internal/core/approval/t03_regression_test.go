package approval

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestRenewEvictsFinishedHistoryWhenQueueIsFull(t *testing.T) {
	m, r, _, key, _ := expiredGrant(t, "read")
	for i := range maxPending {
		finished, _, err := m.Create(Operation{Host: "server", Kind: "exec", Command: "true", Client: fmt.Sprintf("history %d", i)}, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		proof, _ := DecisionProof(finished, false, prove)
		if err = m.Decide(finished.ID, false, proof); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(m.List()); got != maxPending {
		t.Fatalf("fixture queue holds %d records, want %d", got, maxPending)
	}
	c := renewalChallenge(t, m, r.ID)
	renewed, created, err := m.Renew(c.ID, ed25519.Sign(key, RenewalProofMessage(*c)))
	if err != nil || !created || renewed.Status != "pending" {
		t.Fatal("finished history blocked a renewal", err, created, renewed.Status)
	}
	if got := len(m.List()); got != maxPending {
		t.Fatalf("renewal grew the queue to %d records", got)
	}
}

func TestWithdrawAndRevokeKeepTerminalStatus(t *testing.T) {
	denied, deniedRequest, deniedTicket := setup(t)
	proof, _ := DecisionProof(deniedRequest, false, prove)
	if err := denied.Decide(deniedRequest.ID, false, proof); err != nil {
		t.Fatal(err)
	}
	finished, finishedRequest, finishedTicket := setup(t)
	approve(t, finished, finishedRequest)
	_, _, cancel, err := finished.Start(context.Background(), finishedRequest.ID, finishedTicket)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	finished.Finish(finishedRequest.ID)
	for _, test := range []struct {
		m      *Manager
		r      Request
		ticket string
		want   string
	}{{denied, deniedRequest, deniedTicket, "denied"}, {finished, finishedRequest, finishedTicket, "finished"}} {
		got, changed, err := test.m.WithdrawRequest(test.r.ID, test.ticket)
		if err != nil || changed || got.Status != test.want {
			t.Fatal("withdrawal rewrote a terminal record", test.want, got.Status, changed, err)
		}
		revoke, _ := RevokeProof(test.r, prove)
		got, changed, err = test.m.RevokeRequest(test.r.ID, revoke)
		if err != nil || changed || got.Status != test.want {
			t.Fatal("revocation rewrote a terminal record", test.want, got.Status, changed, err)
		}
		if stored, _ := test.m.Get(test.r.ID); stored.Status != test.want {
			t.Fatal("stored terminal status changed", test.want, stored.Status)
		}
	}
	live, r, ticket := setup(t)
	got, changed, err := live.WithdrawRequest(r.ID, ticket)
	if err != nil || !changed || got.Status != "withdrawn" || got.ID != r.ID {
		t.Fatal("live withdrawal did not report its record", got.Status, changed, err)
	}
}

// A dormant session has no live record for a later Get; the snapshot returned
// by the withdrawal is what the broker audits.
func TestWithdrawDormantSessionReturnsItsRecord(t *testing.T) {
	m, r, ticket, _, _ := expiredGrant(t, "read")
	got, changed, err := m.WithdrawRequest(r.ID, ticket)
	if err != nil || !changed || got.ID != r.ID || got.Status != "withdrawn" || got.Operation.Kind != "grant" {
		t.Fatal("dormant withdrawal returned no audit record", got, changed, err)
	}
}

func TestCreateFromPeerNeverListsARequestWithoutItsPeer(t *testing.T) {
	m := New(prove)
	peer := Peer{PID: 4242, Path: "/synthetic/caller", Instance: "synthetic-instance"}
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-done:
				return
			default:
			}
			for _, r := range m.List() {
				if r.Peer != peer {
					t.Error("listed a request before its peer was recorded", r.ID)
					return
				}
			}
		}
	})
	for i := range 64 {
		r, _, err := m.CreateFromPeer(Operation{Host: "server", Kind: "exec", Command: "true", Client: "peer race"}, time.Minute, fmt.Sprintf("pid:%d", i), peer)
		if err != nil || r.Peer != peer {
			t.Fatal("created request lost its peer", err)
		}
	}
	close(done)
	wg.Wait()
}

func TestStartingDelegatedWorkRefreshesSessionActivity(t *testing.T) {
	m, p, _, key := grantFixture(t, "full")
	now := time.Now()
	m.now = func() time.Time { return now }
	approve(t, m, p)
	child, ticket := delegated(t, m, p, key, "exec")
	now = now.Add(2 * time.Minute)
	_, _, cancel, err := m.Start(context.Background(), child.ID, ticket)
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	parent, err := m.Get(p.ID)
	if err != nil || parent.Activity == nil || !parent.Activity.LastUsed.Equal(now) {
		t.Fatal("starting delegated work did not refresh the session", err, parent.Activity)
	}
}
