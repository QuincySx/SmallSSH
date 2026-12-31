// Package desktop uses MyGo's native UI and Ghostty terminal. It never dials SSH
// directly: human and AI operations share the same broker and grants.
package desktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sshclient/internal/ui/desktop/components"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/approval"
	"sshclient/internal/core/vault"
	"sshclient/internal/model/connectcfg"
	"sshclient/internal/model/monitor"
	"sshclient/internal/platform/localipc"
	"sshclient/internal/platform/systemauth"
	"sshclient/internal/shared/client"
	"sshclient/internal/shared/protocol"
	"sshclient/internal/shared/transfer"
	"sshclient/internal/ui/desktopcontrol"
)

type session struct {
	connectionState    string
	connectionError    string
	connectionCancel   context.CancelFunc
	connectionMismatch bool
	group              *terminalGroup
	host               string
	name               string
	containerName      string
	term               *terminal.Terminal
	stream             *client.Stream
	requestID          string
	stats              *monitor.Stats
	history            statusHistory
	statusSource       *serverStatusState
	monitorStatus      string
	// monitorActive mirrors what the broker was last told: whether this
	// session's server status is on screen.
	monitorActive        bool
	monitor              *monitorSender
	closed               bool
	management           *serverManagementUI
	target               approval.Operation
	searchOpen           bool
	searchQuery          string
	searchLastSent       string
	searchFocus          bool
	searchStatus         terminal.SearchStatus
	autoReconnectCancel  context.CancelFunc
	autoReconnectNext    time.Time
	autoReconnectAttempt int
	autoReconnectBusy    bool
	autoReconnectStopped bool
	autoReconnectError   string
}
type terminalOpenRequest struct {
	group   *terminalGroup
	opened  func(*session)
	pending *session
}

type app struct {
	dispatch      func(func())
	prompt        promptState
	win           *mygo.Window
	dir           string
	client        client.Client
	server        *desktopSession
	ctx           context.Context
	cancel        context.CancelFunc
	sessionCtx    context.Context
	sessionCancel context.CancelFunc
	online        bool
	busy          bool
	create        bool
	epoch         atomic.Uint64
	queryOwner    atomic.Pointer[desktopSession]
	status        string
	page          int

	appShell
	appConnections
	appDiagnostics
	appLayout
	appFiles
	appEditor
	appSnippets
	appTransfers
	appAuth
	appUnlock
	appTerminals
}

func Run(dir string) error {
	return RunWithOptions(dir, Options{})
}

func RunWithOptions(dir string, opts Options) error {
	a := &app{dir: dir, client: client.Client{Dir: dir}, appConnections: appConnections{port: "22", form: vault.Profile{Port: 22, Auth: "password"}}, appFiles: appFiles{remotePath: "/"}, appEditor: newAppEditor()}
	defer a.destroyPresence()
	a.pollWake = make(chan struct{}, 1)
	a.startup = newStartup(opts.Background)
	mygo.App.SetActivationPolicy(a.startup.policy())
	a.notified = make(map[string]bool)
	a.groups = make(map[string]*bool)
	a.sidebarWidth = 190
	a.terminalShare = 72
	a.terminalWidthShare = 65
	a.snippetSelected = -1
	a.fileSelected = -1
	a.dock = toolCommands
	a.loadLayout()
	a.loadBehavior()
	a.loadTemplateVariables()
	a.transfers = transfer.New(dir)
	a.create = !vault.Exists(dir)
	a.ctx, a.cancel = context.WithCancel(context.Background())
	defer a.cancel()
	// Cmd-Q stops the run loop instead of closing the window, so this is the only
	// cleanup on that path: without it the broker never writes its closing record
	// or its audit anchor.
	defer func() {
		if a.server != nil {
			a.server.Close()
		}
	}()
	var control *desktopcontrol.Server
	var startupErr error
	defer func() {
		if control != nil {
			control.Close()
		}
	}()
	mygo.App.OnDidBecomeActive(func() {
		a.startup.activations++
		a.applicationActive = true
		// Recheck authentication surfaces in ordinary application windows.
		a.queueUnlockAuthentication()
		a.queueInlineApproval()
	})
	mygo.App.OnDidResignActive(func() { a.applicationActive = false })
	mygo.App.OnBeforeQuit(a.beforeQuit)
	mygo.App.OnQuitCanceled(a.quitCanceled)
	mygo.App.OnActivate(func(visible bool) { a.presenceActivate(visible) })
	offLocale := mygo.App.OnLocaleChanged(func(string) { a.refreshLanguage() })
	defer offLocale()
	mygo.App.WhenReady(func() {
		a.win = mygo.NewWindow(a.mainWindowOptions(opts.Background, runtime.GOOS))
		a.installMenu()
		a.installPresence()
		a.win.OnClose(a.mainWindowClosing)
		a.win.OnClosed(func() { a.shutdown() })
		a.win.OnReadyToShow(func() { a.mainWindowReady = true; a.queueInlineApproval(); a.queueUnlockAuthentication() })
		a.win.OnFocus(func() { a.queueInlineApproval(); a.queueUnlockAuthentication() })
		a.win.OnBlur(func() { setNativeCursorHidden(false) })
		a.win.OnShow(func() { a.queueInlineApproval(); a.queueUnlockAuthentication(); a.syncMonitorVisibility() })
		a.win.OnHide(func() {
			setNativeCursorHidden(false)
			a.clearInlineApproval()
			if a.unlockPanel == nil {
				a.cancelUnlockAttempt()
			}
			a.syncMonitorVisibility()
		})
		mygo.Power.OnLockScreen(func() { a.lock() })
		mygo.Power.OnSuspend(func() { a.lock() })
		a.auth = systemauth.New(a.win.NativeHandle())
		a.refreshAuth()
		if local, err := client.NewLocalService(a.dir); err == nil {
			a.unlockService = local.Client()
			if !a.create && !opts.Background {
				go func() {
					ctx, cancel := context.WithTimeout(a.ctx, 12*time.Second)
					defer cancel()
					_ = local.Ensure(ctx)
				}()
			}
		}
		if opts.Background {
			control, startupErr = desktopcontrol.Start(a.ctx, a.dir, a.handleDesktopControl)
			if startupErr != nil {
				mygo.App.Quit()
				return
			}
		}
		go a.poll()
	})
	if err := mygo.App.Run(); err != nil {
		return err
	}
	return startupErr
}

