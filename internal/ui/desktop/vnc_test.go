package desktop

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/des"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/vault"
	"sshclient/internal/daemon/broker"
	"sshclient/internal/shared/client"
	"sshclient/internal/testkit/testserver"
	"sshclient/pkg/rfb"
	"sshclient/pkg/rfb/linuxassist"
	"sshclient/pkg/rfbui"
)

func TestVNCDialogPrefillsHostSeparatesPortAndOffersDirectOrSSH(t *testing.T) {
	a := &app{online: true, appConnections: appConnections{connections: []vault.Summary{{ID: "a", Host: "192.0.2.10"}, {ID: "b", Host: "2001:db8::10"}}}}
	a.openVNC("a")
	if a.vnc.address != "192.0.2.10" || a.vnc.port != "5900" || a.vnc.mode != "direct" {
		t.Fatal("VNC defaults did not use the selected server", a.vnc)
	}
	tt := ui.NewTester(a.vncDialog, 680, 700)
	for _, label := range []string{"VNC 主机地址", "VNC 端口", "连接方式选择", "配置远端 TigerVNC…"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatal("missing VNC field", label)
		}
	}
	if _, ok := tt.Find("打开位置选择"); ok {
		t.Fatal("unrequested presentation selector remains")
	}
	if _, ok := tt.Find("VNC 密码"); ok {
		t.Fatal("asked for credentials before negotiating VNC authentication")
	}
	if err := tt.Click("连接方式选择"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("通过 SSH 通道"); err != nil {
		t.Fatal(err)
	}
	if a.vnc.mode != "ssh" {
		t.Fatal("SSH option is unavailable")
	}
	a.vnc.address, a.vnc.port = "127.0.0.1", "5901"
	a.openVNC("a")
	if a.vnc.address != "127.0.0.1" || a.vnc.port != "5901" {
		t.Fatal("reconnect discarded chosen address")
	}
	canceled := false
	a.vnc.pending = &vncRun{cancel: func() { canceled = true }}
	a.openVNC("b")
	if !canceled || a.vnc.pending != nil || a.vnc.address != "2001:db8::10" || a.vnc.port != "5900" || a.vnc.mode != "direct" {
		t.Fatal("switching servers retained another destination or pending request")
	}
}

func TestVNCTargetCombinesIPv4DNSAndIPv6AndValidatesPort(t *testing.T) {
	for _, test := range []struct{ address, port, want string }{
		{"192.0.2.10", "5900", "192.0.2.10:5900"}, {"vnc.example", "5901", "vnc.example:5901"},
		{"2001:db8::1", "5900", "[2001:db8::1]:5900"}, {" [::1] ", " 5902 ", "[::1]:5902"},
	} {
		got, err := vncTarget(test.address, test.port)
		if err != nil || got != test.want {
			t.Fatal(got, err)
		}
	}
	for _, test := range [][2]string{{"", "5900"}, {"192.0.2.1:5900", "5900"}, {"bad host", "5900"}, {"::1", "0"}, {"127.0.0.1", "65536"}, {"127.0.0.1", "vnc"}} {
		if _, err := vncTarget(test[0], test[1]); err == nil {
			t.Fatal("accepted invalid target", test)
		}
	}
}

func drainVNCUpdates(updates chan func(), until func() bool, timeout time.Duration) bool {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		if until() {
			return true
		}
		select {
		case fn := <-updates:
			fn()
		case <-deadline.C:
			return until()
		}
	}
}

