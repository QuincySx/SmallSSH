package desktop

import (
	"fmt"
	"path"
	"sshclient/internal/ui/desktop/components"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/model/sshdata"
)

// File panes share their one-line actions with existing context menus; all
// transfers retain an immutable snapshot of both locations.
const (
	toolFiles = iota
	toolTransfers
	toolCommands
	toolDiagnostics
)

func (a *app) showTool(index int) {
	if tool := a.workspaceTools[index]; tool != nil {
		a.activateWorkspaceTab(tool.group, workspaceTab{tool: tool})
		a.page = 1
		a.invalidateWindows()
		return
	}
	if index == toolTransfers {
		a.showTransfers()
		return
	}
	a.dock, a.toolsHidden, a.page = index, false, 1
	if a.toolsDetached {
		a.detachTools()
	}
}

func (a *app) fileArea(c *ui.Context) {
	a.ensureFileLayout()
	if a.dock == toolTransfers {
		a.dock = toolFiles // Reserved persisted ID; transfers now have a global entry.
	}
	var tabs []components.PanelTab
	kinds := []int{toolCommands, toolFiles, toolDiagnostics}
	for _, kind := range kinds {
		if a.workspaceTools[kind] == nil {
			tabs = append(tabs, components.PanelTab{ID: kind, Title: workspaceToolTitle(c, kind)})
		}
	}
	if len(tabs) > 0 && a.workspaceTools[a.dock] != nil {
		a.dock = tabs[0].ID
	}
	area := ui.Column(c).Fill().Gap(0).Label(tr(c, "工具面板"))
	area.Children(func() {
		// Commands come first: it is the page an owner usually wants right after a
		// connection, while files and server status are opened on demand.
		components.PanelBar(c, &a.dock, tabs, func() {
			label := tr(c, "在标签页打开功能区")
			if a.dock == toolFiles {
				label = tr(c, "在标签页打开文件管理")
			}
			if a.workspaceCanvas {
				label = tr(c, "移到画布")
			}
			if components.SVGButton(c, components.ExpandPanelIcon, label).Disabled(len(tabs) == 0).Clicked() {
				a.openWorkspaceTool(a.dock)
			}
			if a.fileExpanded && !a.toolsWin.rendering {
				if components.Button(c, tr(c, "恢复分栏")).Label(tr(c, "恢复终端分栏")).Height(28).Clicked() {
					a.fileExpanded = false
				}
			}
			switch components.PanelLayoutMenuAt(c, &a.toolsLayoutOpen, a.effectiveToolsDockSide(c), a.fileExpanded, a.toolsDetached) {
			case components.PanelDetach:
				a.detachTools()
			case components.PanelDockBottom:
				a.setToolsDock(false)
			case components.PanelDockRight:
				a.setToolsDock(true)
			case components.PanelDockTop:
				a.setToolsDockSide("top")
			case components.PanelDockLeft:
				a.setToolsDockSide("left")
			case components.PanelPromote:
				a.openWorkspaceTool(a.dock)
			case components.PanelToggleExpanded:
				a.fileExpanded = !a.fileExpanded
				a.contentFocus = !a.fileExpanded && a.terminalFocusWanted()
			case components.PanelHide:
				a.setToolsHidden(true)
			}
			if components.SVGButton(c, components.CloseIcon, tr(c, "收起工具面板")).Tooltip(tr(c, "收起工具面板 · Cmd/Ctrl+Shift+J")).Clicked() {
				a.setToolsHidden(true)
			}
		}, components.PanelBarOptions{Tab: func(tab ui.Element, kind int) {
			tab.Drag(terminalTabDrag{owner: a, generation: a.epoch.Load(), fromDock: true, dockKind: kind, toolSource: a.currentTerminal()})
		}})
		if a.toolsDetached != a.toolsWin.rendering || a.toolsHidden {
			return
		}
		if len(tabs) == 0 {
			ui.Column(c).Fill().Center().Children(func() {
				ui.Text(c, tr(c, "功能区已独立为标签页，可拖回此处停靠")).FontSize(12).TextColor(c.Theme().TextMuted)
			})
			return
		}
		switch a.dock {
		case toolTransfers:
			a.workspaceActivity(c)
		case toolCommands:
			a.commandsView(c)
		case toolDiagnostics:
			a.diagnosticsView(c)
		default:
			a.fileWindows(c, a.fileLayout)
		}
	})
	if d, ok := ui.DragOver[terminalTabDrag](area); ok && a.validTerminalDrag(d) && d.tool != nil {
		area.Border(1, c.Theme().Accent)
	}
	if d, ok := ui.Drop[terminalTabDrag](area); ok && a.validTerminalDrag(d) && d.tool != nil {
		a.dockWorkspaceTool(d.tool)
	}
}