// Relabel existing windows without opening them or changing terminal focus.
func (a *app) refreshLanguage() {
	a.refreshPresenceLabels()
	if a.win != nil {
		a.win.SetTitle(applicationName)
		a.installMenu()
	}
	if a.toolsWin.handle != nil {
		a.toolsWin.handle.SetTitle(a.toolsWindowTitle())
	}
	if a.settingsWin.handle != nil {
		a.settingsWin.handle.SetTitle(tr(nil, "设置"))
	}
	a.refreshEditorWindowTitle()
	if a.approvalWin != nil {
		title := tr(nil, "访问授权")
		for _, r := range a.requests {
			if r.ID == a.approvalID {
				title = a.approvalWindowTitle(r)
				break
			}
		}
		a.approvalWin.SetTitle(title)
		a.approvalWin.Invalidate()
	}
	a.invalidateWindows()
}

func (a *app) shutdown() {
	setNativeCursorHidden(false)
	a.closeVNCs()
	a.closeAllRDPRuns()
	a.closeTunnels()
	a.destroyPresence()
	a.approvalTerms, a.approvalAutoAttempted = nil, nil
	a.cancelEditorRead()
	a.closeEditorWindow()
	a.closeSettingsWindow()
	a.filesTabOpen, a.filesTabSelected = false, false
	a.workspaceTools, a.renderingWorkspaceTool = nil, nil
	a.stopSnippetHistoryWrites()
	a.closeUnlockPanel()
	a.disposeUnlockState()
	a.closeApprovalAuthentication()
	a.epoch.Add(1)
	a.clearApprovalHistory()
	a.clearServerStatuses()
	a.closeServerNotes()
	a.cancelFileProperties()
	a.cancelDockerWork()
	a.closeToolsWindow()
	if a.sessionCancel != nil {
		a.sessionCancel()
	}
	a.resetConnectionEditor()
	_ = a.saveLayout()
	a.cancelDirectoryLoads()
	if a.authCancel != nil {
		a.authCancel()
	}
	a.cancel()
	if a.transfers != nil {
		a.transfers.PauseAll()
	}
	if a.server != nil {
		a.server.Close()
	}
	for _, s := range a.sessions {
		if s.term != nil {
			s.term.Close()
		}
	}
}

// isActive reports whether this application is the one in front. The backend is
// asked directly once it runs, so activation cannot drift from our own record of
// the events it sent. Before App.Run (headless tests) the events are all there is.
func (a *app) isActive() bool {
	if !mygo.App.IsReady() {
		return a.applicationActive
	}
	return mygo.App.IsActive()
}