func TestVNCTabsKeepIndependentNativeViewersAcrossSelectionDragCanvasAndClose(t *testing.T) {
	a, updates, windows := vncUIFixture(t)
	srv := startSyntheticRFBServer(t, "", false)
	host, port, err := net.SplitHostPort(srv.addr)
	if err != nil {
		t.Fatal(err)
	}
	a.vnc.address, a.vnc.port, a.vnc.mode, a.vnc.presentation = host, port, "direct", "tab"
	for i := 1; i <= 2; i++ {
		a.startVNC()
		if !drainVNCUpdates(updates, func() bool { return len(a.vnc.runs) == i }, 10*time.Second) {
			t.Fatal("VNC tab did not open", a.vnc.message)
		}
	}
	if len(*windows) != 0 || len(a.vnc.runs) != 2 {
		t.Fatal("VNC did not create independent workspace tabs", a.vnc.message)
	}
	first, second := a.vnc.runs[0], a.vnc.runs[1]
	if first.tab == second.tab || first.tab.kind == second.tab.kind || first.native == nil || second.native == nil || first.native == second.native {
		t.Fatal("VNC tabs share identity or viewer")
	}
	firstViewer, secondViewer := first.native, second.native
	group := first.tab.group
	a.activateWorkspaceTab(group, workspaceTab{tool: first.tab})
	tt := ui.NewTester(func(c *ui.Context) { a.renderWorkspaceTool(c, group.selectedTool) }, 900, 600)
	if _, ok := tt.Find("VNC 远程桌面内容"); !ok {
		t.Fatal("selected tab did not render native VNC viewer")
	}
	a.dropWorkspaceTab(a.workspaceTabPayload(workspaceTab{tool: second.tab}), group, workspaceTab{}, "right")
	if second.tab.group == first.tab.group || second.native != secondViewer {
		t.Fatal("moving tab replaced its native remote connection")
	}
	a.setWorkspaceCanvas(true)
	a.setWorkspaceCanvas(false)
	if first.native != firstViewer || second.native != secondViewer {
		t.Fatal("canvas changed live native VNC viewers")
	}
	a.toggleVNCFullscreen(first)
	if a.vnc.fullscreen != first || first.native != firstViewer {
		t.Fatal("fullscreen replaced live native viewer")
	}
	fullscreen := ui.NewTester(a.view, 1100, 760)
	if _, ok := fullscreen.Find("退出全屏"); !ok {
		t.Fatal("fullscreen did not render native fullscreen toolbar")
	}
	a.toggleVNCFullscreen(first)
	if a.vnc.fullscreen != nil || first.native != firstViewer {
		t.Fatal("leaving fullscreen lost connection")
	}
	a.toggleVNCFullscreen(first)
	a.closeWorkspaceTab(workspaceTab{tool: first.tab})
	if a.vnc.fullscreen != nil {
		t.Fatal("closing fullscreen tab retained presentation")
	}
	if !firstViewer.Closed() || secondViewer.Closed() || len(a.vnc.runs) != 1 {
		t.Fatal("closing VNC tab affected another viewer", firstViewer.Closed(), secondViewer.Closed(), len(a.vnc.runs))
	}
	a.closeVNCs()
	if !secondViewer.Closed() || len(a.vnc.runs) != 0 {
		t.Fatal("lock cleanup retained native viewer")
	}
}

func TestVNCSavedTargetRestoresAndPasswordIsBoundToDestination(t *testing.T) {
	for _, changed := range []bool{false, true} {
		a, updates, _ := vncUIFixture(t)
		srv := startSyntheticRFBServer(t, "pass1234", false)
		_, srvPort, _ := net.SplitHostPort(srv.addr)
		value := vault.VNCSettings{Address: "127.0.0.1:" + srvPort, Mode: "direct", Password: "pass1234"}
		if err := a.client.SaveVNCSettings(a.ctx, a.vnc.host, value, a.client.Owner); err != nil {
			t.Fatal(err)
		}
		a.closeVNCDialog()
		a.vnc.address = ""
		a.openVNC(a.vnc.host)
		if !drainVNCUpdates(updates, func() bool { return !a.vnc.loading }, 5*time.Second) {
			t.Fatal("saved target did not load")
		}
		if a.vnc.port != srvPort || a.vnc.mode != "direct" {
			t.Fatal("saved VNC target not restored", a.vnc.port, srvPort, a.vnc.mode)
		}
		if changed {
			srv2 := startSyntheticRFBServer(t, "pass1234", false)
			_, p2, _ := net.SplitHostPort(srv2.addr)
			a.vnc.port = p2
		}
		a.vnc.presentation = "tab"
		a.startVNC()
		if !drainVNCUpdates(updates, func() bool { return len(a.vnc.runs) == 1 }, 5*time.Second) {
			t.Fatal("viewer did not open")
		}
		v := a.vnc.runs[0].native
		if changed && v.SavedPassword() != "" || !changed && v.SavedPassword() != value.Password {
			t.Fatal("password crossed VNC target boundary", changed, v.SavedPassword())
		}
	}
}

