package desktop

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
	"sshclient/docs/design"
	"sshclient/internal/core/vault"
	"sshclient/internal/ui/desktop/components"
)

func (a *app) terminalGroupDrop(c *ui.Context, panel ui.Element, g *terminalGroup, before *session, edges bool) {
	a.workspaceGroupDrop(c, panel, g, workspaceTab{session: before}, edges)
}

func (a *app) terminalGroupView(c *ui.Context, g *terminalGroup, first, last bool) {
	panel := ui.Column(c).Fill().MinWidth(0).MinHeight(0).Gap(0).Key(fmt.Sprintf("terminal-group:%d", g.id)).Label(fmt.Sprintf(tr(c, "终端组%d"), g.id))
	panel.Children(func() {
		g.canvasBounds = panel.Bounds()
		previous := a.renderingTerminalGroup
		a.renderingTerminalGroup = g
		defer func() { a.renderingTerminalGroup = previous }()
		if a.workspaceCanvas || len(a.terminalGroups()) > 1 {
			if len(a.workspaceTabs(g)) > 0 {
				a.canvasPaneHeader(c, g, panel.Bounds())
			} else {
				a.terminalGroupHeader(c, g, false, false, panel.Bounds().W, panel.Bounds())
			}
		}
		if g.selectedTool != nil {
			a.renderWorkspaceTool(c, g.selectedTool)
		} else if g.editorSelected && a.editorTerminalGroup == g && a.editPath != "" {
			a.editorStage(c)
		} else if g.active != nil && a.online && a.hasSession(g.active) {
			a.sessionTerminal(c, g.active)
		} else {
			a.emptyTerminalGroup(c)
		}
		a.workspaceGroupDrop(c, panel, g, workspaceTab{}, true)
	})
	if g.selectedTool != nil && panel.FocusWithin() && !a.applyingTerminalFocus {
		a.activateWorkspaceTab(g, workspaceTab{tool: g.selectedTool})
	}
}

func (a *app) terminalGroupHeader(c *ui.Context, g *terminalGroup, first, last bool, width float32, groupBounds ...ui.Rect) {
	entries := a.workspaceTabs(g)
	selected := a.selectedWorkspaceTab(g)
	displayedTab, displayedEditor, displayedTool := g.active, g.editorSelected, g.selectedTool
	reveal := g.revealedTab != displayedTab || g.revealedEditor != displayedEditor || g.revealedTool != displayedTool
	headerHeight := float32(components.PanelHeaderHeight)
	if first && last {
		headerHeight = workspaceTopTabHeight
	}
	header := components.HeaderBar(c).Height(headerHeight).Padding(0, components.PanelInset).Label(fmt.Sprintf(tr(c, "终端栏标题%d"), g.id))
	if width <= 0 {
		width = header.Bounds().W
	}
	if width != g.headerWidth {
		g.headerWidth = width
		reveal = true
		c.AnimationFrame()
	}
	tabWidth := float32(210)
	if width > 0 {
		tabWidth = workspaceTabWidth(width-12-36, len(entries))
	}
	header.Children(func() {
		if len(entries) > 0 {
			a.workspaceTabStrip(c, g, entries, selected, tabWidth, headerHeight, reveal, groupBounds...)
		} else {
			ui.Spacer(c).Grow(1).MinWidth(0).Height(headerHeight).DragWindow()
		}
		if !last && a.workspaceCanvas {
			components.ButtonGroup(c, func() { a.canvasPaneActions(c, g) }).MinWidth(0).Shrink(1)
		}
	})
	g.revealedTab, g.revealedEditor, g.revealedTool = displayedTab, displayedEditor, displayedTool
	if selected != a.selectedWorkspaceTab(g) {
		c.AnimationFrame()
	}
}

