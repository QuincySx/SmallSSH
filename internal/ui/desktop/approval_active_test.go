package desktop

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/approval"
	"sshclient/internal/core/auditlog"
	"sshclient/internal/core/vault"
)

func TestApprovalIdleChoiceMatchesBrokerGrant(t *testing.T) {
	for _, choice := range []string{"5 分钟", "闲置不断开"} {
		t.Run(choice, func(t *testing.T) {
			h := newConnectionFlowHarness(t)
			owner := h.server.OwnerVault()
			if err := h.a.client.SaveConnection(h.ctx, vault.ProfileChange{Profile: h.fixture.Profile()}, owner); err != nil {
				t.Fatal(err)
			}
			r, delegation, err := h.a.client.RequestSession(h.ctx, "fixture", "offline test", "read", time.Hour, 15*time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			defer delegation.Close()
			state := &approvalPromptState{}
			h.a.bindApprovalFlow(r, state, h.a.postUI, func() bool { return true }, func() {})
			h.ui = ui.NewTester(func(c *ui.Context) {
				h.a.approvalPrompt(c, r, state, func(bool, bool) {}, func() {})
			}, 420, 620)
			h.click("会话闲置时长")
			h.click(choice)
			lifetime, idle, activeIdle := state.chosenLifetime(r), 5*60, 5*60
			if choice == "闲置不断开" {
				idle, activeIdle = lifetime, 0
			}
			send := state.flow.submission(r, true)
			state.noIdle = !state.noIdle // Later frames must not change a submitted decision.
			start := time.Now()
			if err := send(h.ctx, owner); err != nil {
				t.Fatal(err)
			}
			approved, err := h.server.ApprovalManager().Get(r.ID)
			duration := time.Duration(lifetime) * time.Second
			if err != nil || approved.Status != "approved" || approved.Operation.Grant.IdleSeconds != idle ||
				approved.Operation.Grant.LifetimeSeconds != lifetime || approved.Activity == nil ||
				approved.Activity.IdleSeconds != activeIdle || approved.Expires.Before(start.Add(duration)) ||
				approved.Expires.After(approved.Activity.ApprovedAt.Add(duration)) {
				t.Fatal("broker did not apply reviewed grant terms", err, approved.Status, approved.Operation.Grant.IdleSeconds, approved.Operation.Grant.LifetimeSeconds)
			}
		})
	}
}

func TestActiveGrantIdleEditAndRevokeUseOwnerRPCAndPersistAudit(t *testing.T) {
	h := newConnectionFlowHarness(t)
	if err := h.a.client.SaveConnection(h.ctx, vault.ProfileChange{Profile: h.fixture.Profile()}, h.server.OwnerVault()); err != nil {
		t.Fatal(err)
	}
	r, delegation, err := h.a.client.RequestSession(h.ctx, "fixture", "offline audit actor", "read", time.Hour, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer delegation.Close()
	if err := h.a.client.Decide(h.ctx, r.ID, true, false, h.pass); err != nil {
		t.Fatal(err)
	}
	approved, err := h.server.ApprovalManager().Get(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	h.a.requests = []approval.Request{approved}
	h.a.approvalTab = 1
	h.a.identities = offlineIdentities()
	h.ui = ui.NewTester(h.a.approvalView, 1100, 800)
	h.click("调整闲置期限")
	if err := h.ui.ChooseMenuItem("闲置不撤销"); err != nil {
		t.Fatal(err)
	}
	h.wait(func() bool { return !h.a.grantBusy })
	current, err := h.server.ApprovalManager().Get(r.ID)
	if err != nil || current.Activity == nil || current.Activity.IdleSeconds != 0 || current.Expires != approved.Expires {
		t.Fatal("UI changed total deadline or did not apply idle rule", err, h.a.status)
	}
	page, err := h.a.client.History(h.ctx, auditlog.Query{Related: r.ID}, h.server.OwnerVault())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range page.Events {
		if e.Event == "grant_policy_changed" && e.PreviousIdle != nil && *e.PreviousIdle == 900 && e.IdleSeconds == 0 {
			found = true
		}
	}
	if !found {
		t.Fatal("idle edit was not auditable")
	}
	h.click("撤销授权：" + r.ID)
	h.wait(func() bool { return !h.a.grantBusy })
	current, err = h.server.ApprovalManager().Get(r.ID)
	if err != nil || current.Status != "revoked" {
		t.Fatal("UI did not revoke current authority", err)
	}
}

func TestLiveMediumReviewSwitchInActiveAndAuditDetails(t *testing.T) {
	h := newConnectionFlowHarness(t)
	if err := h.a.client.SaveConnection(h.ctx, vault.ProfileChange{Profile: h.fixture.Profile()}, h.server.OwnerVault()); err != nil {
		t.Fatal(err)
	}
	r, delegation, err := h.a.client.RequestSession(h.ctx, "fixture", "audit switch fixture", "guarded", time.Hour, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer delegation.Close()
	if err := h.a.client.Decide(h.ctx, r.ID, true, false, h.pass); err != nil {
		t.Fatal(err)
	}
	approved, err := h.server.ApprovalManager().Get(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	h.a.requests = []approval.Request{approved}
	h.a.approvalTab, h.a.identities = 1, offlineIdentities()
	h.ui = ui.NewTester(h.a.approvalView, 1100, 800)
	if h.ui.HasText(mediumReviewOffNotice) {
		t.Fatal("the note appeared while per-operation review was enabled")
	}
	h.click("中风险文件操作确认开关")
	h.wait(func() bool { return !h.a.grantBusy && h.ui.HasText(mediumReviewOffNotice) })
	current, err := h.server.ApprovalManager().Get(r.ID)
	if err != nil || current.ConfirmsMediumReview() {
		t.Fatal("live toggle stayed on", err, h.a.status)
	}
	page, err := h.a.client.History(h.ctx, auditlog.Query{Related: r.ID}, h.server.OwnerVault())
	if err != nil {
		t.Fatal(err)
	}
	var record auditlog.Event
	for _, event := range page.Events {
		if event.Event == "grant_policy_changed" {
			record = event
			break
		}
	}
	if record.MediumReview == nil || *record.MediumReview || record.PreviousMediumReview == nil || !*record.PreviousMediumReview || record.Generation != r.Generation() {
		t.Fatal("audit did not record the rule change", record)
	}
	h.ui = ui.NewTester(func(c *ui.Context) { h.a.approvalHistoryDetail(c, record) }, 450, 800)
	if !h.ui.HasText("记录时确认中风险文件操作") || !h.ui.HasText("当前授权 · 确认中风险文件操作") {
		t.Fatal("history and current controls are missing", h.ui.Texts())
	}
	h.click("中风险文件操作确认开关")
	h.wait(func() bool { return !h.a.grantBusy && !h.ui.HasText(mediumReviewOffNotice) })
	current, err = h.server.ApprovalManager().Get(r.ID)
	if err != nil || !current.ConfirmsMediumReview() || *record.MediumReview {
		t.Fatal("re-enabling review rewrote historical state or did not take effect", err, h.a.status)
	}
	record.Generation = "older-generation"
	h.ui.Frame()
	if !h.ui.HasText("记录时确认中风险文件操作") || h.ui.HasText("当前授权 · 确认中风险文件操作") {
		t.Fatal("old generation appeared editable", h.ui.Texts())
	}
}
