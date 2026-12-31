package rfb

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// Client is a thread-safe native RFB (VNC) protocol client.
type Client struct {
	cfg              Config
	conn             net.Conn
	r                *bufio.Reader
	protoMinor       int
	serverProtoMinor int
	serverSecTypes   []uint8

	// Async buffered write pipeline (eliminates UI-thread lock & syscall stalls).
	writeMu         sync.Mutex
	writeQueue      [][]byte
	hasPendingMove  bool
	pendingMoveMask uint8
	pendingMoveX    uint16
	pendingMoveY    uint16
	hasLastPointer  bool
	lastPointerMask uint8
	lastPointerX    uint16
	lastPointerY    uint16
	lastMoveFlush   time.Time
	writeWake       chan struct{}
	writeDone       chan struct{}
	writerStarted   atomic.Bool

	mu                   sync.RWMutex
	desktopName          string
	remoteOS             RemoteOS
	fb                   *image.RGBA
	pendingDirty         image.Rectangle
	pf                   PixelFormat
	frameVersion         atomic.Uint64
	consumedVersion      atomic.Uint64
	pendingUpdateReq     atomic.Bool
	supportsExtDesktop   bool
	supportsContUpdates  bool
	supportsFence        bool
	supportsExtClipboard bool
	supportsQEMUExtKey   atomic.Bool
	contUpdatesEnabled   bool
	qualityLevel         int
	lastScreens          []extScreen
	localClipboardText   string
	remoteClipboardText  string
	closed               atomic.Bool
	done                 chan struct{}

	// Decoder state owned exclusively by the reader goroutine (zero lock held).
	backFB        *image.RGBA
	zlibStream    persistentZlib
	zrleStream    persistentZlib
	tightStreams  [4]persistentZlib
	scratch       []byte
	compScratch   []byte
	decompScratch []byte
	cursorScratch []byte
}

var clipZlibPool = sync.Pool{
	New: func() any {
		return zlib.NewWriter(io.Discard)
	},
}

type extScreen struct {
	id    uint32
	x, y  uint16
	w, h  uint16
	flags uint32
}

// Dial connects to an RFB server over TCP, completes handshake and negotiation,
// and starts the background reader loop.
func Dial(ctx context.Context, addr string, cfg Config) (*Client, error) {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
	}
	client, err := Connect(ctx, conn, cfg)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return client, nil
}

// Connect runs the RFB handshake over an existing connection and starts reading
// server messages until Close or disconnect.
func Connect(ctx context.Context, conn net.Conn, cfg Config) (*Client, error) {
	c := &Client{
		cfg:          cfg,
		qualityLevel: 7, // Crisp quality with ~3x lower bandwidth than 9 over WAN/SSH
		writeWake:    make(chan struct{}, 1),
		writeDone:    make(chan struct{}),
		done:         make(chan struct{}),
	}
	c.setConn(conn)

	// Cancel handshake if ctx is canceled.
	stopWatch := context.AfterFunc(ctx, func() {
		_ = c.Close()
	})
	err := c.handshake(ctx)
	stopWatch()
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	if err := c.sendInitialSetup(); err != nil {
		_ = c.Close()
		return nil, err
	}
	c.writerStarted.Store(true)
	go c.writeLoop()
	go c.readLoop()
	return c, nil
}

func (c *Client) setConn(conn net.Conn) {
	c.conn = conn
	c.r = bufio.NewReaderSize(conn, 64*1024)
}

func (c *Client) buildEncodings(quality int) []int32 {
	if quality < 0 {
		quality = 0
	} else if quality > 9 {
		quality = 9
	}
	compress := 2
	if quality <= 4 {
		compress = 4
	}
	return []int32{
		EncCopyRect, // RFC 6143 §7.5.2: CopyRect first for instant window drag/scroll
		EncTight,
		EncZRLE,
		EncHextile,
		EncZlib,
		EncRaw,
		EncTightPNG,
		EncQualityLevel0 + int32(quality),
		EncCompressLevel0 + int32(compress),
		EncExtendedDesktopSize,
		EncDesktopSize,
		EncContinuousUpdates,
		EncFence,
		EncCursor,
		EncExtendedClipboard,
		EncQEMUExtendedKeyEvent,
		EncLastRect,
	}
}

func (c *Client) sendInitialSetup() error {
	// Coalesce SetPixelFormat + SetEncodings + initial FramebufferUpdateRequest
	// into a single TCP write during connection startup.
	pf := canonicalPixelFormat
	encodings := c.buildEncodings(c.qualityLevel)
	w, h := c.Size()
	total := 20 + 4 + len(encodings)*4
	if w > 0 && h > 0 {
		total += 10
	}
	buf := make([]byte, total)
	buf[0] = msgSetPixelFormat
	buf[4] = pf.BitsPerPixel
	buf[5] = pf.Depth
	if pf.BigEndian {
		buf[6] = 1
	}
	if pf.TrueColor {
		buf[7] = 1
	}
	binary.BigEndian.PutUint16(buf[8:10], pf.RedMax)
	binary.BigEndian.PutUint16(buf[10:12], pf.GreenMax)
	binary.BigEndian.PutUint16(buf[12:14], pf.BlueMax)
	buf[14] = pf.RedShift
	buf[15] = pf.GreenShift
	buf[16] = pf.BlueShift

	off := 20
	buf[off] = msgSetEncodings
	binary.BigEndian.PutUint16(buf[off+2:off+4], uint16(len(encodings)))
	for i, enc := range encodings {
		binary.BigEndian.PutUint32(buf[off+4+i*4:off+8+i*4], uint32(enc))
	}
	off += 4 + len(encodings)*4
	if w > 0 && h > 0 {
		buf[off] = msgFramebufferUpdateRequest
		binary.BigEndian.PutUint16(buf[off+6:off+8], uint16(w))
		binary.BigEndian.PutUint16(buf[off+8:off+10], uint16(h))
	}
	return c.writeDirect(buf)
}

