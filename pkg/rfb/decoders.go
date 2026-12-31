package rfb

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
)

func imageRGBA(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	// Initialize alpha to opaque black so unmodified pixels are opaque.
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 0xff
	}
	return img
}

func validateRect(fb *image.RGBA, x, y, w, h int) error {
	if fb == nil {
		return errors.New("帧缓冲未初始化")
	}
	b := fb.Bounds()
	if x < 0 || y < 0 || w < 0 || h < 0 || x+w > b.Dx() || y+h > b.Dy() {
		return fmt.Errorf("越界矩形 (%d,%d %dx%d) 超出帧缓冲 %dx%d", x, y, w, h, b.Dx(), b.Dy())
	}
	return nil
}

func fillRGBARect(fb *image.RGBA, x, y, w, h int, r, g, b byte) {
	if w <= 0 || h <= 0 {
		return
	}
	stride := fb.Stride
	pix := fb.Pix
	// Prepare first row then copy down.
	rowStart := y*stride + x*4
	for i := 0; i < w; i++ {
		off := rowStart + i*4
		pix[off] = r
		pix[off+1] = g
		pix[off+2] = b
		pix[off+3] = 0xff
	}
	firstRow := pix[rowStart : rowStart+w*4]
	for row := 1; row < h; row++ {
		dst := (y+row)*stride + x*4
		copy(pix[dst:dst+w*4], firstRow)
	}
}

func (c *Client) decodeRaw(r io.Reader, fb *image.RGBA, x, y, w, h int) error {
	if err := validateRect(fb, x, y, w, h); err != nil {
		return err
	}
	if w == 0 || h == 0 {
		return nil
	}
	rowBytes := w * 4
	if cap(c.scratch) < rowBytes {
		c.scratch = make([]byte, rowBytes)
	}
	row := c.scratch[:rowBytes]
	for dy := 0; dy < h; dy++ {
		if _, err := io.ReadFull(r, row); err != nil {
			return err
		}
		dst := fb.Pix[(y+dy)*fb.Stride+x*4 : (y+dy)*fb.Stride+(x+w)*4]
		copy(dst, row)
		for i := 3; i < len(dst); i += 4 {
			dst[i] = 0xff
		}
	}
	return nil
}

func (c *Client) decodeCopyRect(r io.Reader, fb *image.RGBA, x, y, w, h int) error {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return err
	}
	srcX := int(binary.BigEndian.Uint16(hdr[0:2]))
	srcY := int(binary.BigEndian.Uint16(hdr[2:4]))
	if err := validateRect(fb, x, y, w, h); err != nil {
		return err
	}
	if err := validateRect(fb, srcX, srcY, w, h); err != nil {
		return err
	}
	if w == 0 || h == 0 || (srcX == x && srcY == y) {
		return nil
	}
	stride := fb.Stride
	pix := fb.Pix
	if srcY < y {
		for dy := h - 1; dy >= 0; dy-- {
			src := (srcY+dy)*stride + srcX*4
			dst := (y+dy)*stride + x*4
			copy(pix[dst:dst+w*4], pix[src:src+w*4])
		}
	} else {
		for dy := 0; dy < h; dy++ {
			src := (srcY+dy)*stride + srcX*4
			dst := (y+dy)*stride + x*4
			copy(pix[dst:dst+w*4], pix[src:src+w*4])
		}
	}
	return nil
}

func (c *Client) decodeRRE(r io.Reader, fb *image.RGBA, x, y, w, h int) error {
	if err := validateRect(fb, x, y, w, h); err != nil {
		return err
	}
	var hdr [8]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return err
	}
	count := binary.BigEndian.Uint32(hdr[0:4])
	fillRGBARect(fb, x, y, w, h, hdr[4], hdr[5], hdr[6])
	var sub [12]byte
	for i := uint32(0); i < count; i++ {
		if _, err := io.ReadFull(r, sub[:]); err != nil {
			return err
		}
		sx := x + int(binary.BigEndian.Uint16(sub[4:6]))
		sy := y + int(binary.BigEndian.Uint16(sub[6:8]))
		sw := int(binary.BigEndian.Uint16(sub[8:10]))
		sh := int(binary.BigEndian.Uint16(sub[10:12]))
		if err := validateRect(fb, sx, sy, sw, sh); err != nil {
			return err
		}
		fillRGBARect(fb, sx, sy, sw, sh, sub[0], sub[1], sub[2])
	}
	return nil
}

