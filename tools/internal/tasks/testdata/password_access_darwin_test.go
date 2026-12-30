package darwin

import (
	"runtime"
	"testing"

	"github.com/egoist/mygo/internal/platform"
)

type passwordAXRecorder struct {
	platform.WindowHandler
	events []platform.SurfaceEvent
}

func (r *passwordAXRecorder) SurfaceEvent(e platform.SurfaceEvent) bool {
	r.events = append(r.events, e)
	return true
}

// Exercise the shipping Objective-C selectors in-process, without creating any
// window, asking for accessibility permission, or reading another process.
func TestSmallSSHNativePasswordAccessibility(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	theBackend = New()
	registerAccessClass()
	withPool(func() {
		obj := send(send(class("MyGoAccessibilityElement"), "alloc"), "init")
		defer send(obj, "release")
		recorder := &passwordAXRecorder{}
		node := platform.AccessNode{Role: platform.RoleTextField, States: platform.AccessPassword, Actions: platform.ActionSetValue}
		el := &accessElement{obj: obj, s: &surface{w: &window{h: recorder}}, node: node}
		theBackend.byAccess[obj] = el
		defer delete(theBackend.byAccess, obj)
		for _, tc := range []struct {
			setter string
			action platform.AccessActionKind
		}{{"setAccessibilityValue:", platform.AccessSetValue}, {"setAccessibilitySelectedText:", platform.AccessInsertText}} {
			recorder.events = nil
			send(obj, tc.setter, uintptr(nsString("synthetic-value")))
			if len(recorder.events) != 1 || recorder.events[0].Action != tc.action || recorder.events[0].Text != "synthetic-value" {
				t.Fatalf("%s did not deliver input to the field", tc.setter)
			}
			if stringOf(send(obj, "accessibilityValue")) != "" || stringOf(send(obj, "accessibilityAttributeValue:", uintptr(nsString("AXValue")))) != "" ||
				stringOf(sendSuper(obj, "MyGoAccessibilityElement", sel("accessibilityValue"))) != "" ||
				stringOf(send(obj, "accessibilitySelectedText")) != "" {
				t.Fatalf("%s exposed or cached password text", tc.setter)
			}
		}
		el.node.States = 0
		send(obj, "setAccessibilityValue:", uintptr(nsString("public-value")))
		if stringOf(send(obj, "accessibilityValue")) != "public-value" {
			t.Fatal("ordinary text field lost its accessible value")
		}
	})
}