func vncUIFixture(t *testing.T) (*app, chan func(), *[]*fakeToolsWindow) {
	t.Helper()
	ssh := testserver.NewWithForwarding(t)
	dir, err := os.MkdirTemp("", "vnc-ui-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	pass := []byte("synthetic VNC UI fixture password")
	source, err := vault.New(pass)
	if err != nil {
		t.Fatal(err)
	}
	p := ssh.Profile()
	source.Put(p)
	if err := vault.Save(vault.Path(dir), source, true); err != nil {
		t.Fatal(err)
	}
	source.Close()
	server, err := broker.Open(dir, pass)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	updates := make(chan func(), 128)
	a := &app{ctx: ctx, dir: dir, online: true, server: testDesktopSession(server), client: client.Client{Dir: dir, Owner: server.OwnerVault()}, dispatch: func(fn func()) {
		select {
		case updates <- fn:
		default:
		}
	}, appConnections: appConnections{connections: []vault.Summary{{ID: p.ID, Name: "VNC 测试服务器", Host: p.Host, Port: p.Port}}}}
	var windows []*fakeToolsWindow
	a.newVNCWindow = func(options mygo.WindowOptions, closed func()) toolsWindow {
		w := &fakeToolsWindow{options: options, onClosed: closed, title: options.Title}
		windows = append(windows, w)
		return w
	}
	a.openVNC(p.ID)
	if a.vnc.loading {
		if !drainVNCUpdates(updates, func() bool { return !a.vnc.loading }, 5*time.Second) {
			t.Fatal("VNC settings lookup did not finish")
		}
	}
	a.vnc.presentation = "window"
	t.Cleanup(a.closeVNCs)
	return a, updates, &windows
}

func TestVNCDirectAndSSHTunnelEndToEndNativeRFBAndLockCleanup(t *testing.T) {
	for _, mode := range []string{"direct", "ssh"} {
		t.Run(mode, func(t *testing.T) {
			a, updates, windows := vncUIFixture(t)
			srv := startSyntheticRFBServer(t, "", true)
			var err error
			a.vnc.address, a.vnc.port, err = net.SplitHostPort(srv.addr)
			if err != nil {
				t.Fatal(err)
			}
			a.vnc.mode, a.vnc.viewOnly = mode, false
			if mode == "direct" {
				a.client = client.Client{Dir: t.TempDir()}
			}
			var gotClip string
			a.vnc.writeClipboard = func(text string) { gotClip = text }
			a.startVNC()
			if !drainVNCUpdates(updates, func() bool { return len(a.vnc.runs) == 1 }, 15*time.Second) {
				t.Fatal("VNC did not open", a.vnc.message)
			}
			if len(*windows) != 1 || a.vnc.open || a.vnc.pending != nil {
				t.Fatal("VNC did not open its native window", a.vnc.message)
			}
			v := a.vnc.runs[0].native
			if !drainVNCUpdates(updates, func() bool {
				return v.State() == "connected" && v.FrameVersion() > 0
			}, 10*time.Second) {
				t.Fatal("native RFB viewer did not reach connected framebuffer state")
			}
			// Render in headless tester and verify GPU bitmap uploaded pixels.
			tt := ui.NewTester(v.View, 900, 600)
			if _, ok := tt.Find("远程桌面"); !ok {
				t.Fatal("native VNC canvas missing")
			}
			fw, fh := v.FrameSize()
			if !v.HasBitmap() || fw != 64 || fh != 48 {
				t.Fatalf("unexpected bitmap state: bitmap=%v fb=%dx%d", v.HasBitmap(), fw, fh)
			}
			if !drainVNCUpdates(updates, func() bool { return gotClip == "你好世界-RFB" }, 5*time.Second) {
				t.Fatalf("remote UTF-8 clipboard did not sync, got %q", gotClip)
			}

			w := (*windows)[0]
			a.lock()
			w.finishPendingUpdates()
			if w.closed != 1 || w.hidden != 1 || a.vnc.open || len(a.vnc.runs) != 0 {
				t.Fatal("lock left a VNC viewer open")
			}
			select {
			case <-srv.closed:
			case <-time.After(5 * time.Second):
				t.Fatal("lock leaked the VNC target socket")
			}
		})
	}
}

func TestVNCCancelPendingOpenRejectsLateViewer(t *testing.T) {
	a, updates, windows := vncUIFixture(t)
	a.startVNC()
	select {
	case update := <-updates:
		a.closeVNCDialog()
		update()
	case <-time.After(15 * time.Second):
		t.Fatal("VNC setup did not return")
	}
	if len(*windows) != 0 || a.vnc.open || a.vnc.pending != nil || len(a.vnc.runs) != 0 {
		t.Fatal("cancelled VNC setup opened a late viewer")
	}
}

func TestVNCDisconnectedViewerReleasesSlotAndRetainsReconnectTarget(t *testing.T) {
	updates := make(chan func(), 2)
	a := &app{online: true, dispatch: func(fn func()) { updates <- fn }}
	a.epoch.Store(3)
	a.vnc.host, a.vnc.address, a.vnc.port, a.vnc.mode = "server", "127.0.0.1", "5901", "ssh"
	var ended *vncRun
	for range 8 {
		_, cancel := context.WithCancel(context.Background())
		run := &vncRun{cancel: cancel}
		a.vnc.runs = append(a.vnc.runs, run)
		if ended == nil {
			ended = run
		}
		t.Cleanup(cancel)
	}
	window := &fakeToolsWindow{onClosed: func() { a.stopVNC(ended) }}
	ended.window = window
	a.finishVNC(ended, a.epoch.Load(), context.Background(), errors.New("synthetic tunnel disconnect"))
	select {
	case fn := <-updates:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("disconnect did not reach UI")
	}
	window.finishPendingUpdates()
	if len(a.vnc.runs) != 7 || window.closed != 1 || window.hidden != 1 || ended.window != nil {
		t.Fatal("disconnected viewer retained its window slot", len(a.vnc.runs), window.closed)
	}
	if !strings.Contains(a.status, "synthetic tunnel disconnect") {
		t.Fatal("disconnect reason was not retained", a.status)
	}
	a.openVNC("server")
	if (a.vnc.address != "127.0.0.1" || a.vnc.port != "5901" || a.vnc.mode != "ssh") || !a.vnc.open {
		t.Fatal("existing reconnect entry lost the selected target")
	}
	a.finishVNC(ended, a.epoch.Load(), context.Background(), errors.New("late completion"))
	(<-updates)()
	if len(a.vnc.runs) != 7 || window.closed != 1 {
		t.Fatal("repeated completion closed another viewer")
	}
}

func TestVNCOldGenerationCannotCloseCurrentViewer(t *testing.T) {
	updates := make(chan func(), 1)
	a := &app{online: true, dispatch: func(fn func()) { updates <- fn }}
	a.epoch.Store(4)
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	run := &vncRun{cancel: cancel}
	window := &fakeToolsWindow{onClosed: func() { a.stopVNC(run) }}
	run.window = window
	a.vnc.runs = []*vncRun{run}
	a.finishVNC(run, 3, context.Background(), errors.New("stale disconnect"))
	(<-updates)()
	if len(a.vnc.runs) != 1 || window.hidden != 0 || run.window == nil || a.status != "" {
		t.Fatal("stale transport completion changed current owner state")
	}
}

func TestVNCKeymapCmdToCtrlAndTrackpadScrollAccumulator(t *testing.T) {
	// Test Cmd->Ctrl on darwin vs raw Super.
	ksRaw, xtRaw := rfbui.MapKeyEvent(ui.InputEvent{Kind: ui.InputKeyDown, Code: ui.CodeSuperLeft}, false)
	if ksRaw != rfb.XKSuperL || xtRaw != 0x15b {
		t.Fatalf("raw Super mismatch: ks=0x%x xt=0x%x", ksRaw, xtRaw)
	}
	if runtime.GOOS == "darwin" {
		ksMapped, xtMapped := rfbui.MapKeyEvent(ui.InputEvent{Kind: ui.InputKeyDown, Code: ui.CodeSuperLeft}, true)
		if ksMapped != rfb.XKControlL || xtMapped != 0x1d {
			t.Fatalf("macOS Cmd->Ctrl mismatch: ks=0x%x xt=0x%x", ksMapped, xtMapped)
		}
	}
	ksC, xtC := rfbui.MapKeyEvent(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyC, Code: ui.CodeKeyC, Mods: ui.Shift}, true)
	if ksC != 'C' || xtC != 0x2e {
		t.Fatalf("shifted key C mismatch: ks=0x%x xt=0x%x", ksC, xtC)
	}

	// Test trackpad smooth scroll accumulator.
	var acc rfbui.ScrollAccumulator
	sx, sy := acc.Push(0, 10, true, false)
	if sx != 0 || sy != 0 {
		t.Fatalf("sub-threshold delta should not emit step: %d,%d", sx, sy)
	}
	sx, sy = acc.Push(0, 16, true, false)
	if sx != 0 || sy != 1 {
		t.Fatalf("accumulated delta should emit 1 down step: %d,%d", sx, sy)
	}
	// Direction reversal resets remainder cleanly.
	sx, sy = acc.Push(0, -24, true, false)
	if sx != 0 || sy != -1 {
		t.Fatalf("reversed delta should emit -1 up step: %d,%d", sx, sy)
	}
	// Tiny momentum drift is ignored.
	sx, sy = acc.Push(0.5, 0.8, true, true)
	if sx != 0 || sy != 0 {
		t.Fatalf("tiny momentum drift should be ignored: %d,%d", sx, sy)
	}
	// Discrete mouse wheel emits immediately.
	sx, sy = acc.Push(0, 3, false, false)
	if sx != 0 || sy != 1 {
		t.Fatalf("discrete mouse wheel mismatch: %d,%d", sx, sy)
	}
}

