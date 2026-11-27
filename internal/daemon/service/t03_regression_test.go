package service_test

import (
	"context"
	"testing"
	"time"

	"sshclient/internal/shared/protocol"
)

// An owner asking for an envelope that was never deposited gets an answer on
// its control connection; the owner session itself stays open.
func TestOwnerQuickUnlockMissKeepsControlConnection(t *testing.T) {
	fixture := newB04c2b1Fixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	prepared := prepareB04c3c(t, ctx, fixture, "prepare-quick-unlock-miss")
	commitB04c3c(t, fixture, prepared)
	header := func(action string) protocol.ServiceMessage {
		return protocol.ServiceMessage{
			Action: action, Major: protocol.ServiceProtocolMajor, Minor: prepared.hello.minor,
			Epoch: prepared.hello.epoch, Generation: prepared.hello.generation,
		}
	}
	for _, action := range []string{"quickUnlockRecord", "quickUnlockStatus"} {
		reply := exchangeB04c2b1(t, action, prepared.hello.wire, header(action))
		if reply.Action != action || len(reply.QuickUnlock) != 0 || reply.QuickUnlockState == nil || reply.QuickUnlockState.Available {
			t.Fatalf("%s: action=%q errorCode=%q records=%d", action, reply.Action, reply.ErrorCode, len(reply.QuickUnlock))
		}
	}
	heartbeat := exchangeB04c2b1(t, "heartbeat", prepared.hello.wire, header("heartbeat"))
	if heartbeat.Action != "heartbeat" || heartbeat.ErrorCode != "" {
		t.Fatalf("owner control connection ended after a quick-unlock miss: action=%q errorCode=%q", heartbeat.Action, heartbeat.ErrorCode)
	}
}
