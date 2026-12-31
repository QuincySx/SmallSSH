package rfbui

import (
	"math"
	"runtime"

	"github.com/egoist/mygo/ui"
	"sshclient/pkg/rfb"
)

// ScrollAccumulator converts high-resolution trackpad pixel deltas into smooth,
// predictable RFB wheel clicks while keeping discrete mouse wheels immediate.
type ScrollAccumulator struct {
	accX, accY float32
}

const trackpadStepDIP float32 = 24

// Push accumulates a scroll event and returns discrete RFB wheel steps.
func (a *ScrollAccumulator) Push(dx, dy float32, precise, momentum bool) (stepsX, stepsY int) {
	if !precise {
		if dx > 0 {
			stepsX = 1
		} else if dx < 0 {
			stepsX = -1
		}
		if dy > 0 {
			stepsY = 1
		} else if dy < 0 {
			stepsY = -1
		}
		a.accX, a.accY = 0, 0
		return stepsX, stepsY
	}
	if momentum && math.Abs(float64(dx)) < 1.5 && math.Abs(float64(dy)) < 1.5 {
		return 0, 0
	}
	if dx != 0 && (a.accX > 0 && dx < 0 || a.accX < 0 && dx > 0) {
		a.accX = 0
	}
	if dy != 0 && (a.accY > 0 && dy < 0 || a.accY < 0 && dy > 0) {
		a.accY = 0
	}
	a.accX += dx
	a.accY += dy
	for a.accX >= trackpadStepDIP {
		stepsX++
		a.accX -= trackpadStepDIP
	}
	for a.accX <= -trackpadStepDIP {
		stepsX--
		a.accX += trackpadStepDIP
	}
	for a.accY >= trackpadStepDIP {
		stepsY++
		a.accY -= trackpadStepDIP
	}
	for a.accY <= -trackpadStepDIP {
		stepsY--
		a.accY += trackpadStepDIP
	}
	if stepsX > 4 {
		stepsX = 4
	} else if stepsX < -4 {
		stepsX = -4
	}
	if stepsY > 4 {
		stepsY = 4
	} else if stepsY < -4 {
		stepsY = -4
	}
	return stepsX, stepsY
}

// Reset clears any accumulated sub-step delta.
func (a *ScrollAccumulator) Reset() { a.accX, a.accY = 0, 0 }

// KeymapMode controls how local primary shortcut modifiers translate to the remote OS.
type KeymapMode uint8

const (
	// KeymapNative passes modifier keys through unchanged (e.g. Mac->Mac, Linux->Linux, Win<->Linux).
	KeymapNative KeymapMode = iota
	// KeymapCmdToCtrl maps local macOS Command (Super) to remote Control (Mac->Linux/Windows).
	KeymapCmdToCtrl
	// KeymapCtrlToCmd maps local Control to remote macOS Command/Super (Linux/Windows->Mac).
	KeymapCtrlToCmd
)

// AutoKeymapMode picks the symmetric shortcut translation for a (localGOOS, remoteOS) pair.
// Matching modifier families (Mac->Mac, Linux/Win->Linux/Win) pass through unchanged, while
// cross-family sessions translate automatically (Mac->Linux/Win: Cmd->Ctrl, Linux/Win->Mac: Ctrl->Cmd).
func AutoKeymapMode(localGOOS string, remoteOS rfb.RemoteOS) KeymapMode {
	if localGOOS == "darwin" {
		if remoteOS == rfb.RemoteOSMacOS {
			return KeymapNative
		}
		return KeymapCmdToCtrl
	}
	if remoteOS == rfb.RemoteOSMacOS {
		return KeymapCtrlToCmd
	}
	return KeymapNative
}

// PreferredTranslateMode returns the active cross-family translation mode for localGOOS.
func PreferredTranslateMode(localGOOS string) KeymapMode {
	if localGOOS == "darwin" {
		return KeymapCmdToCtrl
	}
	return KeymapCtrlToCmd
}

// MapKeyEvent maps a MyGo InputKeyDown/InputKeyUp event to an X11 keysym and
// QEMU XT scancode. When cmdToCtrl is true on macOS, Command (Super) maps
// seamlessly to remote Control so Cmd+C/V/X/A/Z/F work natively on remote hosts.
func MapKeyEvent(ev ui.InputEvent, cmdToCtrl bool) (keysym uint32, xtCode uint32) {
	mode := KeymapNative
	if cmdToCtrl && runtime.GOOS == "darwin" {
		mode = KeymapCmdToCtrl
	}
	return MapKeyEventMode(ev, mode)
}

