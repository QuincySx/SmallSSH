package desktop

import (
	"fmt"
	"weak"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"sshclient/internal/core/vault"
	"sshclient/internal/ui/desktop/components"
)

func (a *app) deleteConnection(d vault.Summary) {
	if a.deletingConnection {
		a.status = tr(nil, "正在删除")
		return
	}
	a.ask(tr(nil, "删除连接？"), d.Name+" · "+d.User+"@"+d.Host, tr(nil, "删除本机连接资料及已保存凭据，撤销现有授权。该连接的编辑标签会关闭，未保存内容会丢失；服务器上的文件保留。"), "", "", tr(nil, "删除连接"), func(value string) {
		owner, err := a.unlockedOwner()
		if err != nil {
			a.status = err.Error()
			return
		}
		cli, gen, ctx := a.client, a.epoch.Load(), a.operationContext()
		a.work(&a.deletingConnection, func() (func(), error) {
			e := cli.DeleteProfile(ctx, d.ID, owner)
			return func() {
				if gen != a.epoch.Load() {
					return
				}
				a.forgetConnection(d)
				a.status = tr(nil, "本机连接已删除")
			}, e
		})
	})
	a.prompt.secret = false
	a.prompt.danger = true
}
func filterConnections(values []vault.Summary, id string) []vault.Summary {
	out := make([]vault.Summary, 0, len(values))
	for _, d := range values {
		if d.ID != id {
			out = append(out, d)
		}
	}
	return out
}

type promptState struct {
	fingerprints                                 []identityFingerprint
	paste                                        *terminalPasteReview
	trustStep                                    *connectionTrustStep
	route                                        *savedRouteEditor
	host                                         dialogHost
	docker                                       *dockerDialogState
	properties                                   *filePropertiesState
	serial                                       *serialDialogState
	tmux                                         *tmuxDialogState
	vars                                         *snippetVarsDialogState
	rdp                                          *rdpDialogState
	open                                         bool
	detached                                     bool
	title, target, message, value, field, accept string
	secret, multiline                            bool
	width                                        float32
	size                                         components.DialogSize
	connectionIdentity                           bool
	danger                                       bool
	error                                        string
	generation                                   uint64
	validate                                     func(string) error
	confirm                                      func(string)
	cancel                                       func()
	cancelText                                   string
}

func (a *app) ask(title, target, message, field, value, accept string, fn func(string)) {
	if a.prompt.cancel != nil {
		a.dismissPrompt()
	}
	a.cancelFileProperties()
	a.cancelDockerDialog()
	a.prompt = promptState{open: true, host: a.currentDialogHost(), detached: a.toolsWindowFocused(), title: title, target: target, message: message, field: field, value: value, accept: accept, confirm: fn, generation: a.epoch.Load()}
	a.invalidateWindows()
}

func (a *app) promptView(c *ui.Context) {
	if a.prompt.route != nil {
		a.savedRouteDialog(c)
		return
	}
	if a.prompt.docker != nil {
		a.dockerDialogView(c)
		return
	}
	if a.prompt.properties != nil {
		a.filePropertiesView(c)
		return
	}
	if a.prompt.serial != nil {
		a.serialDialogView(c)
		return
	}
	if a.prompt.tmux != nil {
		a.tmuxDialogView(c)
		return
	}
	if a.prompt.vars != nil {
		a.templateVarsDialogView(c)
		return
	}
	if a.prompt.rdp != nil {
		a.rdpDialogView(c)
		return
	}
	submit := false
	options := components.DialogOptions{
		Title: a.prompt.title, Target: reviewText(a.prompt.target), Description: a.prompt.message, Width: a.prompt.width, Size: a.prompt.size,
	}
	if len(a.prompt.fingerprints) > 0 {
		options.Description = ""
	}
	components.Dialog(c, &a.prompt.open, options, func() {
		if len(a.prompt.fingerprints) > 0 {
			a.prompt.fingerprintReview(c)
		}
		if paste := a.prompt.paste; paste != nil {
			ui.Checkbox(c, &paste.remember, tr(c, "此终端后续粘贴不再询问"))
			submit = c.Shortcut(0, ui.KeyEnter)
		}
		if a.prompt.field != "" {
			ui.Field(c, a.prompt.field, func() {
				if a.prompt.multiline {
					ui.TextArea(c, &a.prompt.value).Height(140).FillWidth().Label(a.prompt.field)
				} else {
					input := ui.TextInput(c, &a.prompt.value).FillWidth().Height(components.FormHeight).Label(a.prompt.field).AutoFocus()
					if a.prompt.secret {
						input.Password()
					}
					if input.Changed() {
						a.prompt.error = ""
					}
					submit = input.Submitted()
				}
			}).Error(a.prompt.error)
		}
	}, func() {
		cancelText := a.prompt.cancelText
		if cancelText == "" {
			cancelText = tr(c, "取消")
		}
		if components.Button(c, cancelText).Height(components.FormHeight).Clicked() {
			a.dismissPrompt()
			return
		}
		variant := components.Primary
		if a.prompt.danger {
			variant = components.Destructive
		}
		busy := a.busy && a.prompt.paste == nil
		button := components.Button(c, a.prompt.accept, components.ButtonOptions{Variant: variant, Disabled: busy}).Height(components.FormHeight)
		if button.Clicked() || submit && !busy {
			if a.prompt.generation != a.epoch.Load() || !a.online {
				a.prompt = promptState{}
				return
			}
			if a.prompt.validate != nil {
				if err := a.prompt.validate(a.prompt.value); err != nil {
					a.prompt.error = err.Error()
					return
				}
			}
			fn, value := a.prompt.confirm, a.prompt.value
			a.prompt = promptState{}
			if fn != nil {
				fn(value)
			}
		}
	})
	if !a.prompt.open {
		a.dismissPrompt()
	}
}