func TestVNCAssistDiagnosisParserAndTigerVNCCommand(t *testing.T) {
	sample := `=== SESSIONS ===
Class=user Type=x11 Active=no Display=:0
Class=greeter Type=x11 Active=yes Display=:1
=== DPMS ===
  Monitor is Off
=== LISTEN ===
LISTEN 0 5 127.0.0.1:5901 0.0.0.0:* users:(("Xtigervnc",pid=221,fd=8))`
	diag := parseVNCAssistDiagnosis(sample)
	if !diag.HasVT8Lock || !diag.HasDPMSOff || !diag.HasTigerVNC || diag.TigerPort != "5901" {
		t.Fatalf("diagnosis parser mismatch: %+v", diag)
	}
	if !strings.Contains(diag.Summary, "锁屏") || !strings.Contains(diag.Summary, "熄屏") || !strings.Contains(diag.Summary, "5901") {
		t.Fatalf("diagnosis summary missing expected findings: %q", diag.Summary)
	}

	cmd := linuxassist.TigerVNCSetupCommand(5901)
	if !strings.Contains(cmd, "-localhost yes") || !strings.Contains(cmd, "-AcceptSetDesktopSize=1") || !strings.Contains(cmd, "install -m 755 /dev/stdin") {
		t.Fatalf("unexpected TigerVNC setup command: %s", cmd)
	}
	if strings.Contains(cmd, "/etc/") {
		t.Fatal("TigerVNC setup command should not write to /etc/")
	}

	a := &app{online: true, appConnections: appConnections{connections: []vault.Summary{{ID: "h1", Name: "Demo", Host: "10.0.0.1"}}}}
	a.vnc.assist = vncAssistState{
		open:        true,
		mode:        "diagnose",
		host:        "h1",
		summary:     diag.Summary,
		details:     diag.Details,
		hasVT8Lock:  diag.HasVT8Lock,
		hasDPMSOff:  diag.HasDPMSOff,
		hasTigerVNC: diag.HasTigerVNC,
		tigerPort:   diag.TigerPort,
	}
	tt := ui.NewTester(a.vncAssistDialog, 680, 720)
	for _, label := range []string{"试试方案一", "试试方案二", "切换连接"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatal("missing VNC assist button", label)
		}
	}
}