// MapKeyEventMode maps a MyGo InputKeyDown/InputKeyUp event using an explicit KeymapMode.
func MapKeyEventMode(ev ui.InputEvent, mode KeymapMode) (keysym uint32, xtCode uint32) {
	code := ev.Code
	switch mode {
	case KeymapCmdToCtrl:
		switch code {
		case ui.CodeSuperLeft:
			return rfb.XKControlL, 0x1d
		case ui.CodeSuperRight:
			return rfb.XKControlR, 0x11d
		}
	case KeymapCtrlToCmd:
		switch code {
		case ui.CodeControlLeft:
			return rfb.XKSuperL, 0x15b
		case ui.CodeControlRight:
			return rfb.XKSuperR, 0x15c
		}
	}
	switch code {
	case ui.CodeShiftLeft:
		return rfb.XKShiftL, 0x2a
	case ui.CodeShiftRight:
		return rfb.XKShiftR, 0x36
	case ui.CodeControlLeft:
		return rfb.XKControlL, 0x1d
	case ui.CodeControlRight:
		return rfb.XKControlR, 0x11d
	case ui.CodeAltLeft:
		return rfb.XKAltL, 0x38
	case ui.CodeAltRight:
		return rfb.XKAltR, 0x138
	case ui.CodeSuperLeft:
		return rfb.XKSuperL, 0x15b
	case ui.CodeSuperRight:
		return rfb.XKSuperR, 0x15c
	case ui.CodeCapsLock:
		return rfb.XKCapsLock, 0x3a
	}

	xt := XTScancode(code)
	shifted := ev.Mods&ui.Shift != 0

	switch ev.Key {
	case ui.KeyEnter:
		return rfb.XKReturn, xtOr(xt, 0x1c)
	case ui.KeyEscape:
		return rfb.XKEscape, xtOr(xt, 0x01)
	case ui.KeyBackspace:
		return rfb.XKBackSpace, xtOr(xt, 0x0e)
	case ui.KeyTab:
		return rfb.XKTab, xtOr(xt, 0x0f)
	case ui.KeySpace:
		return 0x20, xtOr(xt, 0x39)
	case ui.KeyDelete:
		return rfb.XKDelete, xtOr(xt, 0x153)
	case ui.KeyInsert:
		return rfb.XKInsert, xtOr(xt, 0x152)
	case ui.KeyHome:
		return rfb.XKHome, xtOr(xt, 0x147)
	case ui.KeyEnd:
		return rfb.XKEnd, xtOr(xt, 0x14f)
	case ui.KeyPageUp:
		return rfb.XKPageUp, xtOr(xt, 0x149)
	case ui.KeyPageDown:
		return rfb.XKPageDown, xtOr(xt, 0x151)
	case ui.KeyLeft:
		return rfb.XKLeft, xtOr(xt, 0x14b)
	case ui.KeyRight:
		return rfb.XKRight, xtOr(xt, 0x14d)
	case ui.KeyUp:
		return rfb.XKUp, xtOr(xt, 0x148)
	case ui.KeyDown:
		return rfb.XKDown, xtOr(xt, 0x150)
	case ui.KeyF1:
		return rfb.XKF1, xtOr(xt, 0x3b)
	case ui.KeyF2:
		return rfb.XKF2, xtOr(xt, 0x3c)
	case ui.KeyF3:
		return rfb.XKF3, xtOr(xt, 0x3d)
	case ui.KeyF4:
		return rfb.XKF4, xtOr(xt, 0x3e)
	case ui.KeyF5:
		return rfb.XKF5, xtOr(xt, 0x3f)
	case ui.KeyF6:
		return rfb.XKF6, xtOr(xt, 0x40)
	case ui.KeyF7:
		return rfb.XKF7, xtOr(xt, 0x41)
	case ui.KeyF8:
		return rfb.XKF8, xtOr(xt, 0x42)
	case ui.KeyF9:
		return rfb.XKF9, xtOr(xt, 0x43)
	case ui.KeyF10:
		return rfb.XKF10, xtOr(xt, 0x44)
	case ui.KeyF11:
		return rfb.XKF11, xtOr(xt, 0x57)
	case ui.KeyF12:
		return rfb.XKF12, xtOr(xt, 0x58)
	}

	if ev.Key >= ui.KeyA && ev.Key <= ui.KeyZ {
		ch := byte('a') + byte(ev.Key-ui.KeyA)
		if shifted {
			ch = byte('A') + byte(ev.Key-ui.KeyA)
		}
		return uint32(ch), xt
	}
	if ev.Key >= ui.Key0 && ev.Key <= ui.Key9 {
		const shiftedDigits = ")!@#$%^&*("
		idx := int(ev.Key - ui.Key0)
		if shifted {
			return uint32(shiftedDigits[idx]), xt
		}
		return uint32('0' + idx), xt
	}

	switch ev.Key {
	case ui.KeyMinus:
		return pickShift('-', '_', shifted), xt
	case ui.KeyEqual:
		return pickShift('=', '+', shifted), xt
	case ui.KeyBracketLeft:
		return pickShift('[', '{', shifted), xt
	case ui.KeyBracketRight:
		return pickShift(']', '}', shifted), xt
	case ui.KeyBackslash:
		return pickShift('\\', '|', shifted), xt
	case ui.KeySemicolon:
		return pickShift(';', ':', shifted), xt
	case ui.KeyQuote:
		return pickShift('\'', '"', shifted), xt
	case ui.KeyBackquote:
		return pickShift('`', '~', shifted), xt
	case ui.KeyComma:
		return pickShift(',', '<', shifted), xt
	case ui.KeyPeriod:
		return pickShift('.', '>', shifted), xt
	case ui.KeySlash:
		return pickShift('/', '?', shifted), xt
	}
	return 0, xt
}

