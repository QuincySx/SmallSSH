package desktop

import (
	"context"
	"errors"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/approval"
	"sshclient/internal/core/vault"
	"sshclient/internal/platform/systemauth"
	"sshclient/internal/shared/client"
)

// Authentication opens an owner session; its result must return through the UI
// gate before an approval proof can be sent for this reviewed generation.
type approvalAuthFlow struct {
	context      context.Context
	post         func(func())
	current      func() bool
	authenticate func(context.Context, []byte, bool) (*vault.Session, error)
	denyOwner    func() (client.OwnerProof, error)
	submit       func(context.Context, approval.Request, bool, client.OwnerProof) error
	// bind runs on the UI thread and snapshots the grant terms the background
	// submission sends; the prompt state may change once the goroutine starts.
	bind      func(approval.Request, bool) func(context.Context, client.OwnerProof) error
	done      func()
	handled   func()
	claimAuto func() bool
	canAllow  func(approval.Request) bool
}

func approvalRequestKey(r approval.Request) string { return r.ID + "\x00" + r.Nonce }

// submission must run on the UI thread. A substituted submit replaces bind.
func (f *approvalAuthFlow) submission(r approval.Request, allow bool) func(context.Context, client.OwnerProof) error {
	if submit := f.submit; submit != nil {
		return func(ctx context.Context, owner client.OwnerProof) error { return submit(ctx, r, allow, owner) }
	}
	return f.bind(r, allow)
}

func (s *approvalPromptState) stopAttempt() {
	// Invalidate before cancellation: authenticators may still return success.
	s.sequence++
	cancel := s.cancel
	s.cancel = nil
	s.busy, s.submitting, s.systemAttempt = false, false, false
	s.password = ""
	if cancel != nil {
		cancel()
	}
	if s.presentation != nil {
		// Release the old native token before another click can retry. Merely
		// cancelling its context would leave a short asynchronous overlap.
		s.presentation.Cancel()
	}
}

func (s *approvalPromptState) cancelVerification() {
	s.stopAttempt()
	s.autoAttempted, s.autoRetryAt = true, time.Time{}
}

func (s *approvalPromptState) dispose() {
	s.closed = true
	s.stopAttempt()
	if s.presentation != nil {
		s.presentation.Close()
	}
}

func (s *approvalPromptState) placeAuthentication(bounds ui.Rect) {
	placeAuthenticationFrame(s.host, s.presentation, bounds)
}

func (s *approvalPromptState) expandPassword() {
	if s.submitting {
		return
	}
	s.cancelVerification()
	s.passwordMode, s.focusPassword = true, true
	s.status = ""
}

func (s *approvalPromptState) start(r approval.Request, allow, system, automatic bool) {
	f := s.flow
	if f == nil || s.closed || s.busy || s.requestKey != approvalRequestKey(r) || f.context.Err() != nil || !f.current() || !allow && f.denyOwner == nil || allow && !system && s.password == "" && !s.direct {
		return
	}
	if allow && (automatic && followsUnlock(r) || !s.canAllow(r)) {
		return
	}
	s.sequence++
	seq := s.sequence
	key := approvalRequestKey(r)
	ctx, cancel := context.WithCancel(f.context)
	s.cancel, s.busy, s.status, s.systemAttempt = cancel, true, "", system
	pass := []byte(s.password)
	s.password = ""
	valid := func() bool {
		return !s.closed && s.sequence == seq && s.requestKey == key && ctx.Err() == nil && f.current()
	}
	finish := func(err error) {
		if err == nil && f.handled != nil {
			f.handled()
		}
		if !valid() {
			cancel()
			return
		}
		wasAuthenticating := allow && !s.submitting
		s.busy, s.submitting, s.systemAttempt, s.cancel = false, false, false, nil
		cancel()
		if err == nil {
			f.done()
			return
		}
		// An explicit cancellation stays silent, and a system-readiness
		// interruption is retried once, as on the landing page. Both are
		// outcomes the applicant did not cause and cannot act on.
		if systemauth.IsAuthenticationCancelled(err) {
			s.status = ""
			return
		}
		if at, retry := retryAutomatic(err, automatic, s.autoRetryUsed, time.Now()); retry {
			s.autoRetryUsed, s.autoAttempted, s.autoRetryAt, s.status = true, false, at, ""
			return
		}
		if system && wasAuthenticating {
			s.passwordMode, s.focusPassword, s.autoAttempted = true, true, true
			switch systemauth.AuthenticationErrorCode(err) {
			case "authenticationFailed", "notReady", "biometryLocked", "biometryUnavailable":
				return
			}
			if errors.Is(err, systemauth.ErrFingerprintNotRecognized) {
				return
			}
		}
		s.status = tr(nil, err.Error())
	}
	if !allow || s.direct {
		wipe(pass)
		owner, err := f.denyOwner()
		if err != nil {
			finish(err)
			return
		}
		s.submitting = true
		send := f.submission(r, allow)
		go func() {
			err := send(ctx, owner)
			f.post(func() { finish(err) })
		}()
		return
	}
	go func() {
		defer wipe(pass)
		owner, err := f.authenticate(ctx, pass, system)
		f.post(func() {
			if !valid() {
				cancel()
				if owner != nil {
					owner.Close()
				}
				return
			}
			if err != nil || owner == nil {
				if owner != nil {
					owner.Close()
				}
				if err == nil {
					err = errors.New(tr(nil, "系统验证不可用"))
				}
				finish(err)
				return
			}
			// After this final gate the decision may be sent. Method switching
			// stays disabled; cancelling an RPC cannot retract an approval.
			s.submitting = true
			send := f.submission(r, true)
			go func() {
				defer owner.Close()
				err := send(ctx, owner)
				f.post(func() { finish(err) })
			}()
		})
	}()
}

