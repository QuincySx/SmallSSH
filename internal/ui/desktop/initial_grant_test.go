package desktop

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/approval"
	"sshclient/internal/platform/systemauth"
	"sshclient/internal/shared/client"
	"sshclient/internal/shared/protocol"
	"sshclient/internal/testkit/testserver"
)

func pendingLockedFixture() protocol.LockedGrant {
	_, r := reviewFixture("guarded")
	return protocol.LockedGrant{ID: "0123456789abcdef0123456789abcdef", Host: r.Operation.Host, Client: r.Operation.Client, Scope: r.Operation.Grant, Expires: time.Now().Add(time.Minute), Peer: approval.Peer{PID: 42, Path: "/synthetic/SmallSSH.app/Contents/Resources/cli/smallssh", Instance: "synthetic-instance", CodeID: "synthetic-executable", Bundle: "smallssh"}}
}

func TestInitialGrantBindingMatchesOnlyTheReviewedServerAndProcess(t *testing.T) {
	h := newVaultUnlockHarness(t)
	g := pendingLockedFixture()
	h.a.setLockedGrant(h.a.epoch.Load(), &g)
	review := h.a.lockedGrant
	h.a.beginVaultUnlockAttempt(true, true)
	select {
	case <-h.started:
		t.Fatal("arrival triggered system authentication")
	default:
	}
	h.a.pass = "synthetic input"
	h.a.beginReviewedUnlock(false, false, review)
	if awaitApprovalValue(t, h.started) {
		t.Fatal("password was not used")
	}
	owner := generatedApprovalOwner(t)
	if err := owner.Put(testserver.New(t).Profile()); err != nil {
		t.Fatal(err)
	}
	h.results <- approvalAuthResult{owner: owner}
	awaitApprovalValue(t, h.ui)()
	awaitApprovalValue(t, h.opened)
	awaitApprovalValue(t, h.ui)()
	if !h.a.online || h.a.lockedGrant != nil || h.a.reviewAfterUnlock == nil {
		t.Fatal("explicit unlock did not retain the reviewed request")
	}
	want := h.a.reviewAfterUnlock
	r := want.expected
	r.ID, r.Nonce = "broker-id", "broker-generation"
	if !want.matches(r, time.Now()) {
		t.Fatal("original agent cannot continue")
	}
	for _, change := range []func(*approval.Request){
		func(r *approval.Request) { r.Operation.Grant.Permission = "full" }, func(r *approval.Request) { r.Operation.Grant.WriteRoot = "/elsewhere" }, func(r *approval.Request) { r.Operation.HostFingerprint = "another-key" }, func(r *approval.Request) { r.Operation.Endpoint = "different" }, func(r *approval.Request) { r.Operation.UnlockIntent = "" }, func(r *approval.Request) { r.Peer.Instance = "other-process" }, func(r *approval.Request) { r.Peer.Path = "/other/location" }, func(r *approval.Request) { r.Peer.CodeID = "other-image" }, func(r *approval.Request) { r.Renewal = true }, func(r *approval.Request) { r.ParentID = "in-session" }, func(r *approval.Request) { r.Status = "withdrawn" },
	} {
		other := r
		change(&other)
		if want.matches(other, time.Now()) {
			t.Fatal("accepted substituted request", other)
		}
	}
	if want.matches(r, g.Expires) {
		t.Fatal("accepted expired consent")
	}
}

func TestInitialGrantLeavingDuringAuthenticationDropsBinding(t *testing.T) {
	h := newVaultUnlockHarness(t)
	g := pendingLockedFixture()
	h.a.setLockedGrant(0, &g)
	h.a.pass = "synthetic"
	h.a.beginReviewedUnlock(false, false, h.a.lockedGrant)
	awaitApprovalValue(t, h.started)
	h.a.setLockedGrant(0, nil)
	owner := generatedApprovalOwner(t)
	if err := owner.Put(testserver.New(t).Profile()); err != nil {
		t.Fatal(err)
	}
	h.results <- approvalAuthResult{owner: owner}
	if h.a.online || h.a.reviewAfterUnlock != nil || h.a.lockedGrant != nil {
		t.Fatal("abandoned request retained consent")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := owner.Proof([]byte("closed")); err != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("abandoned authentication retained the vault")
		}
		time.Sleep(time.Millisecond)
	}
	if h.count.Load() != 0 {
		t.Fatal("abandoned request opened the broker")
	}
}