// A single service lock may span several local resets (screen lock, sleep,
// idle). Its identity lasts until a new authenticated session replaces it.
type serviceLockReceipt struct {
	completed bool
	failed    bool
}

func (r *serviceLockReceipt) message() string {
	switch {
	case r == nil:
		return tr(nil, "已锁定")
	case !r.completed:
		return tr(nil, "正在锁定连接服务…")
	case r.failed:
		return tr(nil, "界面已锁定，连接服务未确认锁定")
	default:
		return tr(nil, "已锁定，连接与授权已撤销")
	}
}

func (a *app) lock() {
	s := a.server
	if s != nil {
		s.revoke()
	}
	a.closeVNCs()
	a.closeAllRDPRuns()
	a.closeTunnels()
	a.cancelEditorRead()
	a.closeEditorWindow()
	a.closeSettingsWindow()
	a.stopSnippetHistoryWrites()
	a.queryOwner.Store(nil)
	a.lockedGrant, a.reviewAfterUnlock, a.unlockIntent = nil, nil, ""
	a.closeUnlockPanel()
	a.disposeUnlockState()
	a.closeApprovalAuthentication()
	a.closeServerNotes()
	a.cancelFileProperties()
	a.cancelDockerWork()
	a.closeToolsWindow()
	a.moveToolDialogsToMain()
	a.cancelAllAutoReconnects()
	a.cancelConnecting()
	if a.sessionCancel != nil {
		a.sessionCancel()
		a.sessionCancel = nil
	}
	a.sessionCtx = nil
	a.busy = false
	a.resetConnectionEditor()
	a.cancelDirectoryLoads()
	if a.authCancel != nil {
		a.authCancel()
	}
	if a.transfers != nil {
		a.transfers.PauseAll()
	}
	a.resetGroupsOnLock()
	a.epoch.Add(1)
	a.online = false
	a.clearApprovalHistory()
	a.prompt = promptState{}
	if a.approvalWin != nil {
		a.approvalWin.Close()
		a.approvalWin = nil
	}
	for _, s := range a.sessions {
		if s.term != nil {
			s.term.Close()
		}
	}
	a.clearServerStatuses()
	a.appTerminals.resetOnLock()
	a.server = nil
	if s != nil {
		receipt := &serviceLockReceipt{}
		a.lockReceipt = receipt
		done := make(chan struct{})
		a.unlockCleanup = done
		go func() {
			defer close(done)
			err := s.Lock()
			a.postUI(func() {
				if a.online || a.lockReceipt != receipt {
					return
				}
				receipt.completed, receipt.failed = true, err != nil
				a.status = receipt.message()
				// The service may have removed the quick unlock envelope.
				a.refreshAuth()
			})
		}()
	}
	a.status = a.lockReceipt.message()
	if a.win != nil {
		a.win.Invalidate()
	}
}

