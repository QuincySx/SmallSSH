package desktop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/model/sshdata"
)

func nextFileUpdate(t *testing.T, queue <-chan func()) func() {
	t.Helper()
	select {
	case fn := <-queue:
		return fn
	case <-time.After(5 * time.Second):
		t.Fatal("file operation did not post a result")
		return nil
	}
}

func TestBackgroundSavesFinishIndependentlyAndRecoverOriginalDraft(t *testing.T) {
	for _, conflict := range []bool{true, false} {
		dir := t.TempDir()
		first, second := filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")
		original := "original"
		if conflict {
			original = "external change"
		}
		if err := os.WriteFile(first, []byte(original), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(second, []byte("two"), 0600); err != nil {
			t.Fatal(err)
		}
		queue := make(chan func(), 16)
		a := &app{ctx: context.Background(), online: true, dispatch: func(fn func()) { queue <- fn }}
		p := newFilePane(localEndpoint, false)
		p.treeHidden = true
		b := p.browser()
		files := []sshdata.File{{Name: "a.txt"}, {Name: "b.txt"}}
		a.applyDirectory(b, true, dir, files, b.seq, true)
		a.installEditor(localEndpoint, first, "original", textHash([]byte("original")))
		firstDoc := a.edit
		firstDoc.Insert("draft ")
		a.saveEditor()
		firstDone := nextFileUpdate(t, queue)
		if conflict {
			a.closeEditor()
		} else {
			firstDoc.Insert("later ")
		}
		a.openEntries(p, dir, files[1:])
		if a.prompt.open || a.editPath != second || a.backgroundEditors[firstDoc] == nil {
			t.Fatal("opening another file during a save requested discard or dropped the first document")
		}
		pumpFileUpdates(t, queue, func() bool { return a.editorRead == nil })
		a.edit.Insert("updated ")
		secondDoc := a.edit
		a.saveEditor()
		pumpFileUpdates(t, queue, func() bool { return a.saveTarget == "" })
		firstDone()
		if a.edit != secondDoc || a.editPath != second || a.editorSaveError != "" || a.editorModified() || !strings.Contains(a.editorSaveMessage, second) {
			t.Fatal("older completion changed the active document", a.editPath, a.editorSaveMessage)
		}
		d := a.backgroundEditors[firstDoc]
		if d == nil || (d.editorSaveError != "") != conflict {
			t.Fatal("parked draft was lost or has the wrong result", d)
		}
		list := ui.NewTester(func(c *ui.Context) { a.browserPane(c, p) }, 900, 460)
		menu, action, want := "后台文件 (1)", "尚未保存 · ", "draft original"
		if conflict {
			menu += " · 1 项失败"
			action = "保存失败 · "
		} else {
			want = "draft later original"
		}
		if err := list.Click(menu); err != nil {
			t.Fatal(err)
		}
		if err := list.ChooseMenuItem(action + first); err != nil {
			t.Fatal(err)
		}
		if a.edit != firstDoc || a.editorRead != nil || a.editPath != first || editorBufferText(a.edit.Buffer) != want || len(a.backgroundEditors) != 0 {
			t.Fatal("opening the background entry did not restore the original buffer")
		}
		got, err := os.ReadFile(second)
		if err != nil || string(got) != "updated two" {
			t.Fatal("second write did not complete", string(got), err)
		}
		got, err = os.ReadFile(first)
		if err != nil || conflict && string(got) != original || !conflict && string(got) != "draft original" {
			t.Fatal("first file changed unexpectedly", string(got), err)
		}
	}
}

func TestBackgroundDeleteDoesNotLockOtherFilesOrRestoreOldSelection(t *testing.T) {
	dir := t.TempDir()
	files := []sshdata.File{{Name: "a"}, {Name: "b"}, {Name: "c"}}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f.Name), []byte(f.Name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	queue := make(chan func(), 16)
	a := &app{ctx: context.Background(), online: true, dispatch: func(fn func()) { queue <- fn }}
	a.ensureFileLayout()
	p := a.localFilePane
	p.treeHidden = true
	b := p.browser()
	a.applyDirectory(b, true, dir, files, b.seq, true)
	other := newFilePane(localEndpoint, false)
	a.applyDirectory(other.browser(), true, dir, files, 0, true)
	remove := func(p *filePane, files []sshdata.File) {
		t.Helper()
		a.fileOperationAt(p, dir, files, "remove")
		if !a.prompt.open {
			t.Fatal("missing delete confirmation")
		}
		confirm := a.prompt.confirm
		a.dismissPrompt()
		confirm("")
	}
	remove(p, files[:1])
	firstDone := nextFileUpdate(t, queue)
	if a.busy {
		t.Fatal("deletion took the global busy flag")
	}
	a.fileOperationAt(other, dir, files[:1], "remove")
	if a.prompt.open {
		t.Fatal("second pane could resubmit the same deletion")
	}
	remove(p, files[1:2])
	secondDone := nextFileUpdate(t, queue)
	b.chosen.Add("c")
	b.selected = b.filesByName["c"]
	a.installEditor(localEndpoint, filepath.Join(dir, "c"), "c", textHash([]byte("c")))
	a.edit.Insert("saved ")
	a.saveEditor()
	pumpFileUpdates(t, queue, func() bool { return a.saveTarget == "" })
	tt := ui.NewTester(func(c *ui.Context) { a.browserPane(c, p) }, 900, 440)
	if !tt.HasText("正在删除 2 项…") {
		t.Fatal("two pending removals not visible", tt.Texts())
	}
	secondDone()
	firstDone()
	if len(a.removing) != 0 || len(b.cache[dir]) != 1 || b.cache[dir][0].Name != "c" || !b.chosen.Has("c") || b.selected != 0 {
		t.Fatal("overlapping deletions lost another selection or left stale rows")
	}
	if data, err := os.ReadFile(filepath.Join(dir, "c")); err != nil || string(data) != "saved c" {
		t.Fatal("deletion blocked the independent save", string(data), err)
	}
}

func TestOverlappingRemovalsRetainEarlierFailure(t *testing.T) {
	dir := t.TempDir()
	files := []sshdata.File{{Name: "nonempty", Directory: true}, {Name: "next"}}
	if err := os.Mkdir(filepath.Join(dir, "nonempty"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"nonempty/keep", "next"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	queue := make(chan func(), 8)
	a := &app{ctx: context.Background(), online: true, dispatch: func(fn func()) { queue <- fn }}
	p := newFilePane(localEndpoint, false)
	b := p.browser()
	a.applyDirectory(b, true, dir, files, b.seq, true)
	loc := fileLocation{p.endpoint, dir, p.route}
	a.startRemoval(loc, fileTarget{host: localEndpoint}, b, files[:1])
	failed := nextFileUpdate(t, queue)
	a.startRemoval(loc, fileTarget{host: localEndpoint}, b, files[1:])
	success := nextFileUpdate(t, queue)
	failed()
	success()
	if len(a.removing) != 0 || !strings.Contains(b.removeMessage, "1/2") || !strings.Contains(b.removeMessage, "nonempty") {
		t.Fatal("the successful batch erased the other batch's failure", b.removeMessage)
	}
}

func TestPendingSaveProtectsDestinationAcrossPanesAndLockDropsResults(t *testing.T) {
	dir := t.TempDir()
	source, dest := filepath.Join(dir, "first"), filepath.Join(dir, "copy")
	queue := make(chan func(), 8)
	a := &app{ctx: context.Background(), online: true, dispatch: func(fn func()) { queue <- fn }}
	a.installEditor(localEndpoint, source, "draft", "")
	a.saveEditorFile(dest, true)
	done := nextFileUpdate(t, queue)
	a.openFileDocument(fileLocation{localEndpoint, filepath.Join(dir, "another"), a.editRoute}, fileTarget{host: localEndpoint})
	p := newFilePane(localEndpoint, false)
	a.fileOperationAt(p, dir, []sshdata.File{{Name: "copy"}}, "remove")
	if a.prompt.open || len(a.backgroundEditors) != 1 {
		t.Fatal("the active Save As did not protect its destination in the other pane")
	}
	a.confirmLock()
	if a.departure == nil || !strings.Contains(strings.Join(a.departure.items, " "), "后台文件") {
		t.Fatal("manual lock overlooked a parked save", a.departure)
	}
	a.lock()
	done()
	if len(a.backgroundEditors) != 0 || a.editPath != "" || len(a.removing) != 0 || a.online {
		t.Fatal("stale save restored a document after lock")
	}
}

func TestRenameAndRefreshKeepLaterFileSelection(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"before", "keep"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	updates := make(chan func(), 8)
	a := &app{ctx: context.Background(), online: true, dispatch: func(f func()) { updates <- f }}
	p := newFilePane(localEndpoint, false)
	b := p.browser()
	files := []sshdata.File{{Name: "before"}, {Name: "keep"}}
	a.applyDirectory(b, true, dir, files, b.seq, true)
	a.fileOperationAt(p, dir, files[:1], "rename")
	confirm := a.prompt.confirm
	a.prompt = promptState{}
	confirm(filepath.Join(dir, "after"))
	loc := fileLocation{localEndpoint, dir, p.route}
	if a.busy || !a.fileChanging(loc.child("before")) || !a.fileChanging(loc.child("after")) || a.fileChanging(loc.child("keep")) || !a.changingBelow(loc) {
		t.Fatal("rename must protect its own paths only")
	}
	b.chosen.Add("keep")
	b.selected = b.filesByName["keep"]
	b.rangeAnchor = "keep"
	pumpFileUpdates(t, updates, func() bool { return len(a.mutating) == 0 && len(b.loading) == 0 })
	if !b.chosen.Has("keep") || b.selected != b.filesByName["keep"] || b.rangeAnchor != "keep" {
		t.Fatal("background rename/refresh cleared a subsequent selection")
	}
	a.loadDirectory(p, dir, true)
	pumpFileUpdates(t, updates, func() bool { return len(b.loading) == 0 })
	if !b.chosen.Has("keep") || b.selected != b.filesByName["keep"] || b.rangeAnchor != "keep" {
		t.Fatal("manual refresh lost selection")
	}
	assertMovedFile(t, filepath.Join(dir, "after"), "before")
}

func TestCreateCompletionKeepsRefreshedEntry(t *testing.T) {
	a := &app{}
	dir := t.TempDir()
	b := newFilePane(localEndpoint, false).browser()
	const name = "new.txt"
	files := []sshdata.File{{Name: name, Size: 17}}
	a.applyDirectory(b, true, dir, files, b.seq, true)
	b.chosen.Add(name)
	a.fileMutationCompleted(fileTarget{host: localEndpoint}, b, dir, "new", filepath.Join(dir, name), "", 0, false)
	if len(b.cache[dir]) != 1 || b.cache[dir][0].Size != 17 || !b.chosen.Has(name) {
		t.Fatal("a late create duplicated or replaced the observed file", b.cache[dir])
	}
}
