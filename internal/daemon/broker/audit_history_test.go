package broker

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sshclient/internal/core/approval"
	"sshclient/internal/core/auditlog"
)

func TestAuditPersistsTheOperationExcerptAndSafeReasonCodes(t *testing.T) {
	dir := t.TempDir()
	a, err := openAudit(dir)
	if err != nil {
		t.Fatal(err)
	}
	op := approval.Operation{Host: "fixture", Client: "label\n<script>", Kind: "exec", Command: "generated command secret", Path: "generated path secret"}
	r := approval.Request{ID: "generated-id", Nonce: "generated private nonce", Operation: op}
	if err = a.writeHost("approved", &r, "Generated host"); err != nil {
		t.Fatal(err)
	}
	if err = a.reject(op, "parent", "protected_path", "Generated host"); err != nil {
		t.Fatal(err)
	}
	if err = a.reject(op, "", "generated error containing sensitive text", ""); err == nil {
		t.Fatal("accepted raw rejection error")
	}
	if err = a.close(); err != nil {
		t.Fatal(err)
	}
	a, err = openAudit(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	p, err := a.history(auditlog.Query{})
	if err != nil || len(p.Events) != 2 {
		t.Fatal(p, err)
	}
	if p.Events[0].Reason != "protected_path" || p.Events[0].ParentID != "parent" || p.Events[0].RequestID == "" || p.Events[1].Client != op.Client || p.Events[1].HostName != "Generated host" {
		t.Fatal(p)
	}
	// Both the approval record and the refusal carry what the owner reviews:
	// the command that would run, and the path it would touch.
	for _, event := range p.Events {
		if event.Event != "approved" && event.Event != "denied" {
			t.Fatalf("unexpected record %+v", event)
		}
		if event.Command != op.Command || event.Path != op.Path {
			t.Fatalf("%s record lost the operation excerpt: %+v", event.Event, event)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	// Credentials, tickets and raw errors stay out of the history even though
	// the operation itself is now kept for review.
	for _, secret := range []string{r.Nonce, "generated error containing sensitive text"} {
		if bytes.Contains(data, []byte(secret)) {
			t.Fatal("persisted operation content")
		}
	}
	if p.Events[1].OperationHash == "" || p.Events[1].Generation == "" {
		t.Fatal("lost compatibility hashes", p.Events[1])
	}
}

func TestAuditHistoryProofBindsChallengeLimitAndCursor(t *testing.T) {
	prove := func(b []byte) ([]byte, error) { return b, nil }
	q := auditlog.Query{Limit: 20, Before: "generated-cursor"}
	p, err := AuditHistoryProof("challenge", q, prove)
	if err != nil {
		t.Fatal(err)
	}
	for _, changed := range []struct {
		id string
		q  auditlog.Query
	}{{"another", q}, {"challenge", auditlog.Query{Limit: 21, Before: q.Before}}, {"challenge", auditlog.Query{Limit: 20, Before: "another"}}} {
		other, _ := AuditHistoryProof(changed.id, changed.q, prove)
		if bytes.Equal(p, other) {
			t.Fatal("proof failed to bind query")
		}
	}
}

func TestAuditKeepsRequestProcessForApprovalAndRefusal(t *testing.T) {
	a, err := openAudit(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	peer := approval.Peer{PID: 45, Path: "/fixture/" + strings.Repeat("directory/", 130) + "smallssh", Bundle: "fixture.cli", Instance: "cli-instance", CodeID: "cdhash:fixture"}
	desktop := approval.Peer{PID: 71, Path: "/fixture/SmallSSH", Instance: "desktop-instance", CodeID: "cdhash:desktop"}
	op := approval.Operation{Client: "caller-supplied label", Kind: "exec"}
	r := approval.Request{ID: "synthetic-request", Peer: peer, Operation: op}
	if err := a.writeHost("approved", &r, "fixture", desktop); err != nil {
		t.Fatal(err)
	}
	if err := a.reject(op, "", "protected_path", "fixture", peer); err != nil {
		t.Fatal(err)
	}
	page, err := a.history(auditlog.Query{Application: peer.CodeID})
	if err != nil || len(page.Events) != 2 {
		t.Fatal(page, err)
	}
	for _, event := range page.Events {
		if event.Executable != peer.Path || event.ExecutableID != peer.CodeID || event.ProcessInstance != peer.Instance || event.Bundle != peer.Bundle || event.PeerPID != peer.PID || event.Client != op.Client {
			t.Fatal("request attributed to another identity", event)
		}
	}
	if page.Events[1].ActorExecutable != desktop.Path || page.Events[1].ActorCodeID != desktop.CodeID {
		t.Fatal("approval lost desktop actor", page.Events[1])
	}
}
