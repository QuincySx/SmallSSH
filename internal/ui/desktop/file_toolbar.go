package desktop

import (
	"github.com/egoist/mygo/ui"
	"sshclient/internal/ui/desktop/components"
)

var fileLocalIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="3" width="18" height="13" rx="2"/><path d="M8 21h8m-4-5v5"/></svg>`))

func (a *app) fileToolbarHeight() float32 {
	if a.renderingWorkspaceTool != nil {
		return components.CanvasToolBarHeight
	}
	return components.ToolHeaderHeight
}

func (a *app) fileToolbar(c *ui.Context, p *filePane, width float32) {
	b := p.browser()
	if width <= 0 {
		// On the first frame the pane has no previous bounds yet.
		width, _ = c.Size()
	}
	compact := width > 0 && width < 720
	tiny := width > 0 && width < 260
	height := a.fileToolbarHeight()
	ui.Row(c).FillWidth().Height(height).Shrink(0).MinWidth(0).Padding(0, components.ToolInset).Gap(2).AlignItems(ui.Center).Children(func() {
		sourceWidth := float32(144)
		if compact {
			sourceWidth = min(112, max(48, width*.25))
		}
		ui.Column(c).Width(sourceWidth).Shrink(0).MinWidth(0).Children(func() { a.fileLocationHeader(c, p) })
		input := ui.TextInput(c, &b.address).Grow(1).MinWidth(28).Height(min(30, height)).Padding(4, 7).FontSize(components.BodyFont).
			Background(ui.Transparent).Border(1, ui.Transparent).Label(a.paneSide(p) + tr(c, "目录路径")).Tooltip(tr(c, "输入目录路径，按 Enter 打开"))
		if input.Submitted() {
			a.navigateDirectory(p, b.address)
		}
		if p.endpoint != localEndpoint {
			panes := a.fileLayout.panes()
			hasLocal := false
			for _, pane := range panes {
				if pane.endpoint == localEndpoint {
					hasLocal = true
					break
				}
			}
			if components.SVGButton(c, fileLocalIcon, tr(c, "显示本机文件")).Size(28, 28).Shrink(0).
				Disabled(len(panes) >= maxFilePanes && !hasLocal).Clicked() {
				a.showLocalFileWindow(p)
			}
		}
		if !tiny && components.SVGButton(c, components.FolderTreeIcon, tr(c, "显示或隐藏目录树")).Size(28, 28).Shrink(0).Clicked() {
			p.treeHidden = !p.treeHidden
		}
		if !compact {
			parent := parentDir(p.endpoint == localEndpoint, b.dir)
			up := components.SVGButton(c, components.UpIcon, tr(c, "上一级")).Size(28, 28).Shrink(0).
				Disabled(p.endpoint == "" || parent == b.dir)
			a.internalFileDropTarget(c, up, p, parent, false)
			if up.Clicked() {
				a.navigateDirectory(p, parent)
			}
		}
		if components.SVGButton(c, components.RefreshIcon, a.paneSide(p)+tr(c, "刷新目录")).Size(28, 28).Shrink(0).
			Disabled(p.endpoint == "" || b.loading[b.dir] != nil).Clicked() {
			a.loadDirectory(p, b.dir, true)
		}
		if !compact {
			if components.SVGButton(c, components.FolderPlusIcon, tr(c, "新建文件夹")).Size(28, 28).Shrink(0).Disabled(a.busy || p.endpoint == "").Clicked() {
				a.fileOperationAt(p, b.dir, nil, "mkdir")
			}
			if components.SVGButton(c, components.UploadIcon, tr(c, "上传文件")).Size(28, 28).Shrink(0).Disabled(a.uploadPickerOpen || p.endpoint == "" || p.endpoint == localEndpoint).Clicked() {
				a.promptPaneUpload(p)
			}
			entries := chosenFiles(b)
			if components.SVGButton(c, components.DownloadIcon, tr(c, "下载到本机…")).Size(28, 28).Shrink(0).Disabled(a.busy || p.endpoint == "" || p.endpoint == localEndpoint || len(entries) == 0).Clicked() {
				a.promptDownload(a.fileTarget(p.endpoint, p.route, b), b.dir, entries)
			}
		}
		components.SVGButton(c, components.MoreIcon, a.paneSide(p)+tr(c, "文件窗口菜单")).Key("file-window-menu").Size(28, 28).Shrink(0).Menu(func(m *ui.Menu) {
			a.activeFilePane = p
			a.fileContextMenu(m, p, b.dir, chosenFiles(b))
			if p.endpoint != "" && p.endpoint != localEndpoint {
				m.Separator()
				if m.Item(tr(c, "上传文件")).Disabled(a.uploadPickerOpen).Chosen() {
					a.promptPaneUpload(p)
				}
				if m.Item(tr(c, "上传文件夹")).Disabled(a.uploadPickerOpen).Chosen() {
					a.promptPaneUploadFolder(p)
				}
			}
			m.Separator()
			if b.tableWidth > 0 && b.tableWidth < components.FileListModifiedMinWidth {
				m.Submenu(tr(c, "按修改时间排序"), func(sortMenu *ui.Menu) {
					for _, desc := range []bool{false, true} {
						label := tr(c, "升序")
						if desc {
							label = tr(c, "降序")
						}
						order := ui.SortOrder{Column: "modified", Descending: desc}
						if sortMenu.Item(label).Checked(b.fileSort == order).Chosen() {
							b.fileSort = order
							b.table.ScrollTo(0, ui.Start)
						}
					}
				})
			}
			if m.Item(tr(c, "显示或隐藏目录树")).Checked(!p.treeHidden).Chosen() {
				p.treeHidden = !p.treeHidden
			}
			a.fileWindowsMenu(m, p)
		})
	})
}