// All app state changes run on the UI thread; blocking work runs separately.
func (a *app) work(busy *bool, fn func() (func(), error)) {
	if busy != nil {
		if *busy {
			return
		}
		*busy = true
	}
	gen, wasOnline := a.epoch.Load(), a.online
	go func() {
		done, e := fn()
		a.postUI(func() {
			if gen != a.epoch.Load() {
				// An obsolete unlock result owns a broker that its guarded callback closes.
				if busy == &a.busy && !wasOnline && done != nil {
					done()
				}
				return
			}
			if busy != nil {
				*busy = false
			}
			if e != nil {
				a.status = e.Error()
				if !a.online {
					a.unlockError = e.Error()
				}
			} else if done != nil {
				done()
			}
		})
	}()
}
func (a *app) unlock() {
	if !a.create {
		a.beginVaultUnlock(false)
		return
	}
	a.unlockError = ""
	pass := []byte(a.pass)
	confirm := a.confirm
	create := a.create
	gen := a.epoch.Load()
	dir := a.dir
	seal := a.quickUnlockSealer() // a new vault is opened with its password
	a.pass = ""
	a.confirm = ""
	a.work(&a.busy, func() (func(), error) {
		defer wipe(pass)
		if create {
			if string(pass) != confirm {
				return nil, errors.New(tr(nil, "两次主密码不一致"))
			}
			release, e := localipc.Acquire(dir)
			if e != nil {
				return nil, e
			}
			v, e := vault.New(pass)
			if e == nil {
				e = vault.Save(vault.Path(dir), v, true)
				v.Close()
			}
			release()
			if e != nil {
				return nil, e
			}
		}
		source, e := vault.Read(vault.Path(dir), pass)
		if e != nil {
			return nil, e
		}
		s, e := openDesktopSession(a.ctx, dir, source, nil, seal)
		if e != nil {
			return nil, e
		}
		return func() {
			if gen != a.epoch.Load() || a.ctx.Err() != nil {
				go s.Abandon()
				return
			}
			a.server = s
			a.client.BrokerKey = s.PublicKeyPin()
			a.online = true
			a.loadTemplateVariables()
			a.page = 1
			a.create = false
			a.epoch.Add(1)
			a.startUnlockedSession()
			a.status = ""
			a.initializeWorkspace()
		}, nil
	})
}
func (a *app) poll() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	var reader *client.ServiceStatusReader
	defer func() { reader.Close() }()
	var active *workspacePoll
	var ctx context.Context
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-t.C:
		case <-a.pollWake:
		}
		epoch := a.epoch.Load()
		owner := a.queryOwner.Load()
		if active != nil && (owner == nil || active.epoch != epoch) {
			active.cancel()
			active = nil
		}
		if owner == nil {
			reader = a.pollUnlockNotice(epoch, reader)
			continue
		}
		reader.Close()
		reader = nil
		if active == nil {
			cli := client.Client{Dir: a.dir, BrokerKey: owner.PublicKeyPin()}
			active = &workspacePoll{epoch: epoch, query: func(ctx context.Context, action string) (protocol.Message, error) {
				return cli.CallWithOwner(ctx, protocol.Message{Action: action}, owner)
			}}
			ctx, active.cancel = context.WithCancel(a.ctx)
			if a.transfers != nil {
				active.list = a.transfers.ListContext
			}
		}
		active.refresh(ctx, a)
	}
}

type workspacePoll struct {
	cancel context.CancelFunc
	epoch  uint64
	query  func(context.Context, string) (protocol.Message, error)
	list   func(context.Context) ([]transfer.Job, error)

	hostBusy atomic.Bool
	jobsBusy atomic.Bool
}

// The poll loop serializes approval snapshots. Host and disk reads run at
// most once each in parallel, so neither spends the approval RPC's budget.
func (p *workspacePoll) refresh(ctx context.Context, a *app) {
	if p.hostBusy.CompareAndSwap(false, true) {
		order := a.connectionOrderVersion.Load()
		go func() {
			defer p.hostBusy.Store(false)
			call, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			h, err := p.query(call, "hosts")
			a.postUI(func() { a.applyConnectionSnapshot(p.epoch, order, h, err) })
		}()
	}
	if p.list != nil && p.jobsBusy.CompareAndSwap(false, true) {
		go func() {
			defer p.jobsBusy.Store(false)
			version := a.transferJobsVersion.Add(1)
			jobs, err := p.list(ctx)
			if err != nil {
				return
			}
			a.postUI(func() {
				if a.online && a.epoch.Load() == p.epoch {
					a.applyTransferJobs(version, jobs)
				}
			})
		}()
	}
	call, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	result, err := p.query(call, "pending")
	if err != nil {
		return
	}
	sort.Slice(result.Requests, func(i, j int) bool { return result.Requests[i].Expires.Before(result.Requests[j].Expires) })
	a.postUI(func() {
		if a.online && a.epoch.Load() == p.epoch {
			a.applyPendingRequests(result.Requests)
		}
	})
}

func (a *app) applyPendingRequests(requests []approval.Request) {
	a.requests = requests
	a.syncUnlockedReview(time.Now())
	a.pruneApprovalTerms()
	if a.approvalCenterVisible() && a.approvalTab == 2 {
		a.refreshApprovalHistoryIfDue()
	}
	if a.approvalCenterVisible() && a.approvalTab == 1 && !a.identities.busy && time.Since(a.identities.lastAttempt) > 10*time.Second {
		a.refreshIdentities(nil)
	}
	if a.approvalWin != nil {
		pending := false
		var current approval.Request
		for _, r := range requests {
			if r.ID == a.approvalID && r.Nonce == a.approvalNonce && r.Status == "pending" {
				pending, current = true, r
			}
		}
		if !pending {
			old := a.approvalWin
			a.approvalWin = nil
			a.approvalID, a.approvalNonce = "", ""
			old.Close()
		} else {
			a.approvalWin.SetTitle(a.approvalWindowTitle(current))
		}
	}
	if r, ok := a.nextApprovalPopup(time.Now()); ok {
		a.showApproval(r)
	}
	if a.selectedRequest == "" {
		for _, r := range a.requests {
			if r.Status == "pending" {
				a.selectedRequest = r.ID
				break
			}
		}
	}
}

