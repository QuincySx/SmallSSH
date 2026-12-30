//go:build terminal_integration

package desktop

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"sshclient/internal/daemon/broker"
	"sshclient/internal/model/connectcfg"
	"sshclient/internal/testkit/testserver"
)

func TestTemporaryRouteTerminalReconnectDerivedTabsAndFiles(t *testing.T) {
	h := newConnectionFlowHarness(t)
	p := h.fixture.Profile()
	p.Network.Proxy = connectcfg.Proxy{Mode: "http", Address: "127.0.0.1:1"}
	if err := h.server.OwnerVault().SaveProfile(broker.VaultPath(h.dir), p); err != nil {
		t.Fatal(err)
	}
	a := h.a
	a.page, a.selected, a.connections = 1, p.ID, h.server.OwnerVault().Summaries()
	route := connectcfg.RouteSelection{Mode: "direct"}
	a.openShellForHostAfter(p.ID, true, nil, route)
	h.wait(func() bool { return readyTerminalCount(a) == 1 })
	source := a.sessions[0]
	if source.target.Route != route {
		t.Fatal("connected session lost route")
	}
	a.newTerminalTab(source)
	h.wait(func() bool { return readyTerminalCount(a) == 2 })
	if a.sessions[1].target.Route != route {
		t.Fatal("derived tab lost route")
	}
	source.term.Close()
	h.wait(func() bool { return source.closed })
	a.reconnectTerminal(source)
	h.wait(func() bool { return !a.hasSession(source) && readyTerminalCount(a) == 2 })
	source = a.sessions[0]
	if source.target.Route != route {
		t.Fatal("reconnect reset route")
	}
	a.activateTerminal(source, true)
	a.openShell() // Ordinary connect must use the broken saved default.
	h.wait(func() bool { return len(a.sessions) == 3 && a.sessions[2].connectionState == "error" })
	if a.sessions[2].target.Route.Temporary() {
		t.Fatal("ordinary connection inherited temporary route")
	}
	a.activateTerminal(source, true)
	a.newCanvasTerminal(source, source.group, "right")
	h.wait(func() bool { return readyTerminalCount(a) == 3 })
	derived := a.sessions[len(a.sessions)-1]
	if derived.target.Route != route {
		t.Fatal("canvas split lost route")
	}
	a.ensurePanes()
	a.syncFollowingFilePanes()
	pane := a.primaryFilePane
	a.loadDirectory(pane, "/", true)
	h.wait(func() bool {
		_, loaded := pane.browser().cache["/"]
		return loaded || pane.browser().loadError["/"] != ""
	})
	if pane.route != route || pane.browser().loadError["/"] != "" {
		t.Fatal("files did not follow route", pane.browser().loadError)
	}
	name := filepath.Join(t.TempDir(), "route-source.txt")
	if err := os.WriteFile(name, []byte("source route"), 0600); err != nil {
		t.Fatal(err)
	}
	a.readEditor(a.fileTarget(p.ID, pane.route, pane.browser()), testserver.RemotePath(name))
	// Read completion is tied to the editor, while another same-host tab is active.
	a.activateTerminal(a.sessions[2], true)
	h.wait(func() bool { return a.editorRead == nil || !a.editorRead.loading })
	if a.editorRead != nil || a.editRoute != route || editorBufferText(a.edit.Buffer) != "source route" {
		t.Fatal("editor read changed route", a.editorRead)
	}
}

func TestShellQueueIsolatesFailedRouteAndReusesTrust(t *testing.T) {
	var attempts atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer proxy.Close()
	h := newConnectionFlowHarness(t)
	p := h.fixture.Profile()
	p.Network.Proxy = connectcfg.Proxy{Mode: "http", Address: proxy.Listener.Addr().String()}
	if err := h.server.OwnerVault().SaveProfile(broker.VaultPath(h.dir), p); err != nil {
		t.Fatal(err)
	}
	a := h.a
	a.page, a.connections = 1, h.server.OwnerVault().Summaries()
	a.openShellForHostAfter(p.ID, true, nil)
	a.openShellForHostAfter(p.ID, true, nil, connectcfg.RouteSelection{Mode: "direct"})
	a.openShellForHostAfter(p.ID, true, nil)
	first, direct, duplicate := a.sessions[0], a.sessions[1], a.sessions[2]
	h.wait(func() bool { return a.connecting[p.ID] == nil || a.prompt.open })
	if a.prompt.open || attempts.Load() != 1 || !first.closed || first.connectionError == "" || duplicate.connectionError != first.connectionError ||
		direct.closed || direct.term == nil || direct.target.Route.Mode != "direct" || len(a.pendingShellOpens) != 0 {
		t.Fatal("route failed outside its queue, retried or requested extra trust", attempts.Load(), a.prompt.title, first.connectionError, duplicate.connectionError, direct.connectionError)
	}
}

func TestCloseDuringHandshakeAdvancesQueuedDirectSession(t *testing.T) {
	h := newConnectionFlowHarness(t)
	p := h.fixture.Profile()
	if err := h.server.OwnerVault().SaveProfile(broker.VaultPath(h.dir), p); err != nil {
		t.Fatal(err)
	}
	a := h.a
	a.page, a.connections = 1, h.server.OwnerVault().Summaries()
	a.openShellForHostAfter(p.ID, true, nil)
	direct := connectcfg.RouteSelection{Mode: "direct"}
	a.openShellForHostAfter(p.ID, true, nil, direct)
	next := a.sessions[1]
	a.closeSessionAt(0)
	h.wait(func() bool { return next.term != nil || next.closed || a.connecting[p.ID] == nil })
	if next.term == nil || next.closed || next.target.Route != direct || len(a.pendingShellOpens) != 0 || len(a.sessions) != 1 {
		t.Fatal("canceled handshake consumed the next route", next.connectionError, a.status)
	}
}
