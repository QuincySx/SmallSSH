// Package rfb implements a pure-Go RFB (VNC) 3.3/3.7/3.8 client protocol engine
// with modern extensions (VeNCrypt TLS, Tight/ZRLE/Hextile/CopyRect/Zlib/Raw,
// ExtendedDesktopSize, ExtendedClipboard UTF-8, ContinuousUpdates, Fence,
// Cursor, and QEMUExtendedKeyEvent) using only the Go standard library.
package rfb

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"image"
)

// RFB security types.
const (
	SecInvalid  uint8 = 0
	SecNone     uint8 = 1
	SecVNCAuth  uint8 = 2
	SecTight    uint8 = 16
	SecVeNCrypt uint8 = 19
)

// VeNCrypt sub-types.
const (
	VeNCryptPlain     uint32 = 256
	VeNCryptTLSNone   uint32 = 257
	VeNCryptTLSVnc    uint32 = 258
	VeNCryptTLSPlain  uint32 = 259
	VeNCryptX509None  uint32 = 260
	VeNCryptX509Vnc   uint32 = 261
	VeNCryptX509Plain uint32 = 262
)

// RFB encodings and pseudo-encodings.
const (
	EncRaw                  int32 = 0
	EncCopyRect             int32 = 1
	EncRRE                  int32 = 2
	EncHextile              int32 = 5
	EncZlib                 int32 = 6
	EncTight                int32 = 7
	EncZRLE                 int32 = 16
	EncTightPNG             int32 = -260
	EncDesktopSize          int32 = -223
	EncLastRect             int32 = -224
	EncCursor               int32 = -239
	EncQEMUExtendedKeyEvent int32 = -258
	EncExtendedDesktopSize  int32 = -308
	EncFence                int32 = -312
	EncContinuousUpdates    int32 = -313
	EncExtendedClipboard    int32 = -1063131698 // 0xC0A1E5CE

	EncCompressLevel0 int32 = -256 // -256..-247 (levels 0..9)
	EncQualityLevel0  int32 = -32  // -32..-23 (levels 0..9)
)

// Client-to-server message types.
const (
	msgSetPixelFormat           uint8 = 0
	msgSetEncodings             uint8 = 2
	msgFramebufferUpdateRequest uint8 = 3
	msgKeyEvent                 uint8 = 4
	msgPointerEvent             uint8 = 5
	msgClientCutText            uint8 = 6
	msgEnableContinuousUpdates  uint8 = 150
	msgClientFence              uint8 = 248
	msgSetDesktopSize           uint8 = 251
	msgQEMUClientMessage        uint8 = 255
)

// Server-to-client message types.
const (
	srvFramebufferUpdate      uint8 = 0
	srvSetColourMapEntries    uint8 = 1
	srvBell                   uint8 = 2
	srvServerCutText          uint8 = 3
	srvEndOfContinuousUpdates uint8 = 150
	srvServerFence            uint8 = 248
)

// Extended Clipboard format and action flags (TigerVNC / RFB spec).
const (
	clipFormatText uint32 = 1 << 0

	clipActionCaps    uint32 = 1 << 24
	clipActionRequest uint32 = 1 << 25
	clipActionPeek    uint32 = 1 << 26
	clipActionNotify  uint32 = 1 << 27
	clipActionProvide uint32 = 1 << 28

	maxClipboardBytes = 2 << 20 // 2 MiB safety cap
)

// Pointer button masks.
const (
	ButtonLeft       uint8 = 1 << 0
	ButtonMiddle     uint8 = 1 << 1
	ButtonRight      uint8 = 1 << 2
	ButtonWheelUp    uint8 = 1 << 3
	ButtonWheelDown  uint8 = 1 << 4
	ButtonWheelLeft  uint8 = 1 << 5
	ButtonWheelRight uint8 = 1 << 6
)

// PixelFormat describes the RFB wire pixel layout.
type PixelFormat struct {
	BitsPerPixel uint8
	Depth        uint8
	BigEndian    bool
	TrueColor    bool
	RedMax       uint16
	GreenMax     uint16
	BlueMax      uint16
	RedShift     uint8
	GreenShift   uint8
	BlueShift    uint8
}

// canonicalPixelFormat requests 32bpp little-endian R8G8B8X8 matching Go's image.RGBA byte order.
var canonicalPixelFormat = PixelFormat{
	BitsPerPixel: 32,
	Depth:        24,
	BigEndian:    false,
	TrueColor:    true,
	RedMax:       255,
	GreenMax:     255,
	BlueMax:      255,
	RedShift:     0,
	GreenShift:   8,
	BlueShift:    16,
}

// Credentials holds optional VNC login fields supplied by the caller.
type Credentials struct {
	Username string
	Password string
}

// CredentialRequest lists which fields the server requires.
type CredentialRequest struct {
	NeedUsername bool
	NeedPassword bool
}

// CursorShape holds a server-supplied cursor sprite and its hotspot.
type CursorShape struct {
	Image *image.RGBA
	HotX  int
	HotY  int
}

// RemoteOS identifies the operating system family of a remote VNC desktop.
type RemoteOS uint8

const (
	RemoteOSUnknown RemoteOS = iota
	RemoteOSLinux
	RemoteOSWindows
	RemoteOSMacOS
)

// String returns the canonical human-readable OS family name.
func (o RemoteOS) String() string {
	switch o {
	case RemoteOSLinux:
		return "Linux"
	case RemoteOSWindows:
		return "Windows"
	case RemoteOSMacOS:
		return "macOS"
	default:
		return "Unknown"
	}
}

// Config configures a native RFB client connection.
type Config struct {
	Shared bool

	// ServerName is used for standard TLS certificate verification when
	// OnVerifyCertificate is nil.
	ServerName string

	// AllowInsecurePlainAuth opts in to unencrypted VeNCryptPlain authentication.
	// Disabled by default so saved credentials are never sent in cleartext without TLS.
	AllowInsecurePlainAuth bool

	// OnCredentials is called during authentication when the server requires
	// credentials. Returning an error aborts the handshake.
	OnCredentials func(ctx context.Context, req CredentialRequest) (Credentials, error)

	// OnVerifyCertificate is called for TLS-based security types (VeNCrypt TLS/X509)
	// with the peer certificate SHA-256 fingerprint ("SHA256:..."). Returning an
	// error rejects the connection. When nil, anonymous TLS is accepted only for
	// loopback SSH-tunneled sessions if VerifyServer is not required.
	OnVerifyCertificate func(ctx context.Context, fingerprint string) error

	// OnFrame is invoked after one or more rectangles update the framebuffer.
	OnFrame func(dirty image.Rectangle)

	// OnResize is invoked when the server changes the framebuffer dimensions.
	OnResize func(width, height int, supportsClientResize bool)

	// OnCursor is invoked when the server sends a cursor shape update.
	OnCursor func(cursor CursorShape)

	// OnClipboard is invoked when the server sends clipboard UTF-8 text.
	OnClipboard func(text string)

	// OnBell is invoked on RFB bell messages.
	OnBell func()

	// OnDisconnect is invoked once when the reader loop terminates.
	OnDisconnect func(err error)
}

func sha256Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}