func (s *approvalPromptState) canAllow(r approval.Request) bool {
	if missingUnlockTarget(r) {
		return false
	}
	return s.flow == nil || s.flow.canAllow == nil || s.flow.canAllow(r)
}

func (a *app) directReview(r approval.Request) bool {
	if !a.online || a.server == nil {
		return false
	}
	// A missing fingerprint leaves only the explicit denial available.
	return missingUnlockTarget(r) || a.resumedRequest(r) || r.InitialGrant() && len(a.server.InitialReviewCertificate()) > 0
}

func (a *app) bindApprovalFlow(r approval.Request, state *approvalPromptState, post func(func()), current func() bool, done func()) {
	state.requestKey = approvalRequestKey(r)
	state.direct = a.directReview(r)
	state.resumed = followsUnlock(r)
	resumed := a.resumedRequest(r)
	a.initializeApprovalGrant(r, state)
	auth, dir, cli, store := a.approvalAuth(state.host), a.dir, a.client, a.quickStore()
	epoch := a.epoch.Load()
	if !state.direct && state.host != nil && auth != nil && auth.SupportsEmbedded() {
		state.presentation = systemauth.NewEmbeddedPresentation(mygo.RunOnMain)
	}
	presentation := state.presentation
	state.flow = &approvalAuthFlow{
		context: a.operationContext(), post: post, current: current, done: done,
		handled: func() {
			if a.epoch.Load() == epoch {
				if resumed {
					a.reviewAfterUnlock = nil
				}
				a.markApprovalHandled(r)
			}
		},
		canAllow: func(reviewed approval.Request) bool {
			if !resumed {
				return true
			}
			g := a.reviewAfterUnlock
			if a.epoch.Load() != epoch || !a.online || a.server == nil || !g.boundTo(reviewed, time.Now()) || !a.pendingApproval(reviewed) {
				return false
			}
			if reviewed.LockedCommand() {
				return len(g.commandCertificate) != 0
			}
			return len(a.server.InitialReviewCertificate()) != 0
		},
		claimAuto: func() bool {
			key := approvalRequestKey(r)
			if a.approvalAutoAttempted[key] {
				return false
			}
			if a.approvalAutoAttempted == nil {
				a.approvalAutoAttempted = make(map[string]bool)
			}
			a.approvalAutoAttempted[key] = true
			return true
		},
		authenticate: func(ctx context.Context, pass []byte, system bool) (*vault.Session, error) {
			if system {
				// Only the view embedded in our own window is acceptable here
				// when the platform has one: the system's own sheet would put a
				// second dialog on top of this one. The prompt names the request.
				return openQuickUnlock(ctx, auth, store, dir, approvalAuthReason(r), presentation)
			}
			return vault.Read(vault.Path(dir), pass)
		},
		denyOwner: a.unlockedOwner,
		bind: func(reviewed approval.Request, allow bool) func(context.Context, client.OwnerProof) error {
			// Only the second, explicit decision can use the scoped command
			// certificate. Never fall back to a generic approval on mismatch.
			if allow && resumed {
				if !state.canAllow(reviewed) {
					return func(context.Context, client.OwnerProof) error { return approval.ErrDenied }
				}
				if reviewed.LockedCommand() {
					certificate := a.reviewAfterUnlock.commandCertificate
					return func(ctx context.Context, owner client.OwnerProof) error {
						return cli.DecideUnlockedCommand(ctx, reviewed, owner, certificate)
					}
				}
			}
			lifetime, idle := 0, 0
			skipMediumReview := false
			if allow && reviewed.Operation.Kind == "grant" {
				lifetime = state.chosenLifetime(reviewed)
				idle = state.chosenIdle(reviewed)
				skipMediumReview = state.skipMediumReview
			}
			return func(ctx context.Context, owner client.OwnerProof) error {
				return cli.DecideReviewedWithTerms(ctx, reviewed, allow, false, lifetime, idle, skipMediumReview, owner)
			}
		},
	}
}

