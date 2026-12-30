package desktop

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/approval"
	"sshclient/internal/shared/protocol"
	"sshclient/internal/shared/transfer"
)

func TestPendingApprovalsDoNotWaitForTransfersOrHosts(t *testing.T) {
	a, request, _ := popupFixture()
	request.OwnerIssued = true // Review inline only. Never present a native window.
	updates := make(chan func(), 8)
	a.dispatch = func(update func()) { updates <- update }
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var hostCalls, scans atomic.Int32
	hostStarted, scanStarted := make(chan struct{}, 1), make(chan struct{}, 1)
	release := make(chan struct{})
	pending := []approval.Request{request}
	p := &workspacePoll{
		epoch: a.epoch.Load(),
		query: func(call context.Context, action string) (protocol.Message, error) {
			if _, ok := call.Deadline(); !ok {
				t.Error("missing RPC timeout", action)
			}
			if action == "pending" {
				return protocol.Message{Requests: pending}, nil
			}
			if hostCalls.Add(1) == 1 {
				hostStarted <- struct{}{}
			}
			select {
			case <-call.Done():
				return protocol.Message{}, call.Err()
			case <-release:
				return protocol.Message{Hosts: []string{"late"}}, nil
			}
		},
		list: func(call context.Context) ([]transfer.Job, error) {
			if scans.Add(1) == 1 {
				scanStarted <- struct{}{}
			}
			select {
			case <-call.Done():
				return nil, call.Err()
			case <-release:
				return []transfer.Job{{ID: "late"}}, nil
			}
		},
	}
	start := time.Now()
	p.refresh(ctx, a)
	awaitApprovalValue(t, hostStarted)
	awaitApprovalValue(t, scanStarted)
	awaitApprovalValue(t, updates)()
	center := ui.NewTester(a.approvalView, 1000, 760)
	if len(a.requests) != 1 || !center.HasText(request.Operation.Endpoint) {
		t.Fatal("request not visible while other reads are pending", center.Texts())
	}
	t.Logf("request visible in %v while both reads are blocked", time.Since(start))
	pending = nil
	p.refresh(ctx, a)
	awaitApprovalValue(t, updates)()
	center.Frame()
	if len(a.requests) != 0 || center.HasText(request.Operation.Endpoint) || hostCalls.Load() != 1 || scans.Load() != 1 {
		t.Fatal("withdrawal blocked, or refresh started duplicate work", center.Texts(), hostCalls.Load(), scans.Load())
	}

	// Lock and unlock before any of the old callbacks have run.
	pending = []approval.Request{request}
	p.refresh(ctx, a)
	a.lock()
	a.online = true
	close(release)
	for range 3 {
		awaitApprovalValue(t, updates)()
	}
	if len(a.requests)+len(a.hosts)+len(a.jobs) != 0 {
		t.Fatal("a late response populated another session")
	}
}
