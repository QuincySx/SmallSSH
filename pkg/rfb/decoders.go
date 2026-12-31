package rfb

import (
	"bufio"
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
	for dy := 0; dy < h; dy++ {
		dst := fb.Pix[(y+dy)*fb.Stride+x*4 : (y+dy)*fb.Stride+(x+w)*4]
		if _, err := io.ReadFull(r, dst); err != nil {
			return err
		}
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

const (
	maxRFBDesktopDim        = 8192
	maxPersistentZlibBuffer = 32 << 20
	maxTightImagePixels     = 32_000_000
)

// persistentZlib feeds discrete RFB compressed chunks into a single persistent
// zlib stream (used by Zlib, ZRLE, and Tight streams 0..3).
type persistentZlib struct {
	buf       bytes.Buffer
	zr        io.ReadCloser
	br        *bufio.Reader
	needReset bool
}

func (z *persistentZlib) appendChunk(chunk []byte) error {
	if z.buf.Len()+len(chunk) > maxPersistentZlibBuffer {
		return fmt.Errorf("zlib 缓冲区溢出 (%d 字节)", z.buf.Len()+len(chunk))
	}
	z.buf.Write(chunk)
	return nil
}

func (z *persistentZlib) reset() {
	z.buf.Reset()
	if z.zr != nil {
		z.needReset = true
	}
	if z.br != nil {
		z.br.Reset(nil)
	}
}

func (z *persistentZlib) ensureReader() error {
	if z.zr == nil {
		r, err := zlib.NewReader(&z.buf)
		if err != nil {
			return err
		}
		z.zr = r
		z.needReset = false
		if z.br != nil {
			z.br.Reset(z.zr)
		}
		return nil
	}
	if z.needReset {
		if res, ok := z.zr.(zlib.Resetter); ok {
			if err := res.Reset(&z.buf, nil); err != nil {
				return err
			}
			z.needReset = false
			if z.br != nil {
				z.br.Reset(z.zr)
			}
			return nil
		}
		_ = z.zr.Close()
		r, err := zlib.NewReader(&z.buf)
		if err != nil {
			z.zr = nil
			return err
		}
		z.zr = r
		z.needReset = false
		if z.br != nil {
			z.br.Reset(z.zr)
		}
	}
	return nil
}

func (z *persistentZlib) bufferedReader() (*bufio.Reader, error) {
	if err := z.ensureReader(); err != nil {
		return nil, err
	}
	if z.br == nil {
		z.br = bufio.NewReaderSize(z.zr, 16*1024)
	}
	return z.br, nil
}

func (z *persistentZlib) decompressInto(chunk []byte, dst []byte) error {
	if err := z.appendChunk(chunk); err != nil {
		return err
	}
	if err := z.ensureReader(); err != nil {
		return err
	}
	_, err := io.ReadFull(z.zr, dst)
	return err
}

func ensureSlice(s []byte, n int) []byte {
	if cap(s) < n {
		return make([]byte, n)
	}
	return s[:n]
}

func (c *Client) decodeZlib(r io.Reader, fb *image.RGBA, x, y, w, h int) error {
	if err := validateRect(fb, x, y, w, h); err != nil {
		return err
	}
	var length uint32
	if err := binary.Read(r, binary.BigEndian, &length); err != nil {
		return err
	}
	maxAllowed := uint64(w)*uint64(h)*4 + (64 << 10)
	if maxAllowed > maxPersistentZlibBuffer {
		maxAllowed = maxPersistentZlibBuffer
	}
	if uint64(length) > maxAllowed {
		return fmt.Errorf("Zlib 矩形过大: %d", length)
	}
	c.compScratch = ensureSlice(c.compScratch, int(length))
	if _, err := io.ReadFull(r, c.compScratch); err != nil {
		return err
	}
	want := w * h * 4
	c.decompScratch = ensureSlice(c.decompScratch, want)
	if err := c.zlibStream.decompressInto(c.compScratch, c.decompScratch); err != nil {
		return fmt.Errorf("Zlib 解压失败: %w", err)
	}
	rowBytes := w * 4
	for dy := 0; dy < h; dy++ {
		src := c.decompScratch[dy*rowBytes : (dy+1)*rowBytes]
		dst := fb.Pix[(y+dy)*fb.Stride+x*4 : (y+dy)*fb.Stride+(x+w)*4]
		copy(dst, src)
		for i := 3; i < len(dst); i += 4 {
			dst[i] = 0xff
		}
	}
	return nil
}

func (c *Client) decodeZRLE(r io.Reader, fb *image.RGBA, x, y, w, h int) error {
	if err := validateRect(fb, x, y, w, h); err != nil {
		return err
	}
	var length uint32
	if err := binary.Read(r, binary.BigEndian, &length); err != nil {
		return err
	}
	maxAllowed := uint64(w)*uint64(h)*4 + (64 << 10)
	if maxAllowed > maxPersistentZlibBuffer {
		maxAllowed = maxPersistentZlibBuffer
	}
	if uint64(length) > maxAllowed {
		return fmt.Errorf("ZRLE 矩形过大: %d", length)
	}
	c.compScratch = ensureSlice(c.compScratch, int(length))
	if _, err := io.ReadFull(r, c.compScratch); err != nil {
		return err
	}
	if err := c.zrleStream.appendChunk(c.compScratch); err != nil {
		return fmt.Errorf("ZRLE 缓冲溢出: %w", err)
	}
	br, err := c.zrleStream.bufferedReader()
	if err != nil {
		return fmt.Errorf("ZRLE 初始化 zlib 失败: %w", err)
	}

	readCPixel := func() (byte, byte, byte, error) {
		var p [3]byte
		if _, err := io.ReadFull(br, p[:]); err != nil {
			return 0, 0, 0, err
		}
		return p[0], p[1], p[2], nil
	}
	readRunLen := func() (int, error) {
		total := 1
		for {
			b, err := br.ReadByte()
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
	var rawTile [64 * 64 * 3]byte
	var rawPal [128 * 3]byte
	for ty := y; ty < y+h; ty += 64 {
		th := min(64, y+h-ty)
		for tx := x; tx < x+w; tx += 64 {
			tw := min(64, x+w-tx)
			sub, err := br.ReadByte()
			if err != nil {
				return fmt.Errorf("ZRLE 读取子编码失败: %w", err)
			}
			switch {
			case sub == 0: // Raw (single bulk read per tile)
				need := tw * th * 3
				if _, err := io.ReadFull(br, rawTile[:need]); err != nil {
					return err
				}
				srcIdx := 0
				for dy := 0; dy < th; dy++ {
					off := (ty+dy)*fb.Stride + tx*4
					for dx := 0; dx < tw; dx++ {
						fb.Pix[off] = rawTile[srcIdx]
						fb.Pix[off+1] = rawTile[srcIdx+1]
						fb.Pix[off+2] = rawTile[srcIdx+2]
						fb.Pix[off+3] = 0xff
						off += 4
						srcIdx += 3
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
				if _, err := io.ReadFull(br, rawPal[:palSize*3]); err != nil {
					return err
				}
				for i := 0; i < palSize; i++ {
					palette[i] = [3]byte{rawPal[i*3], rawPal[i*3+1], rawPal[i*3+2]}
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
							cur, err = br.ReadByte()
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
			case sub == 128: // Plain RLE (no per-pixel div/mod)
				total := tw * th
				pos, dx, dy := 0, 0, 0
				rowOff := ty*fb.Stride + tx*4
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
					pos += run
					for run > 0 {
						off := rowOff + dx*4
						fb.Pix[off], fb.Pix[off+1], fb.Pix[off+2], fb.Pix[off+3] = rr, gg, bb, 0xff
						dx++
						if dx == tw {
							dx = 0
							dy++
							rowOff = (ty+dy)*fb.Stride + tx*4
						}
						run--
					}
				}
			case sub >= 130: // Palette RLE (bulk palette read, no per-pixel div/mod)
				palSize := int(sub - 128)
				if _, err := io.ReadFull(br, rawPal[:palSize*3]); err != nil {
					return err
				}
				for i := 0; i < palSize; i++ {
					palette[i] = [3]byte{rawPal[i*3], rawPal[i*3+1], rawPal[i*3+2]}
				}
				total := tw * th
				pos, dx, dy := 0, 0, 0
				rowOff := ty*fb.Stride + tx*4
				for pos < total {
					b, err := br.ReadByte()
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
					pos += run
					col := palette[idx]
					for run > 0 {
						off := rowOff + dx*4
						fb.Pix[off], fb.Pix[off+1], fb.Pix[off+2], fb.Pix[off+3] = col[0], col[1], col[2], 0xff
						dx++
						if dx == tw {
							dx = 0
							dy++
							rowOff = (ty+dy)*fb.Stride + tx*4
						}
						run--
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
		c.compScratch = ensureSlice(c.compScratch, length)
		if _, err := io.ReadFull(r, c.compScratch); err != nil {
			return err
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(c.compScratch))
		if err != nil {
			return fmt.Errorf("Tight JPEG 头无效: %w", err)
		}
		if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > w || cfg.Height > h || int64(cfg.Width)*int64(cfg.Height) > maxTightImagePixels {
			return fmt.Errorf("Tight JPEG 尺寸越界: %dx%d (矩形 %dx%d)", cfg.Width, cfg.Height, w, h)
		}
		img, err := jpeg.Decode(bytes.NewReader(c.compScratch))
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
		c.compScratch = ensureSlice(c.compScratch, length)
		if _, err := io.ReadFull(r, c.compScratch); err != nil {
			return err
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(c.compScratch))
		if err != nil {
			return fmt.Errorf("Tight PNG 头无效: %w", err)
		}
		if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > w || cfg.Height > h || int64(cfg.Width)*int64(cfg.Height) > maxTightImagePixels {
			return fmt.Errorf("Tight PNG 尺寸越界: %dx%d (矩形 %dx%d)", cfg.Width, cfg.Height, w, h)
		}
		img, err := png.Decode(bytes.NewReader(c.compScratch))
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
	var rawPal [256 * 3]byte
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
		if _, err := io.ReadFull(r, rawPal[:palSize*3]); err != nil {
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
	c.decompScratch = ensureSlice(c.decompScratch, uncompressedLen)
	payload := c.decompScratch
	if uncompressedLen < 12 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return err
		}
	} else {
		compLen, err := readCompactLen(r)
		if err != nil {
			return err
		}
		c.compScratch = ensureSlice(c.compScratch, compLen)
		if _, err := io.ReadFull(r, c.compScratch); err != nil {
			return err
		}
		if err := c.tightStreams[streamID].decompressInto(c.compScratch, payload); err != nil {
			return fmt.Errorf("Tight zlib 解压失败: %w", err)
		}
	}

	pix := fb.Pix
	stride := fb.Stride
	switch filterID {
	case 0: // CopyFilter
		for dy := 0; dy < h; dy++ {
			srcRow := payload[dy*rowBytes:]
			dstOff := (y+dy)*stride + x*4
			for dx := 0; dx < w; dx++ {
				s := dx * 3
				pix[dstOff] = srcRow[s]
				pix[dstOff+1] = srcRow[s+1]
				pix[dstOff+2] = srcRow[s+2]
				pix[dstOff+3] = 0xff
				dstOff += 4
			}
		}
	case 1: // PaletteFilter
		if palSize <= 2 {
			c0, c1 := palette[0], palette[1]
			for dy := 0; dy < h; dy++ {
				srcRow := payload[dy*rowBytes:]
				dstOff := (y+dy)*stride + x*4
				dx := 0
				for bIdx := 0; dx < w; bIdx++ {
					b := srcRow[bIdx]
					limit := min(8, w-dx)
					for bit := 0; bit < limit; bit++ {
						if (b & (0x80 >> uint(bit))) != 0 {
							pix[dstOff], pix[dstOff+1], pix[dstOff+2], pix[dstOff+3] = c1[0], c1[1], c1[2], 0xff
						} else {
							pix[dstOff], pix[dstOff+1], pix[dstOff+2], pix[dstOff+3] = c0[0], c0[1], c0[2], 0xff
						}
						dstOff += 4
					}
					dx += limit
				}
			}
		} else {
			for dy := 0; dy < h; dy++ {
				srcRow := payload[dy*rowBytes:]
				dstOff := (y+dy)*stride + x*4
				for dx := 0; dx < w; dx++ {
					idx := int(srcRow[dx])
					if idx >= palSize {
						idx = 0
					}
					col := palette[idx]
					pix[dstOff], pix[dstOff+1], pix[dstOff+2], pix[dstOff+3] = col[0], col[1], col[2], 0xff
					dstOff += 4
				}
			}
		}
	case 2: // GradientFilter (zero-alloc: reads neighbors directly from fb.Pix)
		if w > 0 && h > 0 {
			// First row (dy == 0)
			srcRow := payload[:rowBytes]
			dstOff := y*stride + x*4
			pix[dstOff] = srcRow[0]
			pix[dstOff+1] = srcRow[1]
			pix[dstOff+2] = srcRow[2]
			pix[dstOff+3] = 0xff
			for dx := 1; dx < w; dx++ {
				s := dx * 3
				d := dstOff + dx*4
				pix[d] = byte(int(pix[d-4]) + int(srcRow[s]))
				pix[d+1] = byte(int(pix[d-3]) + int(srcRow[s+1]))
				pix[d+2] = byte(int(pix[d-2]) + int(srcRow[s+2]))
				pix[d+3] = 0xff
			}
			// Subsequent rows (dy >= 1)
			for dy := 1; dy < h; dy++ {
				srcRow = payload[dy*rowBytes:]
				dstOff = (y+dy)*stride + x*4
				upOff := (y+dy-1)*stride + x*4
				// First column (dx == 0): predict from pixel above
				pix[dstOff] = byte(int(pix[upOff]) + int(srcRow[0]))
				pix[dstOff+1] = byte(int(pix[upOff+1]) + int(srcRow[1]))
				pix[dstOff+2] = byte(int(pix[upOff+2]) + int(srcRow[2]))
				pix[dstOff+3] = 0xff
				// Interior pixels (dx >= 1): branchless clamp(left + up - upLeft)
				for dx := 1; dx < w; dx++ {
					s := dx * 3
					d := dstOff + dx*4
					u := upOff + dx*4
					for ch := 0; ch < 3; ch++ {
						est := int(pix[d-4+ch]) + int(pix[u+ch]) - int(pix[u-4+ch])
						if est < 0 {
							est = 0
						} else if est > 255 {
							est = 255
						}
						pix[d+ch] = byte(est + int(srcRow[s+ch]))
					}
					pix[d+3] = 0xff
				}
			}
		}
	}
	return nil
}

func (c *Client) decodeCursor(r io.Reader, hotX, hotY, w, h int) (CursorShape, error) {
	if w < 0 || h < 0 || w > 512 || h > 512 {
		return CursorShape{}, fmt.Errorf("光标尺寸异常: %dx%d", w, h)
	}
	pixelBytes := w * h * 4
	maskRow := (w + 7) / 8
	maskBytes := maskRow * h
	c.cursorScratch = ensureSlice(c.cursorScratch, pixelBytes+maskBytes)
	pixels := c.cursorScratch[:pixelBytes]
	if _, err := io.ReadFull(r, pixels); err != nil {
		return CursorShape{}, err
	}
	mask := c.cursorScratch[pixelBytes : pixelBytes+maskBytes]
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