func hostID(s string) string { return strings.SplitN(s, " · ", 2)[0] }
func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func (a *app) view(c *ui.Context) {
	// What this frame shows decides whether the broker keeps sampling servers
	// nobody is looking at.
	defer a.syncMonitorVisibility()
	// Browser-like content zoom: MyGo lays the view out in a window 1/z its size
	// and draws it z times larger, so text and glyphs stay sharp.
	c.SetZoom(a.viewZoom())
	defer a.queueUnlockAuthentication()
	defer a.queueInlineApproval()
	defer a.publishToolsState()
	a.vnc.hideNativeCursor = false
	defer func() {
		if a.win != nil {
			setNativeCursorHidden(a.vnc.hideNativeCursor)
		}
	}()
	components.ApplyTheme(c, !a.online)
	if a.online && a.vnc.fullscreen != nil && a.vnc.fullscreen.native != nil {
		a.vnc.fullscreen.native.View(c)
		a.vncDialog(c)
		a.vncAssistDialog(c)
		return
	}
	t := c.Theme()
	frame := ui.Column(c).Fill().Background(t.Background)
	if a.online && a.workspaceNavigationPage() == 1 {
		inset := components.WorkspaceInset
		targetTop := inset
		if a.sidebarHidden {
			_, targetTop = workspaceHeaderMetrics(c)
		}
		top := frame.AnimateWith("connection-sidebar-top", targetTop, 180*time.Millisecond, ui.EaseInOut)
		frame.Draw(func(p *ui.Painter, r ui.Rect) {
			width := components.SidebarWidth(c, a.sidebarWidth, a.sidebarHidden)
			card := ui.Rect{X: r.X + inset, Y: r.Y + top, W: width, H: max(0, r.H-top-inset)}
			shadowAlpha := float32(.07)
			if t.Dark {
				shadowAlpha = .24
			}
			p.Shadow(card, components.PanelRadius, 0, 2, 10, 0, ui.RGBA(0, 0, 0, shadowAlpha))
			p.Stroke(ui.Rect{X: card.X - .5, Y: card.Y - .5, W: card.W + 1, H: card.H + 1}, t.Border.Alpha(.75), components.PanelRadius+.5, 1)
			p.Fill(card, t.Surface, components.PanelRadius)
		})
	}
	frame.Children(func() {

		if !a.online {
			lockedWindowChrome(c)
			if a.unlockPanel == nil {
				a.lockedView(c)
			} else {
				ui.Box(c).Fill().Center().Children(func() {
					if components.Button(c, tr(c, "访问授权")).Clicked() {
						showReviewPanel(a.unlockPanel)
					}
				})
			}
		} else {
			a.workspaceHeader(c)
			a.workspaceView(c)
		}
		if a.online {
			a.workspaceStatusNotice(c)
		}
		if a.departure != nil {
			a.departureDialog(c, dialogHostMain)
			return
		}
		if a.online && a.page == 0 && !(a.prompt.open && a.prompt.connectionIdentity) {
			a.connectionView(c)
		}
		a.snippetRunDialog(c)
		if !a.snippetDetached || !a.toolsDetached || a.toolsHidden {
			a.snippetDialog(c)
		}
		a.tunnelsView(c)
		a.vncDialog(c)
		a.vncAssistDialog(c)
		a.serverNotesDialog(c)
		a.promptForHost(c, dialogHostMain)
	})
}
func field(c *ui.Context, label string, value *string, secret bool) {
	ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).Width(170)
		v := ui.TextInput(c, value).Grow(1).Label(label)
		if secret {
			v.Password()
		}
	})
}