func (a *app) paneSide(p *filePane) string {
	if len(a.fileLayout.panes()) <= 1 {
		return ""
	}
	return a.filePaneLabel(p)
}

func (a *app) browserPane(c *ui.Context, p *filePane) {
	a.ensureFilePaneID(p)
	pane := ui.Column(c).FillWidth().Grow(1).MinHeight(0).MinWidth(0).Gap(0).Key(p.id).Label(a.filePaneLabel(p))
	pane.Children(func() {
		if width := pane.Bounds().W; width > 0 {
			p.treeWidth = min(p.treeWidth, max(60, width*.4))
		}
		a.fileToolbar(c, p, pane.Bounds().W)
		b := p.browser()
		if p.endpoint != "" && a.online && a.server != nil && a.filePaneVisible(p) {
			if _, loaded := b.cache[b.dir]; !loaded && b.loading[b.dir] == nil && b.loadError[b.dir] == "" {
				a.loadDirectory(p, b.dir, true)
			}
		}
		list := func() {
			ui.Column(c).Fill().MinWidth(0).MinHeight(0).Gap(0).Children(func() { a.fileList(c, p, b); a.filePaneFooter(c, p, b) })
		}
		if p.treeHidden {
			list()
		} else {
			components.Split(c, &p.treeWidth, func() {
				ui.Column(c).Fill().MinWidth(0).MinHeight(0).Background(c.Theme().Background.Mix(c.Theme().Surface, .6)).Children(func() { a.directoryTree(c, p, b) })
			}, list).FillWidth().Grow(1).MinHeight(0)
		}
	})
	a.nativeFileDropTarget(c, pane, p, p.browser().dir)
	if pane.FocusWithin() {
		a.activeFilePane = p
	}
}

func (a *app) filePaneFooter(c *ui.Context, p *filePane, b *directoryBrowser) {
	text := filePaneCounts(b.cache[b.dir], b.chosen.Len())
	if _, loaded := b.cache[b.dir]; !loaded {
		text = ""
	}
	if b.loading[b.dir] != nil {
		if text != "" {
			text += " · "
		}
		text += tr(c, "正在读取…")
	}
	if b.loadError[b.dir] != "" {
		text = tr(c, "读取失败 · ") + reviewText(b.loadError[b.dir])
	}
	location := fileLocation{p.endpoint, b.dir, p.route}
	pending := a.pendingRemovals(location)
	ui.Row(c).FillWidth().MinHeight(28).Shrink(0).Padding(4, 8).Gap(8).AlignItems(ui.Center).Justify(ui.End).Children(func() {
		a.fileOpenFeedback(c, p, b.dir)
		a.backgroundEditorMenu(c, p.endpoint, p.route)
		if len(pending) > 0 {
			ui.Spinner(c).Size(14, 14).Shrink(0).Label(tr(c, "正在删除"))
			ui.Text(c, fmt.Sprintf(tr(c, "正在删除 %d 项…"), len(pending))).SingleLine().FontSize(11)
		} else if b.removeDir == b.dir && b.removeMessage != "" {
			ui.Text(c, b.removeMessage).SingleLine().MinWidth(0).Shrink(1).FontSize(11).Tooltip(b.removeMessage)
		}
		if a.directoryMutating(location) {
			ui.Spinner(c).Size(14, 14).Shrink(0).Label(tr(c, "正在处理文件…"))
			if b.moveFeedback == "" {
				ui.Text(c, tr(c, "正在处理文件…")).SingleLine().FontSize(11)
			}
		}
		if b.moveFeedback != "" {
			ui.Text(c, b.moveFeedback).SingleLine().MinWidth(0).Shrink(1).FontSize(11).
				TextColor(c.Theme().TextMuted).Tooltip(b.moveFeedback)
		}
		ui.Spacer(c).Grow(1).MinWidth(0)
		ui.Text(c, text).SingleLine().MinWidth(0).FontSize(11).TextColor(c.Theme().TextMuted).Tooltip(text)
		if b.chosen.Len() > 0 {
			blocked := a.busy
			if len(a.mutating) != 0 || len(a.removing) != 0 || a.saveTarget != "" || len(a.backgroundEditors) != 0 {
				for name := range b.chosen.All() {
					if a.fileChanging(location.child(name)) {
						blocked = true
						break
					}
				}
			}
			if components.Button(c, tr(c, "删除所选")).Disabled(blocked).Clicked() {
				a.fileOperation(p, "remove")
			}
		}
		if b.loadError[b.dir] != "" && components.Button(c, tr(c, "重试")).Clicked() {
			a.loadDirectory(p, b.dir, true)
		}
	})
}