// SetQuality dynamically updates the Tight JPEG quality level (0..9) and
// re-sends SetEncodings to the server.
func (c *Client) SetQuality(level int) error {
	if level < 0 {
		level = 0
	} else if level > 9 {
		level = 9
	}
	c.mu.Lock()
	c.qualityLevel = level
	c.mu.Unlock()
	return c.sendSetEncodings(c.buildEncodings(level))
}

// Quality returns the currently configured Tight quality level (0..9).
func (c *Client) Quality() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.qualityLevel
}

// Close closes the underlying connection and stops the reader and writer goroutines.
func (c *Client) Close() error {
	if c.closed.Swap(true) {
		return nil
	}
	c.wakeWriter()
	if c.conn != nil {
		return c.conn.Close()
	}
	return nil
}

// Done returns a channel closed when the reader loop exits.
func (c *Client) Done() <-chan struct{} { return c.done }

// DesktopName returns the server-reported desktop title.
func (c *Client) DesktopName() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.desktopName
}

// RemoteOS returns the remote operating system family detected during handshake.
func (c *Client) RemoteOS() RemoteOS {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.remoteOS
}

// ServerProtoMinor returns the raw minor version advertised by the RFB server
// (for example 8 for RFB 003.008 or 889 for Apple Screen Sharing RFB 003.889).
func (c *Client) ServerProtoMinor() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.serverProtoMinor
}

// DetectRemoteOS infers the remote desktop OS family from RFB handshake metadata.
func DetectRemoteOS(serverProtoMinor int, serverSecTypes []uint8, desktopName string) RemoteOS {
	if serverProtoMinor == 889 {
		return RemoteOSMacOS
	}
	for _, st := range serverSecTypes {
		switch st {
		case 30, 33, 35, 36: // Apple DH / ARD / macOS Screen Sharing
			return RemoteOSMacOS
		}
	}
	if os := ParseRemoteOS(desktopName); os != RemoteOSUnknown {
		return os
	}
	if hasX11DisplaySuffix(desktopName) {
		return RemoteOSLinux
	}
	return RemoteOSUnknown
}

// ParseRemoteOS parses an OS or desktop name string into a RemoteOS family.
func ParseRemoteOS(name string) RemoteOS {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return RemoteOSUnknown
	}
	for _, tok := range []string{"macos", "mac os", "os x", "darwin", "macbook", "imac", "mac mini", "mac studio", "mac pro"} {
		if strings.Contains(low, tok) {
			return RemoteOSMacOS
		}
	}
	for _, tok := range []string{
		"windows", "tightvnc", "ultravnc", "win10", "win11", "win7", "win-", "desktop-",
	} {
		if strings.Contains(low, tok) {
			return RemoteOSWindows
		}
	}
	for _, tok := range []string{
		"linux", "ubuntu", "debian", "fedora", "arch", "centos", "rocky", "alpine", "kali",
		"x11vnc", "tigervnc", "xvnc", "wayvnc", "x0vncserver", "xfce", "gnome", "kde", "plasma",
	} {
		if strings.Contains(low, tok) {
			return RemoteOSLinux
		}
	}
	return RemoteOSUnknown
}

func hasX11DisplaySuffix(name string) bool {
	// Match typical X11 desktop titles like "debian:0", "host:2 (root)", "box-1:1 - TigerVNC".
	// Require a hostname-like token before ':' (contains a letter, no earlier ':')
	// so timestamps like "12:30:45" or IPv6 literals do not false-match.
	for i := 1; i < len(name); i++ {
		if name[i] != ':' {
			continue
		}
		prev := name[i-1]
		if prev == ' ' || prev == ':' {
			continue
		}
		hasLetter := false
		hasPriorColon := false
		for k := i - 1; k >= 0 && name[k] != ' '; k-- {
			ch := name[k]
			if ch == ':' {
				hasPriorColon = true
				break
			}
			if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') {
				hasLetter = true
			}
		}
		if !hasLetter || hasPriorColon {
			continue
		}
		j := i + 1
		for j < len(name) && name[j] >= '0' && name[j] <= '9' {
			j++
		}
		if j == i+1 || j-(i+1) > 2 {
			continue
		}
		if j == len(name) || name[j] == ' ' || name[j] == '(' || name[j] == '-' || name[j] == '.' {
			return true
		}
	}
	return false
}

// Size returns the current framebuffer width and height.
func (c *Client) Size() (int, int) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.fb == nil {
		return 0, 0
	}
	b := c.fb.Bounds()
	return b.Dx(), b.Dy()
}

// SupportsResize reports whether the server advertised ExtendedDesktopSize.
func (c *Client) SupportsResize() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.supportsExtDesktop
}