func TestVNCBlankBannerButtonsAreClickableOverCanvas(t *testing.T) {
	srv := startSyntheticRFBServerWithPixels(t, "", false, [4]byte{0, 0, 0, 0xff})
	diagnoseClicks := 0
	v := rfbui.New(rfbui.Options{
		Context:      context.Background(),
		DialAddr:     srv.addr,
		EnableAssist: true,
		OnDiagnoseWake: func(_ *rfbui.Viewer) {
			diagnoseClicks++
		},
	})
	t.Cleanup(v.Close)
	v.Start()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if v.State() == "connected" && v.FrameVersion() > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if v.State() != "connected" {
		t.Fatalf("viewer did not connect: %s", v.State())
	}
	v.SetPreviewState(nil, "已连接 · 经 SSH", true, false, false, 5*time.Second)
	tt := ui.NewTester(v.View, 900, 600)
	if err := tt.Click("诊断与唤醒"); err != nil {
		t.Fatalf("failed to click blank-screen banner action over live canvas: %v", err)
	}
	if diagnoseClicks != 1 {
		t.Fatalf("expected OnDiagnoseWake to fire once, got %d", diagnoseClicks)
	}
	if err := tt.Click("忽略提示"); err != nil {
		t.Fatalf("failed to click dismiss on blank-screen banner over live canvas: %v", err)
	}
	if _, ok := tt.Find("诊断与唤醒"); ok {
		t.Fatal("blank-screen banner remained visible after clicking dismiss")
	}
}

