package rdp

import (
	"encoding/binary"
	"image"
)

const (
	bitmapFlagCompressed uint16 = 0x0001
	bitmapFlagNoCompHdr  uint16 = 0x0400

	maxRDPBitmapDim         = 8192
	maxRDPBitmapBytes       = 64 << 20
	maxRDPUpdateBudgetBytes = 64 << 20
)

// bitmapRect represents one TS_BITMAP_DATA rectangle from a slow-path or
// fast-path bitmap update PDU.
type bitmapRect struct {
	Left, Top, Right, Bottom int
	Width, Height            int
	BPP                      int
	Flags                    uint16
	Data                     []byte
}

// parseBitmapUpdate parses the rectangles inside a Bitmap Update payload
// (both Slow-Path UPDATETYPE_BITMAP and Fast-Path FASTPATH_UPDATETYPE_BITMAP).
func parseBitmapUpdate(data []byte) []bitmapRect {
	if len(data) < 4 {
		return nil
	}
	// updateType (uint16 LE) + numberRectangles (uint16 LE)
	numRects := int(binary.LittleEndian.Uint16(data[2:4]))
	off := 4
	rects := make([]bitmapRect, 0, min(numRects, 64))
	for i := 0; i < numRects && off+18 <= len(data); i++ {
		left := int(binary.LittleEndian.Uint16(data[off : off+2]))
		top := int(binary.LittleEndian.Uint16(data[off+2 : off+4]))
		right := int(binary.LittleEndian.Uint16(data[off+4 : off+6]))
		bottom := int(binary.LittleEndian.Uint16(data[off+6 : off+8]))
		w := int(binary.LittleEndian.Uint16(data[off+8 : off+10]))
		h := int(binary.LittleEndian.Uint16(data[off+10 : off+12]))
		bpp := int(binary.LittleEndian.Uint16(data[off+12 : off+14]))
		flags := binary.LittleEndian.Uint16(data[off+14 : off+16])
		dataLen := int(binary.LittleEndian.Uint16(data[off+16 : off+18]))
		off += 18
		if off+dataLen > len(data) {
			break
		}
		rects = append(rects, bitmapRect{
			Left: left, Top: top, Right: right, Bottom: bottom,
			Width: w, Height: h, BPP: bpp, Flags: flags,
			Data: data[off : off+dataLen],
		})
		off += dataLen
	}
	return rects
}