func TestInitialGrantDecisionButtons(t *testing.T) {
	a, r := reviewFixture("guarded")
	a.ctx = context.Background()
	a.online = true
	a.server = &desktopSession{reviewCertificate: []byte("fixture")}
	state := &approvalPromptState{}
	a.bindApprovalFlow(r, state, func(f func()) { f() }, func() bool { return true }, func() {})
	if !state.direct || state.queueable(authReadiness{}, time.Now) {
		t.Fatal("unlocked approval attempted authentication")
	}
	var decisions []bool
	tt := ui.NewTester(func(c *ui.Context) {
		a.approvalPrompt(c, r, state, func(allow, system bool) {
			if system {
				t.Fatal("unlocked approval requested biometrics")
			}
			decisions = append(decisions, allow)
		}, func() {})
	}, 420, 332)
	if _, ok := tt.Find("保险库主密码"); ok {
		t.Fatal("unlocked first approval showed a password field")
	}
	for _, label := range []string{"拒绝", "同意"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if len(decisions) != 2 || decisions[0] || !decisions[1] {
		t.Fatal(decisions)
	}
	r.Renewal = true
	if a.directReview(r) {
		t.Fatal("renewal received initial-approval controls")
	}
}

func TestInitialGrantFailedFingerprintKeepsPasswordAndRequest(t *testing.T) {
	h := newVaultUnlockHarness(t)
	g := pendingLockedFixture()
	h.a.setLockedGrant(0, &g)
	h.a.beginReviewedUnlock(true, false, h.a.lockedGrant)
	awaitApprovalValue(t, h.started)
	h.results <- approvalAuthResult{err: systemauth.ErrFingerprintNotRecognized}
	awaitApprovalValue(t, h.ui)()
	if h.a.online || !h.state.passwordMode || h.a.unlockError != "" || h.a.lockedGrant == nil || h.a.reviewAfterUnlock != nil {
		t.Fatal("failed fingerprint changed the request or displayed a warning")
	}
}

func resumedApprovalFixture(command bool) (*app, approval.Request) {
	a, r := reviewFixture("guarded")
	g := pendingLockedFixture()
	r.Peer, r.Operation.UnlockIntent = g.Peer, g.ID
	r.Nonce, r.Expires = "nonce", g.Expires
	if command {
		r.Operation.Kind, r.Operation.Command, r.Operation.Grant = "exec", "uname -a", approval.GrantScope{}
	}
	a.ctx, a.online = context.Background(), true
	a.server = &desktopSession{reviewCertificate: []byte("synthetic-review")}
	a.unlockIntent = g.ID
	a.reviewAfterUnlock = &unlockedReview{expected: r, serverName: "已核对的服务器", commandCertificate: []byte("synthetic-command")}
	a.connections = nil
	return a, r
}

func TestUnlockNeverSubmitsOrAuthenticatesBeforeExplicitReview(t *testing.T) {
	for _, command := range []bool{false, true} {
		for _, allow := range []bool{false, true} {
			a, r := resumedApprovalFixture(command)
			a.syncUnlockedReview(time.Now()) // The CLI has yet to reconnect.
			other := r
			other.ID, other.Operation.UnlockIntent = "another", ""
			a.requests = []approval.Request{other, r}
			a.syncUnlockedReview(time.Now())
			if a.requests[0].ID != r.ID || a.selectedRequest != r.ID || a.notified[approvalNoticeKey(r)] {
				t.Fatal("original request was not selected for review")
			}
			updates := make(chan func(), 2)
			sent := make(chan bool, 2)
			state := &approvalPromptState{}
			a.bindApprovalFlow(r, state, func(f func()) { updates <- f }, func() bool { return a.pendingApproval(r) }, func() {})
			state.flow.submit = func(_ context.Context, _ approval.Request, yes bool, _ client.OwnerProof) error {
				sent <- yes
				return nil
			}
			state.start(r, true, true, true)
			if state.busy || !state.direct || !state.canAllow(r) {
				t.Fatal("automatic decision or unavailable explicit review")
			}
			view := ui.NewTester(func(c *ui.Context) {
				a.approvalPrompt(c, r, state, func(yes, system bool) { state.start(r, yes, system, false) }, func() {})
			}, 420, a.approvalPromptHeight(r, state))
			for _, label := range []string{"已核对的服务器", r.Operation.Endpoint, r.Operation.HostFingerprint, "同意", "拒绝"} {
				if !view.HasText(label) {
					t.Fatal(label, view.Texts())
				}
			}
			if command && !view.HasText(r.Operation.Command) || !command && !view.HasText("授权时长") {
				t.Fatal(view.Texts())
			}
			if err := view.Click(map[bool]string{true: "同意", false: "拒绝"}[allow]); err != nil {
				t.Fatal(err)
			}
			if got := awaitApprovalValue(t, sent); got != allow {
				t.Fatal(got)
			}
			awaitApprovalValue(t, updates)()
			if a.reviewAfterUnlock != nil || state.canAllow(r) || !a.notified[approvalNoticeKey(r)] || len(sent) > 0 {
				t.Fatal("an explicit decision left a reusable proof")
			}
		}
	}
}

func TestUnlockedReviewRejectsChangesWithdrawalAndReplay(t *testing.T) {
	for name, change := range map[string]func(*app){
		"withdrawal":      func(a *app) { a.requests = nil },
		"new generation":  func(a *app) { a.requests[0].Nonce = "next" },
		"replacement":     func(a *app) { a.requests[0].ID = "another" },
		"other process":   func(a *app) { a.requests[0].Peer.Instance = "changed" },
		"other endpoint":  func(a *app) { a.requests[0].Operation.Endpoint = "different" },
		"other key":       func(a *app) { a.requests[0].Operation.HostFingerprint = "changed" },
		"other command":   func(a *app) { a.requests[0].Operation.Command = "hostname" },
		"expired intent":  func(a *app) { a.reviewAfterUnlock.expected.Expires = time.Now().Add(-time.Second) },
		"changed expiry":  func(a *app) { a.requests[0].Expires = a.requests[0].Expires.Add(time.Minute) },
		"expired request": func(a *app) { a.requests[0].Expires = time.Now().Add(-time.Second) },
		"missing intent":  func(a *app) { a.requests[0].Operation.UnlockIntent = "" },
	} {
		t.Run(name, func(t *testing.T) {
			a, r := resumedApprovalFixture(true)
			a.requests = []approval.Request{r}
			a.syncUnlockedReview(time.Now())
			state := &approvalPromptState{}
			a.bindApprovalFlow(r, state, a.postUI, func() bool { return a.pendingApproval(r) }, func() {})
			if !state.canAllow(r) {
				t.Fatal("valid request could not be reviewed")
			}
			change(a)
			if state.canAllow(r) {
				t.Fatal("change was not checked at the final click")
			}
			a.syncUnlockedReview(time.Now())
			a.requests = []approval.Request{r}
			a.syncUnlockedReview(time.Now())
			if a.reviewAfterUnlock != nil || state.canAllow(r) {
				t.Fatal("old intent rebound after a change")
			}
			state.start(r, true, false, false)
			if state.busy {
				t.Fatal("submitted a stale action")
			}
		})
	}
}

func TestUnlockBindingDoesNotExtendToRenewalOrOtherClients(t *testing.T) {
	a, r := resumedApprovalFixture(false)
	a.reviewAfterUnlock = nil // a completed first review
	r.Nonce, r.Renewal = "renewal", true
	if a.directReview(r) || followsUnlock(r) {
		t.Fatal("renewal reused first review or lost its normal verification flow")
	}
	other := r
	other.Renewal = false
	other.Operation.UnlockIntent = "abcdef0123456789abcdef0123456789"
	other.Peer.Instance = "different waiting client"
	if !a.directReview(other) || a.resumedRequest(other) {
		t.Fatal("a second waiting grant inherited or lost authority")
	}
	other.Operation.Kind, other.Operation.Command, other.Operation.Grant = "exec", "uname -a", approval.GrantScope{}
	if a.directReview(other) {
		t.Fatal("a second command inherited the first command's proof")
	}
}

func TestReviewAfterUnlockInApprovalCenter(t *testing.T) {
	a, r := resumedApprovalFixture(true)
	a.page = 3
	a.requests = []approval.Request{r}
	a.syncUnlockedReview(time.Now())
	updates := make(chan func(), 4)
	a.dispatch = func(fn func()) { updates <- fn }
	view := ui.NewTester(a.approvalView, 1080, 760)
	for _, label := range []string{"已核对的服务器", r.Operation.Endpoint, r.Operation.HostFingerprint, r.Operation.Command, "同意", "拒绝"} {
		if !view.HasText(label) {
			t.Fatal(label, view.Texts())
		}
	}
	if a.inlineApproval == nil || !a.inlineApproval.direct || a.inlineApproval.busy {
		t.Fatal("expected idle review in the center")
	}
	a.reviewAfterUnlock = nil
	view.Frame()
	if !view.HasText("申请已失效，请重新发起。") {
		t.Fatal("missing invalidation notice", view.Texts())
	}
	_ = view.Click("同意")
	if a.inlineApproval.busy {
		t.Fatal("invalidated command allowed in center")
	}
}

func TestReviewAfterUnlockRequiresVerifiedHost(t *testing.T) {
	for _, command := range []bool{false, true} {
		a, r := resumedApprovalFixture(command)
		r.Operation.HostFingerprint = ""
		a.reviewAfterUnlock.expected = r
		a.requests = []approval.Request{r}
		a.syncUnlockedReview(time.Now())
		state := &approvalPromptState{}
		a.bindApprovalFlow(r, state, a.postUI, func() bool { return true }, func() {})
		if !state.direct || state.canAllow(r) {
			t.Fatal("unverified target can be approved")
		}
		view := ui.NewTester(func(c *ui.Context) {
			a.approvalPrompt(c, r, state, func(allow, system bool) {
				if allow {
					t.Error("approved unverified host")
				}
			}, func() {})
		}, 420, a.approvalPromptHeight(r, state))
		if !view.HasText("请先连接并核对主机指纹，再重新申请。") || !view.HasText("拒绝") {
			t.Fatal(view.Texts())
		}
		_ = view.Click("同意")
		state.start(r, true, false, false)
		if state.busy {
			t.Fatal("invalid request was sent")
		}
	}
}
