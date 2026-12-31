package desktop

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"sshclient/internal/core/approval"
	"sshclient/internal/core/vault"
	"sshclient/internal/model/connectcfg"
	"sshclient/internal/model/snippet"
	"sshclient/internal/model/sshdata"
	"sshclient/internal/platform/systemauth"
	"sshclient/internal/shared/client"
	"sshclient/internal/shared/transfer"
	"sshclient/internal/ui/servernotes"
)

// appShell holds window shell: startup and presence, preferences, the idle lock and the settings window.
// It is embedded in app so its fields keep their names; resetOnLock clears what
// a lock must not leave behind.
type appShell struct {
	startup             startupState
	presence            presenceState
	departure           *departurePrompt
	keyPicker           func() ([]string, error)
	settingsSection     string
	settingsWin         managedWindow
	newSettingsWindow   toolsWindowFactory
	settingsOpen        bool
	settingsWindowReady bool
	dataBackup          dataBackupState
	behavior            behaviorPreferences
	templateVars        templateVariablesStore
	languageChoice      string
	menu                *mygo.Menu
	mainWindowReady     bool
	applicationActive   bool
	// zoom is the main window's content zoom; 0 means unset, which draws at 100%.
	zoom      float32
	idleWatch sync.Once
	// idleUnlockedAt is when this unlock began, used by the idle lock. It belongs
	// to the UI thread.
	idleUnlockedAt time.Time
}

// appConnections holds the saved-connection list, its sidebar and the connection editor.
// It is embedded in app so its fields keep their names; resetOnLock clears what
// a lock must not leave behind.
type appConnections struct {
	routes                 []vault.RouteSummary
	routeError             string
	connection             connectionEditor
	connections            []vault.Summary
	connectionOrderVersion atomic.Uint64
	pollWake               chan struct{}
	search                 string
	groups                 map[string]*bool
	connectionRailList     ui.ListState
	connectionRailCache    connectionRailModel
	sidebarWidth           float32
	sidebarHidden          bool
	details                *vault.Summary
	hosts                  []string
	selected               string
	form                   vault.Profile
	formNote               vault.ServerNote
	formNoteOriginal       vault.ServerNote
	keyFile                string
	port                   string
	deletingConnection     bool
	backgroundNotes        map[string]*serverNotesState
	serverNotes            *serverNotesState
	notesDNS               servernotes.Lookup
	notesScannedAt         map[string]time.Time
	ftpPlainConfirmed      map[string]bool
}

// appDiagnostics holds remote tools that follow a connection: tunnels, VNC, server status and diagnostics tables.
// It is embedded in app so its fields keep their names; resetOnLock clears what
// a lock must not leave behind.
type appDiagnostics struct {
	tunnels            tunnelManager
	vnc                vncManager
	newVNCWindow       toolsWindowFactory
	rdpRuns            []*rdpRun
	rdpSequence        int
	rdpPinnedCerts     map[string]string
	diagnosticTab      int
	statusMetric       string
	statusRange        string
	statusNetwork      string
	processSort        ui.SortOrder
	serviceSort        ui.SortOrder
	processSearch      string
	managementFallback *serverManagementUI
	serviceSearch      string
	serviceTable       ui.ListState
	processTable       ui.ListState
	serverStatuses     map[string]*serverStatusState
}

// appLayout holds workspace geometry: tool dock, detached windows, workspace tabs and split shares.
// It is embedded in app so its fields keep their names; resetOnLock clears what
// a lock must not leave behind.
type appLayout struct {
	toolsHidden              bool
	toolsRight               bool
	workspaceCanvas          bool
	revealedWorkspaceTab     workspaceTabID
	workspaceHeaderTabsWidth float32
	toolsEdge                string
	toolsLayoutOpen          bool
	filesTabOpen             bool
	filesTabSelected         bool
	workspaceTools           map[int]*workspaceToolTab
	renderingWorkspaceTool   *workspaceToolTab
	workspaceToolBounds      ui.Rect
	workspaceRevision        uint64
	toolsDetached            bool
	toolsWin                 managedWindow
	newToolsWindow           toolsWindowFactory
	toolsPublished           toolsSharedState
	snippetDetached          bool
	transfersDetached        bool
	terminalShare            float32
	terminalWidthShare       float32
	layoutRendered           workspaceLayout
	dock                     int
	contentFocus             bool
}

// appFiles holds the file panes and the local/remote browsing position.
// It is embedded in app so its fields keep their names; resetOnLock clears what
// a lock must not leave behind.
type appFiles struct {
	mutating         map[fileLocation]*fileMutation
	removing         map[fileLocation]*removalBatch
	directorySlots   chan struct{}
	localFilePane    *filePane
	primaryFilePane  *filePane
	fileLayout       *fileLayoutNode
	activeFilePane   *filePane
	filePaneSequence uint64
	fileExpanded     bool
	fileTable        ui.ListState
	fileSelected     int
	listedPath       string
	remotePath       string
	localFile        string
	files            []sshdata.File
}

