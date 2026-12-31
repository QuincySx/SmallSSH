package rfbui

import (
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
	"sshclient/pkg/rfb"
)

func TestMapKeyEventAndScrollAccumulator(t *testing.T) {
	ksRaw, xtRaw := MapKeyEvent(ui.InputEvent{Kind: ui.InputKeyDown, Code: ui.CodeSuperLeft}, false)
	if ksRaw != rfb.XKSuperL || xtRaw != 0x15b {
		t.Fatalf("raw Super mismatch: ks=0x%x xt=0x%x", ksRaw, xtRaw)
	}
	if runtime.GOOS == "darwin" {
		ksMapped, xtMapped := MapKeyEvent(ui.InputEvent{Kind: ui.InputKeyDown, Code: ui.CodeSuperLeft}, true)
		if ksMapped != rfb.XKControlL || xtMapped != 0x1d {
			t.Fatalf("macOS Cmd->Ctrl mismatch: ks=0x%x xt=0x%x", ksMapped, xtMapped)
		}
	}
	ksC, xtC := MapKeyEvent(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyC, Code: ui.CodeKeyC, Mods: ui.Shift}, true)
	if ksC != 'C' || xtC != 0x2e {
		t.Fatalf("shifted key C mismatch: ks=0x%x xt=0x%x", ksC, xtC)
	}

	var acc ScrollAccumulator
	sx, sy := acc.Push(0, 10, true, false)
	if sx != 0 || sy != 0 {
		t.Fatalf("sub-threshold delta should not emit step: %d,%d", sx, sy)
	}
	sx, sy = acc.Push(0, 16, true, false)
	if sx != 0 || sy != 1 {
		t.Fatalf("accumulated delta should emit 1 down step: %d,%d", sx, sy)
	}
	sx, sy = acc.Push(0, -24, true, false)
	if sx != 0 || sy != -1 {
		t.Fatalf("reversed delta should emit -1 up step: %d,%d", sx, sy)
	}
	sx, sy = acc.Push(0.5, 0.8, true, true)
	if sx != 0 || sy != 0 {
		t.Fatalf("tiny momentum drift should be ignored: %d,%d", sx, sy)
	}
	sx, sy = acc.Push(0, 3, false, false)
	if sx != 0 || sy != 1 {
		t.Fatalf("discrete mouse wheel mismatch: %d,%d", sx, sy)
	}
}

func TestAutoKeymapModeAndSymmetricTranslation(t *testing.T) {
	cases := []struct {
		local  string
		remote rfb.RemoteOS
		want   KeymapMode
	}{
		{"darwin", rfb.RemoteOSMacOS, KeymapNative},
		{"darwin", rfb.RemoteOSLinux, KeymapCmdToCtrl},
		{"darwin", rfb.RemoteOSWindows, KeymapCmdToCtrl},
		{"darwin", rfb.RemoteOSUnknown, KeymapCmdToCtrl},
		{"linux", rfb.RemoteOSLinux, KeymapNative},
		{"linux", rfb.RemoteOSWindows, KeymapNative},
		{"linux", rfb.RemoteOSUnknown, KeymapNative},
		{"linux", rfb.RemoteOSMacOS, KeymapCtrlToCmd},
		{"windows", rfb.RemoteOSWindows, KeymapNative},
		{"windows", rfb.RemoteOSLinux, KeymapNative},
		{"windows", rfb.RemoteOSUnknown, KeymapNative},
		{"windows", rfb.RemoteOSMacOS, KeymapCtrlToCmd},
	}
	for _, tc := range cases {
		if got := AutoKeymapMode(tc.local, tc.remote); got != tc.want {
			t.Fatalf("AutoKeymapMode(%q, %v) = %v, want %v", tc.local, tc.remote, got, tc.want)
		}
	}

	if ks, xt := MapKeyEventMode(ui.InputEvent{Kind: ui.InputKeyDown, Code: ui.CodeSuperLeft}, KeymapCmdToCtrl); ks != rfb.XKControlL || xt != 0x1d {
		t.Fatalf("CmdToCtrl SuperLeft = (0x%x, 0x%x), want CtrlL", ks, xt)
	}
	if ks, xt := MapKeyEventMode(ui.InputEvent{Kind: ui.InputKeyDown, Code: ui.CodeControlLeft}, KeymapCtrlToCmd); ks != rfb.XKSuperL || xt != 0x15b {
		t.Fatalf("CtrlToCmd ControlLeft = (0x%x, 0x%x), want SuperL", ks, xt)
	}
	if ks, xt := MapKeyEventMode(ui.InputEvent{Kind: ui.InputKeyDown, Code: ui.CodeSuperLeft}, KeymapNative); ks != rfb.XKSuperL || xt != 0x15b {
		t.Fatalf("Native SuperLeft = (0x%x, 0x%x), want SuperL", ks, xt)
	}
	if ks, xt := MapKeyEventMode(ui.InputEvent{Kind: ui.InputKeyDown, Code: ui.CodeControlLeft}, KeymapNative); ks != rfb.XKControlL || xt != 0x1d {
		t.Fatalf("Native ControlLeft = (0x%x, 0x%x), want CtrlL", ks, xt)
	}
}