// FrameVersion returns a monotonic counter incremented on each framebuffer update.
func (c *Client) FrameVersion() uint64 { return c.frameVersion.Load() }

// MarkFrameConsumed notifies the RFB pipeline that the UI has consumed up to
// version ver, releasing any deferred FramebufferUpdateRequest backpressure.
func (c *Client) MarkFrameConsumed(ver uint64) {
	for {
		prev := c.consumedVersion.Load()
		if ver <= prev {
			break
		}
		if c.consumedVersion.CompareAndSwap(prev, ver) {
			break
		}
	}
	if c.pendingUpdateReq.Swap(false) {
		_ = c.RequestUpdate(true)
	}
}

// CopyFramebuffer copies the full framebuffer pixels into dst (allocating or
// resizing dst if needed) and returns the populated *image.RGBA plus dimensions.
func (c *Client) CopyFramebuffer(dst *image.RGBA) (*image.RGBA, int, int) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.fb == nil {
		return dst, 0, 0
	}
	b := c.fb.Bounds()
	w, h := b.Dx(), b.Dy()
	if dst == nil || dst.Bounds().Dx() != w || dst.Bounds().Dy() != h {
		dst = image.NewRGBA(image.Rect(0, 0, w, h))
	}
	copy(dst.Pix, c.fb.Pix)
	return dst, w, h
}

// CopyDirtyFramebuffer copies only the changed dirty rectangle since sinceVer
// into dst, returning the updated dst, dirty bounding rect, and latest version.
func (c *Client) CopyDirtyFramebuffer(dst *image.RGBA, sinceVer uint64) (*image.RGBA, image.Rectangle, uint64) {
	ver := c.frameVersion.Load()
	if dst != nil && ver == sinceVer {
		return dst, image.Rectangle{}, ver
	}
	c.mu.Lock()
	if c.fb == nil {
		c.mu.Unlock()
		return dst, image.Rectangle{}, ver
	}
	b := c.fb.Bounds()
	w, h := b.Dx(), b.Dy()
	full := dst == nil || dst.Bounds().Dx() != w || dst.Bounds().Dy() != h || sinceVer == 0
	if full {
		if dst == nil || dst.Bounds().Dx() != w || dst.Bounds().Dy() != h {
			dst = image.NewRGBA(image.Rect(0, 0, w, h))
		}
		copy(dst.Pix, c.fb.Pix)
		c.pendingDirty = image.Rectangle{}
		ver = c.frameVersion.Load()
		c.mu.Unlock()
		c.MarkFrameConsumed(ver)
		return dst, image.Rect(0, 0, w, h), ver
	}
	dirty := c.pendingDirty.Intersect(b)
	c.pendingDirty = image.Rectangle{}
	if !dirty.Empty() {
		copyRGBARect(dst, c.fb, dirty)
	}
	ver = c.frameVersion.Load()
	c.mu.Unlock()
	c.MarkFrameConsumed(ver)
	return dst, dirty, ver
}

func copyRGBARect(dst, src *image.RGBA, r image.Rectangle) {
	rowBytes := r.Dx() * 4
	if rowBytes <= 0 || r.Dy() <= 0 {
		return
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		dOff := y*dst.Stride + r.Min.X*4
		sOff := y*src.Stride + r.Min.X*4
		copy(dst.Pix[dOff:dOff+rowBytes], src.Pix[sOff:sOff+rowBytes])
	}
}

// IsBlankBlack checks a fast grid sample of the framebuffer to detect whether
// the remote server is sending an entirely black screen (e.g. DPMS off / VT switched).
func (c *Client) IsBlankBlack() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.fb == nil {
		return false
	}
	b := c.fb.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 {
		return false
	}
	stepX := max(1, w/32)
	stepY := max(1, h/24)
	for y := stepY / 2; y < h; y += stepY {
		row := y * c.fb.Stride
		for x := stepX / 2; x < w; x += stepX {
			off := row + x*4
			if c.fb.Pix[off] > 4 || c.fb.Pix[off+1] > 4 || c.fb.Pix[off+2] > 4 {
				return false
			}
		}
	}
	return true
}

func (c *Client) writeDirect(data []byte) error {
	if c.closed.Load() || c.conn == nil {
		return net.ErrClosed
	}
	_, err := c.conn.Write(data)
	return err
}

func (c *Client) wakeWriter() {
	select {
	case c.writeWake <- struct{}{}:
	default:
	}
}

func (c *Client) writeAll(data []byte) error {
	if c.closed.Load() || c.conn == nil {
		return net.ErrClosed
	}
	if !c.writerStarted.Load() {
		return c.writeDirect(data)
	}
	cp := append([]byte(nil), data...)
	c.writeMu.Lock()
	if c.closed.Load() {
		c.writeMu.Unlock()
		return net.ErrClosed
	}
	// Cap queue growth on severely stalled networks to protect memory.
	if len(c.writeQueue) >= 512 {
		c.writeMu.Unlock()
		return nil
	}
	c.writeQueue = append(c.writeQueue, cp)
	c.writeMu.Unlock()
	c.wakeWriter()
	return nil
}

const pointerMoveCoalesceInterval = 8 * time.Millisecond

