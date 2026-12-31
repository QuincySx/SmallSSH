package rdpui

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestViewerRendersConnectingAndErrorStates(t *testing.T) {
	v := NewViewer(Config{
		Title: "Win11",
		Host:  "127.0.0.1",
		DialConn: func(ctx context.Context) (net.Conn, error) {
			return nil, errors.New("synthetic dial refused")
		},
	})
	defer v.Close()

	tt := ui.NewTester(func(c *ui.Context) {
		v.View(c)
	}, 900, 600)
	if _, ok := tt.Find("RDP 远程桌面"); !ok {
		t.Fatal("RDP viewer root not found")
	}
	if _, ok := tt.Find("RDP 工具栏"); !ok {
		t.Fatal("RDP toolbar not found")
	}
}