// Only native lifecycle code supplies readiness and visibility. Offline
// rendering has no window and never queues an OS authentication dialog.
// queueAutomatic starts the one automatic attempt, on the same readiness and
// with the same single retry the landing page uses. A native view that cannot
// appear yet must not consume the attempt.
func (s *approvalPromptState) queueAutomatic(r approval.Request, ready authReadiness, now func() time.Time, post func(func()), current func() bool) {
	if followsUnlock(r) || !s.queueable(ready, now) || s.autoQueued || !current() {
		return
	}
	s.autoQueued = true
	post(func() {
		s.autoQueued = false
		if !s.queueable(ready, now) || !current() {
			return
		}
		s.autoAttempted = true
		if s.flow != nil && s.flow.claimAuto != nil && !s.flow.claimAuto() {
			return
		}
		s.start(r, true, true, true)
	})
}

func (s *approvalPromptState) queueable(ready authReadiness, now func() time.Time) bool {
	return !s.direct && !s.closed && !s.passwordMode && !s.busy && ready.ready(now(), s.autoAttempted, s.autoRetryAt, s.presentation)
}

func (a *app) pendingApproval(r approval.Request) bool {
	for _, current := range a.requests {
		if current.ID == r.ID && current.Nonce == r.Nonce && current.Status == "pending" {
			if r.Operation.UnlockIntent != "" || current.Operation.UnlockIntent != "" {
				return current.Operation == r.Operation && current.Peer == r.Peer && current.Expires.Equal(r.Expires) &&
					current.InitialGrant() == r.InitialGrant() && current.LockedCommand() == r.LockedCommand()
			}
			return true
		}
	}
	return false
}

func (a *app) clearInlineApproval() {
	if a.inlineApproval != nil {
		a.inlineApproval.dispose()
		a.inlineApproval = nil
	}
	a.ownerPass, a.approvalPasswordMode = "", false
	a.approvalReviewKey = ""
}

func (a *app) queueInlineApproval() {
	state, win := a.inlineApproval, a.approvalHostWindow()
	if state == nil || win == nil || state.flow == nil {
		return
	}
	if !a.online || !a.approvalCenterVisible() || a.approvalTab != 0 || a.approvalWin != nil || !state.flow.current() {
		a.clearInlineApproval()
		return
	}
	for _, r := range a.requests {
		if approvalRequestKey(r) == state.requestKey {
			state.queueAutomatic(r, authReadiness{windowReady: a.approvalHostReady(), visible: win.IsVisible(), focused: win.IsFocused(), active: a.isActive(), systemReady: a.approvalSystemReady()}, time.Now, win.Update, func() bool {
				return a.inlineApproval == state && state.flow.current() && !win.IsDestroyed() && win.IsVisible() && win.IsFocused() && a.isActive() && a.approvalSystemReady()
			})
			return
		}
	}
}

func (a *app) closeApprovalAuthentication() {
	a.clearInlineApproval()
	if a.popupApproval != nil {
		a.popupApproval.dispose()
		a.popupApproval = nil
	}
}