// Work bound to this context is cancelled when the desktop session ends.
func (a *app) operationContext() context.Context {
	ctx := context.Background()
	if a.sessionCtx != nil {
		ctx = a.sessionCtx
	} else if a.ctx != nil {
		ctx = a.ctx
	}
	if source := a.serverStateSession(); source != nil {
		ctx = client.WithRoute(ctx, source.host, source.target.Route)
	}
	return ctx
}
func (a *app) startUnlockedSession() {
	a.lockReceipt = nil
	a.idleUnlockedAt = time.Now()
	if a.server != nil {
		a.connectionRailCache.loading = true
		a.queryOwner.Store(a.server)
		a.wakePoll()
	}
	if a.sessionCancel != nil {
		a.sessionCancel()
	}
	a.sessionCtx, a.sessionCancel = context.WithCancel(a.ctx)
	if server := a.server; server != nil && server.done != nil {
		ctx, gen := a.sessionCtx, a.epoch.Load()
		go func() {
			select {
			case <-ctx.Done():
				return
			case <-server.done:
			}
			a.postUI(func() {
				if a.server == server && a.epoch.Load() == gen {
					a.lock()
					a.status = tr(nil, "连接服务会话已结束，请重新解锁")
					a.unlockError = a.status
				}
			})
		}()
	}

}
func (a *app) begin(op approval.Operation, execute func(*client.Stream) (func(), error)) {
	a.beginContext(a.operationContext(), op, execute, nil)
}
func (a *app) beginContext(ctx context.Context, op approval.Operation, execute func(*client.Stream) (func(), error), failed func(error)) {
	report := func(err error) {
		if failed != nil {
			failed(err)
		} else {
			a.status = err.Error()
		}
	}
	owner, err := a.unlockedOwner()
	if err != nil {
		report(err)
		return
	}
	if op.Host == "" {
		report(errors.New(tr(nil, "请先选择连接")))
		return
	}
	ctx = client.WithAuthChallenge(ctx, a.promptSSHAuthChallenge(op.Host))
	cli, gen := a.client, a.epoch.Load()
	go func() {
		stream, err := cli.StartWithOwner(ctx, op, owner)
		if err != nil {
			a.postUI(func() {
				if gen == a.epoch.Load() && ctx.Err() == nil {
					report(err)
				}
			})
			return
		}
		done, err := execute(stream)
		stream.Close()
		a.postUI(func() {
			if gen != a.epoch.Load() || ctx.Err() != nil {
				return
			}
			if err != nil {
				report(err)
			} else if done != nil {
				done()
			}
		})
	}()
}
func (a *app) openShell()               { a.openShellMode(false) }
func (a *app) openShellMode(force bool) { a.openShellAfter(force, nil) }
func (a *app) openShellAfter(force bool, opened func(*session)) {
	a.openShellForHostAfter(a.selected, force, opened)
}

func (a *app) openShellForHostAfter(host string, force bool, opened func(*session), route ...connectcfg.RouteSelection) {
	a.filesTabSelected = false
	a.ensureTerminalGroups()
	if len(route) != 0 && route[0].Temporary() {
		if _, err := a.unlockedOwner(); err != nil {
			a.status = err.Error()
			return
		}
		pending := a.reserveTerminal(host, a.activeTerminalGroup, opened == nil)
		pending.target.Route = route[0]
		a.openShellInGroup(host, true, pending.group, opened, pending)
		return
	}
	a.openShellInGroup(host, force, a.activeTerminalGroup, opened)
}