func (a *app) workspaceView(c *ui.Context) {
	a.layoutRendered = a.currentWorkspaceLayout()
	page := a.workspaceNavigationPage()
	if page != 1 {
		a.workspaceContent(c, page)
		return
	}
	a.ensurePanes()
	c.Key("workbench-navigation-split")
	ui.Column(c).FillWidth().Grow(1).MinHeight(0).Padding(0, components.WorkspaceInset, components.WorkspaceInset, components.WorkspaceInset).Children(func() {
		components.SidebarSplit(c, &a.sidebarWidth, a.sidebarHidden, func() {
			a.connectionSidebar(c, a.sidebarHidden)
		}, func() {
			a.workspaceContent(c, page)
		})
	})
}

type workspaceLayout struct {
	sidebarHidden, toolsHidden, toolsRight, expanded, detached bool
	filesSelected                                              bool
	terminals                                                  weak.Pointer[terminalLayoutNode]
	edge                                                       string
	revision                                                   uint64
}

func (a *app) currentWorkspaceLayout() workspaceLayout {
	return workspaceLayout{sidebarHidden: a.sidebarHidden, toolsHidden: a.toolsHidden, toolsRight: a.toolsRight,
		expanded: a.fileExpanded, detached: a.toolsDetached, filesSelected: a.filesTabSelected,
		terminals: weak.Make(a.terminalLayout), edge: a.toolsEdge, revision: a.workspaceRevision}
}

func (a *app) contentLayoutReady() bool { return a.layoutRendered == a.currentWorkspaceLayout() }

func (a *app) setToolsHidden(hidden bool) {
	if a.toolsDetached {
		if !hidden {
			a.detachTools()
			return
		}
		a.closeToolsWindow()
		a.transfersOpen = false
		a.moveToolDialogsToMain()
	}
	a.toolsHidden, a.fileExpanded = hidden, false
	a.toolsLayoutOpen = false
	if a.page == 1 {
		a.contentFocus = a.terminalFocusWanted()
	}
}

func (a *app) setToolsDock(right bool) {
	side := "bottom"
	if right {
		side = "right"
	}
	a.setToolsDockSide(side)
}

func (a *app) setToolsDockSide(side string) {
	if side != "right" {
		side = "bottom"
	}
	if a.toolsDetached {
		a.closeToolsWindow()
		a.toolsDetached = false
		a.resetToolPresentation()
		a.moveToolDialogsToMain()
	}
	a.toolsEdge = ""
	a.toolsRight, a.toolsHidden, a.fileExpanded = side == "right", false, false
	a.toolsLayoutOpen = false
	a.contentFocus = a.terminalFocusWanted()
	a.workspaceRevision++
}

func (a *app) toolsToggle(c *ui.Context) {
	c.Key("workspace-tools-toggle")
	label := tr(c, "隐藏工具面板")
	if a.toolsHidden {
		label = tr(c, "显示工具面板")
	}
	icon := components.BottomPanelIcon
	if a.toolsDockRight(c) {
		icon = components.RightPanelIcon
	}
	if a.toolsDetached {
		icon = components.DetachPanelIcon
	}
	if components.SVGButton(c, icon, label).Tooltip(label + " · Cmd/Ctrl+Shift+J").Clicked() {
		a.setToolsHidden(!a.toolsHidden)
	}
}

