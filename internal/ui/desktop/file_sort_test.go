package desktop

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/model/sshdata"
)

func TestFileHeadersSortSizeAndTimeWithoutChangingSelection(t *testing.T) {
	a := fileFollowDemo()
	p := a.primaryFilePane
	p.treeHidden = true
	b := p.browser()
	dir := b.dir
	old := time.Unix(100, 0)
	a.applyDirectory(b, false, dir, []sshdata.File{
		{Name: "folder", Directory: true},
		{Name: "alpha.txt", Size: 100, Modified: old},
		{Name: "beta.txt", Size: 4, Modified: old.Add(time.Hour)},
		{Name: "zeta.txt", Size: 40, Modified: old.Add(time.Minute)},
	}, b.seq, true)
	tt := ui.NewTester(func(c *ui.Context) { a.browserPane(c, p) }, 950, 520)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	checkOrder := func(names ...string) {
		t.Helper()
		bottom := float32(-1)
		for _, name := range names {
			rect, found := tt.Find(name)
			if !found || rect.Y <= bottom {
				t.Fatal("unexpected row order", names, b.fileRows)
			}
			bottom = rect.Y
		}
		selection := chosenFiles(b)
		if len(selection) != 1 || selection[0].Name != "alpha.txt" || b.selected < 0 || b.fileRows[b.selected].Name != "alpha.txt" {
			t.Fatal("sorting changed the selected item or range anchor", selection, b.selected)
		}
	}
	click("alpha.txt")
	click("大小")
	checkOrder("folder", "beta.txt", "zeta.txt", "alpha.txt")
	click("大小")
	checkOrder("folder", "alpha.txt", "zeta.txt", "beta.txt")
	click("修改时间")
	checkOrder("folder", "alpha.txt", "zeta.txt", "beta.txt")
	click("修改时间")
	checkOrder("folder", "beta.txt", "zeta.txt", "alpha.txt")
	if err := tt.RightClick("beta.txt"); err != nil {
		t.Fatal(err)
	}
	if p.contextPopup == nil || p.contextPopup.name != "beta.txt" {
		t.Fatal("sorted row's context menu lost the file", p.contextPopup)
	}
	tt.Key(0, ui.KeyEscape)
	click("alpha.txt")
	tt.SetSize(340, 520)
	tt.Frame()
	if _, visible := tt.Find("修改时间"); visible {
		t.Fatal("test pane is not narrow enough for the menu fallback")
	}
	click("文件窗口菜单")
	if err := tt.ChooseMenuItem("按修改时间排序", "升序"); err != nil {
		t.Fatal(err)
	}
	checkOrder("folder", "alpha.txt", "zeta.txt", "beta.txt")
}

func TestFileRangeSharesAnchorAcrossMouseKeyboardAndSort(t *testing.T) {
	a := fileFollowDemo()
	p := a.primaryFilePane
	p.treeHidden = true
	b := p.browser()
	a.applyDirectory(b, false, b.dir, []sshdata.File{
		{Name: "alpha.txt", Size: 50}, {Name: "bravo.txt", Size: 10},
		{Name: "charlie.txt", Size: 30}, {Name: "delta.txt", Size: 20},
		{Name: "echo.txt", Size: 40},
	}, b.seq, true)
	tt := ui.NewTester(func(c *ui.Context) { a.browserPane(c, p) }, 900, 480)
	click := func(mod ui.Modifiers, label string) {
		t.Helper()
		if err := tt.ClickWith(mod, label); err != nil {
			t.Fatal(err)
		}
	}
	want := func(names ...string) {
		t.Helper()
		files := chosenFiles(b)
		var got []string
		for _, f := range files {
			got = append(got, f.Name)
		}
		if !slices.Equal(names, got) {
			t.Fatalf("selected %v, want %v", got, names)
		}
	}
	click(0, "bravo.txt")
	tt.Key(0, ui.KeyDown)
	want("charlie.txt")
	click(ui.Shift, "echo.txt")
	want("charlie.txt", "delta.txt", "echo.txt")
	click(ui.Shift, "bravo.txt")
	want("bravo.txt", "charlie.txt")
	click(0, "大小")
	click(ui.Shift, "50 B")
	want("charlie.txt", "echo.txt", "alpha.txt")
	tt.Key(ui.Shift, ui.KeyUp)
	want("charlie.txt", "echo.txt")
	tt.Key(0, ui.KeyBackspace)
	if !a.prompt.open || !strings.Contains(a.prompt.message, "2 项") || !strings.Contains(a.prompt.message, "charlie.txt") || !strings.Contains(a.prompt.message, "echo.txt") {
		t.Fatal("Delete key did not confirm the displayed selection", a.prompt)
	}
}