func (a *app) openShellInGroup(host string, force bool, targetGroup *terminalGroup, opened func(*session), reserved ...*session) {
	var replace *session
	if !force {
		for _, s := range a.sessions {
			if s.host == host && s.target.Kind != "docker-terminal" && !s.target.Route.Temporary() {
				if !s.closed {
					a.page = 1
					a.activateTerminal(s, true)
					return
				}
				replace = s
			}
		}
	}

	owner, err := a.unlockedOwner()
	if err != nil {
		a.status = err.Error()
		return
	}
	if host == "" {
		a.status = tr(nil, "请先选择连接")
		return
	}
	var pending *session
	if len(reserved) != 0 {
		pending = reserved[0]
	}
	if pending == nil {
		pending = a.reserveTerminal(host, targetGroup, opened == nil)
	}
	if !a.hasSession(pending) {
		return
	}
	if a.connecting[host] != nil {
		pending.connectionState = "queued"
		if a.pendingShellOpens == nil {
			a.pendingShellOpens = make(map[string][]terminalOpenRequest)
		}
		a.pendingShellOpens[host] = append(a.pendingShellOpens[host], terminalOpenRequest{group: targetGroup, opened: opened, pending: pending})
		pending.connectionCancel = func() {
			requests := a.pendingShellOpens[host]
			for i, request := range requests {
				if request.pending == pending {
					requests = append(requests[:i], requests[i+1:]...)
					break
				}
			}
			if len(requests) == 0 {
				delete(a.pendingShellOpens, host)
			} else {
				a.pendingShellOpens[host] = requests
			}
		}
		return
	}
	pending.connectionState, pending.connectionError, pending.closed = "connecting", "", false
	ctx, cancel := context.WithCancel(client.WithAuthChallenge(client.WithRoute(a.operationContext(), host, pending.target.Route), a.promptSSHAuthChallenge(host)))
	pending.connectionCancel = cancel
	gen, cli := a.epoch.Load(), a.client
	if a.connecting == nil {
		a.connecting = map[string]context.CancelFunc{}
	}
	// Keep the in-flight entry until its completion runs. A new request cannot
	// replace it while a canceled result is still waiting on the UI queue.
	a.connecting[host] = func() {
		cancel()
		a.failMatchingShellOpens(pending, tr(nil, "连接已取消"))
	}
	a.status = tr(nil, "正在连接 ") + a.hostName(host) + "…"

	// Trust and SSH startup share a single queue slot. Only its UI completion
	// releases the slot, even when the tab has already disappeared.
	complete := func(stream *client.Stream, err error) {
		if gen != a.epoch.Load() || !a.online {
			cancel()
			if stream != nil {
				stream.Close()
			}
			return
		}
		delete(a.connecting, host)
		defer a.openNextShell(host)
		pending.connectionCancel = nil
		if ctx.Err() != nil || !a.hasSession(pending) || errors.Is(err, context.Canceled) {
			cancel()
			if a.hasSession(pending) {
				pending.failShellOpen(tr(nil, "连接已取消"))
				if errors.Is(ctx.Err(), context.DeadlineExceeded) {
					pending.connectionError = tr(nil, "连接超时，请检查网络后重试")
				}
			}
			if stream != nil {
				stream.Close()
			}
			if a.status == tr(nil, "正在连接 ")+a.hostName(host)+"…" {
				a.status = ""
			}
			return
		}
		if err != nil {
			cancel()
			pending.failShellOpen(connectionError(err))
			pending.connectionMismatch = isHostKeyMismatch(err)
			a.failMatchingShellOpens(pending, pending.connectionError)
			if !pending.connectionMismatch {
				a.status = pending.connectionError
			}
			return
		}
		attached := a.attachTerminalInGroup(stream, host, cancel, false, pending.group, pending)
		if a.status == tr(nil, "正在连接 ")+a.hostName(host)+"…" {
			a.status = ""
		}
		if attached == nil {
			a.failMatchingShellOpens(pending, a.status)
			return
		}
		if replace != nil {
			a.replaceClosedTerminal(replace, attached)
		}
		if opened != nil {
			a.status = ""
			opened(attached)
		}
	}
	connect := func() {
		go func() {
			stream, err := cli.ConnectWithOwner(ctx, host, owner)
			a.postUI(func() { complete(stream, err) })
		}()
	}
	for _, profile := range a.connections {
		if profile.ID == host {
			a.ensureConnectionTrusted(ctx, host, pending.target.Route, connect, func(err error) { complete(nil, err) })
			return
		}
	}
	// The sidebar can lag a just-saved connection. The broker still checks
	// the saved host key before authentication.
	connect()
}

func (a *app) openNextShell(host string) {
	for a.connecting[host] == nil && len(a.pendingShellOpens[host]) > 0 {
		queue := a.pendingShellOpens[host]
		next := queue[0]
		queue[0] = terminalOpenRequest{}
		if len(queue) == 1 {
			delete(a.pendingShellOpens, host)
		} else {
			a.pendingShellOpens[host] = queue[1:]
		}
		if next.pending == nil || !a.hasSession(next.pending) || next.pending.closed {
			continue
		}
		if _, err := a.unlockedOwner(); err != nil {
			next.pending.failShellOpen(err.Error())
			continue
		}
		a.openShellInGroup(host, true, next.group, next.opened, next.pending)
		return
	}
}

func (a *app) attachTerminal(stream *client.Stream, host string, finish context.CancelFunc, activate ...bool) *session {
	a.ensureTerminalGroups()
	return a.attachTerminalInGroup(stream, host, finish, len(activate) == 0 || activate[0], a.activeTerminalGroup)
}

