//go:build darwin

package desktop

import (
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

var darwinCursor struct {
	once      sync.Once
	mu        sync.Mutex
	cls       objc.Class
	selHide   objc.SEL
	selUnhide objc.SEL
	hidden    bool
}

func initDarwinCursor() {
	darwinCursor.once.Do(func() {
		if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
			return
		}
		darwinCursor.cls = objc.GetClass("NSCursor")
		darwinCursor.selHide = objc.RegisterName("hide")
		darwinCursor.selUnhide = objc.RegisterName("unhide")
	})
}

// setNativeCursorHidden balances [NSCursor hide] / [NSCursor unhide] on the
// main UI thread so hovering a VNC canvas with a remote cursor never draws
// duplicate pointers, and never leaves the macOS cursor stuck hidden.
func setNativeCursorHidden(hidden bool) {
	initDarwinCursor()
	darwinCursor.mu.Lock()
	defer darwinCursor.mu.Unlock()
	if darwinCursor.cls == 0 || darwinCursor.hidden == hidden {
		return
	}
	darwinCursor.hidden = hidden
	if hidden {
		objc.ID(darwinCursor.cls).Send(darwinCursor.selHide)
	} else {
		objc.ID(darwinCursor.cls).Send(darwinCursor.selUnhide)
	}
}