func (c *Client) writeLoop() {
	defer close(c.writeDone)
	bw := bufio.NewWriterSize(c.conn, 64*1024)
	var moveTimer *time.Timer
	var moveTimerC <-chan time.Time
	stopMoveTimer := func() {
		if moveTimer != nil {
			moveTimer.Stop()
			moveTimerC = nil
		}
	}
	defer stopMoveTimer()

	for {
		c.writeMu.Lock()
		closed := c.closed.Load()
		batch := c.writeQueue
		c.writeQueue = nil

		var sendMove bool
		var moveMask uint8
		var moveX, moveY uint16
		var delay time.Duration
		if c.hasPendingMove {
			since := time.Since(c.lastMoveFlush)
			if len(batch) > 0 || since >= pointerMoveCoalesceInterval {
				sendMove = true
				moveMask, moveX, moveY = c.pendingMoveMask, c.pendingMoveX, c.pendingMoveY
				c.hasPendingMove = false
				c.lastMoveFlush = time.Now()
			} else {
				delay = pointerMoveCoalesceInterval - since
			}
		}
		c.writeMu.Unlock()

		if len(batch) == 0 && !sendMove {
			if closed {
				return
			}
			if delay > 0 {
				if moveTimer == nil {
					moveTimer = time.NewTimer(delay)
				} else {
					moveTimer.Reset(delay)
				}
				moveTimerC = moveTimer.C
			} else {
				stopMoveTimer()
			}
			select {
			case <-c.writeWake:
			case <-moveTimerC:
				moveTimerC = nil
			}
			continue
		}

		for _, msg := range batch {
			if _, err := bw.Write(msg); err != nil {
				return
			}
		}
		if sendMove {
			var pmsg [6]byte
			pmsg[0] = msgPointerEvent
			pmsg[1] = moveMask
			binary.BigEndian.PutUint16(pmsg[2:4], moveX)
			binary.BigEndian.PutUint16(pmsg[4:6], moveY)
			if _, err := bw.Write(pmsg[:]); err != nil {
				return
			}
		}
		if err := bw.Flush(); err != nil {
			return
		}
		if closed {
			return
		}
	}
}

func (c *Client) sendSetPixelFormat(pf PixelFormat) error {
	var msg [20]byte
	msg[0] = msgSetPixelFormat
	msg[4] = pf.BitsPerPixel
	msg[5] = pf.Depth
	if pf.BigEndian {
		msg[6] = 1
	}
	if pf.TrueColor {
		msg[7] = 1
	}
	binary.BigEndian.PutUint16(msg[8:10], pf.RedMax)
	binary.BigEndian.PutUint16(msg[10:12], pf.GreenMax)
	binary.BigEndian.PutUint16(msg[12:14], pf.BlueMax)
	msg[14] = pf.RedShift
	msg[15] = pf.GreenShift
	msg[16] = pf.BlueShift
	return c.writeAll(msg[:])
}

func (c *Client) sendSetEncodings(encodings []int32) error {
	buf := make([]byte, 4+len(encodings)*4)
	buf[0] = msgSetEncodings
	binary.BigEndian.PutUint16(buf[2:4], uint16(len(encodings)))
	for i, enc := range encodings {
		binary.BigEndian.PutUint32(buf[4+i*4:8+i*4], uint32(enc))
	}
	return c.writeAll(buf)
}

// RequestUpdate asks the server for a framebuffer update covering the entire desktop.
func (c *Client) RequestUpdate(incremental bool) error {
	w, h := c.Size()
	if w <= 0 || h <= 0 {
		return nil
	}
	var msg [10]byte
	msg[0] = msgFramebufferUpdateRequest
	if incremental {
		msg[1] = 1
	}
	binary.BigEndian.PutUint16(msg[6:8], uint16(w))
	binary.BigEndian.PutUint16(msg[8:10], uint16(h))
	return c.writeAll(msg[:])
}

func (c *Client) enableContinuousUpdates(enable bool, w, h uint16) error {
	var msg [10]byte
	msg[0] = msgEnableContinuousUpdates
	if enable {
		msg[1] = 1
	}
	binary.BigEndian.PutUint16(msg[6:8], w)
	binary.BigEndian.PutUint16(msg[8:10], h)
	return c.writeAll(msg[:])
}

// SendPointer sends a pointer position and button mask. Duplicate coordinates
// are dropped, pure pointer moves coalesce at up to ~120 Hz, and button state
// transitions flush strictly in order.
func (c *Client) SendPointer(mask uint8, x, y uint16) error {
	if c.closed.Load() || c.conn == nil {
		return net.ErrClosed
	}
	if !c.writerStarted.Load() {
		var msg [6]byte
		msg[0] = msgPointerEvent
		msg[1] = mask
		binary.BigEndian.PutUint16(msg[2:4], x)
		binary.BigEndian.PutUint16(msg[4:6], y)
		return c.writeDirect(msg[:])
	}
	c.writeMu.Lock()
	if c.hasLastPointer && c.lastPointerMask == mask && c.lastPointerX == x && c.lastPointerY == y {
		c.writeMu.Unlock()
		return nil
	}
	isButtonChange := !c.hasLastPointer || c.lastPointerMask != mask
	c.hasLastPointer = true
	c.lastPointerMask, c.lastPointerX, c.lastPointerY = mask, x, y
	if isButtonChange {
		// Flush any coalesced move before the button transition, then queue this event.
		if c.hasPendingMove {
			pm := make([]byte, 6)
			pm[0] = msgPointerEvent
			pm[1] = c.pendingMoveMask
			binary.BigEndian.PutUint16(pm[2:4], c.pendingMoveX)
			binary.BigEndian.PutUint16(pm[4:6], c.pendingMoveY)
			c.writeQueue = append(c.writeQueue, pm)
			c.hasPendingMove = false
		}
		ev := make([]byte, 6)
		ev[0] = msgPointerEvent
		ev[1] = mask
		binary.BigEndian.PutUint16(ev[2:4], x)
		binary.BigEndian.PutUint16(ev[4:6], y)
		c.writeQueue = append(c.writeQueue, ev)
		c.lastMoveFlush = time.Now()
	} else {
		c.hasPendingMove = true
		c.pendingMoveMask, c.pendingMoveX, c.pendingMoveY = mask, x, y
	}
	c.writeMu.Unlock()
	c.wakeWriter()
	return nil
}