func (a *app) attachTerminalInGroup(stream *client.Stream, host string, finish context.CancelFunc, activate bool, targetGroup *terminalGroup, reserved ...*session) *session {
	gen := a.epoch.Load()
	if a.notified == nil {
		a.notified = map[string]bool{}
	}
	a.notified[stream.RequestID] = true
	// The broker starts collecting as soon as the session subscribes; the first
	// frame decides whether anything shows it.
	var sess *session
	if len(reserved) != 0 {
		sess = reserved[0]
	}
	if sess == nil {
		sess = &session{group: targetGroup, host: host}
	}
	sess.target, sess.requestID, sess.stream = stream.Operation, stream.RequestID, stream
	sess.monitorStatus, sess.monitorActive = "正在读取服务器状态…", true
	conn := &client.TerminalConn{
		Stream:         stream,
		OnStats:        func(stats *monitor.Stats) { a.updateServerStatus(sess, gen, stats, "自动更新") },
		OnMonitorError: func(message string) { a.updateServerStatus(sess, gen, nil, message) },
	}
	term, e := a.newWorkspaceTerminal(sess, conn)
	if e != nil {
		stream.Close()
		a.status = e.Error()
		if a.hasSession(sess) {
			sess.closed, sess.connectionState, sess.connectionError = true, "error", e.Error()
		}
		if finish != nil {
			finish()
		}
		return nil
	}
	name := host
	for _, d := range a.connections {
		if d.ID == host {
			name = d.Name
			break
		}
	}
	base := name
	for n := 2; ; n++ {
		collision := false
		for _, existing := range a.sessions {
			if existing != sess && existing.name == name {
				collision = true
				break
			}
		}
		if !collision {
			break
		}
		name = fmt.Sprintf("%s (%d)", base, n)
	}
	if sess.name == "" {
		sess.name = name
	}
	previousTerm := sess.term
	a.cancelTerminalPaste(sess)
	a.cancelAutoReconnect(sess, false)
	sess.autoReconnectAttempt, sess.autoReconnectStopped, sess.autoReconnectError = 0, false, ""
	sess.searchOpen, sess.searchLastSent, sess.searchStatus = false, "", terminal.SearchStatus{}
	sess.monitor.close()
	monitor := newMonitorSender(stream.SetMonitorActive)
	sess.term, sess.closed, sess.monitor = term, false, monitor
	sess.connectionState, sess.connectionError, sess.connectionCancel = "", "", nil
	if previousTerm != nil {
		previousTerm.Close()
	}
	if !a.hasSession(sess) {
		a.sessions = append(a.sessions, sess)
	}
	if a.page == 1 && activate {
		a.active = len(a.sessions) - 1
		// A fresh connection starts on the commands page; files and server
		// status stay available but are opened on demand.
		a.dock = toolCommands
		a.syncFollowingFilePanes()
		a.contentFocus = true
		a.editShown = false
		a.status = ""
	}
	go func() {
		<-term.Done()
		monitor.close()
		if finish != nil {
			finish()
		}
		a.postUI(func() {
			if gen == a.epoch.Load() && a.hasSession(sess) && sess.term == term {
				wasClosed := sess.closed
				a.cancelTerminalPaste(sess)
				a.detachServerStatus(sess)
				sess.closed = true
				sess.monitorStatus = "已断开，保留最后状态"
				if !wasClosed && a.online {
					a.scheduleAutoReconnect(sess)
				}
			}
		})
	}()
	return sess
}
func (a *app) decide(id string, allow, revoke bool) {
	if a.grantBusy {
		return
	}
	pass := []byte(a.ownerPass)
	a.ownerPass = ""
	reviewed, ok := a.reviewedApproval(id)
	if !ok {
		wipe(pass)
		a.status = tr(nil, "授权请求已变化，请重新查看")
		return
	}
	cli := a.client
	ctx := a.operationContext()
	owner, ownerErr := a.unlockedOwner()
	a.work(&a.grantBusy, func() (func(), error) {
		defer wipe(pass)
		var e error
		if !allow || revoke {
			if ownerErr != nil {
				return nil, ownerErr
			}
			e = cli.DecideReviewedWithOwner(ctx, reviewed, allow, revoke, owner)
		} else {
			e = cli.DecideReviewed(ctx, reviewed, allow, revoke, pass)
		}
		return func() {
			a.markApprovalHandled(reviewed)
			a.status = tr(nil, "授权决定已处理")
			if revoke {
				for i, r := range a.requests {
					if r.ID == reviewed.ID && r.Nonce == reviewed.Nonce || r.ParentID == reviewed.ID {
						a.requests[i].Status = "revoked"
					}
				}
			}
		}, e
	})
}

type limitBuffer struct {
	bytes.Buffer
	limit int
}

func (b *limitBuffer) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		return 0, errors.New(tr(nil, "文本超过4 MiB，请直接下载"))
	}
	return b.Buffer.Write(p)
}
func (a *app) download() {
	files, e := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: a.win, Title: tr(nil, "下载到本机")})
	if e != nil {
		a.status = e.Error()
		return
	}
	if files == "" {
		return
	}
	a.addTransfer("download", files, a.remotePath)
}
