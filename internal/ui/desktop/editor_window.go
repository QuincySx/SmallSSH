package desktop

import (
	"bytes"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"sshclient/internal/ui/desktop/components"
)

// The close request and final close are separate: a native close must first
// pass the same unsaved-document check as the toolbar action.
type editorWindowFactory func(mygo.WindowOptions, func(), func()) toolsWindow

// Close after confirmation must bypass the native close-request hook.
type nativeEditorWindow struct{ *mygo.Window }

func (w nativeEditorWindow) Close() { w.Destroy() }

func editorBufferText(buffer *editor.Buffer) string {
	var out bytes.Buffer
	_, _ = buffer.WriteTo(&out) // bytes.Buffer writes cannot fail.
	return out.String()
}

func editorBufferSize(buffer *editor.Buffer) int {
	// MyGo preserves per-line endings, including mixed CRLF/LF files.
	n, _ := buffer.WriteTo(io.Discard)
	return int(n)
}

func (a *app) editorPathParts() (string, string) {
	if a.editLocal {
		return filepath.Base(a.editPath), filepath.Dir(a.editPath)
	}
	return path.Base(a.editPath), path.Dir(a.editPath)
}

func (a *app) refreshEditorWindowTitle() {
	if a.editorWin.handle != nil {
		name, _ := a.editorPathParts()
		a.editorWin.setTitle(name)
	}
}

func (a *app) editorWindowFocused() bool {
	return a.editorWin.focused()
}

func (a *app) openEditorWindow() {
	factory := a.newEditorWindow
	if factory == nil {
		if a.win == nil {
			return
		}
		factory = func(options mygo.WindowOptions, requestClose, closed func()) toolsWindow {
			w := mygo.NewWindow(options)
			w.OnClose(func(e *mygo.CloseEvent) { e.PreventDefault(); requestClose() })
			w.OnClosed(closed)
			return nativeEditorWindow{w}
		}
	}
	a.editorWin.focusRequested = true
	if a.editorWin.handle != nil {
		a.refreshEditorWindowTitle()
		a.showPresenceWindow(a.editorWin.handle)
		a.editorWin.handle.Invalidate()
		return
	}
	sequence, ok := a.editorWin.begin()
	if !ok {
		return
	}
	a.spawnWindow(&a.editorWin, windowSpawn{sequence: sequence,
		wanted: func() bool { return a.editPath != "" },
		build: func() toolsWindow {
			name, _ := a.editorPathParts()
			options := mygo.WindowOptions{Title: name, Width: 900, Height: 680,
				MinWidth: 560, MinHeight: 360, Hidden: true, Content: ui.View(a.editorWindowView)}
			applyHiddenWindowChrome(&options, runtime.GOOS)
			return factory(options, func() {
				if a.editorWin.isCurrent(sequence) {
					restore := a.editorWin.enterRender()
					a.closeEditor()
					restore()
				}
			}, func() {
				if a.editorWin.isCurrent(sequence) {
					a.editorWin.handle = nil
				}
			})
		},
		failed: func() bool {
			a.status = tr(nil, "无法打开编辑器窗口")
			return true
		}})
}

func (a *app) closeEditorWindow() {
	destroyWindow(a.editorWin.release())
}

func (a *app) editorWindowView(c *ui.Context) {
	defer a.editorWin.enterRender()()
	c.SetZoom(a.viewZoom())
	components.ApplyTheme(c, false)
	if a.edit == nil || a.editPath == "" {
		return
	}
	name, dir := a.editorPathParts()
	components.WindowFrame(c, components.WindowFrameOptions{
		Title:         reviewText(name),
		Target:        a.endpointName(a.editHost) + " · " + reviewText(dir),
		Close:         a.closeEditor,
		CloseDisabled: a.editorSaving == a.edit,
		Actions: func() {
			disabled := a.editorRead != nil || a.busy || a.editorSaving == a.edit || !a.edit.Buffer.Modified()
			if components.SVGButton(c, components.SaveIcon, tr(c, "保存")).Disabled(disabled).Clicked() {
				a.saveEditor()
			}
			components.SVGButton(c, components.MoreIcon, tr(c, "编辑操作")).Menu(func(m *ui.Menu) {
				if m.Item(tr(c, "另存为")).Disabled(a.editorRead != nil || a.busy).Chosen() {
					a.saveEditorAs()
				}
			})
		},
		Footer: func() {
			if a.status != "" {
				ui.Text(c, reviewText(a.status)).FillWidth().Padding(3, 10).SingleLine().FontSize(11).TextColor(c.Theme().TextMuted)
			}
			if a.editorRead != nil {
				return
			}
			pos := a.edit.CursorPos()
			ending := "LF"
			if a.edit.Buffer.LineEnding() == "\r\n" {
				ending = "CRLF"
			}
			ui.Row(c).FillWidth().Padding(5, 10).Gap(12).Children(func() {
				ui.Text(c, fmt.Sprintf(tr(c, "%d 行 · 第 %d 行，第 %d 列"), a.edit.Buffer.LineCount(), pos.Line+1, pos.Col+1)).FontSize(11).TextColor(c.Theme().TextMuted)
				ui.Spacer(c).Grow(1)
				ui.Text(c, fmt.Sprintf("UTF-8 · %s · %d B", ending, editorBufferSize(a.edit.Buffer))).FontSize(11).TextColor(c.Theme().TextMuted)
			})
		},
	}, func() {
		if a.editorRead != nil {
			a.editorReadView(c, a.editorRead)
		} else {
			view := editor.View(c, a.edit).FillWidth().Grow(1).MinHeight(0).Label(tr(c, "文件编辑器"))
			if a.editorWin.focusRequested {
				view.Focus()
				a.editorWin.focusRequested = false
			}
			if view.Shortcut(ui.Cmd, ui.KeyS) {
				a.saveEditor()
			}
		}
		a.promptForHost(c, dialogHostEditor)
	})
}