// drawBitmapRect decodes a single bitmap rectangle (raw or RLE) into dst (top-down RGBA)
// and returns the clamped dirty rectangle painted.
func drawBitmapRect(dst *image.RGBA, r bitmapRect) image.Rectangle {
	if dst == nil || r.Width <= 0 || r.Height <= 0 || r.Width > maxRDPBitmapDim || r.Height > maxRDPBitmapDim {
		return image.Rectangle{}
	}
	fbBounds := dst.Bounds()
	// Bound rectangle dimensions relative to the active framebuffer to stop CPU/RAM amplification.
	if r.Width > fbBounds.Dx()+64 || r.Height > fbBounds.Dy()+64 {
		return image.Rectangle{}
	}
	clipW := min(r.Width, r.Right-r.Left+1)
	clipH := min(r.Height, r.Bottom-r.Top+1)
	if clipW <= 0 {
		clipW = r.Width
	}
	if clipH <= 0 {
		clipH = r.Height
	}
	visible := image.Rect(r.Left, r.Top, r.Left+clipW, r.Top+clipH).Intersect(fbBounds)
	if visible.Empty() {
		return image.Rectangle{}
	}

	src := r.Data
	bytesPerPixel := (r.BPP + 7) / 8
	if r.BPP == 15 {
		bytesPerPixel = 2
	}
	if bytesPerPixel < 2 || bytesPerPixel > 4 {
		return image.Rectangle{}
	}
	if int64(r.Width)*int64(r.Height)*int64(bytesPerPixel) > maxRDPBitmapBytes {
		return image.Rectangle{}
	}

	var raw []byte
	if r.Flags&bitmapFlagCompressed != 0 {
		if r.Flags&bitmapFlagNoCompHdr == 0 && len(src) >= 8 {
			// Skip 8-byte TS_CD_HEADER (cbCompFirstRowSize, cbCompMainBodySize, cbScanWidth, cbUncompressedSize)
			src = src[8:]
		}
		raw = decompressRLE(src, r.Width, r.Height, bytesPerPixel)
	} else {
		raw = src
	}

	rowStride := r.Width * bytesPerPixel
	if len(raw) < rowStride*r.Height {
		return image.Rectangle{}
	}

	// RDP bitmaps are bottom-up (row 0 is bottom scanline); iterate only clipped visible pixels.
	yStart := visible.Min.Y - r.Top
	yEnd := visible.Max.Y - r.Top
	xStart := visible.Min.X - r.Left
	xEnd := visible.Max.X - r.Left
	for y := yStart; y < yEnd; y++ {
		dstY := r.Top + y
		srcRow := (r.Height - 1 - y) * rowStride
		dstRowOff := dstY * dst.Stride
		for x := xStart; x < xEnd; x++ {
			dstX := r.Left + x
			sp := srcRow + x*bytesPerPixel
			dp := dstRowOff + dstX*4
			switch r.BPP {
			case 15:
				v := binary.LittleEndian.Uint16(raw[sp : sp+2])
				dst.Pix[dp+0] = byte(((v >> 10) & 0x1F) * 255 / 31)
				dst.Pix[dp+1] = byte(((v >> 5) & 0x1F) * 255 / 31)
				dst.Pix[dp+2] = byte((v & 0x1F) * 255 / 31)
				dst.Pix[dp+3] = 255
			case 16:
				v := binary.LittleEndian.Uint16(raw[sp : sp+2])
				dst.Pix[dp+0] = byte(((v >> 11) & 0x1F) * 255 / 31)
				dst.Pix[dp+1] = byte(((v >> 5) & 0x3F) * 255 / 63)
				dst.Pix[dp+2] = byte((v & 0x1F) * 255 / 31)
				dst.Pix[dp+3] = 255
			case 24:
				dst.Pix[dp+0] = raw[sp+2] // R
				dst.Pix[dp+1] = raw[sp+1] // G
				dst.Pix[dp+2] = raw[sp+0] // B
				dst.Pix[dp+3] = 255
			case 32:
				dst.Pix[dp+0] = raw[sp+2]
				dst.Pix[dp+1] = raw[sp+1]
				dst.Pix[dp+2] = raw[sp+0]
				dst.Pix[dp+3] = 255
			}
		}
	}
	return visible
}

