//go:build preview_qa

package desktop

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestWorkspaceSidebarAndTabSnapshotsWithoutWindows(t *testing.T) {
	if os.Getenv("SSH_CLIENT_PREVIEW_QA") != "1" {
		t.Skip("opt-in offline snapshots")
	}
	dir := os.Getenv("SSH_CLIENT_UI_SNAPSHOT_DIR")
	if !filepath.IsAbs(dir) {
		t.Fatal("absolute snapshot directory required")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, theme := range []string{"light", "dark"} {
		a := sidebarTabFixture()
		tt := ui.NewTesterWith(a.view, 1280, 860, ui.TesterOptions{Dark: theme == "dark"})
		tt.SetTitleBar(ui.TitleBar{Height: 32, Left: 78, Bottom: 32})
		save := func(state string) {
			t.Helper()
			f, err := os.Create(filepath.Join(dir, state+"-"+theme+".png"))
			if err != nil {
				t.Fatal(err)
			}
			err = png.Encode(f, tt.Image())
			closeErr := f.Close()
			if err != nil || closeErr != nil {
				t.Fatal(err, closeErr)
			}
		}
		save("expanded")
		if err := tt.Click("收窄连接侧栏"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(90 * time.Millisecond)
		save("collapsing")
		tt.Advance(110 * time.Millisecond)
		title, ok := tt.Find("顶部标签：Web 生产环境")
		closeButton, closeOK := tt.Find("关闭顶部标签：Web 生产环境")
		if !ok || !closeOK {
			t.Fatal("compact tab or close target missing")
		}
		tt.Move(title.X+workspaceTabInset+3, title.Y+title.H/2)
		save("compact-title-hover")
		tt.Move(closeButton.X+closeButton.W/2, closeButton.Y+closeButton.H/2)
		save("compact-close-hover")
		if err := tt.Click("展开连接侧栏"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(90 * time.Millisecond)
		save("expanding")
	}
}
