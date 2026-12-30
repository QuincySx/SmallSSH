package desktop

import (
	"fmt"
	"net"
	"time"

	"sshclient/internal/core/approval"
	"sshclient/internal/core/vault"
	"sshclient/internal/shared/protocol"
)

type initialGrantReview struct {
	info       protocol.LockedGrant
	submitting bool
}

type unlockedReview struct {
	commandCertificate []byte
	expected           approval.Request
	serverName         string
	requestKey         string
	requestExpiry      time.Time
}

func (g *initialGrantReview) request() approval.Request {
	op := approval.Operation{Kind: "grant", Host: g.info.Host, Client: g.info.Client, Grant: g.info.Scope, UnlockIntent: g.info.ID}
	if g.info.Command != "" {
		op.Kind, op.Command = "exec", g.info.Command
	}
	return approval.Request{ID: g.info.ID, Nonce: g.info.ID, Status: "pending", Expires: g.info.Expires, Peer: g.info.Peer, Operation: op}
}

func (a *app) setLockedGrant(epoch uint64, g *protocol.LockedGrant) {
	if a.online || a.create || a.epoch.Load() != epoch {
		return
	}
	if g != nil && !time.Now().Before(g.Expires) {
		g = nil
	}
	if a.lockedGrant != nil && g != nil && a.lockedGrant.info == *g {
		return
	}
	if a.lockedGrant == nil && g == nil {
		return
	}
	a.closeUnlockPanel()
	a.cancelUnlockAttempt()
	a.unlockError = ""
	a.lockedGrant = nil
	if g != nil {
		a.lockedGrant = &initialGrantReview{info: *g}
		a.showUnlockNotice(epoch, g.Expires, time.Now())
	}
}

func (a *app) refuseInitialGrant(g *initialGrantReview) {
	if a.lockedGrant != g || g == nil || g.submitting {
		return
	}
	a.cancelUnlockAttempt()
	g.submitting = true
	ctx, svc := a.operationContext(), a.unlockService
	go func() {
		err := svc.RefuseLockedGrant(ctx, g.info.ID)
		a.postUI(func() {
			if a.lockedGrant != g {
				return
			}
			g.submitting = false
			if err != nil {
				a.unlockError = err.Error()
			} else {
				a.setLockedGrant(a.epoch.Load(), nil)
			}
			a.wakePoll()
		})
	}()
}

// Resolve the saved profile from the freshly authenticated vault before it is
// handed to the service. Unlocking only binds a target for review.
func (g unlockedReview) resolve(owner *vault.Session) (*unlockedReview, error) {
	p, err := owner.Profile(g.expected.Operation.Host)
	if err != nil {
		return nil, err
	}
	g.serverName = p.Name
	g.expected.Operation.Endpoint = fmt.Sprintf("%s@%s", p.User, net.JoinHostPort(p.Host, fmt.Sprint(p.Port)))
	g.expected.Operation.HostFingerprint = p.Fingerprint
	g.expected.Operation.PathProtection = g.expected.Operation.Kind == "grant" && !p.Policy.Unrestricted
	return &g, nil
}

func (g *unlockedReview) matches(r approval.Request, now time.Time) bool {
	if g == nil || (!r.InitialGrant() && !r.LockedCommand()) || !now.Before(g.expected.Expires) || !now.Before(r.Expires) {
		return false
	}
	p := g.expected.Peer
	return p.Instance != "" && p.CodeID != "" && p == r.Peer && g.expected.Operation == r.Operation
}

// A locked request receives its broker ID and nonce only after authentication.
// Bind exactly once. A missing request on the first poll is normal while the
// waiting CLI reconnects. After binding, withdrawal permanently ends the review.
func (a *app) syncUnlockedReview(now time.Time) {
	g := a.reviewAfterUnlock
	if g == nil {
		return
	}
	for i, r := range a.requests {
		if r.Operation.UnlockIntent != a.unlockIntent {
			continue
		}
		if r.ID == "" || r.Nonce == "" || !g.matches(r, now) || g.requestKey != "" && !g.sameRequest(r) {
			a.reviewAfterUnlock = nil
			return
		}
		if g.requestKey == "" {
			g.requestKey, g.requestExpiry = approvalRequestKey(r), r.Expires
			a.selectedRequest = r.ID
			// Prioritize the request the owner opened, preserving queue order.
			copy(a.requests[1:i+1], a.requests[:i])
			a.requests[0] = r
		}
		return
	}
	if g.requestKey != "" || !now.Before(g.expected.Expires) {
		a.reviewAfterUnlock = nil
	}
}

func (g *unlockedReview) boundTo(r approval.Request, now time.Time) bool {
	return g.matches(r, now) && g.sameRequest(r)
}

func (g *unlockedReview) sameRequest(r approval.Request) bool {
	return g.requestKey == approvalRequestKey(r) && g.requestExpiry.Equal(r.Expires)
}

// Renewals retain the original operation (including its intent) but always
// require a fresh authorization. They cannot reuse the initial review.
func followsUnlock(r approval.Request) bool {
	return r.Operation.UnlockIntent != "" && (r.InitialGrant() || r.LockedCommand())
}

func missingUnlockTarget(r approval.Request) bool {
	return followsUnlock(r) && (r.Operation.Endpoint == "" || r.Operation.HostFingerprint == "")
}

func (a *app) resumedRequest(r approval.Request) bool {
	return followsUnlock(r) && a.unlockIntent == r.Operation.UnlockIntent
}

func (a *app) reviewExpiry(r approval.Request) time.Time {
	if g := a.reviewAfterUnlock; g != nil && g.requestKey == approvalRequestKey(r) && g.expected.Expires.Before(r.Expires) {
		return g.expected.Expires
	}
	return r.Expires
}
