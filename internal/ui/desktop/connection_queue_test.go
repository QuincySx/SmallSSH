package desktop

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/daemon/broker"
	"sshclient/internal/model/connectcfg"
)

func TestFirstTrustAdvancesOnlyTheRemainingTerminal(t *testing.T) {
	for _, phase := range []string{"probe", "prompt", "reject", "lock", "other prompt"} {
		t.Run(phase, func(t *testing.T) {
			h := newConnectionFlowHarness(t)
			p := h.fixture.Profile()
			p.Fingerprint = ""
			if err := h.server.OwnerVault().SaveProfile(broker.VaultPath(h.dir), p); err != nil {
				t.Fatal(err)
			}
			a := h.a
			a.page, a.connections = 1, h.server.OwnerVault().Summaries()
			a.openShellForHostAfter(p.ID, true, nil)
			direct := connectcfg.RouteSelection{Mode: "direct"}
			a.openShellForHostAfter(p.ID, true, nil, direct)
			next := a.sessions[1]
			if next.connectionState != "queued" {
				t.Fatal("expected second route to wait")
			}
			if phase != "probe" {
				h.wait(func() bool { return a.prompt.open })
			}
			stale := a.prompt.confirm
			switch phase {
			case "lock":
				a.lock()
				if a.prompt.open || len(a.connecting) != 0 || len(a.pendingShellOpens) != 0 || len(a.sessions) != 0 {
					t.Fatal("forced lock retained the queue")
				}
				stale("")
				return
			case "reject":
				a.dismissPrompt()
			case "other prompt":
				a.closeSessionAt(0)
				a.closeSessionAt(0)
				a.ask("unrelated", "", "", "", "", "ok", nil)
				h.wait(func() bool { return a.connecting[p.ID] == nil })
				if a.prompt.title != "unrelated" {
					t.Fatal("stale cleanup dismissed a new prompt")
				}
				return
			default:
				a.closeSessionAt(0)
			}
			h.wait(func() bool { return a.connecting[p.ID] == nil || next.connectionState != "queued" })
			if a.connecting[p.ID] == nil || next.closed || next.target.Route != direct || len(a.pendingShellOpens) != 0 {
				t.Fatal("second tab lost its independent connection attempt", next.connectionState, next.connectionError)
			}
			if stale != nil {
				stale("")
			}
			h.wait(func() bool { return a.prompt.open || next.closed })
			if !a.prompt.open || next.closed || h.fixture.Auths.Load() != 0 {
				t.Fatal("second route did not get its own identity review")
			}
			view := ui.NewTester(func(c *ui.Context) { a.promptForHost(c, dialogHostMain) }, 650, 420)
			if err := view.Click("取消"); err != nil {
				t.Fatal(err)
			}
			h.wait(func() bool { return a.connecting[p.ID] == nil })
			if !next.closed || next.connectionState != "error" || h.fixture.Auths.Load() != 0 {
				t.Fatal("canceled route was not retired")
			}
		})
	}
}

func TestShellQueueSkipsRemovedTabsAndReportsOwnerLoss(t *testing.T) {
	a := &app{online: true, ctx: context.Background()}
	first, second := &session{host: "fixture"}, &session{host: "fixture", connectionState: "queued"}
	a.sessions = []*session{second}
	a.pendingShellOpens = map[string][]terminalOpenRequest{"fixture": {{pending: first}, {pending: second}}}
	a.openNextShell("fixture")
	if len(a.pendingShellOpens) != 0 || !second.closed || second.connectionState != "error" || second.connectionError == "" {
		t.Fatal("missing owner left a queued spinner")
	}
}
