package desktop

import (
	"slices"
	"strings"

	"sshclient/internal/core/vault"
	"sshclient/internal/model/connectcfg"
)

// forgetConnection drops everything the app still holds for a connection the
// owner just deleted: open terminals and their queued opens, the connection
// attempt, forwarded ports, VNC viewers, the editor tab, notes and the
// per-host caches. The vault entry is already gone; anything left behind would
// keep a transport or a window alive for a host that no longer exists.
func (a *app) forgetConnection(d vault.Summary) {
	if cancel := a.connecting[d.ID]; cancel != nil {
		cancel()
	}
	delete(a.pendingShellOpens, d.ID)
	a.connections = filterConnections(a.connections, d.ID)
	if docker := a.prompt.docker; docker != nil && docker.session != nil && docker.session.host == d.ID {
		a.closeDockerDialog(docker)
	}
	a.closeHostSessions(d.ID)
	a.closeHostTunnels(d.ID)
	a.closeHostVNC(d.ID)
	for loc, m := range a.mutating {
		if loc.endpoint == d.ID {
			a.finishFileMutation(m)
		}
	}
	for dir, batch := range a.removing {
		if dir.endpoint == d.ID {
			batch.cancel()
			delete(a.removing, dir)
		}
	}
	for doc, saved := range a.backgroundEditors {
		if saved.editHost == d.ID {
			delete(a.backgroundEditors, doc)
		}
	}
	if a.editHost == d.ID {
		a.closeEditorWindow()
		a.clearEditorDocument()
	}
	if a.selected == d.ID {
		a.selected = ""
		if len(a.sessions) > 0 {
			a.selected = a.sessions[a.active].host
		}
	}
	if a.details != nil && a.details.ID == d.ID {
		a.cancelConnectionEditor()
		a.details = nil
	}
	if a.serverNotes != nil && a.serverNotes.target.ID == d.ID {
		a.closeServerNotes()
	}
	if s := a.backgroundNotes[d.ID]; s != nil {
		s.cancel()
		delete(a.backgroundNotes, d.ID)
	}
	delete(a.notesScannedAt, vault.NoteTarget(d))
	for _, pane := range a.allFilePanes() {
		forgetPaneHost(pane, d.ID)
	}
	a.syncFollowingFilePanes()
}

// forgetPaneHost drops the directory state a pane keeps for host, including
// the states of one-off routes, and leaves loads for other hosts running.
func forgetPaneHost(pane *filePane, host string) {
	if pane == nil {
		return
	}
	for key, state := range pane.states {
		if key != host && !strings.HasPrefix(key, host+"\x00") {
			continue
		}
		for _, request := range state.loading {
			request.cancel()
		}
		delete(pane.states, key)
	}
	if pane.endpoint == host {
		pane.endpoint, pane.route = localEndpoint, connectcfg.RouteSelection{}
	}
}

// closeHostSessions closes the terminals of one host through the same path as
// closing a tab, so split groups, container dialogs and the selection follow.
func (a *app) closeHostSessions(host string) {
	for i := len(a.sessions) - 1; i >= 0; i-- {
		if a.sessions[i].host == host {
			a.closeSessionAt(i)
		}
	}
}

// closeHostTunnels stops the forwards that belong to host and forgets its
// endpoint drafts. A forward outlives its dialog, so deleting the host must
// cancel it or the local port keeps relaying to a server the owner removed.
func (a *app) closeHostTunnels(host string) {
	for _, run := range a.tunnels.active {
		if run.host == host && run.cancel != nil {
			run.cancel()
		}
	}
	a.tunnels.active = slices.DeleteFunc(a.tunnels.active, func(run *tunnelRun) bool { return run.host == host })
	if a.tunnels.latest != nil && a.tunnels.latest.host == host {
		a.tunnels.latest = nil
	}
	delete(a.tunnels.drafts, host)
	if a.tunnels.host == host {
		a.tunnels.host = ""
		a.tunnels.open = false
	}
}

// closeHostVNC stops the viewers of host and closes the VNC dialog when it was
// set up for that host.
func (a *app) closeHostVNC(host string) {
	if a.vnc.host == host {
		a.closeVNCDialog()
		a.vnc.host, a.vnc.address = "", ""
	}
	for _, run := range slices.Clone(a.vnc.runs) {
		if run.host == host {
			a.stopVNC(run)
		}
	}
}
