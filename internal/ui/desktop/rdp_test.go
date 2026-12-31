package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/ui/desktop/components"
)

func TestRDPDialogRendersCleanly(t *testing.T) {
	a := &app{online: true, page: 1}
	a.openRDPDialog("")
	if !a.prompt.open || a.prompt.rdp == nil {
		t.Fatal("openRDPDialog did not open modal")
	}
	tt := ui.NewTester(func(c *ui.Context) {
		components.ApplyTheme(c, false)
		a.promptForHost(c, dialogHostMain)
	}, 820, 640)
	if !tt.HasText("RDP 远程桌面") || !tt.HasText("连接 RDP") {
		t.Fatal("RDP dialog missing expected controls")
	}
}