// SendKey sends a standard RFB KeyEvent.
func (c *Client) SendKey(keysym uint32, down bool) error {
	var msg [8]byte
	msg[0] = msgKeyEvent
	if down {
		msg[1] = 1
	}
	binary.BigEndian.PutUint32(msg[4:8], keysym)
	return c.writeAll(msg[:])
}

// SendExtendedKey uses QEMUExtendedKeyEvent when supported by the server and
// xtCode > 0, falling back to standard KeyEvent otherwise.
func (c *Client) SendExtendedKey(keysym, xtCode uint32, down bool) error {
	if c.supportsQEMUExtKey.Load() && xtCode != 0 {
		var msg [12]byte
		msg[0] = msgQEMUClientMessage
		msg[1] = 0 // Extended Key Event submessage
		if down {
			binary.BigEndian.PutUint16(msg[2:4], 1)
		}
		binary.BigEndian.PutUint32(msg[4:8], keysym)
		binary.BigEndian.PutUint32(msg[8:12], xtCode)
		return c.writeAll(msg[:])
	}
	if keysym == 0 {
		return nil
	}
	return c.SendKey(keysym, down)
}

// RequestDesktopSize asks an ExtendedDesktopSize-capable server (e.g. TigerVNC)
// to resize the remote desktop to w x h.
func (c *Client) RequestDesktopSize(w, h uint16) error {
	if w < 320 || h < 200 || w > 8192 || h > 8192 {
		return nil
	}
	c.mu.RLock()
	supported := c.supportsExtDesktop
	screens := append([]extScreen(nil), c.lastScreens...)
	c.mu.RUnlock()
	if !supported {
		return nil
	}
	if len(screens) == 0 {
		screens = []extScreen{{id: 0, x: 0, y: 0, w: w, h: h, flags: 0}}
	} else {
		screens[0].x, screens[0].y = 0, 0
		screens[0].w, screens[0].h = w, h
	}
	buf := make([]byte, 8+len(screens)*16)
	buf[0] = msgSetDesktopSize
	binary.BigEndian.PutUint16(buf[2:4], w)
	binary.BigEndian.PutUint16(buf[4:6], h)
	buf[6] = uint8(len(screens))
	for i, s := range screens {
		off := 8 + i*16
		binary.BigEndian.PutUint32(buf[off:off+4], s.id)
		binary.BigEndian.PutUint16(buf[off+4:off+6], s.x)
		binary.BigEndian.PutUint16(buf[off+6:off+8], s.y)
		binary.BigEndian.PutUint16(buf[off+8:off+10], s.w)
		binary.BigEndian.PutUint16(buf[off+10:off+12], s.h)
		binary.BigEndian.PutUint32(buf[off+12:off+16], s.flags)
	}
	return c.writeAll(buf)
}

// SendClipboard sends text to the remote clipboard, using UTF-8 ExtendedClipboard
// when negotiated with the server and falling back to Latin-1 ClientCutText.
func (c *Client) SendClipboard(text string) error {
	if len(text) > maxClipboardBytes {
		text = text[:maxClipboardBytes]
	}
	c.mu.Lock()
	c.localClipboardText = text
	ext := c.supportsExtClipboard
	c.mu.Unlock()
	if ext {
		// Notify + Provide UTF-8 text via ExtendedClipboard.
		return c.sendExtendedClipboardProvide(text)
	}
	// Classic RFB ClientCutText is ISO-8859-1.
	latin1 := make([]byte, 0, len(text))
	for _, r := range text {
		if r <= 0xff {
			latin1 = append(latin1, byte(r))
		} else {
			latin1 = append(latin1, '?')
		}
	}
	buf := make([]byte, 8+len(latin1))
	buf[0] = msgClientCutText
	binary.BigEndian.PutUint32(buf[4:8], uint32(len(latin1)))
	copy(buf[8:], latin1)
	return c.writeAll(buf)
}

func (c *Client) sendExtendedClipboardCaps() error {
	// Advertise UTF-8 text format + Request/Peek/Notify/Provide capabilities with 2 MiB max.
	var payload [8]byte
	flags := clipActionCaps | clipActionRequest | clipActionPeek | clipActionNotify | clipActionProvide | clipFormatText
	binary.BigEndian.PutUint32(payload[0:4], flags)
	binary.BigEndian.PutUint32(payload[4:8], maxClipboardBytes)
	return c.sendExtendedClipboardRaw(payload[:])
}

