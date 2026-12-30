package desktop

import (
	"math"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"sshclient/docs/design"
	"sshclient/internal/ui/desktop/components"
)

func unlockCardWidth(review *initialGrantReview) int {
	if review != nil {
		return int(design.Length("size-unlock-review-card"))
	}
	return int(design.Length("size-unlock-card"))
}

// Native UI has no FitContent. Measure the committed, unshrunken body
// before showing it and whenever the card changes its layout.
type unlockPanelShape struct {
	password, verifying, details bool
	message, receipt, locale     string
	width                        float32
}

type unlockPanelLayout struct {
	body  ui.Handle
	ctx   *ui.Context
	shape unlockPanelShape
	refit func()
	close func()
}

func (p *unlockPanelLayout) observe(c *ui.Context, shape unlockPanelShape) {
	shape.width, _ = c.Size()
	shape.locale = c.Locale()
	changed := p.ctx != nil && p.shape != shape
	p.ctx, p.shape = c, shape
	if changed && p.refit != nil {
		p.refit()
	}
}

func (p *unlockPanelLayout) height() int {
	return int(math.Ceil(float64(p.body.Bounds(p.ctx).H)))
}

func (p *unlockPanelLayout) fit(win *mygo.Window) {
	height := p.height()
	if height <= 0 {
		return
	}
	frame := win.Bounds()
	area := mygo.Screen.DisplayNearestPoint(mygo.Point{X: frame.X + frame.Width/2, Y: frame.Y + frame.Height/2}).WorkArea
	if area.Height > 0 {
		height = min(height, area.Height)
	}
	if frame.Height == height {
		return
	}
	frame.Y += (frame.Height - height) / 2
	frame.Height = height
	if area.Height > 0 {
		frame.Y = max(area.Y, min(frame.Y, area.Y+area.Height-height))
	}
	win.SetBounds(frame)
}

func (a *app) unlockHost() *mygo.Window {
	if a.unlockPanel != nil {
		return a.unlockPanel
	}
	return a.win
}

func (a *app) closeUnlockPanel() {
	if win := a.unlockPanel; win != nil {
		a.unlockPanel = nil
		a.disposeUnlockState()
		win.Close()
	}
}

// A nonactivating native panel can take password input on the current Space
// without activating or moving the main workbench.
func (a *app) showGlobalUnlock() {
	if a.unlockPanel != nil {
		return
	}
	a.disposeUnlockState()
	review := a.lockedGrant
	panel := &unlockPanelLayout{}
	var win *mygo.Window
	current := func() bool {
		return win != nil && a.unlockPanel == win && !win.IsDestroyed() && !a.online && a.lockedGrant == review
	}
	win = newReviewPanel(mygo.WindowOptions{
		Title: tr(nil, "访问授权"),
		Width: unlockCardWidth(review), Height: approvalWindowHeight, MinWidth: 380,
		Content: ui.View(func(c *ui.Context) {
			if !current() {
				return
			}
			components.ApplyTheme(c, true)
			a.lockedContent(c, panel)
		}),
	})
	a.unlockPanel = win
	panel.close = win.Close
	panel.refit = func() {
		win.Update(func() {
			if current() {
				panel.fit(win)
			}
		})
	}
	win.OnReadyToShow(func() {
		if current() && !a.presence.quitting && a.startup.mayPopup() {
			panel.fit(win)
			showReviewPanel(win)
		}
	})
	win.OnClosed(func() {
		if a.unlockPanel == win {
			a.unlockPanel = nil
			a.disposeUnlockState()
			a.invalidateWindows()
		}
	})
}
