package desktop

import "errors"

const toolVNCBase = 1000

func (a *app) attachVNCTab(run *vncRun) error {
	if run == nil || run.native == nil {
		return errors.New(tr(nil, "无法创建 VNC 标签页"))
	}
	a.ensureTerminalGroups()
	if a.workspaceTools == nil {
		a.workspaceTools = make(map[int]*workspaceToolTab)
	}
	a.vnc.sequence++
	tab := &workspaceToolTab{kind: toolVNCBase + a.vnc.sequence, group: a.activeTerminalGroup, vnc: run}
	run.tab = tab
	a.workspaceTools[tab.kind] = tab
	tab.group.tools = append(tab.group.tools, tab)
	a.placeCanvasTab(workspaceTab{tool: tab}, tab.group)
	a.activateWorkspaceTab(tab.group, workspaceTab{tool: tab})
	a.page = 1
	a.workspaceRevision++
	a.invalidateWindows()
	return nil
}

func (a *app) toggleVNCFullscreen(run *vncRun) {
	if a.vnc.fullscreen == run {
		a.leaveVNCFullscreen(run)
		return
	}
	if run == nil || run.native == nil {
		return
	}
	if a.vnc.fullscreen != nil {
		a.leaveVNCFullscreen(a.vnc.fullscreen)
	}
	a.vnc.fullscreen = run
	if a.win != nil {
		run.fullscreenOff = a.win.OnLeaveFullScreen(func() {
			if a.vnc.fullscreen == run {
				a.leaveVNCFullscreen(run)
			}
		})
		run.wasFullscreen = a.win.IsFullScreen()
		if !run.wasFullscreen {
			a.win.SetFullScreen(true)
		}
	}
	a.invalidateWindows()
}

func (a *app) leaveVNCFullscreen(run *vncRun) {
	if a.vnc.fullscreen != run {
		return
	}
	a.vnc.fullscreen = nil
	if run.fullscreenOff != nil {
		run.fullscreenOff()
		run.fullscreenOff = nil
	}
	if a.win != nil && !run.wasFullscreen {
		a.win.SetFullScreen(false)
	}
	a.invalidateWindows()
}
