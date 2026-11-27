package broker_test

import (
	"context"
	"testing"

	"sshclient/internal/core/auditlog"
	"sshclient/internal/daemon/broker"
	"sshclient/internal/shared/client"
	"sshclient/internal/shared/protocol"
)

// A caller without the owner's proof is refused on the workspace channel like
// on every other owner-only action, and the refusal reaches the audit log.
func TestWorkspaceAccessWithoutOwnerIsAudited(t *testing.T) {
	cli, _ := setup(t)
	ctx := context.Background()
	anonymous := client.Client{Dir: cli.Dir}
	for _, q := range []broker.Message{
		{Action: "workspaceRead", Workspace: &protocol.WorkspaceQuery{Kind: "route-list"}},
		{Action: "workspaceWrite", WorkspaceChange: &protocol.WorkspaceChange{Kind: "snippet-delete"}},
	} {
		if _, err := anonymous.Call(ctx, q); err == nil {
			t.Fatal("anonymous workspace access accepted", q.Action)
		}
	}
	page, err := cli.History(ctx, auditlog.Query{Limit: 100}, cli.Owner)
	if err != nil {
		t.Fatal(err)
	}
	refused := map[string]bool{}
	for _, e := range page.Events {
		if e.Reason == "owner_required" {
			refused[e.Kind] = true
		}
	}
	if !refused["workspaceRead"] || !refused["workspaceWrite"] {
		t.Fatalf("workspace refusals missing from the audit: %v", refused)
	}
}