func pickShift(normal, shifted byte, isShifted bool) uint32 {
	if isShifted {
		return uint32(shifted)
	}
	return uint32(normal)
}

func xtOr(xt, fallback uint32) uint32 {
	if xt != 0 {
		return xt
	}
	return fallback
}

// XTScancode returns the QEMU RFB Extended Key Event XT scancode for a MyGo KeyCode.
func XTScancode(code ui.KeyCode) uint32 {
	switch code {
	case ui.CodeEscape:
		return 0x01
	case ui.CodeDigit1:
		return 0x02
	case ui.CodeDigit2:
		return 0x03
	case ui.CodeDigit3:
		return 0x04
	case ui.CodeDigit4:
		return 0x05
	case ui.CodeDigit5:
		return 0x06
	case ui.CodeDigit6:
		return 0x07
	case ui.CodeDigit7:
		return 0x08
	case ui.CodeDigit8:
		return 0x09
	case ui.CodeDigit9:
		return 0x0a
	case ui.CodeDigit0:
		return 0x0b
	case ui.CodeMinus:
		return 0x0c
	case ui.CodeEqual:
		return 0x0d
	case ui.CodeBackspace:
		return 0x0e
	case ui.CodeTab:
		return 0x0f
	case ui.CodeKeyQ:
		return 0x10
	case ui.CodeKeyW:
		return 0x11
	case ui.CodeKeyE:
		return 0x12
	case ui.CodeKeyR:
		return 0x13
	case ui.CodeKeyT:
		return 0x14
	case ui.CodeKeyY:
		return 0x15
	case ui.CodeKeyU:
		return 0x16
	case ui.CodeKeyI:
		return 0x17
	case ui.CodeKeyO:
		return 0x18
	case ui.CodeKeyP:
		return 0x19
	case ui.CodeBracketLeft:
		return 0x1a
	case ui.CodeBracketRight:
		return 0x1b
	case ui.CodeEnter:
		return 0x1c
	case ui.CodeControlLeft:
		return 0x1d
	case ui.CodeKeyA:
		return 0x1e
	case ui.CodeKeyS:
		return 0x1f
	case ui.CodeKeyD:
		return 0x20
	case ui.CodeKeyF:
		return 0x21
	case ui.CodeKeyG:
		return 0x22
	case ui.CodeKeyH:
		return 0x23
	case ui.CodeKeyJ:
		return 0x24
	case ui.CodeKeyK:
		return 0x25
	case ui.CodeKeyL:
		return 0x26
	case ui.CodeSemicolon:
		return 0x27
	case ui.CodeQuote:
		return 0x28
	case ui.CodeBackquote:
		return 0x29
	case ui.CodeShiftLeft:
		return 0x2a
	case ui.CodeBackslash:
		return 0x2b
	case ui.CodeKeyZ:
		return 0x2c
	case ui.CodeKeyX:
		return 0x2d
	case ui.CodeKeyC:
		return 0x2e
	case ui.CodeKeyV:
		return 0x2f
	case ui.CodeKeyB:
		return 0x30
	case ui.CodeKeyN:
		return 0x31
	case ui.CodeKeyM:
		return 0x32
	case ui.CodeComma:
		return 0x33
	case ui.CodePeriod:
		return 0x34
	case ui.CodeSlash:
		return 0x35
	case ui.CodeShiftRight:
		return 0x36
	case ui.CodeAltLeft:
		return 0x38
	case ui.CodeSpace:
		return 0x39
	case ui.CodeCapsLock:
		return 0x3a
	case ui.CodeF1:
		return 0x3b
	case ui.CodeF2:
		return 0x3c
	case ui.CodeF3:
		return 0x3d
	case ui.CodeF4:
		return 0x3e
	case ui.CodeF5:
		return 0x3f
	case ui.CodeF6:
		return 0x40
	case ui.CodeF7:
		return 0x41
	case ui.CodeF8:
		return 0x42
	case ui.CodeF9:
		return 0x43
	case ui.CodeF10:
		return 0x44
	case ui.CodeF11:
		return 0x57
	case ui.CodeF12:
		return 0x58
	case ui.CodeNumpadEnter:
		return 0x11c
	case ui.CodeControlRight:
		return 0x11d
	case ui.CodeAltRight:
		return 0x138
	case ui.CodeHome:
		return 0x147
	case ui.CodeArrowUp:
		return 0x148
	case ui.CodePageUp:
		return 0x149
	case ui.CodeArrowLeft:
		return 0x14b
	case ui.CodeArrowRight:
		return 0x14d
	case ui.CodeEnd:
		return 0x14f
	case ui.CodeArrowDown:
		return 0x150
	case ui.CodePageDown:
		return 0x151
	case ui.CodeInsert:
		return 0x152
	case ui.CodeDelete:
		return 0x153
	case ui.CodeSuperLeft:
		return 0x15b
	case ui.CodeSuperRight:
		return 0x15c
	default:
		return 0
	}
}