func (a *app) fileLocationHeader(c *ui.Context, p *filePane) {
	choice, label := p.endpoint, a.endpointLabel(p.endpoint)
	if p.endpoint != "" && p.endpoint != localEndpoint {
		found := false
		for _, connection := range a.connections {
			if connection.ID == p.endpoint {
				found = true
				break
			}
		}
		if !found {
			label = reviewText(p.endpoint)
		}
	}
	tip, followLabel := label, tr(c, "文件来源跟随终端")
	if p.follow {
		choice = followTerminalEndpoint
		tip = tr(c, "跟随当前终端 · ") + reviewText(a.endpointName(p.endpoint))
	}
	if s := a.currentTerminal(); p.follow && s != nil && s.target.Kind == "docker-terminal" {
		followLabel = tr(c, "容器宿主机文件来源")
		tip = tr(c, "浏览容器所在 SSH 服务器的文件（宿主机） · ") + reviewText(a.endpointName(p.endpoint))
	}
	if route := a.sessionRouteLabel(c, p.route); route != "" {
		tip += " · " + route
	}
	height := min(float32(components.FileHeaderHeight), a.fileToolbarHeight())
	ui.Row(c).FillWidth().Height(height).Shrink(0).MinWidth(0).Children(func() {
		selectPane := ui.SelectBase(c, &choice)
		selectPane.Trigger.FillWidth().MinWidth(0).Height(height).
			Padding(0, 8).Gap(4).Justify(ui.Start).Label(a.paneSide(p) + tr(c, "文件位置")).Tooltip(tip).Children(func() {
			ui.Text(c, label).Grow(1).MinWidth(0).FontSize(components.BodyFont).SingleLine()
			if p.follow {
				ui.Icon(c, components.FollowIcon).Size(14, 14).Shrink(0).TextColor(c.Theme().TextMuted).Label(followLabel).Tooltip(tip)
			}
			ui.Icon(c, components.ChevronDownIcon).Size(12, 12).Shrink(0).TextColor(c.Theme().TextMuted)
		})
		selectPane.Popup(func(panel ui.Element) {
			panel.MinWidth(180).Padding(4).Background(c.Theme().Surface).Border(1, c.Theme().Border)
			selectPane.Item(followTerminalEndpoint).Padding(6, 10).Children(func() { ui.Text(c, tr(c, "跟随当前终端")) })
			selectPane.Item(localEndpoint).Padding(6, 10).Children(func() { ui.Text(c, tr(c, "本机")) })
			for _, host := range a.connections {
				selectPane.Item(host.ID).Padding(6, 10).Children(func() { ui.Text(c, reviewText(host.Name)) })
			}
		})
		if selectPane.Trigger.Changed() {
			a.chooseFileEndpoint(p, choice)
			b := p.browser()
			if _, loaded := b.cache[b.dir]; !loaded {
				a.loadDirectory(p, b.dir, true)
			}
		}
	})
}

