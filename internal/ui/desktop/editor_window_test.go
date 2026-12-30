package desktop

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"sshclient/internal/model/sshdata"
)

func TestEditorWindowCloseAndStaleCallbacks(t *testing.T) {
	a := &app{}
	var windows []*fakeToolsWindow
	var requests []func()
	a.newEditorWindow = func(options mygo.WindowOptions, request, closed func()) toolsWindow {
		w := &fakeToolsWindow{options: options, onClosed: closed}
		windows = append(windows, w)
		requests = append(requests, request)
		return w
	}
	a.installEditor(localEndpoint, "/tmp/first.txt", "first", "")
	if len(windows) != 1 || !windows[0].options.Hidden || windows[0].shown != 1 || a.editShown {
		t.Fatal("document did not open in an independent window")
	}
	old := windows[0]
	a.edit.Buffer.Set("changed")
	requests[0]()
	if !a.prompt.open || a.editPath == "" || old.hidden != 0 {
		t.Fatal("dirty close did not request confirmation")
	}
	a.prompt.open = false
	a.edit.Buffer.MarkSaved()
	requests[0]()
	if a.editPath != "" || old.hidden != 1 {
		t.Fatal("clean close request did not close the document")
	}
	a.installEditor(localEndpoint, "/tmp/second.txt", "second", "")
	old.finishPendingUpdates()
	requests[0]()
	if len(windows) != 2 || a.editorWin.handle != windows[1] || a.editPath != "/tmp/second.txt" {
		t.Fatal("stale window callback closed replacement document")
	}
}

func TestEditorWindowDefersCreationAndCancelsPending(t *testing.T) {
	var queued []func()
	a := &app{dispatch: func(fn func()) { queued = append(queued, fn) }}
	created := 0
	a.newEditorWindow = func(options mygo.WindowOptions, request, closed func()) toolsWindow {
		created++
		return &fakeToolsWindow{options: options, onClosed: closed}
	}
	a.installEditor(localEndpoint, "/tmp/pending.txt", "", "")
	if len(queued) != 1 || created != 0 || !a.editorWin.pending {
		t.Fatal("window creation was not deferred")
	}
	a.closeEditor()
	queued[0]()
	if created != 0 || a.editorWin.pending {
		t.Fatal("closed document created a delayed window")
	}
}

func TestLocalEditorSavePreservesCRLF(t *testing.T) {
	file := filepath.Join(t.TempDir(), "lines.txt")
	original := "one\r\ntwo\r\n"
	if err := os.WriteFile(file, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	updates := make(chan func(), 4)
	a := &app{ctx: context.Background(), dispatch: func(fn func()) { updates <- fn }}
	a.installEditor(localEndpoint, file, original, textHash([]byte(original)))
	a.edit.Buffer.Set("changed\ntwo\n")
	a.saveEditorFile(file, false)
	if a.saveTarget == "" {
		t.Fatal("local save did not protect the document while in flight")
	}
	select {
	case fn := <-updates:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("save did not complete")
	}
	got, err := os.ReadFile(file)
	if err != nil || string(got) != "changed\r\ntwo\r\n" || a.edit.Buffer.Modified() || a.saveTarget != "" {
		t.Fatalf("saved bytes %q, error %v, modified %v", got, err, a.edit.Buffer.Modified())
	}
}

func TestEditorSaveAllowsImmediateCloseAndKeepsFailedDraft(t *testing.T) {
	for _, fail := range []bool{false, true} {
		dir := t.TempDir()
		name := filepath.Join(dir, "notes.txt")
		disk := "original"
		if fail {
			disk = "changed externally"
		}
		if err := os.WriteFile(name, []byte(disk), 0600); err != nil {
			t.Fatal(err)
		}
		updates := make(chan func(), 8)
		a := &app{ctx: context.Background(), dispatch: func(fn func()) { updates <- fn }}
		p := newFilePane(localEndpoint, false)
		file := []sshdata.File{{Name: "notes.txt"}}
		a.applyDirectory(p.browser(), true, dir, file, p.browser().seq, true)
		windows := fakeEditorFactory(a)
		a.installEditor(localEndpoint, name, "original", textHash([]byte("original")))
		pumpFileUpdates(t, updates, func() bool { return len(*windows) == 1 })
		doc := a.edit
		doc.Insert("edited ")
		ed := ui.NewTester(a.editorWindowView, 560, 360)
		if err := ed.Click("保存"); err != nil {
			t.Fatal(err)
		}
		if _, ok := ed.Find("正在保存"); !ok || !ed.HasText("正在保存…") {
			t.Fatal("editor did not render progress before completion", ed.Texts())
		}
		if err := ed.Click("关闭"); err != nil {
			t.Fatal(err)
		}
		if a.editorWin.handle != nil || (*windows)[0].hidden != 1 || a.edit != doc || a.saveTarget == "" {
			t.Fatal("closing did not dismiss the window while retaining the write")
		}
		list := ui.NewTester(func(c *ui.Context) { a.browserPane(c, p) }, 700, 440)
		if !list.HasText("正在保存 · notes.txt") {
			t.Fatal("pending save missing in the file pane", list.Texts())
		}
		pumpFileUpdates(t, updates, func() bool { return a.saveTarget == "" })
		list.Frame()
		got, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if !fail {
			if string(got) != "edited original" || a.editPath != "" || a.editorWin.handle != nil {
				t.Fatal("successful background write did not finish quietly", string(got), a.editPath)
			}
			continue
		}
		if string(got) != disk || !list.HasText("保存失败 · notes.txt") || a.edit != doc || !doc.Buffer.Modified() || a.editorWin.handle != nil {
			t.Fatal("failed write did not retain the draft beside its file", string(got), list.Texts())
		}
		a.openEntries(p, dir, file)
		pumpFileUpdates(t, updates, func() bool { return len(*windows) == 2 })
		ed = ui.NewTester(a.editorWindowView, 560, 360)
		if a.edit != doc || a.editorRead != nil || !ed.HasText(a.editorSaveError) || editorBufferText(a.edit.Buffer) != "edited original" {
			t.Fatal("reopening did not recover the draft and its error", ed.Texts())
		}
		a.saveEditorFile(filepath.Join(dir, "recovered.txt"), true)
		pumpFileUpdates(t, updates, func() bool { return a.saveTarget == "" })
		if a.editorSaveError != "" || a.edit != doc || a.editorWin.handle == nil || doc.Buffer.Modified() {
			t.Fatal("retry did not clear the error and preserve the reopened window")
		}
	}
}

func TestUndoDuringBackgroundWriteUsesNewDiskBaseline(t *testing.T) {
	file := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(file, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	updates := make(chan func(), 4)
	a := &app{ctx: context.Background(), dispatch: func(fn func()) { updates <- fn }}
	a.installEditor(localEndpoint, file, "original", textHash([]byte("original")))
	a.edit.Insert("updated ")
	a.saveEditor()
	a.edit.Buffer.Undo()
	a.closeEditor()
	pumpFileUpdates(t, updates, func() bool { return a.saveTarget == "" })
	if got, err := os.ReadFile(file); err != nil || string(got) != "updated original" || a.editPath != file || !a.editorModified() {
		t.Fatal("undo lost the draft after a concurrent save", string(got), err, a.editPath)
	}
	a.openEditorWindow()
	a.closeEditor()
	if !a.prompt.open {
		t.Fatal("recovered draft could be discarded without asking")
	}
	a.dismissPrompt()
	a.edit.Buffer.Redo()
	if a.editorModified() {
		t.Fatal("returning to the saved bytes kept an unsaved-change warning")
	}
}