func (c *Client) sendExtendedClipboardRequest() error {
	var payload [4]byte
	binary.BigEndian.PutUint32(payload[0:4], clipActionRequest|clipFormatText)
	return c.sendExtendedClipboardRaw(payload[:])
}

func (c *Client) sendExtendedClipboardProvide(text string) error {
	// RFB ExtendedClipboard PROVIDE carries zlib-compressed:
	//   uint32 length (including trailing NUL) + UTF-8 bytes + NUL
	raw := make([]byte, 4+len(text)+1)
	binary.BigEndian.PutUint32(raw[0:4], uint32(len(text)+1))
	copy(raw[4:], text)
	var zbuf bytes.Buffer
	zw := clipZlibPool.Get().(*zlib.Writer)
	zw.Reset(&zbuf)
	_, writeErr := zw.Write(raw)
	closeErr := zw.Close()
	clipZlibPool.Put(zw)
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	payload := make([]byte, 4+zbuf.Len())
	binary.BigEndian.PutUint32(payload[0:4], clipActionProvide|clipFormatText)
	copy(payload[4:], zbuf.Bytes())
	return c.sendExtendedClipboardRaw(payload)
}

func (c *Client) sendExtendedClipboardRaw(payload []byte) error {
	buf := make([]byte, 8+len(payload))
	buf[0] = msgClientCutText
	// Negative int32 length signals ExtendedClipboard.
	negLen := -int32(len(payload))
	binary.BigEndian.PutUint32(buf[4:8], uint32(negLen))
	copy(buf[8:], payload)
	return c.writeAll(buf)
}

func (c *Client) readLoop() {
	defer func() {
		c.zlibStream.reset()
		c.zrleStream.reset()
		for i := range c.tightStreams {
			c.tightStreams[i].reset()
		}
		close(c.done)
	}()

	var exitErr error
	for {
		msgType, err := c.r.ReadByte()
		if err != nil {
			exitErr = err
			break
		}
		switch msgType {
		case srvFramebufferUpdate:
			if err := c.handleFramebufferUpdate(); err != nil {
				exitErr = err
				goto done
			}
		case srvSetColourMapEntries:
			if err := c.handleColourMap(); err != nil {
				exitErr = err
				goto done
			}
		case srvBell:
			if c.cfg.OnBell != nil {
				c.cfg.OnBell()
			}
		case srvServerCutText:
			if err := c.handleServerCutText(); err != nil {
				exitErr = err
				goto done
			}
		case srvEndOfContinuousUpdates:
			c.mu.Lock()
			c.supportsContUpdates = true
			c.contUpdatesEnabled = false
			w, h := 0, 0
			if c.fb != nil {
				w, h = c.fb.Bounds().Dx(), c.fb.Bounds().Dy()
			}
			c.mu.Unlock()
			if w > 0 && h > 0 {
				_ = c.enableContinuousUpdates(true, uint16(w), uint16(h))
				c.mu.Lock()
				c.contUpdatesEnabled = true
				c.mu.Unlock()
			}
		case srvServerFence:
			if err := c.handleServerFence(); err != nil {
				exitErr = err
				goto done
			}
		default:
			exitErr = fmt.Errorf("未知的 RFB 服务器消息类型: %d", msgType)
			goto done
		}
	}

done:
	wasClosed := c.closed.Swap(true)
	c.wakeWriter()
	if c.conn != nil {
		_ = c.conn.Close()
	}
	if c.writerStarted.Load() {
		<-c.writeDone
	}
	if wasClosed {
		exitErr = nil
	}
	if c.cfg.OnDisconnect != nil {
		c.cfg.OnDisconnect(exitErr)
	}
}

func resizePreservingOverlap(old *image.RGBA, w, h int) *image.RGBA {
	next := imageRGBA(w, h)
	if old != nil {
		overlap := old.Bounds().Intersect(next.Bounds())
		if !overlap.Empty() {
			copyRGBARect(next, old, overlap)
		}
	}
	return next
}