func (a *app) sidebarToggle(c *ui.Context) {
	c.Key("workspace-sidebar-toggle")
	page := a.workspaceNavigationPage()
	label := a.pageSidebarLabel(page)
	_, _, _, _, key := workspaceKeys()
	if components.SVGButton(c, components.SidebarIcon, label, shortcutTip(label, key)).Clicked() {
		a.toggleSidebar()
	}
}

// toggleSidebar is shared by the header button and the View menu.
func (a *app) toggleSidebar() {
	a.sidebarHidden = !a.sidebarHidden
	if a.page == 1 {
		a.contentFocus = a.terminalFocusWanted()
	}
}

func (a *app) pageSidebarLabel(page int) string {
	name := tr(nil, "连接侧栏")
	if page == 3 {
		name = tr(nil, "授权分类")
	} else if page == 4 {
		name = tr(nil, "设置分类")
	}
	if a.sidebarHidden {
		return fmt.Sprintf(tr(nil, "展开%s"), name)
	}
	return fmt.Sprintf(tr(nil, "收窄%s"), name)
}

func (a *app) workspaceContent(c *ui.Context, page int) {
	content := ui.Column(c).Key(page).Label(tr(c, "主内容")).FillWidth().Grow(1).MinHeight(0).MinWidth(0)
	content.Children(func() {
		switch page {
		case 3:
			a.approvalView(c)
		case 4:
			a.settingsView(c)
		default:
			if a.workspaceCanvas {
				ui.Row(c).Fill().Gap(components.WorkspaceGap).Children(func() {
					body := ui.Column(c).FillHeight().Grow(1).MinWidth(0).MinHeight(0)
					body.Children(func() { a.terminalWorkspace(c, body.Bounds().W, body.Bounds().H) })
					a.workspaceAppsRail(c)
				})
			} else {
				a.terminalWorkspace(c, content.Bounds().W, content.Bounds().H)
			}
		}
	})
}

func (a *app) terminalWorkspace(c *ui.Context, width, height float32) {
	a.syncFollowingFilePanes()
	terminal := func() { a.sessionStage(c) }
	tools := func() { a.roundedWorkspacePanel(c, func() { a.fileArea(c) }) }
	if a.toolsDetached || a.toolsHidden {
		terminal()
		return
	}
	if a.fileExpanded {
		tools()
		return
	}
	side := a.effectiveToolsDockSide(c)
	if side == "right" {
		limits := components.SplitLimits{Min: 1, Max: 80, Default: 65}
		if width > 8 {
			room := width - 8
			minimum := min(50, 300*100/room)
			maximum := max(minimum, (room-340)*100/room)
			limits.Min, limits.Max = minimum, min(80, maximum)
		}
		components.SplitPercent(c, &a.terminalWidthShare, limits, func() {
			ui.Column(c).Fill().Padding(0, 3, 0, 0).Children(terminal)
		}, func() { ui.Column(c).Fill().Padding(0, 0, 0, 2).Children(tools) }).Fill()
	} else {
		limits := components.SplitLimits{Min: 30, Max: 90, Default: 72}
		if height > 8 {
			room := height - 1
			limits.Min = max(30, min(50, 166*100/room))
			limits.Max = max(limits.Min, min(90, (room-165)*100/room))
		}
		components.SplitVerticalPercent(c, &a.terminalShare, limits, func() {
			ui.Column(c).Fill().Padding(0, 0, 3, 0).Children(terminal)
		}, func() { ui.Column(c).Fill().Padding(2, 0, 0, 0).Children(tools) }).Fill()
	}
}

// A narrow main window cannot fit a useful terminal and a right-hand tool pane.
// Fall back to bottom docking for this frame without changing the saved choice.
func (a *app) toolsDockRight(c *ui.Context) bool {
	side := a.effectiveToolsDockSide(c)
	return side == "left" || side == "right"
}

func (a *app) savedToolsDockSide() string {
	if a.toolsRight {
		return "right"
	}
	return "bottom"
}

func (a *app) effectiveToolsDockSide(c *ui.Context) string {
	side := a.savedToolsDockSide()
	w, _ := c.Size()
	if a.workspaceCanvas {
		w -= 44
	}
	if a.sidebarHidden {
		w -= components.RailWidth
	} else {
		width := a.sidebarWidth
		if width <= 0 {
			width = 190
		}
		w -= width
	}
	if (side == "left" || side == "right") && w < 640 {
		return "bottom"
	}
	return side
}