func (c *Client) decodeHextile(r io.Reader, fb *image.RGBA, x, y, w, h int) error {
	if err := validateRect(fb, x, y, w, h); err != nil {
		return err
	}
	var bg, fg [4]byte
	for ty := y; ty < y+h; ty += 16 {
		th := min(16, y+h-ty)
		for tx := x; tx < x+w; tx += 16 {
			tw := min(16, x+w-tx)
			var flags [1]byte
			if _, err := io.ReadFull(r, flags[:]); err != nil {
				return err
			}
			f := flags[0]
			if f&1 != 0 { // Raw
				if err := c.decodeRaw(r, fb, tx, ty, tw, th); err != nil {
					return err
				}
				continue
			}
			if f&2 != 0 { // BackgroundSpecified
				if _, err := io.ReadFull(r, bg[:]); err != nil {
					return err
				}
			}
			fillRGBARect(fb, tx, ty, tw, th, bg[0], bg[1], bg[2])
			if f&4 != 0 { // ForegroundSpecified
				if _, err := io.ReadFull(r, fg[:]); err != nil {
					return err
				}
			}
			if f&8 == 0 { // AnySubrects
				continue
			}
			var nBuf [1]byte
			if _, err := io.ReadFull(r, nBuf[:]); err != nil {
				return err
			}
			subrects := int(nBuf[0])
			coloured := f&16 != 0
			for i := 0; i < subrects; i++ {
				col := fg
				if coloured {
					if _, err := io.ReadFull(r, col[:]); err != nil {
						return err
					}
				}
				var xywh [2]byte
				if _, err := io.ReadFull(r, xywh[:]); err != nil {
					return err
				}
				sx := tx + int(xywh[0]>>4)
				sy := ty + int(xywh[0]&0x0f)
				sw := int(xywh[1]>>4) + 1
				sh := int(xywh[1]&0x0f) + 1
				if sx+sw > tx+tw || sy+sh > ty+th {
					return errors.New("Hextile 子矩形越界")
				}
				fillRGBARect(fb, sx, sy, sw, sh, col[0], col[1], col[2])
			}
		}
	}
	return nil
}

// persistentZlib feeds discrete RFB compressed chunks into a single persistent
// zlib stream (used by Zlib, ZRLE, and Tight streams 0..3).
type persistentZlib struct {
	buf bytes.Buffer
	zr  io.ReadCloser
}

func (z *persistentZlib) reset() {
	if z.zr != nil {
		_ = z.zr.Close()
		z.zr = nil
	}
	z.buf.Reset()
}

