package desktop

import (
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"sshclient/docs/design"
	"sshclient/internal/core/vault"
	"sshclient/internal/ui/desktop/components"
)

func sidebarTabFixture() *app {
	a := workspaceModelFixture(2)
	a.sessions[0].name, a.sessions[1].name = "Web 生产环境", "Staging"
	a.connections = []vault.Summary{{ID: "0", Name: "Web 生产环境"}, {ID: "1", Name: "Staging"}}
	a.sidebarWidth = 204
	a.setWorkspaceCanvas(true)
	a.activateTerminal(a.sessions[1], true)
	return a
}

func TestConnectionSidebarBackgroundSlidesUnderWindowControls(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		a := sidebarTabFixture()
		tt := ui.NewTesterWith(a.view, 1280, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: reduced}})
		tt.SetTitleBar(ui.TitleBar{Height: 56, Left: 78, Bottom: 32})
		const headerBottom = 56
		surface := ui.Hex(design.Color(false, "color-surface"))
		top := func() int {
			frame := tt.Image()
			x := int(components.WorkspaceInset + components.RailWidth/2)
			for y := 0; y <= headerBottom; y++ {
				if frame.RGBAAt(x, y) == (color.RGBA{R: surface.R, G: surface.G, B: surface.B, A: surface.A}) {
					return y
				}
			}
			return -1
		}
		if y := top(); y != int(components.WorkspaceInset) {
			t.Fatalf("expanded background top = %d", y)
		}
		for _, toggle := range []struct {
			label string
			end   int
		}{{"收窄连接侧栏", headerBottom}, {"展开连接侧栏", int(components.WorkspaceInset)}} {
			start := top()
			if err := tt.Click(toggle.label); err != nil {
				t.Fatal(err)
			}
			if !reduced {
				if y := top(); y != start {
					t.Fatalf("background jumped at the start of %s: y=%d want %d", toggle.label, y, start)
				}
				tt.Advance(90 * time.Millisecond)
				if y := top(); y <= min(start, toggle.end) || y >= max(start, toggle.end) {
					t.Fatalf("%s did not animate through an intermediate top: y=%d", toggle.label, y)
				}
				tt.Advance(110 * time.Millisecond)
			}
			if y := top(); y != toggle.end {
				t.Fatalf("%s ended at y=%d, want %d (reduce motion: %v)", toggle.label, y, toggle.end, reduced)
			}
		}
	}
}

func TestWorkspaceTabHoverAndCloseShareTheSameSurface(t *testing.T) {
	for _, dark := range []bool{false, true} {
		a := sidebarTabFixture()
		first, second := a.sessions[0], a.sessions[1]
		tt := ui.NewTesterWith(a.view, 1280, 860, ui.TesterOptions{Dark: dark})
		tab, found := tt.Find("顶部标签：" + first.name)
		closeButton, closeFound := tt.Find("关闭顶部标签：" + first.name)
		if !found || !closeFound || tab.Y != closeButton.Y || tab.H != closeButton.H ||
			tab.X+tab.W != closeButton.X+closeButton.W || closeButton.W != workspaceTabCloseWidth {
			t.Fatalf("close target does not share the tab's bounds: tab=%v close=%v", tab, closeButton)
		}
		x, y := closeButton.X+closeButton.W/2, tab.Y+tab.H/2
		hover := ui.Hex(design.Color(dark, "color-surface-hover"))
		for _, pointer := range []float32{tab.X + workspaceTabInset + 3, x} {
			tt.Move(pointer, y)
			image := tt.Image()
			for _, sample := range []float32{tab.X + 8, x} {
				if got := image.RGBAAt(int(sample), int(tab.Y+3)); got != (color.RGBA{R: hover.R, G: hover.G, B: hover.B, A: hover.A}) {
					t.Fatalf("hover at x=%v did not paint one surface through x=%v: %v", pointer, sample, got)
				}
			}
		}
		tt.ClickAt(x, y)
		if len(a.sessions) != 1 || a.sessions[0] != second || a.currentTerminal() != second {
			t.Fatal("close target did not close only the hovered tab")
		}
	}
}
