package desktop

import (
	"github.com/egoist/mygo"
	"sshclient/internal/core/approval"
	"testing"
)

func TestReviewPanelInPointerDisplayWorkArea(t *testing.T) {
	ds := []mygo.Display{
		{ID: 1, Bounds: mygo.Rectangle{Width: 1440, Height: 900}},
		{ID: 2, Bounds: mygo.Rectangle{X: 1440, Y: -200, Width: 1920, Height: 1080}},
		{ID: 3, Bounds: mygo.Rectangle{X: -1920, Y: -100, Width: 1920, Height: 1080}},
	}
	for point, want := range map[mygo.Point]int64{{X: 1440, Y: 30}: 2, {X: -1, Y: 0}: 3, {X: 100, Y: 42}: 1, {X: 1700, Y: -199}: 2} {
		if d, ok := pointerDisplay(point, ds); !ok || d.ID != want {
			t.Fatalf("pointer %v selected %v", point, d.ID)
		}
	}
	frame := mygo.Rectangle{Width: 512, Height: 600}
	for _, tc := range []struct{ area, want mygo.Rectangle }{
		{mygo.Rectangle{X: -1920, Y: 24, Width: 1920, Height: 1056}, mygo.Rectangle{X: -1216, Y: 252, Width: 512, Height: 600}},
		{mygo.Rectangle{X: 800, Y: -1080, Width: 1920, Height: 1080}, mygo.Rectangle{X: 1504, Y: -840, Width: 512, Height: 600}},
		{mygo.Rectangle{X: 1512, Y: -30, Width: 500, Height: 460}, mygo.Rectangle{X: 1512, Y: -30, Width: 500, Height: 460}},
	} {
		if got := centerReviewPanel(frame, tc.area); got != tc.want {
			t.Fatal(tc.area, got, tc.want)
		}
	}
	a, r, now := popupFixture()
	a.presence.backgrounded = true
	a.prompt.open = true
	a.requests = []approval.Request{r}
	if _, ok := a.nextApprovalPopup(now); !ok || !a.presence.backgrounded {
		t.Fatal("resident desktop did not surface a request independently")
	}
	b, r, now := popupFixture()
	b.applicationActive = false
	b.inlineApproval = &approvalPromptState{}
	b.requests = []approval.Request{r}
	if _, ok := b.nextApprovalPopup(now); !ok {
		t.Fatal("covered authorization center suppressed the global panel")
	}

}