func (z *persistentZlib) decompress(chunk []byte, want int) ([]byte, error) {
	z.buf.Write(chunk)
	if z.zr == nil {
		r, err := zlib.NewReader(&z.buf)
		if err != nil {
			return nil, err
		}
		z.zr = r
	}
	if want >= 0 {
		out := make([]byte, want)
		if _, err := io.ReadFull(z.zr, out); err != nil {
			return nil, err
		}
		return out, nil
	}
	var out bytes.Buffer
	var tmp [8192]byte
	for {
		n, err := z.zr.Read(tmp[:])
		if n > 0 {
			out.Write(tmp[:n])
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if z.buf.Len() == 0 && n == 0 {
			break
		}
	}
	return out.Bytes(), nil
}

func (c *Client) decodeZlib(r io.Reader, fb *image.RGBA, x, y, w, h int) error {
	if err := validateRect(fb, x, y, w, h); err != nil {
		return err
	}
	var length uint32
	if err := binary.Read(r, binary.BigEndian, &length); err != nil {
		return err
	}
	if length > 64<<20 {
		return fmt.Errorf("Zlib 矩形过大: %d", length)
	}
	compressed := make([]byte, length)
	if _, err := io.ReadFull(r, compressed); err != nil {
		return err
	}
	raw, err := c.zlibStream.decompress(compressed, w*h*4)
	if err != nil {
		return fmt.Errorf("Zlib 解压失败: %w", err)
	}
	return c.decodeRaw(bytes.NewReader(raw), fb, x, y, w, h)
}

func (c *Client) decodeZRLE(r io.Reader, fb *image.RGBA, x, y, w, h int) error {
	if err := validateRect(fb, x, y, w, h); err != nil {
		return err
	}
	var length uint32
	if err := binary.Read(r, binary.BigEndian, &length); err != nil {
		return err
	}
	if length > 64<<20 {
		return fmt.Errorf("ZRLE 矩形过大: %d", length)
	}
	compressed := make([]byte, length)
	if _, err := io.ReadFull(r, compressed); err != nil {
		return err
	}
	c.zrleStream.buf.Write(compressed)
	if c.zrleStream.zr == nil {
		zr, err := zlib.NewReader(&c.zrleStream.buf)
		if err != nil {
			return fmt.Errorf("ZRLE 初始化 zlib 失败: %w", err)
		}
		c.zrleStream.zr = zr
	}
	zr := c.zrleStream.zr

	// Canonical pixel format has 32bpp, depth 24, RGB shifts 0,8,16 => CPIXEL is 3 bytes (R,G,B).
	readCPixel := func() (byte, byte, byte, error) {
		var p [3]byte
		if _, err := io.ReadFull(zr, p[:]); err != nil {
			return 0, 0, 0, err
		}
		return p[0], p[1], p[2], nil
	}
	readByte := func() (byte, error) {
		var b [1]byte
		if _, err := io.ReadFull(zr, b[:]); err != nil {
			return 0, err
		}
		return b[0], nil
	}
	readRunLen := func() (int, error) {
		total := 1
		for {
			b, err := readByte()
			if err != nil {
				return 0, err
			}
			total += int(b)
			if b != 255 {
				return total, nil
			}
		}
	}

	var palette [128][3]byte
	for ty := y; ty < y+h; ty += 64 {
		th := min(64, y+h-ty)
		for tx := x; tx < x+w; tx += 64 {
			tw := min(64, x+w-tx)
			sub, err := readByte()
			if err != nil {
				return fmt.Errorf("ZRLE 读取子编码失败: %w", err)
			}
			switch {
			case sub == 0: // Raw
				for dy := 0; dy < th; dy++ {
					rowOff := (ty+dy)*fb.Stride + tx*4
					for dx := 0; dx < tw; dx++ {
						rr, gg, bb, err := readCPixel()
						if err != nil {
							return err
						}
						off := rowOff + dx*4
						fb.Pix[off], fb.Pix[off+1], fb.Pix[off+2], fb.Pix[off+3] = rr, gg, bb, 0xff
					}
				}
			case sub == 1: // Solid
				rr, gg, bb, err := readCPixel()
				if err != nil {
					return err
				}
				fillRGBARect(fb, tx, ty, tw, th, rr, gg, bb)
			case sub >= 2 && sub <= 16: // Packed palette
				palSize := int(sub)
				for i := 0; i < palSize; i++ {
					rr, gg, bb, err := readCPixel()
					if err != nil {
						return err
					}
					palette[i] = [3]byte{rr, gg, bb}
				}
				bitsPerIdx := 4
				if palSize == 2 {
					bitsPerIdx = 1
				} else if palSize <= 4 {
					bitsPerIdx = 2
				}
				mask := byte((1 << bitsPerIdx) - 1)
				for dy := 0; dy < th; dy++ {
					rowOff := (ty+dy)*fb.Stride + tx*4
					var cur byte
					bitsLeft := 0
					for dx := 0; dx < tw; dx++ {
						if bitsLeft == 0 {
							var err error
							cur, err = readByte()
							if err != nil {
								return err
							}
							bitsLeft = 8
						}
						bitsLeft -= bitsPerIdx
						idx := int((cur >> bitsLeft) & mask)
						if idx >= palSize {
							return errors.New("ZRLE 调色板索引越界")
						}
						col := palette[idx]
						off := rowOff + dx*4
						fb.Pix[off], fb.Pix[off+1], fb.Pix[off+2], fb.Pix[off+3] = col[0], col[1], col[2], 0xff
					}
				}
			case sub == 128: // Plain RLE
				total := tw * th
				pos := 0
				for pos < total {
					rr, gg, bb, err := readCPixel()
					if err != nil {
						return err
					}
					run, err := readRunLen()
					if err != nil {
						return err
					}
					if pos+run > total {
						return errors.New("ZRLE RLE 长度越界")
					}
					for k := 0; k < run; k++ {
						dy := pos / tw
						dx := pos % tw
						off := (ty+dy)*fb.Stride + (tx+dx)*4
						fb.Pix[off], fb.Pix[off+1], fb.Pix[off+2], fb.Pix[off+3] = rr, gg, bb, 0xff
						pos++
					}
				}
			case sub >= 130: // Palette RLE
				palSize := int(sub - 128)
				for i := 0; i < palSize; i++ {
					rr, gg, bb, err := readCPixel()
					if err != nil {
						return err
					}
					palette[i] = [3]byte{rr, gg, bb}
				}
				total := tw * th
				pos := 0
				for pos < total {
					b, err := readByte()
					if err != nil {
						return err
					}
					idx := int(b & 0x7f)
					if idx >= palSize {
						return errors.New("ZRLE 调色板 RLE 索引越界")
					}
					run := 1
					if b&0x80 != 0 {
						run, err = readRunLen()
						if err != nil {
							return err
						}
					}
					if pos+run > total {
						return errors.New("ZRLE 调色板 RLE 长度越界")
					}
					col := palette[idx]
					for k := 0; k < run; k++ {
						dy := pos / tw
						dx := pos % tw
						off := (ty+dy)*fb.Stride + (tx+dx)*4
						fb.Pix[off], fb.Pix[off+1], fb.Pix[off+2], fb.Pix[off+3] = col[0], col[1], col[2], 0xff
						pos++
					}
				}
			default:
				return fmt.Errorf("不支持的 ZRLE 子编码: %d", sub)
			}
		}
	}
	return nil
}

func readCompactLen(r io.Reader) (int, error) {
	var b [1]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return 0, err
	}
	length := int(b[0] & 0x7f)
	if b[0]&0x80 == 0 {
		return length, nil
	}
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return 0, err
	}
	length |= int(b[0]&0x7f) << 7
	if b[0]&0x80 == 0 {
		return length, nil
	}
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return 0, err
	}
	length |= int(b[0]) << 14
	return length, nil
}