func (a *app) newConnection() {
	if a.connection.phase == "save" {
		return
	}
	page := a.page
	if page == 0 {
		page = a.connection.returnPage
	}
	a.resetConnectionEditor()
	a.connection.returnPage = page
	a.details = nil
	a.form = vault.Profile{ID: vault.ShortID(), Auth: "password", Port: 22}
	a.formNote, a.formNoteOriginal = vault.ServerNote{}, vault.ServerNote{}
	a.port = "22"
	a.ownerPass = ""
	a.page = 0
}
func (a *app) editConnection() {
	if a.connection.phase == "save" {
		return
	}
	page := a.page
	if page == 0 {
		page = a.connection.returnPage
	}
	a.resetConnectionEditor()
	a.connection.returnPage = page
	for _, d := range a.connections {
		if d.ID == a.selected {
			copy := d
			a.details = &copy
			a.form = vault.Profile{ID: d.ID, Name: d.Name, Group: d.Group, Protocol: d.Protocol, Host: d.Host, Port: d.Port, User: d.User, Fingerprint: d.Fingerprint, HostKeyAlgorithm: d.HostKeyAlgorithm, Auth: d.Auth, AgentFingerprint: d.AgentFingerprint, Policy: d.Policy, Terminal: d.Terminal, Network: d.Network, Hardware: d.Hardware}
			a.form.Policy.ProtectedPaths = append([]string(nil), d.Policy.ProtectedPaths...)
			a.formNote, a.formNoteOriginal = vault.ServerNote{}, vault.ServerNote{}
			a.port = fmt.Sprint(d.Port)
			a.ownerPass = ""
			a.connection.authLabel = authLabel(d.Auth)
			a.connection.trustedTarget = targetID(d.Host, d.Port)
			a.page = 0
			a.startConnectionNotes(d.ID)
			return
		}
	}
	a.newConnection()
}
func (a *app) hostName(id string) string {
	for _, d := range a.connections {
		if d.ID == id {
			return d.Name + " · " + d.User + "@" + d.Host
		}
	}
	if id == "" {
		return tr(nil, "选择服务器")
	}
	return id
}

func (a *app) sessionStage(c *ui.Context) {
	stage := ui.Column(c).Fill().Label(tr(c, "终端区域"))
	stage.Children(func() { a.sessionStageContent(c, stage.Bounds().W) })
}
func (a *app) sessionStageContent(c *ui.Context, width float32) {
	a.ensureTerminalGroups()
	a.applyingTerminalFocus = a.contentFocus
	a.renderingTerminalGroups = true
	defer func() {
		a.renderingTerminalGroups = false
		a.renderingTerminalGroup = nil
		a.applyingTerminalFocus = false
		if pending := a.pendingTerminalMutation; pending != nil {
			a.pendingTerminalMutation = nil
			pending()
			c.AnimationFrame()
		}
	}()
	if layout := a.terminalLayout; layout != nil {
		a.workspaceSplitView(c, layout)
	} else {
		a.roundedWorkspacePanel(c, func() { a.terminalGroupView(c, a.singleTerminalGroup, true, true) })
	}
}

func (a *app) workspaceSplitView(c *ui.Context, node *terminalLayoutNode) {
	branch := func(g *terminalGroup, first bool) func() {
		return func() {
			padding := [4]float32{}
			if node.vertical {
				if first {
					padding[2] = 3
				} else {
					padding[0] = 2
				}
			} else {
				if first {
					padding[1] = 3
				} else {
					padding[3] = 2
				}
			}
			ui.Column(c).Fill().MinWidth(0).MinHeight(0).Padding(padding[:]...).Children(func() {
				if g.split != nil {
					a.workspaceSplitView(c, g.split)
				} else {
					a.roundedWorkspacePanel(c, func() { a.terminalGroupView(c, g, false, false) })
				}
			})
		}
	}
	limits := components.SplitLimits{Min: 10, Max: 90, Default: 50}
	if node.vertical {
		components.SplitVerticalPercent(c, &node.share, limits, branch(node.left, true), branch(node.right, false)).Fill()
	} else {
		components.SplitPercent(c, &node.share, limits, branch(node.left, true), branch(node.right, false)).Fill()
	}
}

