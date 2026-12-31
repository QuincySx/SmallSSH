package desktop

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"sshclient/internal/core/vault"
	"sshclient/internal/model/snippet"
)

// Locking revokes every credential and authority the window holds. Each state
// group clears its own fields here, so a field added to a group cannot be
// forgotten by a distant list in lock(). The resets only assign: anything that
// has to cancel work or close a window stays in lock(), where its order against
// the other teardown steps is visible.

func (s *appShell) resetOnLock() {
	s.departure = nil
	s.idleUnlockedAt = time.Time{}
	s.dataBackup.clearSensitive()
	s.dataBackup = dataBackupState{}
	s.templateVars = templateVariablesStore{}
}

func (s *appConnections) resetOnLock() {
	s.deletingConnection = false
	for _, note := range s.backgroundNotes {
		note.discardDraft()
	}
	s.backgroundNotes = nil
	s.connections = nil
	s.routes = nil
	s.routeError = ""
	s.connectionRailCache = connectionRailModel{}
	s.connectionRailList = ui.ListState{}
	s.details = nil
	s.hosts = nil
	s.form, s.port = vault.Profile{}, ""
	s.formNote, s.formNoteOriginal = vault.ServerNote{}, vault.ServerNote{}
}

func (s *appDiagnostics) resetOnLock() {
	s.diagnosticTab = 0
	s.statusMetric, s.statusNetwork, s.processSearch = "", "", ""
	s.serviceSearch = ""
	s.rdpPinnedCerts = nil
}

func (s *appLayout) resetOnLock() {
	s.filesTabOpen, s.filesTabSelected = false, false
	s.workspaceTools, s.renderingWorkspaceTool = nil, nil
	s.layoutRendered, s.toolsPublished = workspaceLayout{}, toolsSharedState{}
	s.revealedWorkspaceTab = workspaceTabID{}
	s.workspaceHeaderTabsWidth = 0
	s.toolsDetached = false
	s.contentFocus = false
	s.toolsLayoutOpen = false
	s.toolsHidden = false
}

func (s *appFiles) resetOnLock() {
	for _, batch := range s.removing {
		batch.cancel()
	}
	s.removing = nil
	for _, change := range s.mutating {
		change.cancel()
	}
	s.mutating = nil
	s.files = nil
	s.fileLayout = nil
	s.activeFilePane = nil
	s.filePaneSequence = 0
	s.localFilePane = nil
	s.primaryFilePane = nil
}

func newAppEditor() appEditor {
	var s appEditor
	s.resetDocument()
	return s
}

func (s *appEditor) resetDocument() {
	s.editorDocument = editorDocument{edit: &editor.State{Buffer: editor.NewBuffer("")}}
	s.editShown = false
}

func (s *appSnippets) resetOnLock() {
	s.snippetSaving = false
	s.snippets = nil
	s.snippetLoad++
	s.snippetSelected = -1
	s.snippetGrid = ui.GridState{}
	s.snippetForm, s.snippetOriginal = snippet.Command{}, snippet.Command{}
	s.snippetRun = nil
	s.snippetVariant = 0
	s.snippetDraft++
	s.snippetError = ""
	s.snippetGroup, s.snippetSearch = "", ""
	s.snippetOpen = false
}

func (s *appTransfers) resetOnLock() {
	s.uploadPickerOpen, s.preparingTransfers = false, 0
	s.transfersOpen = false
	s.activityHistory = [2]int{}
	s.transferHistoryBusy, s.transferHistoryError = false, ""
	s.transferCancelling = nil
	s.jobs, s.transferQueue, s.transferRunning, s.transferJobChanges = nil, nil, nil, nil
	s.transferTable, s.activityTable = ui.ListState{}, ui.ListState{}
	s.uploadConflicts = nil
	s.transferJobsApplied = s.transferJobsVersion.Add(1)
}

func (s *appAuth) resetOnLock() {
	s.approvalTerms, s.approvalAutoAttempted = nil, nil
	s.grantBusy, s.quickUnlockBusy, s.pairingCLI = false, false, false
	s.requests = nil
	s.notified = make(map[string]bool)
}

func (s *appUnlock) resetOnLock() {
	s.pass = ""
	s.ownerPass = ""
	s.confirm = ""
	s.unlockError = ""
}

// cancelConnecting cancels every connection attempt in flight and forgets the
// terminal opens queued behind them.
func (s *appTerminals) cancelConnecting() {
	for _, cancel := range s.connecting {
		cancel()
	}
	s.connecting = nil
	s.pendingShellOpens = nil
}

// resetOnLock runs after the sessions' terminals are closed.
func (s *appTerminals) resetOnLock() {
	s.sessions = nil
	s.terminalLayout, s.lastActiveTerminal = nil, nil
	s.singleTerminalGroup, s.activeTerminalGroup, s.editorTerminalGroup = nil, nil, nil
	s.renderingTerminalGroup = nil
	s.pendingTerminalMutation = nil
	s.terminalGroupSequence = 0
	s.broadcastSessions = nil
}

// resetGroupsOnLock clears the state groups that only need assignment.
func (a *app) resetGroupsOnLock() {
	a.appShell.resetOnLock()
	a.appConnections.resetOnLock()
	a.appDiagnostics.resetOnLock()
	a.appLayout.resetOnLock()
	a.appFiles.resetOnLock()
	a.resetDocument()
	a.backgroundEditors = nil
	a.appSnippets.resetOnLock()
	a.appTransfers.resetOnLock()
	a.appAuth.resetOnLock()
	a.appUnlock.resetOnLock()
}