func (a *app) fileList(c *ui.Context, p *filePane, b *directoryBrowser) {
	a.validateFileContextPopup(p)
	endpoint, dir := p.endpoint, b.dir
	if _, loaded := b.cache[dir]; !loaded && b.loading[dir] != nil {
		// The placeholder takes the list's slot, so MyGo keeps the list's
		// focus on it and hands it back with the rows. Being focusable with
		// the parent-folder key, it lets the keyboard leave a slow folder.
		status := ui.Column(c).Fill().MinHeight(0).Center().Gap(10).Padding(16).Label(tr(c, "文件夹加载状态")).Focusable().FocusRing(false)
		status.Children(func() {
			ui.Spinner(c).Size(24, 24)
			ui.Text(c, tr(c, "正在读取文件夹…")).FontSize(12)
			ui.Text(c, reviewText(dir)).FillWidth().SingleLine().TextAlign(ui.Center).FontSize(12).TextColor(c.Theme().TextMuted)
			// A slow or stuck folder must not trap the pane: cancelling lands
			// on the usual retry / parent view, and the parent is one click.
			ui.Row(c).Gap(8).Children(func() {
				if components.Button(c, tr(c, "取消读取")).Clicked() {
					if pending := b.loading[dir]; pending != nil {
						pending.cancel()
						delete(b.loading, dir)
						b.loadError[dir] = tr(nil, "已取消读取")
					}
				}
				if components.Button(c, tr(c, "上一级")).Clicked() {
					a.navigateDirectory(p, parentDir(endpoint == localEndpoint, dir))
				}
			})
		})
		if status.Shortcut(ui.Alt, ui.KeyUp) {
			a.navigateDirectory(p, parentDir(endpoint == localEndpoint, dir))
		}
		return
	}
	if message := b.loadError[dir]; message != "" {
		// The pane states the refusal itself: no stale rows, and the retry sits
		// where the files would be.
		ui.Column(c).Fill().MinHeight(0).AlignItems(ui.Center).Justify(ui.Center).Gap(10).Padding(16).Children(func() {
			ui.Text(c, reviewText(message)).FillWidth().MaxLines(3).FontSize(12).TextAlign(ui.Center).TextColor(c.Theme().TextMuted)
			if components.Button(c, tr(c, "重试")).Clicked() {
				a.loadDirectory(p, dir, false)
			}
			if components.Button(c, tr(c, "上一级")).Clicked() {
				a.navigateDirectory(p, parentDir(endpoint == localEndpoint, dir))
			}
		})
		return
	}
	fs := b.displayedFiles()
	target := a.fileTarget(endpoint, b.route, b)
	b.table.Selected, b.table.Selection = &b.selected, &b.chosen
	b.table.Sort = &b.fileSort
	b.table.DragRows = func(rows []int) any {
		files := make([]sshdata.File, len(rows))
		for i, row := range rows {
			files[i] = fs[row]
		}
		return fileDrag{endpoint: endpoint, dir: dir, files: files, browser: b, target: target}
	}
	b.table.MenuKeepsSelection = true
	// The modified column follows the room the list actually has: a wide
	// bottom dock shows it, a narrow card or right dock leaves it to the
	// name. Before the first layout, the container's usual size decides.
	showModified := a.fileExpanded || a.toolsWin.rendering || a.filesTabSelected || a.renderingWorkspaceTool != nil && a.renderingWorkspaceTool.kind == toolFiles
	if b.tableWidth > 0 {
		showModified = b.tableWidth >= components.FileListModifiedMinWidth
	}
	table := components.FileList(c, &b.table, len(fs), func(i int) components.FileEntry {
		f := fs[i]
		loading := a.editorRead != nil && a.editorRead.loading && a.editorRead.target.host == endpoint && a.editorRead.name == joinPath(endpoint == localEndpoint, dir, f.Name)
		return components.FileEntry{ID: f.Name, Name: reviewText(f.Name), Directory: f.Directory, Bytes: uint64(max(f.Size, 0)), Modified: f.Modified, Loading: loading}
	}, components.FileListOptions{Label: a.paneSide(p) + tr(c, "文件列表"), ShowModified: showModified, Width: &b.tableWidth, Decorate: func(cell ui.Element, i, col int) {
		f := fs[i]
		a.fileCellContextMenu(c, cell, p, b, dir, f.Name, i, col)
		target := dir
		if f.Directory {
			target = joinPath(endpoint == localEndpoint, dir, f.Name)
		}
		a.fileDropTarget(c, cell, p, target)
	}})
	// The table moves the keyboard cursor, including page-sized moves. Use
	// the same filename anchor as Shift-click to resolve the visible range.
	table.ObserveInput(func(event ui.InputEvent) {
		if event.Kind == ui.InputText {
			b.rangeAnchor = ""
		}
		if event.Kind != ui.InputKeyDown {
			return
		}
		switch event.Key {
		case ui.KeyUp, ui.KeyDown, ui.KeyHome, ui.KeyEnd, ui.KeyPageUp, ui.KeyPageDown:
			b.keyRange = event.Mods == ui.Shift
			if b.keyRange {
				b.rememberRangeAnchor()
			} else {
				b.rangeAnchor = ""
			}
		case ui.KeyA, ui.KeySpace:
			b.rangeAnchor = ""
		}
	})
	if b.keyRange {
		b.keyRange = false
		b.selectFileRange(b.selected, false)
	}
	table.ContextMenu(a.workspaceBoundMenu(func(m *ui.Menu) { a.directoryContextMenu(m, p, b, dir) }))
	a.fileDropTarget(c, table, p, dir)
	if p.focusList && b.table.Focus(c) {
		p.focusList = false
	}
	if table.Submitted() {
		a.openPaneFile(p)
	}
	if b.table.Shortcut(c, 0, ui.KeyF5) {
		a.loadDirectory(p, dir, true)
	}
	if b.table.Shortcut(c, ui.Alt, ui.KeyUp) {
		a.navigateDirectory(p, parentDir(endpoint == localEndpoint, dir))
	}
	if b.table.Shortcut(c, 0, ui.KeyF2) {
		a.fileOperation(p, "rename")
	}
	if b.table.Shortcut(c, 0, ui.KeyDelete) || b.table.Shortcut(c, 0, ui.KeyBackspace) || b.table.Shortcut(c, ui.Cmd, ui.KeyBackspace) {
		a.fileOperation(p, "remove")
	}
}

