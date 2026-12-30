package desktop

import (
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

// NSWindowCollectionBehaviorCanJoinAllApplications (macOS 13+) lets a
// floating panel join another application's full-screen or Stage Manager set.
func configureReviewPanel(win *mygo.Window) {
	panel := objc.ID(win.NativeHandle())
	if panel != 0 {
		const primary, auxiliary, allApplications = 1 << 16, 1 << 17, 1 << 18
		current := uintptr(panel.Send(objc.RegisterName("collectionBehavior")))
		panel.Send(objc.RegisterName("setCollectionBehavior:"), current&^(primary|auxiliary)|allApplications)
		panel.Send(objc.RegisterName("setCanHide:"), false)
	}
}
