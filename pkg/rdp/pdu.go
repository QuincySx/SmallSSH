package rdp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	// Security header flags
	secInfoPkt    uint16 = 0x0040
	secLicensePkt uint16 = 0x0080

	// Share Control PDU types
	pduTypeDemandActive  uint16 = 0x0001
	pduTypeConfirmActive uint16 = 0x0003
	pduTypeDeactivateAll uint16 = 0x0006
	pduTypeData          uint16 = 0x0007

	// Share Data PDU2 types
	pdu2Update      byte = 0x02
	pdu2Control     byte = 0x14
	pdu2Pointer     byte = 0x1B
	pdu2Input       byte = 0x1C
	pdu2Synchronize byte = 0x1F
	pdu2RefreshRect byte = 0x21
	pdu2FontList    byte = 0x27
	pdu2FontMap     byte = 0x28

	// Slow-path Update types
	updateOrders      uint16 = 0x0000
	updateBitmap      uint16 = 0x0001
	updatePalette     uint16 = 0x0002
	updateSynchronize uint16 = 0x0003

	// Fast-Path Output Update codes
	fpUpdateBitmap      byte = 0x01
	fpUpdateSynchronize byte = 0x03

	// Fast-Path Input Event codes
	fpInputScancode byte = 0x00
	fpInputMouse    byte = 0x01
	fpInputUnicode  byte = 0x04

	// Pointer flags (MS-RDPBCGR 2.2.8.1.1.3.1.1.3)
	PtrFlagsWheel    uint16 = 0x0200
	PtrFlagsWheelNeg uint16 = 0x0100
	PtrFlagsMove     uint16 = 0x0800
	PtrFlagsDown     uint16 = 0x8000
	PtrFlagsButton1  uint16 = 0x1000 // Left
	PtrFlagsButton2  uint16 = 0x2000 // Right
	PtrFlagsButton3  uint16 = 0x4000 // Middle

	// Keyboard Fast-Path flags
	KeyFlagRelease   byte = 0x01
	KeyFlagExtended  byte = 0x02
	KeyFlagExtended1 byte = 0x04
)

// buildClientInfoPDU builds the Client Info PDU (MS-RDPBCGR 2.2.1.11) for TLS/CredSSP sessions.
func buildClientInfoPDU(domain, user, password string) []byte {
	domB := encodeUTF16LE(domain)
	usrB := encodeUTF16LE(user)
	pwdB := encodeUTF16LE(password)

	// TS_SECURITY_HEADER (4 bytes)
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, secInfoPkt)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))

	// TS_INFO_PACKET
	flags := uint32(0x00000001 | // INFO_MOUSE
		0x00000002 | // INFO_DISABLECTRLALTDEL
		0x00000008 | // INFO_AUTOLOGON
		0x00000010 | // INFO_UNICODE
		0x00000020 | // INFO_MAXIMIZESHELL
		0x00000040 | // INFO_LOGONNOTIFY
		0x00001000) // INFO_ENABLEWINDOWSKEY
	if password == "" {
		flags &^= 0x00000008
	}

	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))         // CodePage
	_ = binary.Write(&buf, binary.LittleEndian, flags)             // flags
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(domB))) // cbDomain
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(usrB))) // cbUserName
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(pwdB))) // cbPassword
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))         // cbAlternateShell
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))         // cbWorkingDir
	buf.Write(domB)
	buf.Write([]byte{0, 0})
	buf.Write(usrB)
	buf.Write([]byte{0, 0})
	buf.Write(pwdB)
	buf.Write([]byte{0, 0})
	buf.Write([]byte{0, 0}) // AlternateShell null
	buf.Write([]byte{0, 0}) // WorkingDir null

	// Extended Info Packet (minimal)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(2)) // AF_INET
	addrUTF16 := encodeUTF16LE("127.0.0.1")
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(addrUTF16)+2))
	buf.Write(addrUTF16)
	buf.Write([]byte{0, 0})
	dirUTF16 := encodeUTF16LE("C:\\Windows\\System32\\mstscax.dll")
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(dirUTF16)+2))
	buf.Write(dirUTF16)
	buf.Write([]byte{0, 0})
	// ClientTimeZone (172 bytes zero) + ClientSessionId (4) + PerformanceFlags (4)
	buf.Write(make([]byte, 172+4+4))
	return buf.Bytes()
}