func (b *directoryBrowser) rememberRangeAnchor() {
	if _, ok := b.filesByName[b.rangeAnchor]; !ok && b.selected >= 0 && b.selected < len(b.fileRows) {
		b.rangeAnchor = b.fileRows[b.selected].Name
	}
}

func (b *directoryBrowser) selectFileRange(row int, keep bool) {
	if row < 0 || row >= len(b.fileRows) {
		return
	}
	start, ok := b.filesByName[b.rangeAnchor]
	if !ok {
		start, b.rangeAnchor = row, b.fileRows[row].Name
	}
	if !keep {
		b.chosen.Clear()
	}
	for _, file := range b.fileRows[min(start, row) : max(start, row)+1] {
		b.chosen.Add(file.Name)
	}
	b.table.Choose(row)
}

func (a *app) otherPane(p *filePane) *filePane {
	panes := a.fileLayout.panes()
	if len(panes) == 2 {
		if panes[0] == p {
			return panes[1]
		}
		if panes[1] == p {
			return panes[0]
		}
	}
	return nil
}

func (a *app) fileContextMenu(m *ui.Menu, p *filePane, dir string, files []sshdata.File) {
	a.fileContextActions(&fileMenu{native: m}, p, dir, files)
}

func (a *app) fileContextActions(m *fileMenu, p *filePane, dir string, files []sshdata.File) {
	// Capture a pane containing the original browser: a later terminal switch
	// cannot redirect a menu action or an outstanding confirmation.
	endpoint := p.endpoint
	source := p.snapshot()
	if m.Item(tr(nil, "打开 / 编辑")).Disabled(len(files) != 1).Chosen() {
		a.openEntries(source, dir, files)
	}
	other := a.otherPane(p)
	can := other != nil && endpoint != "" && other.endpoint != "" && (endpoint == localEndpoint) != (other.endpoint == localEndpoint)
	for _, f := range files {
		if f.Directory && endpoint == localEndpoint {
			can = false
		}
	}
	if endpoint != "" && endpoint != localEndpoint && m.Item(tr(nil, "下载到本机…")).Disabled(len(files) == 0).Chosen() {
		a.promptDownload(a.fileTarget(endpoint, source.route, source.browser()), dir, files)
	}
	label := tr(nil, "上传到另一栏")
	if endpoint != localEndpoint {
		label = tr(nil, "下载到另一栏")
	}
	if len(a.fileLayout.panes()) <= 2 {
		if m.Item(label).Disabled(!can || len(files) == 0).Chosen() {
			a.transferPaneEntries(source, dir, files, other, other.browser().dir)
		}
	} else {
		m.Submenu(tr(nil, "传输到窗口"), func(m *fileMenu) {
			for _, destination := range a.fileLayout.panes() {
				if destination == p {
					continue
				}
				valid := validDrop(endpoint, destination.endpoint) && len(files) > 0
				for _, file := range files {
					valid = valid && (!file.Directory || endpoint != localEndpoint)
				}
				label := a.filePaneLabel(destination) + " · " + a.endpointName(destination.endpoint) + " · " + destination.browser().dir
				if m.Item(reviewText(label)).Disabled(!valid).Chosen() {
					a.transferPaneEntries(source, dir, files, destination, destination.browser().dir)
				}
			}
		})
	}
	m.Separator()
	a.fileMutationActions(m, source, dir, files, false)
	m.Separator()
	a.directoryMenuActions(m, source, dir)
	m.Separator()
	a.fileFollowActions(m, p)
}

