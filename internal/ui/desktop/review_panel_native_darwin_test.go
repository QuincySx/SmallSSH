//go:build preview_qa

package desktop

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"sshclient/internal/ui/desktop/components"
)

// AppKit owns the process main thread. Isolate the native test from the UI
// Tester and use an accessory application containing only a hidden panel.
func TestMain(m *testing.M) {
	if os.Getenv("SMALLSSH_TEST_HIDDEN_PANEL") != "1" {
		os.Exit(m.Run())
	}
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	ok := false
	mygo.App.WhenReady(func() {
		a := &app{}
		g := pendingLockedFixture()
		g.Scope.Permission, g.Scope.ReadRoot = "read", "/srv/demo"
		a.setLockedGrant(0, &g)
		panel := &unlockPanelLayout{}
		win := newReviewPanel(mygo.WindowOptions{Title: "访问授权", Width: unlockCardWidth(a.lockedGrant), Height: approvalWindowHeight, Content: ui.View(func(c *ui.Context) {
			components.ApplyTheme(c, true)
			a.lockedContent(c, panel)
		})})
		panel.close = win.Close
		configureReviewPanel(win)
		w := objc.ID(win.NativeHandle())
		behavior := uintptr(w.Send(objc.RegisterName("collectionBehavior")))
		const required = 1<<0 | 1<<8 | 1<<18
		ok = win.IsPanel() && !win.IsVisible() && behavior&required == required && w.Send(objc.RegisterName("canHide")) == 0 && w.Send(objc.RegisterName("parentWindow")) == 0 && w.Send(objc.RegisterName("level")) > 0
		if !ok {
			fmt.Fprintln(os.Stderr, "hidden panel:", behavior, win.IsPanel(), win.IsVisible())
		}
		if err := checkNativeReviewCard(win, w); err != nil {
			fmt.Fprintln(os.Stderr, err)
			ok = false
		}
		win.OnReadyToShow(func() {
			panel.fit(win)
			width, height := win.ContentSize()
			if win.IsVisible() || width != 456 || height <= approvalWindowHeight || height != panel.height() || win.Bounds() != win.ContentBounds() {
				fmt.Fprintln(os.Stderr, "hidden content does not fill native card:", width, height, panel.height(), win.IsVisible())
				ok = false
			}
			mygo.App.Quit()
		})
	})
	if err := mygo.App.Run(); err != nil || !ok {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func checkNativeReviewCard(win *mygo.Window, w objc.ID) error {
	// MyGo keeps a titled NSPanel internally and extends its content over
	// the hidden title bar. Check what AppKit actually displays.
	const nonactivatingPanel, fullSizeContentView = 1 << 7, 1 << 15
	style := w.Send(objc.RegisterName("styleMask"))
	if style&nonactivatingPanel == 0 || !objc.Send[bool](w, objc.RegisterName("canBecomeKeyWindow")) || objc.Send[bool](w, objc.RegisterName("canBecomeMainWindow")) {
		return fmt.Errorf("panel must take keyboard input without activating the app, style %#x", style)
	}
	if style&fullSizeContentView == 0 || w.Send(objc.RegisterName("titleVisibility")) != 1 || !objc.Send[bool](w, objc.RegisterName("titlebarAppearsTransparent")) {
		return fmt.Errorf("visible title bar on review card, style %#x", style)
	}
	for i := uintptr(0); i < 3; i++ {
		button := w.Send(objc.RegisterName("standardWindowButton:"), i)
		if button != 0 && !objc.Send[bool](button, objc.RegisterName("isHidden")) {
			return fmt.Errorf("review card shows standard window button %d", i)
		}
	}
	if frame, content := win.Bounds(), win.ContentBounds(); frame != content {
		return fmt.Errorf("review card does not fill window: frame %v, content %v", frame, content)
	}
	layer := w.Send(objc.RegisterName("contentView")).Send(objc.RegisterName("layer"))
	radius := objc.Send[float64](layer, objc.RegisterName("cornerRadius"))
	if radius != 16 || !objc.Send[bool](layer, objc.RegisterName("masksToBounds")) || objc.Send[bool](w, objc.RegisterName("isOpaque")) {
		return fmt.Errorf("review card must clip to transparent 16 pt corners, radius %g", radius)
	}
	return nil
}

func TestNativeReviewPanelStaysHiddenDuringInspection(t *testing.T) {
	if os.Getenv("SSH_CLIENT_PREVIEW_QA") != "1" {
		t.Skip("offline native inspection")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe)
	cmd.Env = append(os.Environ(), "SMALLSSH_TEST_HIDDEN_PANEL=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}
