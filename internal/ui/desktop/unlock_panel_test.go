package desktop

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/platform/systemauth"
	"sshclient/internal/ui/desktop/components"
)

func unlockCardTester(a *app, panel *unlockPanelLayout, width int) *ui.Tester {
	return ui.NewTester(func(c *ui.Context) {
		components.ApplyTheme(c, true)
		a.lockedContent(c, panel)
	}, width, approvalWindowHeight)
}

func TestUnlockCardFillsPanelAndFollowsDetails(t *testing.T) {
	for _, width := range []int{380, 456} {
		a := &app{authStatus: systemauth.Status{Enabled: true, Available: true, Name: "Touch ID"}}
		g := pendingLockedFixture()
		g.Host, g.Scope.Permission, g.Scope.ReadRoot = "preview-7d3ac198.invalid", "read", "/srv/demo"
		a.setLockedGrant(0, &g)
		closed, updates := false, 0
		panel := &unlockPanelLayout{close: func() { closed = true }, refit: func() { updates++ }}
		tt := unlockCardTester(a, panel, width)
		fit := func() int {
			t.Helper()
			h := panel.height()
			if h <= 0 {
				t.Fatal("missing committed card height")
			}
			tt.SetSize(width, h)
			card, ok := tt.Find("保险库卡片")
			button, visible := tt.Find("解锁并查看")
			if !ok || !visible || card.X != 0 || card.Y != 0 || card.W != float32(width) || math.Abs(float64(card.H)-float64(h)) >= 1 ||
				math.Abs(float64(button.Y+button.H+26)-float64(h)) > 1 {
				t.Fatalf("card %v and decision %v do not fill %dx%d", card, button, width, h)
			}
			return h
		}
		h := fit()
		if h >= 520 || !tt.HasText("/srv/demo") || !tt.HasText("拒绝") {
			t.Fatal("request lost compact layout", h, tt.Texts())
		}
		if err := tt.Click("详情"); err != nil || fit() <= h || updates == 0 {
			t.Fatal("details did not expand the panel", err, panel.height(), updates)
		}
		if err := tt.Click("详情"); err != nil || fit() != h {
			t.Fatal("details did not collapse", err, panel.height())
		}
		if err := tt.Click("改用保险库主密码"); err != nil || !tt.HasText("主密码") {
			t.Fatal("password fallback missing", err)
		}
		beforeError := fit()
		a.unlockError = "主密码错误，请重试。"
		tt.Frame()
		if fit() <= beforeError {
			t.Fatal("new error clipped")
		}
		tt.Key(0, ui.KeyEscape)
		if !closed || a.lockedGrant == nil || a.lockedGrant.submitting || a.busy {
			t.Fatal("dismissal should leave the request undecided")
		}
	}
}

func TestUnlockCardWithoutRequestCanClose(t *testing.T) {
	a := &app{}
	closed := false
	panel := &unlockPanelLayout{close: func() { closed = true }}
	w := unlockCardWidth(nil)
	tt := unlockCardTester(a, panel, w)
	tt.SetSize(w, panel.height())
	if err := tt.Click("关闭"); err != nil || !closed {
		t.Fatal("unlock-only card cannot be dismissed", err)
	}
}