// A nil group renders the global strip across all panes. Each tab retains
// its actual owner so selecting it never merges or retiles the workspace.
func (a *app) workspaceTabStrip(c *ui.Context, g *terminalGroup, entries []workspaceTab, selected workspaceTab, tabWidth, height float32, reveal bool, groupBounds ...ui.Rect) {
	active := max(0, slices.Index(entries, selected))
	ui.ScrollHorizontal(c).Grow(1).MinWidth(0).Height(height).Children(func() {
		tabs := ui.TabsBase(c, &active, len(entries))
		tabs.List.Gap(workspaceTabStripGap).AlignItems(ui.Center).Children(func() {
			for i, entry := range entries {
				label := a.workspaceTabTitle(c, entry)
				display := a.workspaceTabDisplayTitle(c, entry)
				owner := g
				if owner == nil {
					owner = a.workspaceTabGroup(entry)
				}
				target := label
				if g == nil {
					target = tr(c, "顶部标签：") + label
				}
				c.Key(entry.key())
				tab := tabs.Tab(i).Height(height).Padding(0, 0, 0, workspaceTabInset).Gap(workspaceTabGap).
					Radius(design.Length("radius-control")).AlignItems(ui.Center).MinWidth(0).
					MaxWidth(tabWidth + workspaceTabGap + workspaceTabCloseWidth).Label(target).Tooltip(display)
				theme := c.Theme()
				fill := ui.Transparent
				if entry == selected {
					if g == nil || a.activeTerminalGroup == g {
						fill = ui.Hex(design.Color(theme.Dark, "color-workspace-selected"))
						tab.TextColor(theme.Accent)
					} else {
						fill = theme.SurfaceHover.Alpha(.6)
						tab.TextColor(theme.TextMuted)
					}
					if reveal {
						tab.ScrollIntoView()
					}
				} else if tab.Hovered() {
					fill = theme.SurfaceHover
				}
				pressed := tab.Pressed()
				tab.Children(func() {
					components.HeaderLabel(c, display).MinWidth(0).MaxWidth(max(0, tabWidth-workspaceTabInset))
					closeLabel := tr(c, "关闭标签：") + label
					if entry.tool != nil && entry.tool.kind == toolFiles {
						closeLabel = tr(c, "关闭文件标签")
					}
					if g == nil {
						closeLabel = tr(c, "关闭顶部标签：") + label
					}
					closeButton := ui.ButtonBase(c).Role(ui.RoleButton).Size(workspaceTabCloseWidth, height).Padding(0).
						Label(closeLabel).Tooltip(tr(c, "关闭 ") + label).TextColor(theme.Text)
					closeButton.Children(func() {
						size := design.Length("text-icon-compact")
						ui.Icon(c, components.CloseIcon).Size(size, size)
					})
					pressed = closeButton.Pressed() || pressed
					if closeButton.Clicked() {
						a.closeWorkspaceTab(entry)
					}
				})
				if pressed {
					fill = theme.SurfacePressed
				}
				tab.Background(fill)
				tab.Drag(a.workspaceTabPayload(entry))
				a.workspaceGroupDrop(c, tab, owner, entry, false, groupBounds...)
				tab.ContextMenu(func(m *ui.Menu) { a.workspaceTabMenu(m, entry) })
				if tab.Clicked() {
					a.activateWorkspaceTab(owner, entry)
				}
			}
		})
		if tabs.List.Changed() && active >= 0 && active < len(entries) {
			a.activateWorkspaceTab(a.workspaceTabGroup(entries[active]), entries[active])
		}
	})
}

func (a *app) emptyTerminalGroup(c *ui.Context) {
	ui.Column(c).Fill().Center().Children(func() {
		ui.Column(c).FillWidth().MaxWidth(360).Padding(0, 12).Gap(10).AlignItems(ui.Center).Children(func() {
			if len(a.connections) == 0 {
				if a.connectionRailCache.loading {
					return
				}
				ui.Text(c, tr(c, "添加你的第一台服务器")).FontSize(18).Bold().TextAlign(ui.Center)
				if components.PrimaryButton(c, tr(c, "添加服务器")).Clicked() {
					a.navigate(a.newConnection)
				}
				return
			}
			index := slices.IndexFunc(a.connections, func(d vault.Summary) bool { return d.ID == a.selected && d.ID != "" })
			if index < 0 {
				ui.Text(c, tr(c, "选择服务器，开始连接")).FontSize(18).Bold().TextAlign(ui.Center)
				if components.PrimaryButton(c, tr(c, "选择服务器")).Clicked() {
					a.focusConnectionSearch(c)
				}
				return
			}
			server := a.connections[index]
			name := server.Name
			if name == "" {
				name = server.Host
			}
			if name == "" {
				name = tr(c, "服务器")
			}
			name = reviewText(name)
			ui.Text(c, name).FontSize(18).Bold().TextAlign(ui.Center).FillWidth().SingleLine().Tooltip(name)
			if server.IsFTP() {
				ui.Text(c, tr(c, "连接此 FTP 服务器以浏览和管理文件。")).FontSize(12).TextColor(c.Theme().TextMuted).TextAlign(ui.Center)
				if components.PrimaryButton(c, tr(c, "打开文件管理")).Clicked() {
					a.openFTPFiles(server.ID)
				}
			} else {
				ui.Text(c, tr(c, "连接此服务器以打开终端。")).FontSize(12).TextColor(c.Theme().TextMuted).TextAlign(ui.Center)
				if components.PrimaryButton(c, tr(c, "连接终端")).Clicked() {
					a.openShell()
				}
			}
		})
	})
}
