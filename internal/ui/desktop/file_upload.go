package desktop

import (
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func (a *app) canUploadTo(p *filePane) bool {
	return a.online && a.transfers != nil && p.endpoint != "" && p.endpoint != localEndpoint
}

func (a *app) promptPaneUpload(p *filePane) {
	parent := a.win
	if a.toolsWindowFocused() {
		if window, ok := a.toolsWin.handle.(*mygo.Window); ok {
			parent = window
		}
	}
	a.selectPaneUpload(p, func() ([]string, error) { return chooseUpload(parent) })
}

func (a *app) promptPaneUploadFolder(p *filePane) {
	parent := a.win
	if a.toolsWindowFocused() {
		if window, ok := a.toolsWin.handle.(*mygo.Window); ok {
			parent = window
		}
	}
	a.selectPaneUpload(p, func() ([]string, error) { return chooseUploadFolder(parent) })
}

func (a *app) selectPaneUpload(p *filePane, pick func() ([]string, error)) {
	if !a.canUploadTo(p) || a.uploadPickerOpen {
		return
	}
	// Keep the destination and its route from the original pane. A native
	// dialog must run outside the render callback.
	b := p.browser()
	target, dir := a.fileTarget(p.endpoint, p.route, b), b.dir
	a.work(&a.uploadPickerOpen, func() (func(), error) {
		files, err := pick()
		return func() { a.queueUploadPaths(target, dir, files) }, err
	})
}

func (a *app) nativeFileDropTarget(c *ui.Context, element ui.Element, p *filePane, dir string) {
	if !a.canUploadTo(p) {
		return
	}
	if element.FileDragOver() {
		element.Border(1, c.Theme().Accent)
	}
	if paths := element.DroppedFiles(); len(paths) > 0 {
		a.queueUploadPaths(a.fileTarget(p.endpoint, p.route, p.browser()), dir, paths)
	}
}

func (a *app) queueUploadPaths(target fileTarget, dir string, paths []string) {
	if len(paths) == 0 {
		return
	}
	items := make([]fileTransferItem, 0, len(paths))
	for _, source := range paths {
		items = append(items, fileTransferItem{name: filepath.Base(source), source: source})
	}
	a.queueFileTransfers(target, "upload", dir, items)
}