func (c *Client) handleFramebufferUpdate() error {
	var hdr [3]byte
	if _, err := io.ReadFull(c.r, hdr[:]); err != nil {
		return err
	}
	numRects := int(binary.BigEndian.Uint16(hdr[1:3]))
	var dirty image.Rectangle
	pixelRects := 0
	resized := false
	sizeChanged := false
	newW, newH := 0, 0
	var extDesktop bool
	var cursorUpdate *CursorShape

	for i := 0; i < numRects; i++ {
		var rh [12]byte
		if _, err := io.ReadFull(c.r, rh[:]); err != nil {
			return err
		}
		rx := int(binary.BigEndian.Uint16(rh[0:2]))
		ry := int(binary.BigEndian.Uint16(rh[2:4]))
		rw := int(binary.BigEndian.Uint16(rh[4:6]))
		rhH := int(binary.BigEndian.Uint16(rh[6:8]))
		enc := int32(binary.BigEndian.Uint32(rh[8:12]))

		if enc == EncLastRect {
			break
		}

		switch enc {
		case EncDesktopSize:
			if rw <= 0 || rhH <= 0 || rw > maxRFBDesktopDim || rhH > maxRFBDesktopDim {
				return fmt.Errorf("DesktopSize 尺寸异常: %dx%d", rw, rhH)
			}
			c.backFB = resizePreservingOverlap(c.backFB, rw, rhH)
			c.mu.RLock()
			extDesktop = c.supportsExtDesktop
			c.mu.RUnlock()
			resized, sizeChanged, newW, newH = true, true, rw, rhH
			continue

		case EncExtendedDesktopSize:
			var countHdr [4]byte
			if _, err := io.ReadFull(c.r, countHdr[:]); err != nil {
				return err
			}
			nScreens := int(countHdr[0])
			screens := make([]extScreen, nScreens)
			for s := 0; s < nScreens; s++ {
				var sb [16]byte
				if _, err := io.ReadFull(c.r, sb[:]); err != nil {
					return err
				}
				screens[s] = extScreen{
					id:    binary.BigEndian.Uint32(sb[0:4]),
					x:     binary.BigEndian.Uint16(sb[4:6]),
					y:     binary.BigEndian.Uint16(sb[6:8]),
					w:     binary.BigEndian.Uint16(sb[8:10]),
					h:     binary.BigEndian.Uint16(sb[10:12]),
					flags: binary.BigEndian.Uint32(sb[12:16]),
				}
			}
			if rw <= 0 || rhH <= 0 || rw > maxRFBDesktopDim || rhH > maxRFBDesktopDim {
				return fmt.Errorf("ExtendedDesktopSize 尺寸异常: %dx%d", rw, rhH)
			}
			if c.backFB == nil || c.backFB.Bounds().Dx() != rw || c.backFB.Bounds().Dy() != rhH {
				c.backFB = resizePreservingOverlap(c.backFB, rw, rhH)
				sizeChanged = true
			}
			c.mu.Lock()
			c.supportsExtDesktop = true
			c.lastScreens = screens
			contEnabled := c.contUpdatesEnabled
			c.mu.Unlock()
			resized, newW, newH = true, rw, rhH
			extDesktop = true
			if contEnabled {
				_ = c.enableContinuousUpdates(true, uint16(rw), uint16(rhH))
			}
			continue

		case EncQEMUExtendedKeyEvent:
			c.supportsQEMUExtKey.Store(true)
			continue

		case EncFence:
			c.mu.Lock()
			c.supportsFence = true
			c.mu.Unlock()
			continue

		case EncContinuousUpdates:
			w, h := 0, 0
			if c.backFB != nil {
				w, h = c.backFB.Bounds().Dx(), c.backFB.Bounds().Dy()
			}
			c.mu.Lock()
			c.supportsContUpdates = true
			c.contUpdatesEnabled = true
			c.mu.Unlock()
			if w > 0 && h > 0 {
				_ = c.enableContinuousUpdates(true, uint16(w), uint16(h))
			}
			continue

		case EncCursor:
			cur, err := c.decodeCursor(c.r, rx, ry, rw, rhH)
			if err != nil {
				return err
			}
			cursorUpdate = &cur
			continue
		}

		// Decode completely lock-free into reader-owned backFB (network I/O +
		// decompression never hold c.mu.Lock()).
		fb := c.backFB
		var decErr error
		switch enc {
		case EncRaw:
			decErr = c.decodeRaw(c.r, fb, rx, ry, rw, rhH)
		case EncCopyRect:
			decErr = c.decodeCopyRect(c.r, fb, rx, ry, rw, rhH)
		case EncRRE:
			decErr = c.decodeRRE(c.r, fb, rx, ry, rw, rhH)
		case EncHextile:
			decErr = c.decodeHextile(c.r, fb, rx, ry, rw, rhH)
		case EncZlib:
			decErr = c.decodeZlib(c.r, fb, rx, ry, rw, rhH)
		case EncZRLE:
			decErr = c.decodeZRLE(c.r, fb, rx, ry, rw, rhH)
		case EncTight:
			decErr = c.decodeTight(c.r, fb, rx, ry, rw, rhH, false)
		case EncTightPNG:
			decErr = c.decodeTight(c.r, fb, rx, ry, rw, rhH, true)
		default:
			decErr = fmt.Errorf("不支持的 RFB 编码: %d", enc)
		}
		if decErr != nil {
			return decErr
		}
		pixelRects++
		rect := image.Rect(rx, ry, rx+rw, ry+rhH)
		if dirty.Empty() {
			dirty = rect
		} else {
			dirty = dirty.Union(rect)
		}
	}

	// Publish decoded dirty region from backFB -> front fb under a microsecond lock.
	publishFrame := false
	if sizeChanged || pixelRects > 0 {
		c.mu.Lock()
		if sizeChanged && c.backFB != nil {
			c.fb = resizePreservingOverlap(c.fb, c.backFB.Bounds().Dx(), c.backFB.Bounds().Dy())
			c.pendingDirty = c.fb.Bounds()
			if pixelRects > 0 {
				copyRGBARect(c.fb, c.backFB, dirty.Intersect(c.fb.Bounds()))
				dirty = c.fb.Bounds()
				publishFrame = true
			}
		} else if pixelRects > 0 && c.fb != nil && c.backFB != nil {
			clamped := dirty.Intersect(c.fb.Bounds())
			if !clamped.Empty() {
				copyRGBARect(c.fb, c.backFB, clamped)
				if c.pendingDirty.Empty() {
					c.pendingDirty = clamped
				} else {
					c.pendingDirty = c.pendingDirty.Union(clamped)
				}
				publishFrame = true
			}
		}
		c.mu.Unlock()
	}

	if resized && c.cfg.OnResize != nil {
		c.cfg.OnResize(newW, newH, extDesktop)
	}
	if cursorUpdate != nil && c.cfg.OnCursor != nil {
		c.cfg.OnCursor(*cursorUpdate)
	}
	if publishFrame {
		ver := c.frameVersion.Add(1)
		if c.cfg.OnFrame != nil {
			c.cfg.OnFrame(dirty)
		}
		c.mu.RLock()
		cont := c.contUpdatesEnabled
		c.mu.RUnlock()
		if !cont {
			consumed := c.consumedVersion.Load()
			if consumed > 0 && ver >= consumed+2 {
				c.pendingUpdateReq.Store(true)
			} else {
				_ = c.RequestUpdate(!sizeChanged)
			}
		}
	} else if resized {
		c.mu.RLock()
		cont := c.contUpdatesEnabled
		c.mu.RUnlock()
		if !cont {
			_ = c.RequestUpdate(false)
		}
	}
	return nil
}