func (c *Client) decodeTight(r io.Reader, fb *image.RGBA, x, y, w, h int, allowPNG bool) error {
	if err := validateRect(fb, x, y, w, h); err != nil {
		return err
	}
	var ctlBuf [1]byte
	if _, err := io.ReadFull(r, ctlBuf[:]); err != nil {
		return err
	}
	ctl := ctlBuf[0]
	for i := 0; i < 4; i++ {
		if ctl&(1<<i) != 0 {
			c.tightStreams[i].reset()
		}
	}
	compType := ctl >> 4
	switch compType {
	case 8: // Fill
		var p [3]byte
		if _, err := io.ReadFull(r, p[:]); err != nil {
			return err
		}
		fillRGBARect(fb, x, y, w, h, p[0], p[1], p[2])
		return nil
	case 9: // JPEG
		length, err := readCompactLen(r)
		if err != nil {
			return err
		}
		data := make([]byte, length)
		if _, err := io.ReadFull(r, data); err != nil {
			return err
		}
		img, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("Tight JPEG 解码失败: %w", err)
		}
		draw.Draw(fb, image.Rect(x, y, x+w, y+h), img, img.Bounds().Min, draw.Src)
		return nil
	case 10: // PNG (TightPNG)
		if !allowPNG {
			return errors.New("收到未启用的 TightPNG 数据")
		}
		length, err := readCompactLen(r)
		if err != nil {
			return err
		}
		data := make([]byte, length)
		if _, err := io.ReadFull(r, data); err != nil {
			return err
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("Tight PNG 解码失败: %w", err)
		}
		draw.Draw(fb, image.Rect(x, y, x+w, y+h), img, img.Bounds().Min, draw.Src)
		return nil
	}
	if compType > 7 {
		return fmt.Errorf("不支持的 Tight 压缩类型: %d", compType)
	}

	// Basic compression: stream index in bits 4..5, read-filter-id in bit 6.
	streamID := int((ctl >> 4) & 0x03)
	filterID := byte(0) // CopyFilter
	if ctl&0x40 != 0 {
		var fBuf [1]byte
		if _, err := io.ReadFull(r, fBuf[:]); err != nil {
			return err
		}
		filterID = fBuf[0]
	}

	var palette [256][3]byte
	palSize := 0
	rowBytes := w * 3
	switch filterID {
	case 0: // CopyFilter (TPIXEL = 3 bytes RGB)
		rowBytes = w * 3
	case 1: // PaletteFilter
		var pBuf [1]byte
		if _, err := io.ReadFull(r, pBuf[:]); err != nil {
			return err
		}
		palSize = int(pBuf[0]) + 1
		rawPal := make([]byte, palSize*3)
		if _, err := io.ReadFull(r, rawPal); err != nil {
			return err
		}
		for i := 0; i < palSize; i++ {
			palette[i] = [3]byte{rawPal[i*3], rawPal[i*3+1], rawPal[i*3+2]}
		}
		if palSize <= 2 {
			rowBytes = (w + 7) / 8
		} else {
			rowBytes = w
		}
	case 2: // GradientFilter
		rowBytes = w * 3
	default:
		return fmt.Errorf("不支持的 Tight Filter: %d", filterID)
	}

	uncompressedLen := rowBytes * h
	var payload []byte
	if uncompressedLen < 12 {
		payload = make([]byte, uncompressedLen)
		if _, err := io.ReadFull(r, payload); err != nil {
			return err
		}
	} else {
		compLen, err := readCompactLen(r)
		if err != nil {
			return err
		}
		compData := make([]byte, compLen)
		if _, err := io.ReadFull(r, compData); err != nil {
			return err
		}
		payload, err = c.tightStreams[streamID].decompress(compData, uncompressedLen)
		if err != nil {
			return fmt.Errorf("Tight zlib 解压失败: %w", err)
		}
	}

	switch filterID {
	case 0: // CopyFilter
		for dy := 0; dy < h; dy++ {
			srcRow := payload[dy*rowBytes:]
			dstOff := (y+dy)*fb.Stride + x*4
			for dx := 0; dx < w; dx++ {
				fb.Pix[dstOff+dx*4] = srcRow[dx*3]
				fb.Pix[dstOff+dx*4+1] = srcRow[dx*3+1]
				fb.Pix[dstOff+dx*4+2] = srcRow[dx*3+2]
				fb.Pix[dstOff+dx*4+3] = 0xff
			}
		}
	case 1: // PaletteFilter
		for dy := 0; dy < h; dy++ {
			srcRow := payload[dy*rowBytes:]
			dstOff := (y+dy)*fb.Stride + x*4
			if palSize <= 2 {
				for dx := 0; dx < w; dx++ {
					idx := (srcRow[dx/8] >> uint(7-(dx%8))) & 1
					col := palette[idx]
					fb.Pix[dstOff+dx*4], fb.Pix[dstOff+dx*4+1], fb.Pix[dstOff+dx*4+2], fb.Pix[dstOff+dx*4+3] = col[0], col[1], col[2], 0xff
				}
			} else {
				for dx := 0; dx < w; dx++ {
					idx := int(srcRow[dx])
					if idx >= palSize {
						idx = 0
					}
					col := palette[idx]
					fb.Pix[dstOff+dx*4], fb.Pix[dstOff+dx*4+1], fb.Pix[dstOff+dx*4+2], fb.Pix[dstOff+dx*4+3] = col[0], col[1], col[2], 0xff
				}
			}
		}
	case 2: // GradientFilter
		prevRow := make([]int, w*3)
		curRow := make([]int, w*3)
		for dy := 0; dy < h; dy++ {
			srcRow := payload[dy*rowBytes:]
			dstOff := (y+dy)*fb.Stride + x*4
			for dx := 0; dx < w; dx++ {
				for ch := 0; ch < 3; ch++ {
					est := 0
					if dy == 0 && dx == 0 {
						est = 0
					} else if dy == 0 {
						est = curRow[(dx-1)*3+ch]
					} else if dx == 0 {
						est = prevRow[dx*3+ch]
					} else {
						est = curRow[(dx-1)*3+ch] + prevRow[dx*3+ch] - prevRow[(dx-1)*3+ch]
						if est < 0 {
							est = 0
						} else if est > 255 {
							est = 255
						}
					}
					val := (est + int(srcRow[dx*3+ch])) & 0xff
					curRow[dx*3+ch] = val
				}
				fb.Pix[dstOff+dx*4] = byte(curRow[dx*3])
				fb.Pix[dstOff+dx*4+1] = byte(curRow[dx*3+1])
				fb.Pix[dstOff+dx*4+2] = byte(curRow[dx*3+2])
				fb.Pix[dstOff+dx*4+3] = 0xff
			}
			prevRow, curRow = curRow, prevRow
		}
	}
	return nil
}