func (a *app) fileMutationMenu(m *ui.Menu, source *filePane, dir string, files []sshdata.File, root bool) {
	a.fileMutationActions(&fileMenu{native: m}, source, dir, files, root)
}

func (a *app) fileMutationActions(m *fileMenu, source *filePane, dir string, files []sshdata.File, root bool) {
	if m.Item(tr(nil, "重命名 / 移动")).Disabled(root || len(files) != 1).Chosen() {
		a.fileOperationAt(source, dir, files, "rename")
	}
	if m.Item(tr(nil, "权限 / 属性")).Disabled(len(files) != 1).Chosen() {
		a.fileOperationAt(source, dir, files, "chmod")
	}
	if m.Item(tr(nil, "删除")).Disabled(root || len(files) == 0 || a.removalBlocked(fileLocation{source.endpoint, dir, source.route}, files)).Chosen() {
		a.fileOperationAt(source, dir, files, "remove")
	}
}

func (a *app) treeContextMenu(m *ui.Menu, p *filePane, b *directoryBrowser, dir string) {
	endpoint := p.endpoint
	source := p.snapshot()
	local := endpoint == localEndpoint
	parent := parentDir(local, dir)
	if m.Item(tr(nil, "打开文件夹")).Chosen() {
		a.navigateDirectory(source, dir)
	}
	if !local && parent != dir && m.Item(tr(nil, "下载到本机…")).Chosen() {
		a.promptDownload(a.fileTarget(endpoint, b.route, b), parent, []sshdata.File{{Name: path.Base(dir), Directory: true}})
	}
	m.Separator()
	if parent == dir {
		if m.Item(tr(nil, "权限 / 属性")).Chosen() {
			a.openFileProperties(source, dir)
		}
		m.Item(tr(nil, "重命名 / 移动")).Disabled(true)
		m.Item(tr(nil, "删除")).Disabled(true)
	} else {
		a.fileMutationMenu(m, source, parent, []sshdata.File{{Name: baseName(local, dir), Directory: true}}, false)
	}
	m.Separator()
	a.directoryActions(m, source, dir)
	m.Separator()
	a.fileFollowMenu(m, p)
}