func TestVNCAutoKeymapDetectsRemoteOSAndToggles(t *testing.T) {
	macSrv := startSyntheticRFBServerCustom(t, "RFB 003.889\n", "MacBook-Pro", [4]byte{0x20, 0x80, 0xd0, 0xff})
	macViewer := rfbui.New(rfbui.Options{
		Context:  context.Background(),
		DialAddr: macSrv.addr,
	})
	t.Cleanup(macViewer.Close)
	macViewer.Start()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if macViewer.State() == "connected" && macViewer.FrameVersion() > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if macViewer.RemoteOS() != rfb.RemoteOSMacOS {
		t.Fatalf("expected RemoteOSMacOS, got %v", macViewer.RemoteOS())
	}
	if want := rfbui.AutoKeymapMode(runtime.GOOS, rfb.RemoteOSMacOS); macViewer.KeymapMode() != want {
		t.Fatalf("Mac target auto keymap = %v, want %v", macViewer.KeymapMode(), want)
	}

	linuxSrv := startSyntheticRFBServerCustom(t, "RFB 003.008\n", "debian:0", [4]byte{0x20, 0x80, 0xd0, 0xff})
	linuxViewer := rfbui.New(rfbui.Options{
		Context:  context.Background(),
		DialAddr: linuxSrv.addr,
	})
	t.Cleanup(linuxViewer.Close)
	linuxViewer.Start()
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if linuxViewer.State() == "connected" && linuxViewer.FrameVersion() > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if linuxViewer.RemoteOS() != rfb.RemoteOSLinux {
		t.Fatalf("expected RemoteOSLinux, got %v", linuxViewer.RemoteOS())
	}
	initialMode := linuxViewer.KeymapMode()
	if want := rfbui.AutoKeymapMode(runtime.GOOS, rfb.RemoteOSLinux); initialMode != want {
		t.Fatalf("Linux target auto keymap = %v, want %v", initialMode, want)
	}

	tt := ui.NewTester(linuxViewer.View, 900, 600)
	if err := tt.Click("快捷键映射"); err != nil {
		t.Fatalf("failed to click rail keymap toggle: %v", err)
	}
	if linuxViewer.KeymapMode() == initialMode {
		t.Fatalf("rail keymap toggle did not change mode (still %v)", linuxViewer.KeymapMode())
	}
	if err := tt.Click("更多操作"); err != nil {
		t.Fatalf("failed to open more popover: %v", err)
	}
	checkboxLabel := "⌘ 键映射为 Ctrl"
	if runtime.GOOS != "darwin" {
		checkboxLabel = "Ctrl 键映射为 ⌘"
	}
	if err := tt.Click(checkboxLabel); err != nil {
		t.Fatalf("failed to toggle keymap checkbox %q in more popover: %v", checkboxLabel, err)
	}
	if linuxViewer.KeymapMode() != initialMode {
		t.Fatalf("more popover checkbox did not restore mode %v (got %v)", initialMode, linuxViewer.KeymapMode())
	}
}