func (c *Client) handleColourMap() error {
	var hdr [5]byte
	if _, err := io.ReadFull(c.r, hdr[:]); err != nil {
		return err
	}
	n := int(binary.BigEndian.Uint16(hdr[3:5]))
	_, err := io.CopyN(io.Discard, c.r, int64(n)*6)
	return err
}

func (c *Client) handleServerFence() error {
	var hdr [8]byte
	if _, err := io.ReadFull(c.r, hdr[:]); err != nil {
		return err
	}
	flags := binary.BigEndian.Uint32(hdr[3:7])
	length := int(hdr[7])
	if length > 64 {
		return fmt.Errorf("Fence 负载过长: %d", length)
	}
	var buf [73]byte
	if length > 0 {
		if _, err := io.ReadFull(c.r, buf[9:9+length]); err != nil {
			return err
		}
	}
	// If Request bit (1<<31) is set, echo back with Request cleared.
	if flags&(1<<31) != 0 {
		buf[0] = msgClientFence
		binary.BigEndian.PutUint32(buf[4:8], flags&^(uint32(1)<<31))
		buf[8] = byte(length)
		_ = c.writeAll(buf[:9+length])
	}
	return nil
}

func (c *Client) handleServerCutText() error {
	var hdr [7]byte
	if _, err := io.ReadFull(c.r, hdr[:]); err != nil {
		return err
	}
	rawLen := int32(binary.BigEndian.Uint32(hdr[3:7]))
	if rawLen < 0 {
		return c.handleExtendedClipboard(int(-rawLen))
	}
	if int(rawLen) > maxClipboardBytes {
		_, err := io.CopyN(io.Discard, c.r, int64(rawLen))
		return err
	}
	data := make([]byte, rawLen)
	if _, err := io.ReadFull(c.r, data); err != nil {
		return err
	}
	// Classic ServerCutText is ISO-8859-1; if valid UTF-8 (some servers send UTF-8), keep it.
	var text string
	if utf8.Valid(data) {
		text = string(data)
	} else {
		runes := make([]rune, len(data))
		for i, b := range data {
			runes[i] = rune(b)
		}
		text = string(runes)
	}
	c.mu.Lock()
	c.remoteClipboardText = text
	c.mu.Unlock()
	if c.cfg.OnClipboard != nil {
		c.cfg.OnClipboard(text)
	}
	return nil
}

func (c *Client) handleExtendedClipboard(length int) error {
	if length < 4 || length > maxClipboardBytes+64 {
		if length > 0 {
			_, err := io.CopyN(io.Discard, c.r, int64(length))
			return err
		}
		return errors.New("ExtendedClipboard 长度无效")
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(c.r, payload); err != nil {
		return err
	}
	flags := binary.BigEndian.Uint32(payload[0:4])
	switch {
	case flags&clipActionCaps != 0:
		c.mu.Lock()
		c.supportsExtClipboard = true
		c.mu.Unlock()
		_ = c.sendExtendedClipboardCaps()
	case flags&clipActionNotify != 0:
		if flags&clipFormatText != 0 {
			_ = c.sendExtendedClipboardRequest()
		}
	case flags&clipActionRequest != 0:
		if flags&clipFormatText != 0 {
			c.mu.RLock()
			local := c.localClipboardText
			c.mu.RUnlock()
			_ = c.sendExtendedClipboardProvide(local)
		}
	case flags&clipActionProvide != 0:
		if flags&clipFormatText == 0 || len(payload) <= 4 {
			return nil
		}
		zr, err := zlib.NewReader(bytes.NewReader(payload[4:]))
		if err != nil {
			return nil
		}
		defer zr.Close()
		raw, err := io.ReadAll(io.LimitReader(zr, maxClipboardBytes+8))
		if err != nil || len(raw) < 4 {
			return nil
		}
		textLen := int(binary.BigEndian.Uint32(raw[0:4]))
		if textLen <= 0 || 4+textLen > len(raw) {
			return nil
		}
		textBytes := raw[4 : 4+textLen]
		// Strip trailing NUL per RFB ExtendedClipboard spec.
		textBytes = bytes.TrimRight(textBytes, "\x00")
		text := string(textBytes)
		c.mu.Lock()
		c.remoteClipboardText = text
		c.mu.Unlock()
		if c.cfg.OnClipboard != nil {
			c.cfg.OnClipboard(text)
		}
	}
	return nil
}
