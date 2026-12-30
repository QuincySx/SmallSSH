package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"sshclient/internal/shared/client"
)

func TestAgentToolContinuesAfterOneApprovalAndHoldsReviewedOperation(t *testing.T) {
	owner, ctx := sessionFixture(t)
	c := owner
	c.Owner = nil
	in, send := io.Pipe()
	receive, out := io.Pipe()
	defer receive.Close()
	exited := make(chan error, 1)
	go func() { err := serveAgentTools(ctx, c, "fixture agent", in, out); out.Close(); exited <- err }()
	defer send.Close()
	enc, dec := json.NewEncoder(send), json.NewDecoder(receive)
	write := func(id int, method string, params any) {
		t.Helper()
		q := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
		if id > 0 {
			q["id"] = id
		}
		if err := enc.Encode(q); err != nil {
			t.Fatal(err)
		}
	}
	read := func(want int) string {
		t.Helper()
		var r struct {
			ID     int
			Result json.RawMessage
			Error  *rpcError
		}
		if err := dec.Decode(&r); err != nil || r.ID != want || r.Error != nil {
			t.Fatalf("reply %d: %#v %v", want, r, err)
		}
		return string(r.Result)
	}
	call := func(id int, name, command string) {
		args := map[string]string{"host": "fixture"}
		if command != "" {
			args["command"] = command
		}
		write(id, "tools/call", map[string]any{"name": name, "arguments": args})
	}
	write(1, "initialize", map[string]string{"protocolVersion": agentToolVersion})
	read(1)
	write(0, "notifications/initialized", nil)
	call(2, "connect", "")
	parent := pendingCLISession(t, ctx, owner, exited)
	write(3, "ping", nil)
	read(3) // The original connect has no reply before the desktop decision.
	if err := owner.DecideReviewedWithOwner(ctx, parent, true, false, owner.Owner); err != nil {
		t.Fatal(err)
	}
	got := read(2)
	if !strings.Contains(got, "已连接") || strings.Contains(got, parent.Operation.Grant.PairingCode()) {
		t.Fatal("unexpected connect result", got)
	}
	call(4, "exec", "uname -a")
	if got = read(4); !strings.Contains(got, "fixture stdout: uname -a") {
		t.Fatal("approved session required another connect", got)
	}
	for i, allow := range []bool{false, true} {
		id := 10 + i*3
		call(id, "exec", "systemctl restart nginx")
		// A ping response can pass the blocked operation. Its request ID
		// gets exactly one result only after the owner decides.
		write(id+1, "ping", nil)
		read(id + 1)
		decideCLIOperation(t, ctx, owner, parent.ID, allow)
		got := read(id)
		if allow != strings.Contains(got, "fixture stdout: systemctl restart nginx") || allow == strings.Contains(got, `"isError":true`) {
			t.Fatal(allow, got)
		}
		call(id+2, "exec", "uname -n")
		if got = read(id + 2); !strings.Contains(got, "fixture stdout: uname -n") {
			t.Fatal(got)
		}
	}
	send.Close()
	select {
	case err := <-exited:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	waitCommandSessionRevoked(t, ctx, owner, parent.ID)
}

func TestAgentConnectDenialAndCancellation(t *testing.T) {
	for _, decision := range []string{"deny", "cancel"} {
		t.Run(decision, func(t *testing.T) {
			owner, ctx := sessionFixture(t)
			c := owner
			c.Owner = nil
			s := agentSession{lifetime: ctx, client: c, label: "fixture"}
			defer s.close()
			call, cancel := context.WithCancel(ctx)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- s.connect(call, guardedSession("fixture"), io.Discard) }()
			parent := pendingCLISession(t, ctx, owner, done)
			if decision == "deny" {
				if err := owner.DecideReviewedWithOwner(ctx, parent, false, false, owner.Owner); err != nil {
					t.Fatal(err)
				}
			} else {
				cancel()
			}
			err := <-done
			if err == nil || decision == "deny" && !errors.Is(err, client.ErrOperationDenied) {
				t.Fatalf("unexpected %s result: %v", decision, err)
			}
			if s.client.Delegation != nil {
				t.Fatal("unsuccessful connect retained a grant")
			}
			if decision == "cancel" {
				waitCommandSessionRevoked(t, ctx, owner, parent.ID)
			}
		})
	}
}

func TestJSONConnectWithdrawsWhenStdinCloses(t *testing.T) {
	owner, ctx := sessionFixture(t)
	c := owner
	c.Owner = nil
	in, send := io.Pipe()
	defer send.Close()
	done := make(chan error, 1)
	go func() {
		_, err := serveSession(ctx, c, "fixture", []string{"--pair", "fixture"}, in, io.Discard, io.Discard)
		done <- err
	}()
	if err := json.NewEncoder(send).Encode(sessionInput{ID: "first", Action: "connect"}); err != nil {
		t.Fatal(err)
	}
	parent := pendingCLISession(t, ctx, owner, done)
	send.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("transport stalled on EOF")
	}
	waitCommandSessionRevoked(t, ctx, owner, parent.ID)
}
