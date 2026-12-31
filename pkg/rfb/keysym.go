package rfb

// Standard X11 keysyms used by RFB KeyEvent and QEMUExtendedKeyEvent.
const (
	XKBackSpace uint32 = 0xff08
	XKTab       uint32 = 0xff09
	XKReturn    uint32 = 0xff0d
	XKEscape    uint32 = 0xff1b
	XKHome      uint32 = 0xff50
	XKLeft      uint32 = 0xff51
	XKUp        uint32 = 0xff52
	XKRight     uint32 = 0xff53
	XKDown      uint32 = 0xff54
	XKPageUp    uint32 = 0xff55
	XKPageDown  uint32 = 0xff56
	XKEnd       uint32 = 0xff57
	XKInsert    uint32 = 0xff63
	XKDelete    uint32 = 0xffff

	XKF1  uint32 = 0xffbe
	XKF2  uint32 = 0xffbf
	XKF3  uint32 = 0xffc0
	XKF4  uint32 = 0xffc1
	XKF5  uint32 = 0xffc2
	XKF6  uint32 = 0xffc3
	XKF7  uint32 = 0xffc4
	XKF8  uint32 = 0xffc5
	XKF9  uint32 = 0xffc6
	XKF10 uint32 = 0xffc7
	XKF11 uint32 = 0xffc8
	XKF12 uint32 = 0xffc9

	XKShiftL   uint32 = 0xffe1
	XKShiftR   uint32 = 0xffe2
	XKControlL uint32 = 0xffe3
	XKControlR uint32 = 0xffe4
	XKCapsLock uint32 = 0xffe5
	XKAltL     uint32 = 0xffe9
	XKAltR     uint32 = 0xffea
	XKSuperL   uint32 = 0xffeb
	XKSuperR   uint32 = 0xffec
)

// UnicodeKeysym converts a Unicode rune to an X11 keysym per RFC 6143 / X11 spec.
func UnicodeKeysym(r rune) uint32 {
	if r >= 0x20 && r <= 0x7e {
		return uint32(r)
	}
	if r >= 0xa0 && r <= 0xff {
		return uint32(r)
	}
	if r >= 0x0100 && r <= 0x10ffff {
		return 0x01000000 | uint32(r)
	}
	return 0
}