func decodeCursor(r io.Reader, hotX, hotY, w, h int) (CursorShape, error) {
	if w < 0 || h < 0 || w > 512 || h > 512 {
		return CursorShape{}, fmt.Errorf("光标尺寸异常: %dx%d", w, h)
	}
	pixelBytes := w * h * 4
	maskRow := (w + 7) / 8
	maskBytes := maskRow * h
	pixels := make([]byte, pixelBytes)
	if _, err := io.ReadFull(r, pixels); err != nil {
		return CursorShape{}, err
	}
	mask := make([]byte, maskBytes)
	if _, err := io.ReadFull(r, mask); err != nil {
		return CursorShape{}, err
	}
	if w == 0 || h == 0 {
		return CursorShape{HotX: hotX, HotY: hotY}, nil
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for dy := 0; dy < h; dy++ {
		for dx := 0; dx < w; dx++ {
			visible := (mask[dy*maskRow+dx/8] >> uint(7-(dx%8))) & 1
			src := (dy*w + dx) * 4
			dst := dy*img.Stride + dx*4
			if visible != 0 {
				img.Pix[dst] = pixels[src]
				img.Pix[dst+1] = pixels[src+1]
				img.Pix[dst+2] = pixels[src+2]
				img.Pix[dst+3] = 0xff
			}
		}
	}
	return CursorShape{Image: img, HotX: hotX, HotY: hotY}, nil
}