func (a *app) openEntries(p *filePane, dir string, files []sshdata.File) {
	if len(files) != 1 {
		return
	}
	if files[0].Directory {
		a.navigateDirectory(p, joinPath(p.endpoint == localEndpoint, dir, files[0].Name))
		return
	}
	name, endpoint := joinPath(p.endpoint == localEndpoint, dir, files[0].Name), p.endpoint
	a.openFileDocument(fileLocation{endpoint, name, p.route}, a.fileTarget(endpoint, p.route, p.browser()))
}

func (a *app) directoryContextMenu(m *ui.Menu, p *filePane, b *directoryBrowser, dir string) {
	if m.Item(tr(nil, "打开文件夹")).Chosen() {
		a.navigateDirectory(p, dir)
	}
	a.directoryActions(m, p, dir)
	m.Separator()
	a.fileFollowMenu(m, p)
}

func (a *app) fileFollowMenu(m *ui.Menu, p *filePane) {
	a.fileFollowActions(&fileMenu{native: m}, p)
}

func (a *app) fileFollowActions(m *fileMenu, p *filePane) {
	if m.Item(tr(nil, "跟随当前终端")).Checked(p.follow).Chosen() {
		if p.follow {
			p.follow = false
		} else {
			a.chooseFileEndpoint(p, followTerminalEndpoint)
		}
	}
}

func (a *app) directoryActions(m *ui.Menu, p *filePane, dir string) {
	a.directoryMenuActions(&fileMenu{native: m}, p, dir)
}

func (a *app) directoryMenuActions(m *fileMenu, p *filePane, dir string) {
	if m.Item(tr(nil, "新建文件夹")).Disabled(p.endpoint == "").Chosen() {
		a.fileOperationAt(p, dir, nil, "mkdir")
	}
	if m.Item(tr(nil, "新建文本文件")).Disabled(p.endpoint == "").Chosen() {
		a.fileOperationAt(p, dir, nil, "new")
	}
	m.Separator()
	if m.Item(tr(nil, "刷新")).Disabled(p.endpoint == "").Chosen() {
		a.loadDirectory(p, dir, dir == p.browser().dir)
	}
	if m.Item(tr(nil, "上一级")).Disabled(parentDir(p.endpoint == localEndpoint, dir) == dir).Chosen() {
		a.navigateDirectory(p, parentDir(p.endpoint == localEndpoint, dir))
	}
}

type fileDrag struct {
	endpoint, dir string
	files         []sshdata.File
	browser       *directoryBrowser
	target        fileTarget
}

func (a *app) fileDropTarget(c *ui.Context, e ui.Element, p *filePane, dir string) {
	a.nativeFileDropTarget(c, e, p, dir)
	a.internalFileDropTarget(c, e, p, dir, true)
}

func (a *app) internalFileDropTarget(c *ui.Context, e ui.Element, p *filePane, dir string, allowTransfer bool) {
	if d, ok := ui.DragOver[fileDrag](e); ok {
		if a.canMoveDroppedFiles(d, p, dir) {
			e.Border(1, c.Theme().Focus).Background(c.Theme().Focus.Alpha(0.12))
		} else if allowTransfer && validDrop(d.endpoint, p.endpoint) {
			e.Background(c.Theme().Accent.Alpha(0.14))
		}
	}
	if d, ok := ui.Drop[fileDrag](e); ok {
		if a.canMoveDroppedFiles(d, p, dir) {
			a.moveDroppedFiles(d, p, dir)
		} else if allowTransfer && validDrop(d.endpoint, p.endpoint) {
			target := d.target
			if d.endpoint == localEndpoint {
				target = a.fileTarget(p.endpoint, p.route, p.browser())
			}
			a.transferEntries(d.endpoint, d.dir, d.files, p.endpoint, dir, target)
		}
	}
}

func validDrop(from, to string) bool {
	return from != "" && to != "" && (from == localEndpoint) != (to == localEndpoint)
}

func (a *app) cancelDirectoryLoads() {
	for _, p := range a.allFilePanes() {
		cancelPaneLoads(p)
	}
}

func cancelPaneLoads(p *filePane) {
	if p == nil {
		return
	}
	for _, b := range p.states {
		for _, request := range b.loading {
			request.cancel()
		}
		clear(b.loading)
	}
}