type syntheticRFBServer struct {
	addr   string
	closed chan struct{}
}

func startSyntheticRFBServer(t *testing.T, password string, sendClipboard bool) *syntheticRFBServer {
	return startSyntheticRFBServerWithPixels(t, password, sendClipboard, [4]byte{0x20, 0x80, 0xd0, 0xff})
}

func startSyntheticRFBServerWithPixels(t *testing.T, password string, sendClipboard bool, pixel [4]byte) *syntheticRFBServer {
	return startSyntheticRFBServerFull(t, "RFB 003.008\n", "Test", password, sendClipboard, pixel)
}

func startSyntheticRFBServerCustom(t *testing.T, protoVer, desktopName string, pixel [4]byte) *syntheticRFBServer {
	return startSyntheticRFBServerFull(t, protoVer, desktopName, "", false, pixel)
}

func startSyntheticRFBServerFull(t *testing.T, protoVer, desktopName, password string, sendClipboard bool, pixel [4]byte) *syntheticRFBServer {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	srv := &syntheticRFBServer{addr: ln.Addr().String(), closed: make(chan struct{})}
	var closeOnce sync.Once
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() {
					c.Close()
					closeOnce.Do(func() { close(srv.closed) })
				}()
				handleSyntheticRFBConn(c, protoVer, desktopName, password, sendClipboard, pixel)
			}(conn)
		}
	}()
	return srv
}

func handleSyntheticRFBConn(c net.Conn, protoVer, desktopName, password string, sendClipboard bool, pixel [4]byte) {
	_, _ = c.Write([]byte(protoVer))
	ver := make([]byte, 12)
	if _, err := io.ReadFull(c, ver); err != nil {
		return
	}
	if password == "" {
		_, _ = c.Write([]byte{1, 1}) // 1 type: None
		sel := make([]byte, 1)
		if _, err := io.ReadFull(c, sel); err != nil {
			return
		}
		_, _ = c.Write([]byte{0, 0, 0, 0})
	} else {
		_, _ = c.Write([]byte{1, 2}) // 1 type: VNCAuth
		sel := make([]byte, 1)
		if _, err := io.ReadFull(c, sel); err != nil {
			return
		}
		challenge := []byte("0123456789abcdef")
		_, _ = c.Write(challenge)
		resp := make([]byte, 16)
		if _, err := io.ReadFull(c, resp); err != nil {
			return
		}
		expected := vncAuthEncryptForTest(password, challenge)
		if string(resp) != string(expected) {
			_, _ = c.Write([]byte{0, 0, 0, 1})
			return
		}
		_, _ = c.Write([]byte{0, 0, 0, 0})
	}
	// Read ClientInit.
	ci := make([]byte, 1)
	if _, err := io.ReadFull(c, ci); err != nil {
		return
	}
	// Send ServerInit (64x48, 32-bit RGBX).
	si := make([]byte, 24+len(desktopName))
	binary.BigEndian.PutUint16(si[0:2], 64)
	binary.BigEndian.PutUint16(si[2:4], 48)
	si[4] = 32 // bpp
	si[5] = 24 // depth
	si[6] = 0  // little endian
	si[7] = 1  // true color
	binary.BigEndian.PutUint16(si[8:10], 255)
	binary.BigEndian.PutUint16(si[10:12], 255)
	binary.BigEndian.PutUint16(si[12:14], 255)
	si[14], si[15], si[16] = 0, 8, 16
	binary.BigEndian.PutUint32(si[20:24], uint32(len(desktopName)))
	copy(si[24:], desktopName)
	_, _ = c.Write(si)

	sentFrame := false
	buf := make([]byte, 1)
	for {
		if _, err := io.ReadFull(c, buf); err != nil {
			return
		}
		switch buf[0] {
		case 0: // SetPixelFormat
			_, _ = io.ReadFull(c, make([]byte, 19))
		case 2: // SetEncodings
			hdr := make([]byte, 3)
			if _, err := io.ReadFull(c, hdr); err != nil {
				return
			}
			n := int(binary.BigEndian.Uint16(hdr[1:3]))
			_, _ = io.ReadFull(c, make([]byte, n*4))
		case 3: // FramebufferUpdateRequest
			_, _ = io.ReadFull(c, make([]byte, 9))
			if !sentFrame {
				sentFrame = true
				var fbu [16]byte
				fbu[0] = 0 // FramebufferUpdate
				binary.BigEndian.PutUint16(fbu[2:4], 1)
				binary.BigEndian.PutUint16(fbu[8:10], 64)
				binary.BigEndian.PutUint16(fbu[10:12], 48)
				_, _ = c.Write(fbu[:])
				pix := make([]byte, 64*48*4)
				for i := 0; i < len(pix); i += 4 {
					pix[i], pix[i+1], pix[i+2], pix[i+3] = pixel[0], pixel[1], pixel[2], pixel[3]
				}
				_, _ = c.Write(pix)
				if sendClipboard {
					// Send ExtendedClipboard UTF-8 Provide (uncompressed raw? No, RFC uses zlib, or Latin-1 fallback; send ServerCutText + ExtCaps).
					// Send ExtClipboard Caps then zlib-compressed UTF-8 Provide.
					sendExtClipboardUTF8(c, "你好世界-RFB")
				}
			}
		case 4: // KeyEvent
			_, _ = io.ReadFull(c, make([]byte, 7))
		case 5: // PointerEvent
			_, _ = io.ReadFull(c, make([]byte, 5))
		case 6: // ClientCutText
			hdr := make([]byte, 7)
			if _, err := io.ReadFull(c, hdr); err != nil {
				return
			}
			n := int32(binary.BigEndian.Uint32(hdr[3:7]))
			if n < 0 {
				n = -n
			}
			_, _ = io.ReadFull(c, make([]byte, n))
		case 255: // QEMU
			_, _ = io.ReadFull(c, make([]byte, 11))
		}
	}
}

