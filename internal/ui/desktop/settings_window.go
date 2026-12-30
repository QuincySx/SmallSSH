package desktop

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"runtime"
	"sshclient/internal/platform/systemauth"
	"sshclient/internal/ui/desktop/components"
)

func (a *app) openSettingsWindow(section string) {
	if !a.online {
		return
	}
	if a.presence.backgrounded {
		// This entry is an explicit user action, unlike deferred creation.
		a.showFromPresence()
	}
	if !a.settingsOpen {
		a.clearInlineApproval()
	}
	if a.page == 3 || a.page == 4 {
		a.page = 1
	}
	a.selectSettingsSection(section)
	a.settingsOpen = true
	if a.settingsWin.handle != nil {
		a.showPresenceWindow(a.settingsWin.handle)
		a.invalidateWindows()
		return
	}
	seq, ok := a.settingsWin.begin()
	if !ok {
		return
	}
	factory := a.newSettingsWindow
	if factory == nil {
		if a.win == nil {
			a.settingsWin.pending = false // No native application: the generation still advanced.
			return
		}
		factory = func(o mygo.WindowOptions, closed func()) toolsWindow {
			w := mygo.NewWindow(o)
			w.OnReadyToShow(func() {
				if a.settingsWin.isCurrent(seq) && a.settingsOpen {
					a.settingsWindowReady = true
					a.invalidateWindows()
				}
			})
			w.OnFocus(func() { a.queueInlineApproval() })
			w.OnShow(func() { a.queueInlineApproval() })
			w.OnHide(func() {
				if a.settingsWin.isCurrent(seq) {
					a.clearInlineApproval()
					a.ownerPass = ""
					if a.authCancel != nil {
						a.authCancel()
					}
				}
			})
			w.OnClosed(closed)
			return w
		}
	}
	a.spawnWindow(&a.settingsWin, windowSpawn{sequence: seq,
		wanted: func() bool { return a.online && a.settingsOpen },
		build: func() toolsWindow {
			opts := mygo.WindowOptions{Title: tr(nil, "设置"), Width: 1080, Height: 760, MinWidth: 720, MinHeight: 520, Hidden: true, Content: ui.View(a.settingsWindowView)}
			applyHiddenWindowChrome(&opts, runtime.GOOS)
			return factory(opts, func() {
				if a.settingsWin.isCurrent(seq) {
					a.closeSettingsWindow()
				}
			})
		},
		attached: func(w toolsWindow) {
			if native, ok := w.(*mygo.Window); ok {
				a.settingsAuth = systemauth.New(native.NativeHandle())
			}
		},
		failed: func() bool {
			a.settingsOpen = false
			a.status = tr(nil, "无法打开设置窗口")
			return false
		}})
}

func (a *app) closeSettingsWindow() {
	a.cancelIdentitySettings()
	w := a.settingsWin.release()
	a.settingsOpen, a.settingsWindowReady = false, false
	a.ownerPass = ""
	if a.authCancel != nil {
		a.authCancel()
		a.authCancel = nil
	}
	a.clearInlineApproval()
	a.settingsAuth = nil
	if a.prompt.host == dialogHostSettings {
		a.dismissPrompt()
	}
	destroyWindow(w)
	a.invalidateWindows()
}

func (a *app) settingsWindowView(c *ui.Context) {
	if !a.online || !a.settingsOpen {
		return
	}
	restore := a.settingsWin.enterRender()
	defer func() { restore(); a.queueInlineApproval(); a.publishToolsState() }()
	c.SetZoom(a.viewZoom())
	components.ApplyTheme(c, false)
	a.settingsView(c)
	a.promptForHost(c, dialogHostSettings)
}

func (a *app) approvalCenterVisible() bool {
	return a.page == 3 || a.settingsOpen && a.settingsSection == settingsApprovals
}

func (a *app) approvalHostWindow() *mygo.Window {
	if a.settingsOpen && a.settingsSection == settingsApprovals {
		if w, ok := a.settingsWin.handle.(*mygo.Window); ok {
			return w
		}
		return nil
	}
	return a.win
}

// approvalAuth returns the authenticator parented to host. The settings window
// keeps its own, so closing it never leaves the main window's authenticator
// pointing at a destroyed native handle.
func (a *app) approvalAuth(host *mygo.Window) *systemauth.Service {
	if a.settingsAuth != nil && host != nil {
		if w, ok := a.settingsWin.handle.(*mygo.Window); ok && w == host {
			return a.settingsAuth
		}
	}
	if host != nil && (host == a.unlockPanel || host == a.approvalWin) {
		return systemauth.New(host.NativeHandle())
	}
	return a.auth
}

func (a *app) approvalHostReady() bool {
	if a.settingsOpen && a.settingsSection == settingsApprovals {
		return a.settingsWindowReady
	}
	return a.mainWindowReady
}