func (a *app) sessionTerminal(c *ui.Context, s *session) {
	if s.connectionState != "" {
		a.pendingTerminalView(c, s)
		return
	}
	if s.term != nil {
		if s.closed {
			a.disconnectedTerminalBanner(c, s)
		}
		a.broadcastBanner(c, s)
		a.terminalSearchBar(c, s)
		a.nativeTerminal(c, s)
	} else {
		ui.Spacer(c).FillWidth().Grow(1).MinHeight(0)
	}
}
func (a *app) closeSession() { a.closeSessionAt(a.active) }
func (a *app) closeSessionAt(index int) {
	if index < 0 || index >= len(a.sessions) {
		return
	}
	s := a.sessions[index]
	if a.deferTerminalMutation(func() {
		a.closeSessionAt(a.sessionIndex(s))
	}) {
		return
	}
	if a.snippetRun != nil && a.snippetRun.target == s {
		a.snippetRun = nil
	}
	a.cancelTerminalPaste(s)
	a.cancelAutoReconnect(s, true)
	a.removeBroadcastSession(s)
	a.detachServerStatus(s)
	if s.connectionCancel != nil {
		s.connectionCancel()
		s.connectionCancel = nil
	}
	s.closed = true
	if s.term != nil {
		s.term.Close()
	}
	if s.management != nil && s.management.containerDetails != nil {
		a.closeDockerDialog(s.management.containerDetails)
	}
	current := a.currentTerminal()
	a.removeTerminalFromGroups(s)
	a.sessions = append(a.sessions[:index], a.sessions[index+1:]...)
	a.restoreTerminalSelection(current)
	a.ensureTerminalGroups()
	a.syncFollowingFilePanes()
	a.contentFocus = a.terminalFocusWanted()
}

func (a *app) closeEditor() {
	if a.edit != nil && a.saveTarget != "" {
		a.editorSaveHidden = true
		a.hideEditor()
		a.invalidateWindows()
		return
	}
	close := func(string) {
		a.hideEditor()
		a.clearEditorDocument()
	}
	if a.edit != nil && a.editorModified() {
		a.ask(tr(nil, "关闭未保存的文件？"), a.editPath, tr(nil, "放弃修改后关闭。需要保留修改时，请取消并先保存。"), "", "", tr(nil, "放弃并关闭"), close)
	} else {
		close("")
	}
}

func (a *app) hideEditor() {
	standalone := a.editorWin.handle != nil || a.editorWin.pending
	if a.editorTerminalGroup != nil {
		a.editorTerminalGroup.editorSelected = false
	}
	a.editorTerminalGroup = nil
	a.editShown = false
	a.closeEditorWindow()
	a.contentFocus = !standalone && a.terminalFocusWanted()
}

func (a *app) clearEditorDocument() {
	a.cancelEditorRead()
	a.editorSequence++
	a.resetDocument()
}
func (a *app) editorStage(c *ui.Context) {
	if a.editorRead != nil {
		a.editorReadView(c, a.editorRead)
		return
	}
	ui.Row(c).FillWidth().Padding(5, 8).Gap(6).Children(func() {
		label := a.hostName(a.editHost)
		if a.editLocal {
			label = tr(c, "本机")
		}
		ui.Text(c, label+" · "+a.editPath).SingleLine().Grow(1).FontSize(12)
		if a.editImage == nil && !a.editReadOnly {
			components.ButtonGroup(c, func() {
				saving := a.saveTarget != ""
				label := tr(c, "保存")
				if saving {
					label = tr(c, "正在保存…")
				}
				if components.Button(c, label, components.ButtonOptions{Variant: components.Primary, Disabled: a.busy || !a.editorModified(), Busy: saving}).Clicked() {
					a.saveEditor()
				}
				if components.Button(c, tr(c, "另存为")).Disabled(saving || a.busy).Clicked() {
					a.saveEditorAs()
				}
			}).Label(tr(c, "编辑操作"))
		}
	})
	if a.editImage != nil {
		a.renderEditorImagePreview(c, a.editImage)
		return
	}
	view := editor.View(c, a.edit).FillWidth().Grow(1).MinHeight(0).Label(tr(c, "文件编辑器"))
	if a.contentFocus && a.contentLayoutReady() && (a.renderingTerminalGroup == nil || a.renderingTerminalGroup == a.activeTerminalGroup) {
		view.Focus()
		a.contentFocus = false
	}
	if view.FocusWithin() && a.renderingTerminalGroup != nil && !a.applyingTerminalFocus && !a.contentFocus {
		a.activeTerminalGroup = a.renderingTerminalGroup
		a.editShown = true
	}
	if view.Shortcut(ui.Cmd, ui.KeyS) {
		a.saveEditor()
	}
}

func (a *app) activeTerminalName() string {
	if a.active >= 0 && a.active < len(a.sessions) {
		return sessionDisplayName(nil, a.sessions[a.active])
	}
	return tr(nil, "请先连接终端")
}

func (a *app) dismissPrompt() {
	canceled := a.prompt.cancel
	a.prompt = promptState{}
	if canceled != nil {
		canceled()
	}
}
