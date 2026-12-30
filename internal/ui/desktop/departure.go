package desktop

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"sshclient/internal/ui/desktop/components"
)

type departureAction uint8

const (
	departureLock departureAction = iota
	departureQuit
)

// This dialog must not replace a pending save, confirmation or password prompt.
// Keep only the categories at risk, never draft contents, in its state.
type departurePrompt struct {
	action     departureAction
	host       dialogHost
	generation uint64
	items      []string
	confirmed  bool
}

func (a *app) unsavedWork() []string {
	var items []string
	if a.editPath != "" && (a.saveTarget != "" || a.editorSaveError != "" || a.edit != nil && a.edit.Buffer != nil && a.editorModified()) {
		items = append(items, tr(nil, "当前文件"))
	}
	if n := len(a.backgroundEditors); n > 0 {
		items = append(items, fmt.Sprintf(tr(nil, "后台文件 (%d)"), n))
	}
	n := len(a.backgroundNotes)
	if s := a.serverNotes; s != nil && (s.saving || s.draft != s.original) {
		n++
	}
	if n > 0 {
		items = append(items, fmt.Sprintf(tr(nil, "服务器备注 (%d)"), n))
	}
	if a.page == 0 && (a.connection.phase == "save" || a.connectionHasChanges()) {
		items = append(items, tr(nil, "连接资料"))
	}
	if r := a.prompt.route; r != nil && (r.saving || r.value != r.original || r.replacePassword || r.importText != "" || len(r.nodes) > 0) {
		items = append(items, tr(nil, "连接线路"))
	}
	if a.snippetSaving || a.snippetOpen && !reflect.DeepEqual(a.snippetForm, a.snippetOriginal) {
		items = append(items, tr(nil, "命令编辑"))
	}
	if r := a.snippetRun; r != nil && r.hasDraft() {
		items = append(items, tr(nil, "命令参数"))
	}
	return items
}

// Automatic locks must call lock directly. Only an owner-initiated departure
// can wait for a response, including when the main window is hidden in the tray.
func (a *app) guardDeparture(action departureAction) bool {
	if !a.online || a.presence.quitting {
		return false
	}
	if a.departure != nil {
		return true
	}
	items := a.unsavedWork()
	if len(items) == 0 {
		return false
	}
	if run := a.vnc.fullscreen; run != nil {
		a.leaveVNCFullscreen(run)
	}
	host := a.currentDialogHost()
	if e := a.presence.effects; e != nil && (a.presence.backgrounded || e.mainNeedsRestore != nil && e.mainNeedsRestore()) {
		a.showFromPresence()
		host = dialogHostMain
	}
	a.departure = &departurePrompt{action: action, host: host, generation: a.epoch.Load(), items: items}
	a.invalidateWindows()
	return true
}

func (a *app) confirmLock() {
	if !a.guardDeparture(departureLock) {
		a.lock()
	}
}

func (a *app) mainWindowClosing(e *mygo.CloseEvent) {
	if a.presence.quitting {
		return
	}
	if a.departure != nil {
		e.PreventDefault()
		return
	}
	if !a.presenceClose(e.PreventDefault) && a.guardDeparture(departureQuit) {
		e.PreventDefault()
	}
}

func (a *app) beforeQuit(e *mygo.QuitEvent) {
	// MyGo runs this before closing any windows. Re-enter exactly once after
	// the explicit discard. The OS ending a session cannot be vetoed.
	if e.SessionEnding {
		if a.server != nil {
			a.server.revoke()
		}
	} else {
		confirmed := false
		if d := a.departure; d != nil && d.confirmed && d.action == departureQuit {
			a.departure = nil
			confirmed = d.generation == a.epoch.Load() && slices.Equal(d.items, a.unsavedWork())
		}
		if !confirmed && a.guardDeparture(departureQuit) {
			e.PreventDefault()
			return
		}
	}
	a.departure = nil
	a.presence.quitting = true
}

func (a *app) quitCanceled() { a.presence.quitting = false }

func (a *app) departureDialog(c *ui.Context, host dialogHost) {
	d := a.departure
	if d == nil || d.confirmed {
		return
	}
	if d.host == dialogHostTools && (!a.toolsDetached || a.toolsHidden) ||
		d.host == dialogHostEditor && (a.editorWin.handle == nil || a.editorSaveHidden || a.editPath == "") ||
		d.host == dialogHostSettings && !a.settingsOpen {
		d.host = dialogHostMain
	}
	if d.host != host {
		return
	}
	title, accept := tr(c, "锁定前处理未保存修改"), tr(c, "放弃并锁定")
	message := tr(c, "继续锁定会放弃修改并断开会话。需要保存时请取消。")
	if d.action == departureQuit {
		title, accept = tr(c, "退出前处理未保存修改"), tr(c, "放弃并退出")
		message = tr(c, "继续退出会放弃修改并断开会话。需要保存时请取消。")
	}
	open, discard := true, false
	c.Key("manual-departure")
	components.Dialog(c, &open, components.DialogOptions{Title: title, Target: strings.Join(d.items, " · "), Description: message}, nil, func() {
		if components.Button(c, tr(c, "取消")).Height(components.FormHeight).Clicked() {
			open = false
		}
		discard = components.Button(c, accept, components.ButtonOptions{Variant: components.Destructive}).Height(components.FormHeight).Clicked()
	})
	if a.departure != d || !a.online || d.generation != a.epoch.Load() {
		return
	}
	if !open {
		a.departure = nil
		a.invalidateWindows()
	} else if discard {
		if d.action == departureQuit {
			d.confirmed = true
			a.presence.effects.quit()
			return
		}
		a.departure = nil
		if slices.Equal(d.items, a.unsavedWork()) {
			a.lock()
		} else {
			a.confirmLock()
		}
	}
}
