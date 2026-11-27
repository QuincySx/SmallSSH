package desktop

import (
	"context"
	"slices"
	"testing"
	"time"

	"sshclient/internal/core/vault"
	"sshclient/internal/shared/connectcfg"
)

// Deleting a connection must end everything still attached to it — forwarded
// ports, VNC viewers, queued terminal opens and per-host caches — while leaving
// the other hosts untouched.
func TestForgetConnectionStopsEverythingBoundToTheHost(t *testing.T) {
	gone := vault.Summary{ID: "gone", Name: "已删除", Host: "gone.example", Port: 22, User: "root"}
	kept := vault.Summary{ID: "kept", Name: "保留", Host: "kept.example", Port: 22, User: "root"}
	var cancelled []string
	record := func(name string) context.CancelFunc { return func() { cancelled = append(cancelled, name) } }

	a := &app{
		online: true,
		appConnections: appConnections{
			connections:    []vault.Summary{gone, kept},
			selected:       "gone",
			notesScannedAt: map[string]time.Time{vault.NoteTarget(gone): time.Now(), vault.NoteTarget(kept): time.Now()},
		},
		appTerminals: appTerminals{
			sessions:   []*session{{host: "gone", connectionCancel: record("session-gone")}, {host: "kept", connectionCancel: record("session-kept")}},
			active:     1,
			connecting: map[string]context.CancelFunc{"gone": record("connecting-gone"), "kept": record("connecting-kept")},
			pendingShellOpens: map[string][]terminalOpenRequest{
				"gone": {{}},
				"kept": {{}},
			},
		},
	}
	a.tunnels.active = []*tunnelRun{{host: "gone", cancel: record("tunnel-gone")}, {host: "kept", cancel: record("tunnel-kept")}}
	a.tunnels.latest = a.tunnels.active[0]
	a.tunnels.drafts = map[string]tunnelEndpoints{"gone": {}, "kept": {}}
	a.tunnels.host, a.tunnels.open = "gone", true
	a.vnc.host, a.vnc.address, a.vnc.open = "gone", "10.0.0.1", true
	a.vnc.runs = []*vncRun{{host: "gone", cancel: record("vnc-gone")}, {host: "kept", cancel: record("vnc-kept")}}

	a.forgetConnection(gone)

	got := map[string]bool{}
	for _, name := range cancelled {
		got[name] = true
	}
	for _, want := range []string{"session-gone", "connecting-gone", "tunnel-gone", "vnc-gone"} {
		if !got[want] {
			t.Fatalf("%s was not cancelled: %v", want, cancelled)
		}
	}
	for _, other := range []string{"session-kept", "connecting-kept", "tunnel-kept", "vnc-kept"} {
		if got[other] {
			t.Fatalf("%s belongs to another host but was cancelled", other)
		}
	}
	if len(a.connections) != 1 || a.connections[0].ID != "kept" {
		t.Fatalf("connections = %+v", a.connections)
	}
	if len(a.sessions) != 1 || a.sessions[0].host != "kept" || a.active != 0 || a.selected != "kept" {
		t.Fatalf("sessions = %d, active = %d, selected = %q", len(a.sessions), a.active, a.selected)
	}
	if _, ok := a.pendingShellOpens["gone"]; ok || len(a.pendingShellOpens["kept"]) != 1 {
		t.Fatalf("queued opens = %v", a.pendingShellOpens)
	}
	if len(a.tunnels.active) != 1 || a.tunnels.active[0].host != "kept" || a.tunnels.latest != nil {
		t.Fatalf("tunnels = %+v latest = %v", a.tunnels.active, a.tunnels.latest)
	}
	if _, ok := a.tunnels.drafts["gone"]; ok || len(a.tunnels.drafts) != 1 {
		t.Fatalf("tunnel drafts = %v", a.tunnels.drafts)
	}
	if a.tunnels.open || a.tunnels.host != "" {
		t.Fatalf("tunnel dialog still points at the deleted host: %+v", a.tunnels)
	}
	if a.vnc.open || a.vnc.host != "" || a.vnc.address != "" || len(a.vnc.runs) != 1 || a.vnc.runs[0].host != "kept" {
		t.Fatalf("vnc = %+v", a.vnc)
	}
	if _, ok := a.notesScannedAt[vault.NoteTarget(gone)]; ok || len(a.notesScannedAt) != 1 {
		t.Fatalf("notes cooldown cache = %v", a.notesScannedAt)
	}
}

// The file pane and split layout keep their own references to a host: directory
// states per route, the pane's endpoint and route, and the tab in its group.
func TestForgetConnectionClearsPaneRoutesAndTerminalGroups(t *testing.T) {
	gone := vault.Summary{ID: "gone", Host: "gone.example", Port: 22, User: "root"}
	route := connectcfg.RouteSelection{Mode: "saved", ID: "shared"}
	var cancelled []string
	load := func(name string) *directoryBrowser {
		return &directoryBrowser{loading: map[string]*directoryLoad{"/": {cancel: func() { cancelled = append(cancelled, name) }}}}
	}
	pane := &filePane{endpoint: "gone", route: route, states: map[string]*directoryBrowser{
		"gone":                      load("gone"),
		fileRouteKey("gone", route): load("gone-route"),
		"kept":                      load("kept"),
		fileRouteKey("kept", route): load("kept-route"),
	}}
	goneSession, keptSession := &session{host: "gone"}, &session{host: "kept"}
	a := &app{online: true}
	a.connections = []vault.Summary{gone, {ID: "kept"}}
	a.sessions = []*session{goneSession, keptSession}
	a.localFilePane = pane
	a.ensureTerminalGroups()

	a.forgetConnection(gone)

	if len(cancelled) != 2 || !slices.Contains(cancelled, "gone") || !slices.Contains(cancelled, "gone-route") {
		t.Fatalf("cancelled loads = %v", cancelled)
	}
	if _, ok := pane.states["gone"]; ok {
		t.Fatal("direct state kept")
	}
	if _, ok := pane.states[fileRouteKey("gone", route)]; ok {
		t.Fatal("one-off route state kept")
	}
	if len(pane.states) != 2 {
		t.Fatalf("states of other hosts lost: %v", pane.states)
	}
	if pane.endpoint != localEndpoint || pane.route.Temporary() {
		t.Fatalf("pane still points at the deleted host: %q %+v", pane.endpoint, pane.route)
	}
	if !goneSession.closed || keptSession.closed {
		t.Fatalf("closed: gone = %v, kept = %v", goneSession.closed, keptSession.closed)
	}
	for _, g := range a.terminalGroups() {
		if slices.Contains(g.sessions, goneSession) || g.active == goneSession {
			t.Fatal("a split group still holds the deleted host's terminal")
		}
	}
}