// buildConfirmActivePDU responds to Server Demand Active PDU with client capabilities.
func buildConfirmActivePDU(userID uint16, shareID uint32, width, height int) []byte {
	var caps bytes.Buffer
	numCaps := uint16(0)
	addCap := func(capType uint16, body []byte) {
		numCaps++
		_ = binary.Write(&caps, binary.LittleEndian, capType)
		_ = binary.Write(&caps, binary.LittleEndian, uint16(4+len(body)))
		caps.Write(body)
	}

	// 1. CAPSTYPE_GENERAL (0x0001)
	gen := make([]byte, 20)
	binary.LittleEndian.PutUint16(gen[0:2], 1)                      // OSMAJORTYPE_WINDOWS
	binary.LittleEndian.PutUint16(gen[2:4], 3)                      // OSMINORTYPE_WINDOWS_NT
	binary.LittleEndian.PutUint16(gen[4:6], 0x0200)                 // TS_CAPS_PROTOCOLVERSION
	binary.LittleEndian.PutUint16(gen[10:12], 0x0001|0x0400|0x0004) // FASTPATH_OUTPUT | NO_BITMAP_COMPRESSION_HDR | LONG_CREDENTIALS
	addCap(0x0001, gen)

	// 2. CAPSTYPE_BITMAP (0x0002)
	bmp := make([]byte, 24)
	binary.LittleEndian.PutUint16(bmp[0:2], 24)             // preferredBitsPerPixel
	binary.LittleEndian.PutUint16(bmp[2:4], 1)              // receive1BitPerPixel
	binary.LittleEndian.PutUint16(bmp[4:6], 1)              // receive4BitsPerPixel
	binary.LittleEndian.PutUint16(bmp[6:8], 1)              // receive8BitsPerPixel
	binary.LittleEndian.PutUint16(bmp[8:10], uint16(width)) // desktopWidth
	binary.LittleEndian.PutUint16(bmp[10:12], uint16(height))
	binary.LittleEndian.PutUint16(bmp[14:16], 1) // desktopResizeFlag
	binary.LittleEndian.PutUint16(bmp[16:18], 1) // bitmapCompressionFlag
	binary.LittleEndian.PutUint16(bmp[20:22], 1) // multipleRectangleSupport
	addCap(0x0002, bmp)

	// 3. CAPSTYPE_ORDER (0x0003) - zero order support forces clean bitmap updates
	ord := make([]byte, 84)
	binary.LittleEndian.PutUint16(ord[20:22], 1)      // desktopSaveXGranularity
	binary.LittleEndian.PutUint16(ord[22:24], 20)     // desktopSaveYGranularity
	binary.LittleEndian.PutUint16(ord[26:28], 1)      // maximumOrderLevel
	binary.LittleEndian.PutUint16(ord[30:32], 0x0022) // orderFlags (NEGOTIATEORDERSUPPORT | ZEROBOUNDSDELTASSUPPORT)
	addCap(0x0003, ord)

	// 4. CAPSTYPE_INPUT (0x000D)
	inp := make([]byte, 84)
	binary.LittleEndian.PutUint16(inp[0:2], 0x0001|0x0008|0x0010|0x0020) // SCANCODES | FASTPATH_INPUT | UNICODE | FASTPATH_INPUT2
	binary.LittleEndian.PutUint32(inp[4:8], 0x00000409)
	binary.LittleEndian.PutUint32(inp[8:12], 4)
	binary.LittleEndian.PutUint32(inp[16:20], 12)
	addCap(0x000D, inp)

	// 5. CAPSTYPE_POINTER (0x0008)
	ptr := make([]byte, 6)
	binary.LittleEndian.PutUint16(ptr[0:2], 1)  // colorPointerFlag
	binary.LittleEndian.PutUint16(ptr[2:4], 20) // colorPointerCacheSize
	binary.LittleEndian.PutUint16(ptr[4:6], 20) // pointerCacheSize
	addCap(0x0008, ptr)

	// 6. CAPSTYPE_SHARE (0x0009)
	share := make([]byte, 4)
	addCap(0x0009, share)

	// 7. CAPSTYPE_VIRTUALCHANNEL (0x0014)
	vc := make([]byte, 4)
	addCap(0x0014, vc)

	sourceDesc := []byte("MSTSC\x00")
	var body bytes.Buffer
	_ = binary.Write(&body, binary.LittleEndian, shareID)
	_ = binary.Write(&body, binary.LittleEndian, uint16(0x03EA)) // originatorId
	_ = binary.Write(&body, binary.LittleEndian, uint16(len(sourceDesc)))
	_ = binary.Write(&body, binary.LittleEndian, uint16(4+caps.Len()))
	body.Write(sourceDesc)
	_ = binary.Write(&body, binary.LittleEndian, numCaps)
	_ = binary.Write(&body, binary.LittleEndian, uint16(0)) // pad2Octets
	body.Write(caps.Bytes())

	return wrapShareControl(pduTypeConfirmActive, userID, body.Bytes())
}

