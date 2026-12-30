package desktop

import "github.com/egoist/mygo/ui/editor"

type windowMenuOrigin struct {
	host       dialogHost
	sequence   uint64
	generation uint64
	terminal   *session
	document   *editor.State
	files      bool
	tool       *workspaceToolTab
}

func (a *app) captureWindowMenuOrigin() windowMenuOrigin {
	origin := windowMenuOrigin{host: a.currentDialogHost(), generation: a.epoch.Load(), terminal: a.currentTerminal(), files: a.filesTabSelected}
	if a.activeTerminalGroup != nil {
		origin.tool = a.activeTerminalGroup.selectedTool
	}
	if a.editShown {
		origin.document = a.edit
	}
	switch origin.host {
	case dialogHostTools:
		origin.sequence = a.toolsWin.sequence
	case dialogHostSettings:
		origin.sequence = a.settingsWin.sequence
	case dialogHostEditor:
		origin.sequence = a.editorWin.sequence
		origin.document = a.edit
	}
	return origin
}
func (a *app) runHostedWindowMenuAction(action menuAction, origin windowMenuOrigin) {
	if origin.generation != a.epoch.Load() || a.departure != nil {
		return
	}
	close := action.shortcut == "Cmd+W" || action.shortcut == "Ctrl+Shift+W"
	if !close {
		a.runWindowMenuAction(action, false, origin.sequence)
		return
	}
	switch origin.host {
	case dialogHostEditor:
		if origin.sequence == a.editorWin.sequence && origin.document == a.edit && a.editPath != "" {
			restore := a.editorWin.enterRender()
			a.closeEditor()
			restore()
		}
	case dialogHostSettings:
		if origin.sequence == a.settingsWin.sequence {
			a.closeSettingsWindow()
		}
	case dialogHostTools:
		a.runWindowMenuAction(action, true, origin.sequence)
	default:
		if a.serverNotes != nil && !a.serverNotes.detached {
			a.requestCloseNotes(a.serverNotes)
			return
		}
		if a.page == 0 {
			a.runMenu(action.run)
			return
		}
		if origin.document != nil {
			if a.edit == origin.document {
				a.closeEditor()
			}
		} else if origin.tool != nil {
			if a.workspaceTools[origin.tool.kind] == origin.tool {
				a.closeWorkspaceTab(workspaceTab{tool: origin.tool})
			}
		} else if origin.files {
			if a.filesTabOpen {
				a.closeFileTab()
			}
		} else if origin.terminal != nil {
			a.closeSessionAt(a.sessionIndex(origin.terminal))
		}
	}
}
