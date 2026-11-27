package ownercap

import (
	"sync"
	"testing"
	"time"
)

func TestRegisterAtCapacityReclaimsExpiredSessions(t *testing.T) {
	clock := installFakeClock(t, time.Unix(1_700_000_000, 0))
	pair := newIdentityPair(t)
	revoked := make(chan string, maxSessions)
	registry, err := NewRegistry(testEpoch, func(id string) { revoked <- id })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(registry.Close)
	signer, err := NewSigner()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(signer.Close)
	expired := make(map[string]bool)
	for range maxSessions {
		info, err := registry.Register(pair.ctx, pair.caller, signer.PublicKey(), minLifetime)
		if err != nil {
			t.Fatal(err)
		}
		expired[info.ID] = true
	}
	if _, err := registry.Register(pair.ctx, pair.caller, signer.PublicKey(), minLifetime); err == nil {
		t.Fatal("registered past the live-session limit")
	}
	clock.Advance(minLifetime)
	info, err := registry.Register(pair.ctx, pair.caller, signer.PublicKey(), time.Hour)
	if err != nil {
		t.Fatal("expired sessions were not reclaimed at capacity:", err)
	}
	if expired[info.ID] {
		t.Fatal("reclaimed session ID was reused")
	}
	for range maxSessions {
		if id := receiveWithin(t, revoked, "reclaimed session revocation"); !expired[id] {
			t.Fatalf("revoked %q, which had not expired", id)
		}
	}
	registry.mu.Lock()
	live := len(registry.sessions)
	registry.mu.Unlock()
	if live != 1 {
		t.Fatalf("%d sessions after reclaiming, want 1", live)
	}
}

func TestConcurrentVerifyAndSweepAreRaceFree(t *testing.T) {
	pair := newIdentityPair(t)
	registry, err := NewRegistry(testEpoch, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(registry.Close)
	info, _, proof, payload := registerTestSession(t, registry, pair, time.Hour)
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for i := range 32 {
		wg.Go(func() {
			caller := pair.caller
			if i%2 == 1 {
				caller = pair.peer
			}
			for range 8 {
				id, err := registry.Verify(caller, payload, proof)
				if err != nil || id != info.ID {
					errs <- err
					return
				}
			}
		})
	}
	for range 4 {
		wg.Go(func() {
			for range 8 {
				registry.Sweep()
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal("concurrent Verify failed:", err)
	}
	registry.mu.Lock()
	_, live := registry.sessions[info.ID]
	registry.mu.Unlock()
	if !live {
		t.Fatal("Sweep revoked a session whose identity still verifies")
	}
}
