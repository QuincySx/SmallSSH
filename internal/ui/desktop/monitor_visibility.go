package desktop

import "sync"

// Server status is sampled over SSH, so it follows the screen: the broker probes
// a server only while some subscriber still shows the samples. One collector per
// connection is shared by every terminal on that connection, so pausing here also
// stops the duplicate work several terminals would otherwise cause.

// monitorWanted reports whether this session's status is on screen right now.
func (a *app) monitorWanted(sess *session) bool {
	if sess == nil || !a.online || a.page != 1 {
		return false
	}
	if run := a.snippetRun; run != nil && run.target == sess && !run.manualSystem && len(run.command.Variants) > 0 && sess.target.Kind != "docker-terminal" && (sess.stats == nil || sess.stats.Inventory == nil) {
		return true
	}
	mainVisible := a.win == nil || !a.win.IsDestroyed() && a.win.IsVisible()
	if tool := a.workspaceTools[toolDiagnostics]; tool != nil {
		return mainVisible && !a.fileExpanded && tool.group.selectedTool == tool && a.workspaceToolSource(tool) == sess
	}
	if a.toolsHidden || a.dock != toolDiagnostics {
		return false
	}
	// A detached tools window shows the same session, so it counts as visible
	// even while the main window is hidden.
	if a.toolsDetached && a.toolsWin.handle != nil {
		return sess == a.serverStateSession()
	}
	if !mainVisible {
		return false
	}
	return sess == a.serverStateSession()
}

// syncMonitorVisibility tells the broker which sessions are still shown. It is
// cheap: a message goes out only when a session changes state.
func (a *app) syncMonitorVisibility() {
	for _, group := range a.terminalGroups() {
		for _, sess := range group.sessions {
			a.setMonitorActive(sess, a.monitorWanted(sess))
		}
	}
}

// setMonitorActive runs at the end of every frame, so it only hands the state
// to the session's sender; the socket write may block on the stream's lock.
func (a *app) setMonitorActive(sess *session, active bool) {
	if sess == nil || sess.stream == nil || sess.monitor == nil || sess.monitorActive == active {
		return
	}
	sess.monitorActive = active
	sess.monitor.post(active)
}

// monitorSender delivers a session's latest visibility off the UI thread. Only
// the newest value matters: a pending one is replaced, never queued behind.
type monitorSender struct {
	latest chan bool
	done   chan struct{}
	once   sync.Once
}

func newMonitorSender(send func(bool) error) *monitorSender {
	m := &monitorSender{latest: make(chan bool, 1), done: make(chan struct{})}
	go func() {
		for {
			select {
			case <-m.done:
				return
			case active := <-m.latest:
				select {
				case <-m.done:
					return
				default:
				}
				_ = send(active)
			}
		}
	}()
	return m
}

// post never blocks. It has a single caller, the UI thread, so replacing the
// buffered value always leaves room for the new one.
func (m *monitorSender) post(active bool) {
	for {
		select {
		case m.latest <- active:
			return
		default:
		}
		select {
		case <-m.latest:
		default:
		}
	}
}

func (m *monitorSender) close() {
	if m != nil {
		m.once.Do(func() { close(m.done) })
	}
}