func wrapShareControl(pduType, pduSource uint16, body []byte) []byte {
	total := 6 + len(body)
	out := make([]byte, total)
	binary.LittleEndian.PutUint16(out[0:2], uint16(total))
	binary.LittleEndian.PutUint16(out[2:4], (pduType&0x0F)|(0x0010)) // version 1
	binary.LittleEndian.PutUint16(out[4:6], pduSource)
	copy(out[6:], body)
	return out
}

func wrapShareData(userID uint16, shareID uint32, pduType2 byte, payload []byte) []byte {
	var body bytes.Buffer
	_ = binary.Write(&body, binary.LittleEndian, shareID)
	body.WriteByte(0) // pad1
	body.WriteByte(1) // streamId = STREAM_LOW
	_ = binary.Write(&body, binary.LittleEndian, uint16(len(payload)))
	body.WriteByte(pduType2)
	body.WriteByte(0)                                       // compressedType
	_ = binary.Write(&body, binary.LittleEndian, uint16(0)) // compressedLength
	body.Write(payload)
	return wrapShareControl(pduTypeData, userID, body.Bytes())
}

func buildSynchronizePDU(userID uint16, shareID uint32) []byte {
	var p [4]byte
	binary.LittleEndian.PutUint16(p[0:2], 1) // SYNCMSGTYPE_SYNC
	binary.LittleEndian.PutUint16(p[2:4], 1002)
	return wrapShareData(userID, shareID, pdu2Synchronize, p[:])
}

func buildControlPDU(userID uint16, shareID uint32, action uint16) []byte {
	var p [8]byte
	binary.LittleEndian.PutUint16(p[0:2], action) // 4=COOPERATE, 1=REQUEST_CONTROL
	return wrapShareData(userID, shareID, pdu2Control, p[:])
}

func buildFontListPDU(userID uint16, shareID uint32) []byte {
	var p [8]byte
	binary.LittleEndian.PutUint16(p[4:6], 0x0003) // FONTLIST_FIRST | FONTLIST_LAST
	binary.LittleEndian.PutUint16(p[6:8], 50)
	return wrapShareData(userID, shareID, pdu2FontList, p[:])
}

func buildRefreshRectPDU(userID uint16, shareID uint32, width, height int) []byte {
	var p [12]byte
	p[0] = 1 // numberOfAreas
	binary.LittleEndian.PutUint16(p[4:6], 0)
	binary.LittleEndian.PutUint16(p[6:8], 0)
	binary.LittleEndian.PutUint16(p[8:10], uint16(max(0, width-1)))
	binary.LittleEndian.PutUint16(p[10:12], uint16(max(0, height-1)))
	return wrapShareData(userID, shareID, pdu2RefreshRect, p[:])
}

