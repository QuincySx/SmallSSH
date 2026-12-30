package desktop

import (
	"github.com/egoist/mygo"
	"sshclient/docs/design"
)

func newReviewPanel(opts mygo.WindowOptions) *mygo.Window {
	opts.Panel, opts.Hidden = true, true
	opts.Frameless, opts.UseContentSize, opts.DisableResize = true, true, true
	opts.CornerRadius = int(design.Length("radius-panel"))
	return mygo.NewWindow(opts)
}

func pointerDisplay(point mygo.Point, displays []mygo.Display) (mygo.Display, bool) {
	for _, display := range displays {
		b := display.Bounds
		if point.X >= b.X && point.X < b.X+b.Width && point.Y >= b.Y && point.Y < b.Y+b.Height {
			return display, true
		}
	}
	return mygo.Display{}, false
}

func showReviewPanel(win *mygo.Window) {
	configureReviewPanel(win)
	point := mygo.Screen.CursorScreenPoint()
	display, ok := pointerDisplay(point, mygo.Screen.Displays())
	if !ok {
		display = mygo.Screen.DisplayNearestPoint(point)
	}
	if area := display.WorkArea; area.Width > 0 && area.Height > 0 {
		win.SetBounds(centerReviewPanel(win.Bounds(), area))
	}
	win.Show()
}

func centerReviewPanel(frame, area mygo.Rectangle) mygo.Rectangle {
	frame.Width = min(frame.Width, area.Width)
	frame.Height = min(frame.Height, area.Height)
	frame.X = area.X + (area.Width-frame.Width)/2
	frame.Y = area.Y + (area.Height-frame.Height)/2
	return frame
}