// appEditor holds the file editor tab and its window.
// It is embedded in app so its fields keep their names; resetOnLock clears what
// a lock must not leave behind.
type appEditor struct {
	editorDocument
	backgroundEditors map[*editor.State]*editorDocument
	editShown         bool
	editorWin         managedWindow
	newEditorWindow   editorWindowFactory
	editorSequence    uint64
	editorRead        *fileReadState
}

type editorDocument struct {
	editLocal          bool
	edit               *editor.State
	editImage          *editorImagePreview
	editReadOnly       bool
	saveTarget         string
	editorSaveError    string
	editorSaveMessage  string
	editorSaveHidden   bool
	editorSaveDiverged bool
	editPath           string
	editHash           string
	editHost           string
	editRoute          connectcfg.RouteSelection
	editTarget         fileTarget
}

// appSnippets holds saved commands and their dialogs.
// It is embedded in app so its fields keep their names; resetOnLock clears what
// a lock must not leave behind.
type appSnippets struct {
	snippetSaving        bool
	snippetGrid          ui.GridState
	snippetSelected      int
	snippets             []snippet.Command
	snippetLoad          uint64
	snippetSearch        string
	snippetGroup         string
	snippetForm          snippet.Command
	snippetOriginal      snippet.Command
	snippetVariant       int // 0 selects the default body; variants start at 1.
	snippetRun           *snippetRunState
	snippetDraft         uint64
	snippetError         string
	snippetOpen          bool
	snippetHistoryWrites chan func()
}

// appTransfers holds transfer jobs, Docker jobs and the activity panel.
// It is embedded in app so its fields keep their names; resetOnLock clears what
// a lock must not leave behind.
type appTransfers struct {
	uploadPickerOpen     bool
	preparingTransfers   int
	transfers            *transfer.Manager
	jobs                 []transfer.Job
	dockerJobs           []*dockerJob
	activityTab          int
	activityHistory      [2]int
	transferHistoryBusy  bool
	transferHistoryError string
	transferCancelling   map[string]bool
	transferQueue        []string
	transferRunning      map[string]bool
	uploadConflicts      []uploadConflict
	transferJobsVersion  atomic.Uint64
	transferJobsApplied  uint64
	transferJobChanges   map[string]uint64
	transfersOpen        bool
	transferTable        ui.ListState
	activityTable        ui.ListState
}

// appAuth holds approvals and owner authentication: requests, review state, system verification and quick unlock.
// It is embedded in app so its fields keep their names; resetOnLock clears what
// a lock must not leave behind.
type appAuth struct {
	grantBusy             bool
	quickUnlockBusy       bool
	pairingCLI            bool
	authCancel            context.CancelFunc
	authSequence          uint64
	approvalTab           int
	approvalHistory       approvalHistoryState
	auth                  *systemauth.Service
	settingsAuth          *systemauth.Service
	authStatus            systemauth.Status
	quickUnlock           quickUnlockStore
	legacyAuthChecked     bool
	identities            identitySettingsState
	requests              []approval.Request
	selectedRequest       string
	approvalReviewKey     string
	approvalPasswordMode  bool
	inlineApproval        *approvalPromptState
	popupApproval         *approvalPromptState
	approvalTerms         map[string]approvalTerms
	approvalAutoAttempted map[string]bool
	approvalWin           *mygo.Window
	approvalID            string
	approvalNonce         string
	notified              map[string]bool
}

// appUnlock holds the lock screen: password fields, the unlock attempt and its service.
// It is embedded in app so its fields keep their names; resetOnLock clears what
// a lock must not leave behind.
type appUnlock struct {
	unlockPanel       *mygo.Window
	lockedGrant       *initialGrantReview
	reviewAfterUnlock *unlockedReview
	unlockIntent      string // Retained to reject replays after the binding is consumed.
	unlockService     client.ServiceClient
	lastUnlockNotice  time.Time
	pass              string
	confirm           string
	unlockError       string
	unlockState       *unlockState
	unlockCleanup     <-chan struct{}
	lockReceipt       *serviceLockReceipt // Survives repeated lock events until the next session.
	ownerPass         string
}

// appTerminals holds terminal sessions, their split layout and pending opens.
// It is embedded in app so its fields keep their names; resetOnLock clears what
// a lock must not leave behind.
type appTerminals struct {
	sessions                []*session
	terminalLayout          *terminalLayoutNode
	singleTerminalGroup     *terminalGroup
	activeTerminalGroup     *terminalGroup
	editorTerminalGroup     *terminalGroup
	terminalGroupSequence   uint64
	renderingTerminalGroups bool
	pendingTerminalMutation func()
	renderingTerminalGroup  *terminalGroup
	lastActiveTerminal      *session
	applyingTerminalFocus   bool
	connecting              map[string]context.CancelFunc
	pendingShellOpens       map[string][]terminalOpenRequest
	broadcastSessions       map[*session]bool
	active                  int
}