func sendExtClipboardUTF8(c net.Conn, text string) {
	// Announce Caps first (flags: Caps | Provide | UTF8, plus 4-byte max UTF-8 size).
	var caps [16]byte
	caps[0] = 3 // ServerCutText
	negLen := int32(-8)
	binary.BigEndian.PutUint32(caps[4:8], uint32(negLen))
	binary.BigEndian.PutUint32(caps[8:12], (1<<24)|(1<<28)|1)
	binary.BigEndian.PutUint32(caps[12:16], 65536)
	_, _ = c.Write(caps[:])

	// Build zlib payload: uint32(len) + utf8 bytes.
	raw := make([]byte, 4+len(text))
	binary.BigEndian.PutUint32(raw[0:4], uint32(len(text)))
	copy(raw[4:], text)
	compressed := zlibCompressTest(raw)
	payloadLen := 4 + len(compressed)
	hdr := make([]byte, 8+payloadLen)
	hdr[0] = 3
	neg := int32(-payloadLen)
	binary.BigEndian.PutUint32(hdr[4:8], uint32(neg))
	binary.BigEndian.PutUint32(hdr[8:12], (1<<28)|1) // Provide | UTF8
	copy(hdr[12:], compressed)
	_, _ = c.Write(hdr)
}

func zlibCompressTest(data []byte) []byte {
	var b bytes.Buffer
	w := zlib.NewWriter(&b)
	_, _ = w.Write(data)
	_ = w.Close()
	return b.Bytes()
}

func vncAuthEncryptForTest(password string, challenge []byte) []byte {
	var key [8]byte
	for i := 0; i < len(password) && i < 8; i++ {
		b := password[i]
		var rev byte
		for bit := 0; bit < 8; bit++ {
			if b&(1<<bit) != 0 {
				rev |= 1 << (7 - bit)
			}
		}
		key[i] = rev
	}
	block, _ := des.NewCipher(key[:])
	out := make([]byte, 16)
	block.Encrypt(out[0:8], challenge[0:8])
	block.Encrypt(out[8:16], challenge[8:16])
	return out
}