// decompressRLE decodes MS-RDPBCGR 2.2.9.1.1.3.1.2.4 Interleaved RLE bitmaps
// for 16-bpp (2B), 24-bpp (3B), and 32-bpp (4B) pixels.
func decompressRLE(src []byte, width, height, bpp int) []byte {
	if width <= 0 || height <= 0 || width > maxRDPBitmapDim || height > maxRDPBitmapDim || bpp < 2 || bpp > 4 {
		return nil
	}
	totalBytes := int64(width) * int64(height) * int64(bpp)
	if totalBytes <= 0 || totalBytes > maxRDPBitmapBytes {
		return nil
	}
	out := make([]byte, int(totalBytes))
	totalPixels := width * height
	pos := 0 // pixel index in out
	i := 0   // byte index in src

	var fg [4]byte
	for k := 0; k < bpp; k++ {
		fg[k] = 0xFF
	}
	insertFg := false

	readPixel := func(dst *[4]byte) bool {
		if i+bpp > len(src) {
			return false
		}
		copy(dst[:bpp], src[i:i+bpp])
		i += bpp
		return true
	}
	putPixel := func(p [4]byte) {
		if pos < totalPixels {
			copy(out[pos*bpp:(pos+1)*bpp], p[:bpp])
			pos++
		}
	}
	copyAboveOrZero := func(xorFg bool) {
		if pos >= totalPixels {
			return
		}
		var p [4]byte
		if pos >= width {
			copy(p[:bpp], out[(pos-width)*bpp:(pos-width+1)*bpp])
		}
		if xorFg {
			for k := 0; k < bpp; k++ {
				p[k] ^= fg[k]
			}
		}
		putPixel(p)
	}

	for i < len(src) && pos < totalPixels {
		hdr := src[i]
		i++
		code := hdr >> 5
		var run int

		// Special mega / lite codes (top 4 bits >= 0xC)
		if hdr&0xF0 >= 0xC0 {
			switch hdr & 0xF0 {
			case 0xC0: // LITE_SET_FG_FG_RUN
				run = int(hdr & 0x0F)
				if run == 0 {
					if i >= len(src) {
						return out
					}
					run = int(src[i]) + 16
					i++
				}
				if !readPixel(&fg) {
					return out
				}
				for k := 0; k < run && pos < totalPixels; k++ {
					copyAboveOrZero(true)
				}
				insertFg = false
				continue
			case 0xD0: // LITE_DITHERED_RUN
				run = int(hdr & 0x0F)
				if run == 0 {
					if i >= len(src) {
						return out
					}
					run = int(src[i]) + 16
					i++
				}
				var p1, p2 [4]byte
				if !readPixel(&p1) || !readPixel(&p2) {
					return out
				}
				for k := 0; k < run && pos < totalPixels; k++ {
					putPixel(p1)
					putPixel(p2)
				}
				insertFg = false
				continue
			case 0xE0: // LITE_SET_FG_FGBG_IMAGE
				run = int(hdr & 0x0F)
				if run == 0 {
					if i >= len(src) {
						return out
					}
					run = int(src[i]) + 1
					i++
				} else {
					run *= 8
				}
				if !readPixel(&fg) {
					return out
				}
				for run > 0 && i < len(src) && pos < totalPixels {
					mask := src[i]
					i++
					for bit := 0; bit < 8 && run > 0 && pos < totalPixels; bit++ {
						copyAboveOrZero((mask & (1 << bit)) != 0)
						run--
					}
				}
				insertFg = false
				continue
			case 0xF0:
				switch hdr {
				case 0xF0: // MEGA_MEGA_BG_RUN
					if i+2 > len(src) {
						return out
					}
					run = int(binary.LittleEndian.Uint16(src[i : i+2]))
					i += 2
					for k := 0; k < run && pos < totalPixels; k++ {
						copyAboveOrZero(k == 0 && insertFg)
					}
					insertFg = true
					continue
				case 0xF1: // MEGA_MEGA_FG_RUN
					if i+2 > len(src) {
						return out
					}
					run = int(binary.LittleEndian.Uint16(src[i : i+2]))
					i += 2
					for k := 0; k < run && pos < totalPixels; k++ {
						copyAboveOrZero(true)
					}
					insertFg = false
					continue
				case 0xF2: // MEGA_MEGA_FGBG_IMAGE
					if i+2 > len(src) {
						return out
					}
					run = int(binary.LittleEndian.Uint16(src[i : i+2]))
					i += 2
					for run > 0 && i < len(src) && pos < totalPixels {
						mask := src[i]
						i++
						for bit := 0; bit < 8 && run > 0 && pos < totalPixels; bit++ {
							copyAboveOrZero((mask & (1 << bit)) != 0)
							run--
						}
					}
					insertFg = false
					continue
				case 0xF3: // MEGA_MEGA_COLOR_RUN
					if i+2 > len(src) {
						return out
					}
					run = int(binary.LittleEndian.Uint16(src[i : i+2]))
					i += 2
					var p [4]byte
					if !readPixel(&p) {
						return out
					}
					for k := 0; k < run && pos < totalPixels; k++ {
						putPixel(p)
					}
					insertFg = false
					continue
				case 0xF4: // MEGA_MEGA_COLOR_IMAGE
					if i+2 > len(src) {
						return out
					}
					run = int(binary.LittleEndian.Uint16(src[i : i+2]))
					i += 2
					var p [4]byte
					for k := 0; k < run && pos < totalPixels; k++ {
						if !readPixel(&p) {
							return out
						}
						putPixel(p)
					}
					insertFg = false
					continue
				case 0xF6: // MEGA_MEGA_SET_FG_RUN
					if i+2 > len(src) {
						return out
					}
					run = int(binary.LittleEndian.Uint16(src[i : i+2]))
					i += 2
					if !readPixel(&fg) {
						return out
					}
					for k := 0; k < run && pos < totalPixels; k++ {
						copyAboveOrZero(true)
					}
					insertFg = false
					continue
				case 0xF7: // MEGA_MEGA_SET_FG_FGBG_IMAGE
					if i+2 > len(src) {
						return out
					}
					run = int(binary.LittleEndian.Uint16(src[i : i+2]))
					i += 2
					if !readPixel(&fg) {
						return out
					}
					for run > 0 && i < len(src) && pos < totalPixels {
						mask := src[i]
						i++
						for bit := 0; bit < 8 && run > 0 && pos < totalPixels; bit++ {
							copyAboveOrZero((mask & (1 << bit)) != 0)
							run--
						}
					}
					insertFg = false
					continue
				case 0xF8: // MEGA_MEGA_DITHERED_RUN
					if i+2 > len(src) {
						return out
					}
					run = int(binary.LittleEndian.Uint16(src[i : i+2]))
					i += 2
					var p1, p2 [4]byte
					if !readPixel(&p1) || !readPixel(&p2) {
						return out
					}
					for k := 0; k < run && pos < totalPixels; k++ {
						putPixel(p1)
						putPixel(p2)
					}
					insertFg = false
					continue
				case 0xF9: // SPECIAL_FGBG_1 (0x03)
					mask := byte(0x03)
					for bit := 0; bit < 8 && pos < totalPixels; bit++ {
						copyAboveOrZero((mask & (1 << bit)) != 0)
					}
					insertFg = false
					continue
				case 0xFA: // SPECIAL_FGBG_2 (0x05)
					mask := byte(0x05)
					for bit := 0; bit < 8 && pos < totalPixels; bit++ {
						copyAboveOrZero((mask & (1 << bit)) != 0)
					}
					insertFg = false
					continue
				case 0xFD: // WHITE
					var white [4]byte
					for k := 0; k < bpp; k++ {
						white[k] = 0xFF
					}
					putPixel(white)
					insertFg = false
					continue
				case 0xFE: // BLACK
					putPixel([4]byte{})
					insertFg = false
					continue
				}
			}
			continue
		}

		// Regular 3-bit opcodes (0..5)
		run = int(hdr & 0x1F)
		switch code {
		case 0: // REGULAR_BG_RUN
			if run == 0 {
				if i >= len(src) {
					return out
				}
				run = int(src[i]) + 32
				i++
			}
			for k := 0; k < run && pos < totalPixels; k++ {
				copyAboveOrZero(k == 0 && insertFg)
			}
			insertFg = true
		case 1: // REGULAR_FG_RUN
			if run == 0 {
				if i >= len(src) {
					return out
				}
				run = int(src[i]) + 32
				i++
			}
			for k := 0; k < run && pos < totalPixels; k++ {
				copyAboveOrZero(true)
			}
			insertFg = false
		case 2: // REGULAR_FGBG_IMAGE
			if run == 0 {
				if i >= len(src) {
					return out
				}
				run = int(src[i]) + 1
				i++
			} else {
				run *= 8
			}
			for run > 0 && i < len(src) && pos < totalPixels {
				mask := src[i]
				i++
				for bit := 0; bit < 8 && run > 0 && pos < totalPixels; bit++ {
					copyAboveOrZero((mask & (1 << bit)) != 0)
					run--
				}
			}
			insertFg = false
		case 3: // REGULAR_COLOR_RUN
			if run == 0 {
				if i >= len(src) {
					return out
				}
				run = int(src[i]) + 32
				i++
			}
			var p [4]byte
			if !readPixel(&p) {
				return out
			}
			for k := 0; k < run && pos < totalPixels; k++ {
				putPixel(p)
			}
			insertFg = false
		case 4: // REGULAR_COLOR_IMAGE
			if run == 0 {
				if i >= len(src) {
					return out
				}
				run = int(src[i]) + 32
				i++
			}
			var p [4]byte
			for k := 0; k < run && pos < totalPixels; k++ {
				if !readPixel(&p) {
					return out
				}
				putPixel(p)
			}
			insertFg = false
		case 5: // LITE_SET_FG_RUN (0xA0..0xBF? No: 0xC0 is 1100; 5 is 101 = 0xA0..0xBF)
			// In MS-RDPBCGR: 0xC0..0xCF is LITE_SET_FG_RUN when 4-bit; 0xA0..0xBF is unused.
			insertFg = false
		}
	}
	return out
}
