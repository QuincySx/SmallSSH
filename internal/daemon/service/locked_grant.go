package service

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"sshclient/internal/core/approval"
	"sshclient/internal/daemon/broker"
	"sshclient/internal/platform/localipc"
	"sshclient/internal/shared/protocol"
)

type waitingGrant struct {
	info       protocol.LockedGrant
	generation uint64
	denied     bool
}

// Resolve the desktop from the daemon's own distribution, never a message or PATH.
func companionDesktopCodeID() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	dir := filepath.Dir(exe)
	name := "SmallSSH"
	if runtime.GOOS == "darwin" && filepath.Base(dir) == "Resources" {
		dir = filepath.Join(filepath.Dir(dir), "MacOS")
	}
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	code, _ := localipc.ExecutableCodeID(filepath.Join(dir, name))
	return code
}

func (h *Host) desktopPeer(p *localipc.ProcessIdentity) bool {
	return h.desktopCodeID != "" && p != nil && p.CodeID == h.desktopCodeID && p.Verify() == nil
}

func (h *Host) dropWaitingGrant(w *waitingGrant) {
	if w == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if i := slices.Index(h.waitingGrants, w); i >= 0 {
		h.waitingGrants = slices.Delete(h.waitingGrants, i, i+1)
	}
}

func (h *Host) firstWaitingGrant(minor int) *protocol.LockedGrant {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, w := range h.waitingGrants {
		if (w.info.Command == "" || minor >= protocol.ServiceLockedCommandMinor) && !w.denied && w.generation == h.generation && time.Now().Before(w.info.Expires) {
			info := w.info
			return &info
		}
	}
	return nil
}

func validGrantLabel(s string) bool {
	return s != "" && len(s) <= 256 && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

func validLockedRequest(g *protocol.LockedGrant, action string) bool {
	if g == nil || !validGrantLabel(g.Host) || !validGrantLabel(g.Client) {
		return false
	}
	if action == "waitLockedCommand" {
		return g.Scope == (approval.GrantScope{}) && g.Command != "" && len(g.Command) <= 32768 && utf8.ValidString(g.Command)
	}
	return action == "waitInitialGrant" && g.Command == "" && g.Scope.Validate() == nil && !g.Scope.SkipMediumReview
}

func (h *Host) handleLockedGrant(q protocol.ServiceMessage, peer *localipc.ProcessIdentity, slot **waitingGrant, generation uint64) protocol.ServiceMessage {
	refusal := protocol.ServiceMessage{Action: "error", ErrorCode: "grant_denied", Error: "服务器访问申请已拒绝或失效"}
	isDesktop := q.Action == "refuseInitialGrant" && h.desktopPeer(peer)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing || h.stopping {
		return refusal
	}
	if q.Action == "refuseInitialGrant" {
		if !isDesktop || generation != h.generation || h.core != nil {
			return refusal
		}
		for _, w := range h.waitingGrants {
			if w.info.ID == q.ID && w.generation == generation {
				w.denied = true
				return protocol.ServiceMessage{Action: q.Action}
			}
		}
		return refusal
	}
	w := *slot
	if w == nil {
		g := q.LockedGrant
		if !validLockedRequest(g, q.Action) || peer == nil || peer.Verify() != nil {
			return refusal
		}
		if h.core != nil {
			return protocol.ServiceMessage{Action: "grantReady"}
		}
		if generation != h.generation {
			return refusal
		}
		if h.desktopCodeID == "" {
			return protocol.ServiceMessage{Action: "unlockRequired"}
		}
		now := time.Now()
		h.waitingGrants = slices.DeleteFunc(h.waitingGrants, func(item *waitingGrant) bool {
			return item.denied || !now.Before(item.info.Expires) || item.generation != generation
		})
		if len(h.waitingGrants) >= 6 {
			return protocol.ServiceMessage{Action: "error", Error: "待审批的服务器申请已满"}
		}
		id, err := randomServiceToken()
		if err != nil {
			return refusal
		}
		w = &waitingGrant{generation: generation, info: protocol.LockedGrant{Host: g.Host, Client: g.Client, Scope: g.Scope, Command: g.Command, ID: id, Expires: time.Now().Add(5 * time.Minute), Peer: broker.RequestPeer(peer)}}
		h.waitingGrants = append(h.waitingGrants, w)
		*slot = w
	} else if q.LockedGrant != nil || (q.Action == "waitLockedCommand") != (w.info.Command != "") {
		return refusal
	}
	if w.denied || !time.Now().Before(w.info.Expires) {
		return refusal
	}
	if h.core != nil && h.generation == generation {
		return protocol.ServiceMessage{Action: "grantReady", ID: w.info.ID}
	}
	if h.generation != generation {
		return refusal
	}
	return protocol.ServiceMessage{Action: "grantWaiting"}
}