// writeFastPathInput sends a single Fast-Path Input Event PDU (MS-RDPBCGR 2.2.8.1.2).
func writeFastPathInput(w io.Writer, event []byte) error {
	total := 2 + len(event)
	if total >= 0x80 {
		return fmt.Errorf("rdp: fast-path input event too large (%d)", total)
	}
	frame := make([]byte, total)
	// action=0 (fastpath), numEvents=1 (bits 2..5 = 1 => 0x04)
	frame[0] = 0x04
	frame[1] = byte(total)
	copy(frame[2:], event)
	_, err := w.Write(frame)
	return err
}

func encodeFastPathMouse(flags uint16, x, y uint16) []byte {
	var ev [7]byte
	ev[0] = fpInputMouse << 5
	binary.LittleEndian.PutUint16(ev[1:3], flags)
	binary.LittleEndian.PutUint16(ev[3:5], x)
	binary.LittleEndian.PutUint16(ev[5:7], y)
	return ev[:]
}

func encodeFastPathScancode(scancode byte, flags byte) []byte {
	return []byte{(fpInputScancode << 5) | (flags & 0x1F), scancode}
}

func encodeFastPathUnicode(r uint16, release bool) []byte {
	var flags byte
	if release {
		flags = KeyFlagRelease
	}
	var ev [3]byte
	ev[0] = (fpInputUnicode << 5) | flags
	binary.LittleEndian.PutUint16(ev[1:3], r)
	return ev[:]
}

const maxFastPathReassemblyBytes = 16 << 20

// fastPathAssembler reassembles fragmented Fast-Path Output updates (MS-RDPBCGR 2.2.9.1.2.1).
// Fragment codes: 0=SINGLE, 1=LAST, 2=FIRST, 3=NEXT.
type fastPathAssembler struct {
	active bool
	code   byte
	buf    bytes.Buffer
}

func (a *fastPathAssembler) parse(body []byte) (bitmaps []bitmapRect, err error) {
	off := 0
	for off < len(body) {
		hdr := body[off]
		off++
		updateCode := hdr & 0x0F
		frag := (hdr >> 4) & 0x03
		comp := (hdr >> 6) & 0x03
		if comp&0x02 != 0 {
			if off >= len(body) {
				break
			}
			off++
		}
		if off+2 > len(body) {
			break
		}
		size := int(binary.LittleEndian.Uint16(body[off : off+2]))
		off += 2
		if off+size > len(body) {
			return bitmaps, errors.New("rdp: truncated fast-path output update")
		}
		chunk := body[off : off+size]
		off += size
		switch frag {
		case 0: // FASTPATH_FRAGMENT_SINGLE
			a.active = false
			a.buf.Reset()
			if updateCode == fpUpdateBitmap {
				bitmaps = append(bitmaps, parseBitmapUpdate(chunk)...)
			}
		case 2: // FASTPATH_FRAGMENT_FIRST
			a.buf.Reset()
			a.active = true
			a.code = updateCode
			if len(chunk) <= maxFastPathReassemblyBytes {
				a.buf.Write(chunk)
			} else {
				a.active = false
			}
		case 3: // FASTPATH_FRAGMENT_NEXT
			if a.active {
				if a.buf.Len()+len(chunk) > maxFastPathReassemblyBytes {
					a.active = false
					a.buf.Reset()
				} else {
					a.buf.Write(chunk)
				}
			}
		case 1: // FASTPATH_FRAGMENT_LAST
			if a.active {
				if a.buf.Len()+len(chunk) <= maxFastPathReassemblyBytes {
					a.buf.Write(chunk)
					if a.code == fpUpdateBitmap {
						bitmaps = append(bitmaps, parseBitmapUpdate(a.buf.Bytes())...)
					}
				}
				a.active = false
				a.buf.Reset()
			}
		}
	}
	return bitmaps, nil
}
