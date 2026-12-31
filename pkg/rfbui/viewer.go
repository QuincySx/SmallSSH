// Package rfbui provides a reusable, GPU-accelerated MyGo VNC viewer widget
// backed by pkg/rfb. It has zero dependency on SmallSSH internals so any MyGo
// application can embed a native VNC desktop canvas via Options callbacks.
package rfbui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"net"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"sshclient/pkg/rfb"
)

// ButtonStyle controls visual emphasis for buttons rendered by the viewer.
type ButtonStyle int

const (
	ButtonSecondary ButtonStyle = iota
	ButtonPrimary
	ButtonQuiet
)

// Icons supplies optional SVG icons for the viewer's native control rail.
type Icons struct {
	Keyboard       *ui.SVG
	ClipboardPaste *ui.SVG
	FitScreen      *ui.SVG
	CommandMap     *ui.SVG
	Fullscreen     *ui.SVG
	ViewOnly       *ui.SVG
	WakeScreen     *ui.SVG
	Refresh        *ui.SVG
	Close          *ui.SVG
	More           *ui.SVG
}

// Options configures a standalone MyGo VNC Viewer.
type Options struct {
	// Context governs the lifetime of network connections. Defaults to context.Background().
	Context context.Context
	// DialAddr is dialed via rfb.Dial when DialConn is nil.
	DialAddr string
	// DialConn optionally opens a custom net.Conn (e.g., over an SSH tunnel or pipe).
	DialConn func(ctx context.Context) (net.Conn, error)

	// ConnectedLabel is displayed in the status tooltip once connected.
	ConnectedLabel string
	// ViewOnly starts the viewer in read-only mode.
	ViewOnly bool
	// SavedCredentials preloads optional auto-login credentials.
	SavedCredentials rfb.Credentials
	// RemoteOSHint optionally provides the known remote OS when RFB handshake
	// metadata alone is ambiguous (for example from SSH inventory).
	RemoteOSHint rfb.RemoteOS
	// EnableAssist shows the blank-screen wake banner and diagnose/setup controls.
	EnableAssist bool

	// Icons provides SVG icons for toolbar buttons.
	Icons Icons
	// FormHeight sets the height of auth inputs; defaults to 34.
	FormHeight float32
	// Translate localizes UI strings; defaults to returning text unchanged.
	Translate func(c *ui.Context, text string) string

	// Optional UI primitives to match host app button/literal styling.
	Button     func(c *ui.Context, label string, style ButtonStyle) ui.Element
	IconButton func(c *ui.Context, icon *ui.SVG, label, tooltip string) ui.Element
	Literal    func(c *ui.Context, text string) ui.Element

	// Lifecycle and host integration callbacks.
	OnInvalidate       func()
	OnWriteClipboard   func(text string)
	OnSaveCredentials  func(creds rfb.Credentials) error
	OnCursorHidden     func(hidden bool)
	IsFullscreen       func() bool
	OnToggleFullscreen func()
	OnClose            func()
	OnDiagnoseWake     func(v *Viewer)
	OnSetupRemote      func(v *Viewer)
}

const vncTileSize = 512

type vncTile struct {
	rect image.Rectangle
	buf  *image.RGBA
	bmp  *ui.Bitmap
}

// Viewer owns a native Go RFB session and renders it directly onto MyGo's GPU
// texture pipeline without WKWebView or a local HTTP/WebSocket bridge.
type Viewer struct {
	opts Options

	mu             sync.Mutex
	connectGen     uint64
	client         *rfb.Client
	connectCancel  context.CancelFunc
	closed         bool
	state          string // connecting, authenticating, verify, connected, disconnected, failed
	statusText     string
	canResize      bool
	connectedAt    time.Time
	blankSince     time.Time
	blankDismissed bool

	savedUser, savedPass string
	usedSaved            bool
	pendingUser          string
	pendingPass          string
	pendingRemember      bool

	authOpen         bool
	authNeedUser     bool
	authNeedPass     bool
	authUser         string
	authPass         string
	authRemember     bool
	authCh           chan rfb.Credentials
	authCancel       func()
	authOrVerifyOpen atomic.Bool

	verifyOpen        bool
	verifyFingerprint string
	verifyCh          chan bool

	// GPU framebuffer & cursor state (UI thread).
	bitmap             *ui.Bitmap
	tiles              []vncTile
	tileCols, tileRows int
	frameBuf           *image.RGBA
	renderedVer        uint64
	fbW, fbH           int
	cursorShape        rfb.CursorShape
	cursorBitmap       *ui.Bitmap
	cursorDirty        bool
	nativeCursorHidden bool
	pointerInside      bool
	pointerX           float32
	pointerY           float32
	caretX             float32
	caretY             float32
	buttonMask         uint8
	scrollAcc          ScrollAccumulator

	viewOnly          bool
	autoResize        bool
	scaleFit          bool
	qualityLevel      int
	localOS           string
	remoteOS          rfb.RemoteOS
	keymapMode        KeymapMode
	keymapManual      bool
	keymapSummaryMemo string
	keymapSummaryKey  uint64
	autoClipboard     bool
	lastSyncedClip    string
	lastScheduledW    int
	lastScheduledH    int
	lastCanvasW       int
	lastCanvasH       int
	resizeTimer       *time.Timer
	wantFocus         bool
	wasFocused        bool
	heldKeys          map[uint32]uint32
	keyboardOpen      bool
	moreOpen          bool
	holdCtrl          bool
	holdAlt           bool
	holdShift         bool
	holdSuper         bool
	noticeText        string
	noticeUntil       time.Time
	lastImageRect     ui.Rect
	lastCanvasBounds  ui.Rect
}

// New creates a native MyGo GPU VNC viewer. Call Start() to connect.
func New(opts Options) *Viewer {
	if opts.Context == nil {
		opts.Context = context.Background()
	}
	if opts.FormHeight <= 0 {
		opts.FormHeight = 34
	}
	v := &Viewer{
		opts:          opts,
		state:         "connecting",
		viewOnly:      opts.ViewOnly,
		autoResize:    true,
		scaleFit:      true,
		qualityLevel:  7,
		localOS:       runtime.GOOS,
		remoteOS:      opts.RemoteOSHint,
		keymapMode:    AutoKeymapMode(runtime.GOOS, opts.RemoteOSHint),
		autoClipboard: !opts.ViewOnly,
		savedUser:     opts.SavedCredentials.Username,
		savedPass:     opts.SavedCredentials.Password,
		authRemember:  true,
		wantFocus:     true,
		heldKeys:      make(map[uint32]uint32),
	}
	v.statusText = v.tr(nil, "正在连接…")
	return v
}

func (v *Viewer) tr(c *ui.Context, text string) string {
	if v.opts.Translate != nil {
		return v.opts.Translate(c, text)
	}
	return text
}

func (v *Viewer) button(c *ui.Context, label string, style ButtonStyle) ui.Element {
	if v.opts.Button != nil {
		return v.opts.Button(c, label, style)
	}
	b := ui.Button(c, label)
	switch style {
	case ButtonPrimary:
		b.Background(c.Theme().Accent).TextColor(ui.Hex("#ffffff"))
	case ButtonQuiet:
		b.Background(ui.Transparent)
	}
	return b
}

func (v *Viewer) iconButton(c *ui.Context, icon *ui.SVG, label, tip string) ui.Element {
	if v.opts.IconButton != nil {
		return v.opts.IconButton(c, icon, label, tip)
	}
	b := ui.Button(c, label).Background(ui.Transparent).Size(32, 32).Label(label)
	if tip != "" {
		b.Tooltip(tip)
	}
	return b
}

func (v *Viewer) literal(c *ui.Context, text string) ui.Element {
	if v.opts.Literal != nil {
		return v.opts.Literal(c, text)
	}
	return ui.Text(c, text).FontSize(11).Selectable()
}

// Start dials (or reconnects) the RFB server asynchronously.
func (v *Viewer) Start() {
	v.mu.Lock()
	if v.closed {
		v.mu.Unlock()
		return
	}
	if v.connectCancel != nil {
		v.connectCancel()
	}
	v.connectGen++
	gen := v.connectGen
	oldClient := v.client
	v.client = nil
	ctx, cancel := context.WithCancel(v.opts.Context)
	v.connectCancel = cancel
	v.state = "connecting"
	v.statusText = v.tr(nil, "正在连接…")
	v.authOpen, v.verifyOpen = false, false
	v.authOrVerifyOpen.Store(false)
	v.usedSaved = false
	v.blankSince = time.Time{}
	v.blankDismissed = false
	v.mu.Unlock()
	if oldClient != nil {
		_ = oldClient.Close()
	}
	v.invalidate()

	go func() {
		rfbCfg := rfb.Config{
			Shared: true,
			OnCredentials: func(reqCtx context.Context, req rfb.CredentialRequest) (rfb.Credentials, error) {
				return v.requestCredentials(reqCtx, req)
			},
			OnVerifyCertificate: func(reqCtx context.Context, fp string) error {
				return v.requestCertificateApproval(reqCtx, fp)
			},
			OnFrame: func(dirty image.Rectangle) {
				v.invalidate()
			},
			OnResize: func(w, h int, canResize bool) {
				v.mu.Lock()
				v.canResize = canResize
				v.mu.Unlock()
				v.invalidate()
			},
			OnCursor: func(cur rfb.CursorShape) {
				v.mu.Lock()
				v.cursorShape = cur
				v.cursorDirty = true
				v.mu.Unlock()
				v.invalidate()
			},
			OnClipboard: func(text string) {
				v.handleRemoteClipboard(text)
			},
			OnDisconnect: func(err error) {
				v.handleDisconnect(gen, err)
			},
		}

		var (
			client *rfb.Client
			err    error
		)
		if v.opts.DialConn != nil {
			conn, dialErr := v.opts.DialConn(ctx)
			if dialErr != nil {
				err = dialErr
			} else {
				client, err = rfb.Connect(ctx, conn, rfbCfg)
			}
		} else {
			client, err = rfb.Dial(ctx, v.opts.DialAddr, rfbCfg)
		}
		if err != nil {
			v.mu.Lock()
			if !v.closed && v.connectGen == gen && ctx.Err() == nil {
				v.state = "failed"
				v.statusText = err.Error()
				v.authOpen, v.verifyOpen = false, false
				v.authOrVerifyOpen.Store(false)
			}
			v.mu.Unlock()
			v.invalidate()
			return
		}
		v.mu.Lock()
		if v.closed || v.connectGen != gen || ctx.Err() != nil {
			v.mu.Unlock()
			_ = client.Close()
			return
		}
		v.client = client
		v.state = "connected"
		v.connectedAt = time.Now()
		detectedOS := client.RemoteOS()
		if detectedOS == rfb.RemoteOSUnknown {
			detectedOS = v.opts.RemoteOSHint
		}
		v.remoteOS = detectedOS
		if !v.keymapManual {
			v.keymapMode = AutoKeymapMode(v.localOS, v.remoteOS)
		}
		if v.opts.ConnectedLabel != "" {
			v.statusText = v.opts.ConnectedLabel
		} else {
			v.statusText = v.tr(nil, "已连接")
		}
		saveCreds := rfb.Credentials{Username: v.pendingUser, Password: v.pendingPass}
		shouldSave := v.pendingPass != "" && v.pendingRemember && v.opts.OnSaveCredentials != nil
		v.pendingUser, v.pendingPass = "", ""
		v.mu.Unlock()
		if shouldSave {
			go func() {
				if err := v.opts.OnSaveCredentials(saveCreds); err == nil {
					v.mu.Lock()
					v.savedUser, v.savedPass = saveCreds.Username, saveCreds.Password
					v.mu.Unlock()
					v.Notify(v.tr(nil, "VNC 密码已保存"))
				}
			}()
		}
		v.invalidate()
	}()
}

// Close shuts down the RFB session and releases timers and prompts.
func (v *Viewer) Close() {
	v.mu.Lock()
	v.closed = true
	if v.resizeTimer != nil {
		v.resizeTimer.Stop()
		v.resizeTimer = nil
	}
	if v.connectCancel != nil {
		v.connectCancel()
		v.connectCancel = nil
	}
	if v.authCancel != nil {
		v.authCancel()
		v.authCancel = nil
	}
	client := v.client
	v.client = nil
	v.mu.Unlock()
	v.setNativeCursorHidden(false)
	if client != nil {
		_ = client.Close()
	}
}

func (v *Viewer) setNativeCursorHidden(hidden bool) {
	v.nativeCursorHidden = hidden
	if v.opts.OnCursorHidden != nil {
		v.opts.OnCursorHidden(hidden)
	}
}

// Closed reports whether Close has been called.
func (v *Viewer) Closed() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.closed
}

// State returns the current connection state string.
func (v *Viewer) State() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.state
}

// FrameVersion returns the underlying RFB client's frame counter, or 0 if disconnected.
func (v *Viewer) FrameVersion() uint64 {
	if c := v.currentClient(); c != nil {
		return c.FrameVersion()
	}
	return 0
}

// FrameSize returns the last uploaded framebuffer dimensions.
func (v *Viewer) FrameSize() (int, int) {
	return v.fbW, v.fbH
}

// HasBitmap reports whether a GPU bitmap has been uploaded.
func (v *Viewer) HasBitmap() bool {
	return len(v.tiles) > 0 || v.bitmap != nil
}

// RemoteOS returns the detected (or hinted) remote desktop OS family.
func (v *Viewer) RemoteOS() rfb.RemoteOS {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.remoteOS
}

// KeymapMode returns the currently active shortcut translation mode.
func (v *Viewer) KeymapMode() KeymapMode {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.keymapMode
}

// SetKeymapMode manually overrides the shortcut translation mode for this viewer.
func (v *Viewer) SetKeymapMode(mode KeymapMode) {
	v.mu.Lock()
	v.keymapMode = mode
	v.keymapManual = true
	v.mu.Unlock()
}

// SavedPassword returns the saved password bound to this viewer instance.
func (v *Viewer) SavedPassword() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.savedPass
}

// ResetBlankTimer clears the prolonged black-screen timer and requests a full repaint.
func (v *Viewer) ResetBlankTimer() {
	v.mu.Lock()
	v.blankSince = time.Time{}
	c := v.client
	v.mu.Unlock()
	if c != nil {
		_ = c.RequestUpdate(false)
	}
}

// SetPreviewState populates synthetic state for offline preview_qa snapshots.
func (v *Viewer) SetPreviewState(frame *image.RGBA, status string, canResize, keyboardOpen, holdCtrl bool, blankFor time.Duration) {
	v.mu.Lock()
	v.state = "connected"
	v.statusText = status
	v.canResize = canResize
	if blankFor > 0 {
		v.blankSince = time.Now().Add(-blankFor)
	} else {
		v.blankSince = time.Time{}
	}
	v.mu.Unlock()
	v.keyboardOpen = keyboardOpen
	v.holdCtrl = holdCtrl
	if frame != nil {
		v.bitmap = ui.NewBitmap(frame)
		v.fbW, v.fbH = frame.Bounds().Dx(), frame.Bounds().Dy()
	}
}

// Notify displays a brief toast message inside the VNC canvas.
func (v *Viewer) Notify(msg string) {
	v.mu.Lock()
	v.noticeText = msg
	v.noticeUntil = time.Now().Add(3 * time.Second)
	v.mu.Unlock()
	v.invalidate()
}

func (v *Viewer) invalidate() {
	if v.opts.OnInvalidate != nil {
		v.opts.OnInvalidate()
	}
}

func (v *Viewer) requestCredentials(ctx context.Context, req rfb.CredentialRequest) (rfb.Credentials, error) {
	v.mu.Lock()
	if !v.usedSaved && v.savedPass != "" && (!req.NeedUsername || v.savedUser != "") {
		v.usedSaved = true
		creds := rfb.Credentials{Username: v.savedUser, Password: v.savedPass}
		v.state = "authenticating"
		v.statusText = v.tr(nil, "正在验证 VNC 登录…")
		v.mu.Unlock()
		v.invalidate()
		return creds, nil
	}
	ch := make(chan rfb.Credentials, 1)
	promptCtx, cancel := context.WithCancel(ctx)
	v.state = "authenticating"
	v.statusText = v.tr(nil, "等待 VNC 登录")
	v.authOpen = true
	v.authOrVerifyOpen.Store(true)
	v.authNeedUser = req.NeedUsername
	v.authNeedPass = req.NeedPassword
	v.authUser = v.savedUser
	v.authPass = ""
	v.authRemember = true
	v.authCh = ch
	v.authCancel = cancel
	v.mu.Unlock()
	v.invalidate()

	defer func() {
		v.mu.Lock()
		v.authOpen = false
		v.authOrVerifyOpen.Store(v.verifyOpen)
		v.authCh = nil
		v.authCancel = nil
		v.mu.Unlock()
		v.invalidate()
	}()

	select {
	case creds := <-ch:
		return creds, nil
	case <-promptCtx.Done():
		return rfb.Credentials{}, errors.New(v.tr(nil, "已取消 VNC 登录"))
	}
}

func (v *Viewer) submitAuth() {
	v.mu.Lock()
	ch := v.authCh
	if ch == nil {
		v.mu.Unlock()
		return
	}
	creds := rfb.Credentials{Username: v.authUser, Password: v.authPass}
	v.pendingUser = v.authUser
	v.pendingPass = v.authPass
	v.pendingRemember = v.authRemember
	v.authPass = ""
	v.authOpen = false
	v.statusText = v.tr(nil, "正在验证 VNC 登录…")
	v.mu.Unlock()
	select {
	case ch <- creds:
	default:
	}
	v.invalidate()
}

func (v *Viewer) cancelAuth() {
	v.mu.Lock()
	cancel := v.authCancel
	v.authOpen = false
	v.authPass = ""
	v.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	v.invalidate()
}

func (v *Viewer) requestCertificateApproval(ctx context.Context, fp string) error {
	ch := make(chan bool, 1)
	v.mu.Lock()
	v.state = "verify"
	v.statusText = v.tr(nil, "等待核对 VNC 证书指纹")
	v.verifyOpen = true
	v.authOrVerifyOpen.Store(true)
	v.verifyFingerprint = fp
	v.verifyCh = ch
	v.mu.Unlock()
	v.invalidate()

	defer func() {
		v.mu.Lock()
		v.verifyOpen = false
		v.authOrVerifyOpen.Store(v.authOpen)
		v.verifyCh = nil
		v.mu.Unlock()
		v.invalidate()
	}()

	select {
	case ok := <-ch:
		if !ok {
			return errors.New(v.tr(nil, "已拒绝 VNC 服务器证书"))
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (v *Viewer) respondVerify(allow bool) {
	v.mu.Lock()
	ch := v.verifyCh
	v.verifyOpen = false
	v.mu.Unlock()
	if ch != nil {
		select {
		case ch <- allow:
		default:
		}
	}
	v.invalidate()
}

func (v *Viewer) handleRemoteClipboard(text string) {
	if text == "" || v.opts.OnWriteClipboard == nil {
		return
	}
	v.mu.Lock()
	auto := v.autoClipboard
	if auto {
		v.lastSyncedClip = text
	}
	v.mu.Unlock()
	if !auto {
		return
	}
	v.opts.OnWriteClipboard(text)
}

func (v *Viewer) handleDisconnect(gen uint64, err error) {
	v.mu.Lock()
	if v.closed || v.connectGen != gen {
		v.mu.Unlock()
		return
	}
	v.client = nil
	if err == nil {
		v.state = "disconnected"
		v.statusText = v.tr(nil, "已断开")
	} else {
		v.state = "failed"
		v.statusText = fmt.Sprintf(v.tr(nil, "连接已断开：%v"), err)
	}
	v.mu.Unlock()
	v.invalidate()
}

func (v *Viewer) currentClient() *rfb.Client {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.client
}

func (v *Viewer) ensureTiles(w, h int) {
	cols := (w + vncTileSize - 1) / vncTileSize
	rows := (h + vncTileSize - 1) / vncTileSize
	if v.fbW == w && v.fbH == h && len(v.tiles) == cols*rows && v.tileCols == cols && v.tileRows == rows {
		return
	}
	v.fbW, v.fbH = w, h
	v.tileCols, v.tileRows = cols, rows
	v.bitmap = nil
	v.tiles = make([]vncTile, 0, cols*rows)
	for ty := 0; ty < h; ty += vncTileSize {
		th := min(vncTileSize, h-ty)
		for tx := 0; tx < w; tx += vncTileSize {
			tw := min(vncTileSize, w-tx)
			tb := image.NewRGBA(image.Rect(0, 0, tw, th))
			v.tiles = append(v.tiles, vncTile{
				rect: image.Rect(tx, ty, tx+tw, ty+th),
				buf:  tb,
			})
		}
	}
}

func (v *Viewer) uploadDirtyTiles(frame *image.RGBA, dirty image.Rectangle) {
	if frame == nil || dirty.Empty() {
		return
	}
	b := frame.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return
	}
	v.ensureTiles(w, h)
	for i := range v.tiles {
		t := &v.tiles[i]
		inter := t.rect.Intersect(dirty)
		if inter.Empty() {
			continue
		}
		// Copy only the dirty sub-rows inside this tile (or whole tile on first init).
		copyRect := inter
		if t.bmp == nil {
			copyRect = t.rect
		}
		rowBytes := copyRect.Dx() * 4
		for y := copyRect.Min.Y; y < copyRect.Max.Y; y++ {
			srcOff := y*frame.Stride + copyRect.Min.X*4
			dstOff := (y-t.rect.Min.Y)*t.buf.Stride + (copyRect.Min.X-t.rect.Min.X)*4
			copy(t.buf.Pix[dstOff:dstOff+rowBytes], frame.Pix[srcOff:srcOff+rowBytes])
		}
		if t.bmp == nil {
			t.bmp = ui.NewBitmap(t.buf).Pixelated()
		} else {
			t.bmp.Update(t.buf)
		}
	}
}

func isFrameBlankBlack(frame *image.RGBA) bool {
	if frame == nil {
		return false
	}
	b := frame.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 {
		return false
	}
	stepX := max(1, w/32)
	stepY := max(1, h/24)
	for y := stepY / 2; y < h; y += stepY {
		row := y * frame.Stride
		for x := stepX / 2; x < w; x += stepX {
			off := row + x*4
			if frame.Pix[off] > 4 || frame.Pix[off+1] > 4 || frame.Pix[off+2] > 4 {
				return false
			}
		}
	}
	return true
}

func (v *Viewer) syncFramebuffer() {
	client := v.currentClient()
	if client == nil {
		return
	}
	ver := client.FrameVersion()
	newFrame := false
	if ver != v.renderedVer || (len(v.tiles) == 0 && v.bitmap == nil) {
		buf, dirty, latestVer := client.CopyDirtyFramebuffer(v.frameBuf, v.renderedVer)
		if buf != nil && !dirty.Empty() {
			v.frameBuf = buf
			v.uploadDirtyTiles(buf, dirty)
			v.renderedVer = latestVer
			newFrame = true
		}
	}
	// Only inspect blank-screen status when a new frame actually arrived,
	// directly on UI-owned v.frameBuf with zero RFB client lock contention.
	blankNow := false
	if newFrame && v.opts.EnableAssist {
		blankNow = isFrameBlankBlack(v.frameBuf)
	}
	v.mu.Lock()
	if v.cursorDirty {
		if v.cursorShape.Image != nil {
			v.cursorBitmap = ui.NewBitmap(v.cursorShape.Image)
		} else {
			v.cursorBitmap = nil
		}
		v.cursorDirty = false
	}
	if newFrame && v.state == "connected" && v.opts.EnableAssist && !v.blankDismissed {
		if blankNow {
			if v.blankSince.IsZero() {
				v.blankSince = time.Now()
			}
		} else {
			v.blankSince = time.Time{}
		}
	}
	v.mu.Unlock()
}

func (v *Viewer) scheduleDynamicResize(canvasW, canvasH int) {
	if canvasW < 320 || canvasH < 200 {
		return
	}
	if canvasW == v.lastScheduledW && canvasH == v.lastScheduledH && absInt(canvasW-v.fbW) <= 2 && absInt(canvasH-v.fbH) <= 2 {
		return
	}
	v.lastScheduledW, v.lastScheduledH = canvasW, canvasH
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.autoResize || !v.canResize || v.state != "connected" || v.client == nil {
		return
	}
	if absInt(canvasW-v.fbW) <= 2 && absInt(canvasH-v.fbH) <= 2 {
		return
	}
	if canvasW == v.lastCanvasW && canvasH == v.lastCanvasH {
		return
	}
	v.lastCanvasW, v.lastCanvasH = canvasW, canvasH
	if v.resizeTimer != nil {
		v.resizeTimer.Stop()
	}
	client := v.client
	v.resizeTimer = time.AfterFunc(220*time.Millisecond, func() {
		_ = client.RequestDesktopSize(uint16(canvasW), uint16(canvasH))
	})
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func (v *Viewer) releaseAllHeldKeys() {
	client := v.currentClient()
	if client == nil {
		clear(v.heldKeys)
		v.holdCtrl, v.holdAlt, v.holdShift, v.holdSuper = false, false, false, false
		return
	}
	for ks, xt := range v.heldKeys {
		_ = client.SendExtendedKey(ks, xt, false)
	}
	clear(v.heldKeys)
	if v.holdCtrl {
		_ = client.SendExtendedKey(rfb.XKControlL, 0x1d, false)
		v.holdCtrl = false
	}
	if v.holdAlt {
		_ = client.SendExtendedKey(rfb.XKAltL, 0x38, false)
		v.holdAlt = false
	}
	if v.holdShift {
		_ = client.SendExtendedKey(rfb.XKShiftL, 0x2a, false)
		v.holdShift = false
	}
	if v.holdSuper {
		_ = client.SendExtendedKey(rfb.XKSuperL, 0x15b, false)
		v.holdSuper = false
	}
}

func (v *Viewer) sendKeyTap(ks, xt uint32) {
	if v.viewOnly {
		return
	}
	client := v.currentClient()
	if client == nil {
		return
	}
	_ = client.SendExtendedKey(ks, xt, true)
	_ = client.SendExtendedKey(ks, xt, false)
}

func (v *Viewer) sendCtrlAltDel() {
	if v.viewOnly {
		return
	}
	client := v.currentClient()
	if client == nil {
		return
	}
	v.releaseAllHeldKeys()
	_ = client.SendExtendedKey(rfb.XKControlL, 0x1d, true)
	_ = client.SendExtendedKey(rfb.XKAltL, 0x38, true)
	_ = client.SendExtendedKey(rfb.XKDelete, 0x153, true)
	_ = client.SendExtendedKey(rfb.XKDelete, 0x153, false)
	_ = client.SendExtendedKey(rfb.XKAltL, 0x38, false)
	_ = client.SendExtendedKey(rfb.XKControlL, 0x1d, false)
}

func (v *Viewer) pushLocalClipboard(c *ui.Context, silent bool) {
	if v.viewOnly {
		return
	}
	client := v.currentClient()
	if client == nil {
		return
	}
	text := c.ReadClipboard()
	if text == "" {
		if !silent {
			v.Notify(v.tr(c, "本机剪贴板为空"))
		}
		return
	}
	v.mu.Lock()
	same := text == v.lastSyncedClip
	v.lastSyncedClip = text
	v.mu.Unlock()
	if silent && same {
		return
	}
	go func() {
		if err := client.SendClipboard(text); err == nil && !silent {
			v.Notify(v.tr(nil, "已发送剪贴板到远端"))
		}
	}()
}

func (v *Viewer) mapPointer(localX, localY float32) (uint16, uint16, bool) {
	if v.fbW <= 0 || v.fbH <= 0 || v.lastImageRect.W <= 0 || v.lastImageRect.H <= 0 {
		return 0, 0, false
	}
	rx := (localX - v.lastImageRect.X) * float32(v.fbW) / v.lastImageRect.W
	ry := (localY - v.lastImageRect.Y) * float32(v.fbH) / v.lastImageRect.H
	if rx < 0 {
		rx = 0
	} else if rx >= float32(v.fbW) {
		rx = float32(v.fbW - 1)
	}
	if ry < 0 {
		ry = 0
	} else if ry >= float32(v.fbH) {
		ry = float32(v.fbH - 1)
	}
	return uint16(math.Round(float64(rx))), uint16(math.Round(float64(ry))), true
}

func (v *Viewer) handleCanvasInput(c *ui.Context, ev ui.InputEvent) bool {
	client := v.currentClient()
	if client == nil || v.authOrVerifyOpen.Load() {
		return false
	}
	switch ev.Kind {
	case ui.InputPointerMove:
		v.pointerInside = true
		v.pointerX, v.pointerY = ev.X, ev.Y
		if v.viewOnly {
			return false
		}
		if rx, ry, ok := v.mapPointer(ev.X, ev.Y); ok {
			_ = client.SendPointer(v.buttonMask, rx, ry)
		}
		return true

	case ui.InputPointerDown:
		v.pointerInside = true
		v.pointerX, v.pointerY = ev.X, ev.Y
		v.caretX, v.caretY = ev.X, ev.Y
		v.wantFocus = true
		if v.viewOnly {
			return true
		}
		switch ev.Button {
		case 0:
			v.buttonMask |= rfb.ButtonLeft
		case 1:
			v.buttonMask |= rfb.ButtonRight
		case 2:
			v.buttonMask |= rfb.ButtonMiddle
		}
		if rx, ry, ok := v.mapPointer(ev.X, ev.Y); ok {
			_ = client.SendPointer(v.buttonMask, rx, ry)
		}
		return true

	case ui.InputPointerUp:
		if v.viewOnly {
			return true
		}
		if ev.Canceled {
			v.buttonMask = 0
		} else {
			switch ev.Button {
			case 0:
				v.buttonMask &^= rfb.ButtonLeft
			case 1:
				v.buttonMask &^= rfb.ButtonRight
			case 2:
				v.buttonMask &^= rfb.ButtonMiddle
			}
		}
		if rx, ry, ok := v.mapPointer(ev.X, ev.Y); ok {
			_ = client.SendPointer(v.buttonMask, rx, ry)
		}
		return true

	case ui.InputScroll:
		if v.viewOnly {
			return false
		}
		rx, ry, ok := v.mapPointer(ev.X, ev.Y)
		if !ok {
			return false
		}
		sx, sy := v.scrollAcc.Push(ev.DX, ev.DY, ev.Precise, ev.Momentum)
		sendWheel := func(bit uint8, count int) {
			for i := 0; i < count; i++ {
				_ = client.SendPointer(v.buttonMask|bit, rx, ry)
				_ = client.SendPointer(v.buttonMask, rx, ry)
			}
		}
		if sy < 0 {
			sendWheel(rfb.ButtonWheelUp, -sy)
		} else if sy > 0 {
			sendWheel(rfb.ButtonWheelDown, sy)
		}
		if sx < 0 {
			sendWheel(rfb.ButtonWheelLeft, -sx)
		} else if sx > 0 {
			sendWheel(rfb.ButtonWheelRight, sx)
		}
		return true

	case ui.InputCommand:
		if v.viewOnly {
			return false
		}
		v.mu.Lock()
		mode := v.keymapMode
		remoteOS := v.remoteOS
		localOS := v.localOS
		v.mu.Unlock()
		useSuper := mode == KeymapCtrlToCmd || (mode == KeymapNative && localOS == "darwin")
		switch ev.Text {
		case "paste", "pasteAndMatchStyle":
			if v.autoClipboard {
				v.pushLocalClipboard(c, true)
			}
			v.sendModCombo(useSuper, false, 'v', 0x2f)
			return true
		case "copy":
			v.sendModCombo(useSuper, false, 'c', 0x2e)
			return true
		case "cut":
			v.sendModCombo(useSuper, false, 'x', 0x2d)
			return true
		case "selectAll":
			v.sendModCombo(useSuper, false, 'a', 0x1e)
			return true
		case "undo":
			v.sendModCombo(useSuper, false, 'z', 0x2c)
			return true
		case "redo":
			if !useSuper && remoteOS == rfb.RemoteOSWindows {
				v.sendModCombo(false, false, 'y', 0x15)
			} else {
				v.sendModCombo(useSuper, true, 'z', 0x2c)
			}
			return true
		}
		return false

	case ui.InputKeyDown:
		if v.viewOnly {
			return false
		}
		v.mu.Lock()
		mode := v.keymapMode
		localOS := v.localOS
		v.mu.Unlock()
		if v.autoClipboard && ev.Key == ui.KeyV {
			if (localOS == "darwin" && ev.Mods&ui.Super != 0) || (localOS != "darwin" && ev.Mods&ui.Ctrl != 0) {
				v.pushLocalClipboard(c, true)
			}
		}
		ks, xt := MapKeyEventMode(ev, mode)
		if ks == 0 && xt == 0 {
			return false
		}
		v.heldKeys[ks] = xt
		_ = client.SendExtendedKey(ks, xt, true)
		return true

	case ui.InputKeyUp:
		if v.viewOnly {
			return false
		}
		v.mu.Lock()
		mode := v.keymapMode
		v.mu.Unlock()
		ks, xt := MapKeyEventMode(ev, mode)
		if ks == 0 && xt == 0 {
			return false
		}
		delete(v.heldKeys, ks)
		_ = client.SendExtendedKey(ks, xt, false)
		return true

	case ui.InputText:
		if v.viewOnly || ev.Text == "" {
			return false
		}
		hasNonASCII := false
		for _, r := range ev.Text {
			if r > 0x7e {
				hasNonASCII = true
				break
			}
		}
		if !hasNonASCII {
			return true
		}
		for _, r := range ev.Text {
			if ks := rfb.UnicodeKeysym(r); ks != 0 {
				_ = client.SendKey(ks, true)
				_ = client.SendKey(ks, false)
			}
		}
		return true
	}
	return false
}

func (v *Viewer) sendModCombo(useSuper, withShift bool, ch, xt uint32) {
	client := v.currentClient()
	if client == nil {
		return
	}
	var modKS, modXT uint32
	var modHeld bool
	if useSuper {
		modKS, modXT = rfb.XKSuperL, 0x15b
		_, lHeld := v.heldKeys[rfb.XKSuperL]
		_, rHeld := v.heldKeys[rfb.XKSuperR]
		modHeld = lHeld || rHeld || v.holdSuper
	} else {
		modKS, modXT = rfb.XKControlL, 0x1d
		_, lHeld := v.heldKeys[rfb.XKControlL]
		_, rHeld := v.heldKeys[rfb.XKControlR]
		modHeld = lHeld || rHeld || v.holdCtrl
	}
	_, shiftL := v.heldKeys[rfb.XKShiftL]
	_, shiftR := v.heldKeys[rfb.XKShiftR]
	shiftHeld := shiftL || shiftR || v.holdShift

	if !modHeld {
		_ = client.SendExtendedKey(modKS, modXT, true)
	}
	if withShift && !shiftHeld {
		_ = client.SendExtendedKey(rfb.XKShiftL, 0x2a, true)
	}
	_ = client.SendExtendedKey(ch, xt, true)
	_ = client.SendExtendedKey(ch, xt, false)
	if withShift && !shiftHeld {
		_ = client.SendExtendedKey(rfb.XKShiftL, 0x2a, false)
	}
	if !modHeld {
		_ = client.SendExtendedKey(modKS, modXT, false)
	}
}

func localOSLabel(goos string) string {
	switch goos {
	case "darwin":
		return "Mac"
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	default:
		return goos
	}
}

func (v *Viewer) keymapPairSummary(c *ui.Context) string {
	v.mu.Lock()
	localOS := v.localOS
	remoteOS := v.remoteOS
	mode := v.keymapMode
	manual := v.keymapManual
	v.mu.Unlock()

	remoteName := remoteOS.String()
	if remoteOS == rfb.RemoteOSUnknown {
		remoteName = v.tr(c, "远端")
	} else if remoteOS == rfb.RemoteOSMacOS {
		remoteName = "Mac"
	}
	pair := localOSLabel(localOS) + " → " + remoteName
	switch mode {
	case KeymapCmdToCtrl:
		if manual {
			return fmt.Sprintf(v.tr(c, "%s · 手动开启 ⌘ → Ctrl"), pair)
		}
		return fmt.Sprintf(v.tr(c, "%s · 自动映射 ⌘ → Ctrl"), pair)
	case KeymapCtrlToCmd:
		if manual {
			return fmt.Sprintf(v.tr(c, "%s · 手动开启 Ctrl → ⌘"), pair)
		}
		return fmt.Sprintf(v.tr(c, "%s · 自动映射 Ctrl → ⌘"), pair)
	default:
		if manual {
			return fmt.Sprintf(v.tr(c, "%s · 手动关闭映射"), pair)
		}
		return fmt.Sprintf(v.tr(c, "%s · 无需转换"), pair)
	}
}

func (v *Viewer) toggleKeymap(c *ui.Context) {
	v.mu.Lock()
	localOS := v.localOS
	if v.keymapMode == KeymapNative {
		v.keymapMode = PreferredTranslateMode(localOS)
	} else {
		v.keymapMode = KeymapNative
	}
	v.keymapManual = true
	mode := v.keymapMode
	v.mu.Unlock()
	switch mode {
	case KeymapCmdToCtrl:
		v.Notify(v.tr(c, "已开启 ⌘ → Ctrl 快捷键映射"))
	case KeymapCtrlToCmd:
		v.Notify(v.tr(c, "已开启 Ctrl → ⌘ 快捷键映射"))
	default:
		v.Notify(v.tr(c, "已关闭快捷键映射（原生透传）"))
	}
}

// View renders the native GPU VNC canvas and seamless 40px right control rail.
func (v *Viewer) View(c *ui.Context) {
	v.syncFramebuffer()

	v.mu.Lock()
	state := v.state
	statusText := v.statusText
	canResize := v.canResize
	authOpen := v.authOpen
	verifyOpen := v.verifyOpen
	showBlankBanner := state == "connected" && v.opts.EnableAssist && !v.blankDismissed && !v.blankSince.IsZero() && time.Since(v.blankSince) >= 3*time.Second
	notice := ""
	if v.noticeText != "" && time.Now().Before(v.noticeUntil) {
		notice = v.noticeText
		c.After(time.Until(v.noticeUntil) + 20*time.Millisecond)
	}
	if state == "connected" && v.opts.EnableAssist && !v.blankDismissed && !v.blankSince.IsZero() && time.Since(v.blankSince) < 3*time.Second {
		c.After(3*time.Second - time.Since(v.blankSince) + 50*time.Millisecond)
	}
	v.mu.Unlock()

	t := c.Theme()
	screenBg := ui.Hex("#20232a")
	if t.Dark {
		screenBg = ui.Hex("#14161b")
	}

	ui.Row(c).Fill().Gap(0).MinWidth(0).MinHeight(0).Label(v.tr(c, "VNC 远程桌面内容")).Children(func() {
		ui.Box(c).Grow(1).FillHeight().MinWidth(0).MinHeight(0).Background(screenBg).Clip().Children(func() {
			canvas := ui.Box(c).Fill().Focusable().Label(v.tr(c, "远程桌面"))
			if !v.viewOnly && state == "connected" && !authOpen && !verifyOpen {
				canvas.TextCaret(ui.Rect{X: v.caretX, Y: v.caretY, W: 1, H: 18})
			}
			if v.wantFocus && state == "connected" && !authOpen && !verifyOpen {
				canvas.Focus()
				v.wantFocus = false
			}
			focused := canvas.Focused()
			hovered := canvas.Hovered()
			if !hovered {
				v.pointerInside = false
			}
			// Hide the host OS cursor while hovering the interactive VNC canvas
			// and rendering a server-supplied cursor sprite, preventing double cursors.
			wantHideCursor := hovered && v.pointerInside && v.cursorBitmap != nil && !v.viewOnly && state == "connected" &&
				!authOpen && !verifyOpen && !v.keyboardOpen && !v.moreOpen
			v.setNativeCursorHidden(wantHideCursor)
			if v.wasFocused && !focused {
				v.releaseAllHeldKeys()
				v.scrollAcc.Reset()
			}
			if !v.wasFocused && focused && v.autoClipboard && !v.viewOnly {
				v.pushLocalClipboard(c, true)
			}
			v.wasFocused = focused

			bounds := canvas.Bounds()
			v.lastCanvasBounds = bounds
			if bounds.W >= 320 && bounds.H >= 200 {
				v.scheduleDynamicResize(int(math.Round(float64(bounds.W))), int(math.Round(float64(bounds.H))))
			}

			canvas.HandleInput(func(ev ui.InputEvent) bool {
				return v.handleCanvasInput(c, ev)
			})

			canvas.Draw(func(p *ui.Painter, r ui.Rect) {
				if (len(v.tiles) == 0 && v.bitmap == nil) || v.fbW <= 0 || v.fbH <= 0 {
					v.lastImageRect = ui.Rect{}
					return
				}
				dst := v.computeImageRect(r.W, r.H)
				v.lastImageRect = dst
				if len(v.tiles) > 0 {
					scaleX := dst.W / float32(v.fbW)
					scaleY := dst.H / float32(v.fbH)
					for i := range v.tiles {
						t := &v.tiles[i]
						if t.bmp == nil {
							continue
						}
						x0 := float32(math.Round(float64(r.X + dst.X + float32(t.rect.Min.X)*scaleX)))
						y0 := float32(math.Round(float64(r.Y + dst.Y + float32(t.rect.Min.Y)*scaleY)))
						x1 := float32(math.Round(float64(r.X + dst.X + float32(t.rect.Max.X)*scaleX)))
						y1 := float32(math.Round(float64(r.Y + dst.Y + float32(t.rect.Max.Y)*scaleY)))
						p.Image(t.bmp, ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, ui.FillBox)
					}
				} else {
					absDst := ui.Rect{X: r.X + dst.X, Y: r.Y + dst.Y, W: dst.W, H: dst.H}
					p.Image(v.bitmap, absDst, ui.FillBox)
				}
				if v.pointerInside && v.cursorBitmap != nil {
					cw, ch := v.cursorBitmap.Size()
					scaleX := dst.W / float32(v.fbW)
					scaleY := dst.H / float32(v.fbH)
					cx := r.X + v.pointerX - float32(v.cursorShape.HotX)*scaleX
					cy := r.Y + v.pointerY - float32(v.cursorShape.HotY)*scaleY
					p.Image(v.cursorBitmap, ui.Rect{X: cx, Y: cy, W: float32(cw) * scaleX, H: float32(ch) * scaleY}, ui.FillBox)
				}
			})

			// Overlays are siblings of canvas (not children) so canvas.HandleInput
			// never intercepts pointer clicks or focus on popovers, banners, or prompts.
			if len(v.tiles) == 0 && v.bitmap == nil && !authOpen && !verifyOpen {
				ui.Column(c).Absolute().Top(0).Bottom(0).Start(0).End(0).Center().Gap(8).Children(func() {
					if state == "connecting" || state == "authenticating" {
						ui.Spinner(c).Size(18, 18)
					}
					ui.Text(c, statusText).FontSize(13).TextColor(ui.Hex("#d8dde6"))
					if state == "failed" || state == "disconnected" {
						ui.Row(c).Gap(8).Children(func() {
							if v.button(c, v.tr(c, "重新连接"), ButtonPrimary).Clicked() {
								v.Start()
							}
						})
					}
				})
			}

			if v.keyboardOpen {
				v.keyboardPopoverView(c)
			}
			if v.moreOpen {
				v.morePopoverView(c, statusText, canResize)
			}
			if showBlankBanner {
				v.blankScreenBanner(c)
			}
			if notice != "" {
				ui.Box(c).Absolute().Bottom(14).Start(16).End(16).Center().PassThrough().Children(func() {
					ui.Box(c).Padding(8, 14).Radius(8).Background(t.Surface).Border(1, t.Border).
						Shadow(0, 4, 18, 0, ui.RGBA(0, 0, 0, .18)).Children(func() {
						ui.Text(c, notice).FontSize(12).TextColor(t.Text)
					})
				})
			}
			if authOpen {
				v.authOverlayView(c)
			} else if verifyOpen {
				v.verifyOverlayView(c)
			}
		})

		v.controlRailView(c, state, statusText, canResize)
	})
}

func (v *Viewer) computeImageRect(availW, availH float32) ui.Rect {
	if availW <= 0 || availH <= 0 || v.fbW <= 0 || v.fbH <= 0 {
		return ui.Rect{}
	}
	fw, fh := float32(v.fbW), float32(v.fbH)
	if !v.scaleFit && !v.autoResize {
		x := float32(math.Round(float64((availW - fw) / 2)))
		y := float32(math.Round(float64((availH - fh) / 2)))
		return ui.Rect{X: x, Y: y, W: fw, H: fh}
	}
	scale := min(availW/fw, availH/fh)
	w := float32(math.Round(float64(fw * scale)))
	h := float32(math.Round(float64(fh * scale)))
	x := float32(math.Round(float64((availW - w) / 2)))
	y := float32(math.Round(float64((availH - h) / 2)))
	return ui.Rect{X: x, Y: y, W: w, H: h}
}

func (v *Viewer) controlRailView(c *ui.Context, state, statusText string, canResize bool) {
	t := c.Theme()
	icons := v.opts.Icons
	rail := ui.Column(c).Width(40).FillHeight().Shrink(0).Padding(4).Gap(4).
		AlignItems(ui.Center).Background(t.Surface).Label(v.tr(c, "VNC 工具栏"))
	if t.Dark {
		rail.DrawOver(func(p *ui.Painter, r ui.Rect) {
			p.Line(r.X, r.Y, r.X, r.Y+r.H, 1, t.Border)
		})
	}
	rail.Children(func() {
		dotColor := t.TextMuted
		switch state {
		case "connected":
			dotColor = t.Success
		case "failed":
			dotColor = t.Danger
		}
		ui.Box(c).Size(6, 6).Radius(3).Margin(9, 0).Background(dotColor).Tooltip(statusText).Label(statusText)

		connected := state == "connected"
		interactive := connected && !v.viewOnly

		toolBtn := func(icon *ui.SVG, label, tip string, active, disabled bool) bool {
			btn := v.iconButton(c, icon, label, tip).Disabled(disabled)
			if active {
				btn.Background(t.Accent.Alpha(.14)).TextColor(t.Accent)
			}
			return btn.Clicked()
		}

		heldAny := v.holdCtrl || v.holdAlt || v.holdShift || v.holdSuper
		if toolBtn(icons.Keyboard, v.tr(c, "远程按键"), v.tr(c, "远程按键与组合键"), v.keyboardOpen || heldAny, !interactive) {
			v.keyboardOpen = !v.keyboardOpen
			v.moreOpen = false
		}

		clipTip := v.tr(c, "点击粘贴本机剪贴板（自动同步已开启）")
		if !v.autoClipboard {
			clipTip = v.tr(c, "点击粘贴本机剪贴板（自动同步已关闭）")
		}
		if toolBtn(icons.ClipboardPaste, v.tr(c, "粘贴到远端"), clipTip, v.autoClipboard && interactive, !interactive) {
			v.pushLocalClipboard(c, false)
		}

		resizeLabel := v.tr(c, "适应窗口")
		resizeTip := v.tr(c, "等比缩放适应窗口（服务端不支持动态分辨率）")
		resizeActive := v.scaleFit
		if canResize {
			resizeLabel = v.tr(c, "自适应分辨率")
			resizeTip = v.tr(c, "跟随窗口动态调整远端桌面分辨率")
			resizeActive = v.autoResize
		}
		if toolBtn(icons.FitScreen, resizeLabel, resizeTip, resizeActive, false) {
			if canResize {
				v.autoResize = !v.autoResize
				v.lastCanvasW, v.lastCanvasH = 0, 0
				if v.autoResize {
					v.scaleFit = true
					v.Notify(v.tr(c, "已开启自适应远端分辨率"))
				} else {
					v.Notify(v.tr(c, "已关闭自适应分辨率"))
				}
			} else {
				v.scaleFit = !v.scaleFit
			}
		}

		v.mu.Lock()
		mapped := v.keymapMode != KeymapNative
		v.mu.Unlock()
		cmdTip := v.tr(c, "快捷键映射") + "：" + v.keymapPairSummary(c)
		if toolBtn(icons.CommandMap, v.tr(c, "快捷键映射"), cmdTip, mapped, !interactive) {
			v.toggleKeymap(c)
		}

		if v.opts.OnToggleFullscreen != nil {
			isFS := v.opts.IsFullscreen != nil && v.opts.IsFullscreen()
			fsLabel := v.tr(c, "切换全屏")
			if isFS {
				fsLabel = v.tr(c, "退出全屏")
			}
			if toolBtn(icons.Fullscreen, fsLabel, fsLabel, isFS, false) {
				v.opts.OnToggleFullscreen()
			}
		}

		if toolBtn(icons.ViewOnly, v.tr(c, "只读查看"), v.tr(c, "只读查看（禁止键鼠输入）"), v.viewOnly, false) {
			v.viewOnly = !v.viewOnly
			if v.viewOnly {
				v.releaseAllHeldKeys()
				v.autoClipboard = false
			}
		}

		if v.opts.EnableAssist && v.opts.OnDiagnoseWake != nil {
			if toolBtn(icons.WakeScreen, v.tr(c, "唤醒与诊断"), v.tr(c, "黑屏诊断、一键唤醒桌面或配置 TigerVNC"), false, false) {
				v.opts.OnDiagnoseWake(v)
			}
		}

		if toolBtn(icons.Refresh, v.tr(c, "重新连接"), v.tr(c, "重新连接 VNC"), false, state == "connecting" || state == "authenticating") {
			v.Start()
		}

		if v.opts.OnClose != nil {
			if toolBtn(icons.Close, v.tr(c, "断开连接"), v.tr(c, "断开并关闭 VNC"), false, false) {
				v.opts.OnClose()
			}
		}

		ui.Spacer(c).Grow(1)
		if toolBtn(icons.More, v.tr(c, "更多操作"), v.tr(c, "更多 VNC 选项"), v.moreOpen, false) {
			v.moreOpen = !v.moreOpen
			v.keyboardOpen = false
		}
	})
}

func (v *Viewer) blankScreenBanner(c *ui.Context) {
	t := c.Theme()
	icons := v.opts.Icons
	ui.Box(c).Absolute().Bottom(14).Start(16).End(16).Center().Children(func() {
		ui.Row(c).Padding(8, 12).Gap(10).AlignItems(ui.Center).Radius(10).
			Background(t.Surface).Border(1, t.Border).Shadow(0, 6, 24, 0, ui.RGBA(0, 0, 0, .25)).Children(func() {
			if icons.WakeScreen != nil {
				ui.Icon(c, icons.WakeScreen).Size(15, 15).TextColor(t.Warning)
			}
			ui.Text(c, v.tr(c, "检测到远端画面全黑，可能已熄屏或切换至锁屏终端")).FontSize(12).TextColor(t.Text)
			if v.opts.OnDiagnoseWake != nil {
				if v.button(c, v.tr(c, "诊断与唤醒"), ButtonPrimary).Height(28).Clicked() {
					v.opts.OnDiagnoseWake(v)
				}
			}
			if v.iconButton(c, icons.Close, v.tr(c, "忽略提示"), "").Size(24, 24).Clicked() {
				v.mu.Lock()
				v.blankDismissed = true
				v.mu.Unlock()
			}
		})
	})
}

func (v *Viewer) keyboardPopoverView(c *ui.Context) {
	t := c.Theme()
	ui.Box(c).Absolute().Top(8).End(8).Width(272).Padding(12).Radius(12).
		Background(t.Surface).Border(1, t.Border).Shadow(0, 8, 32, 0, ui.RGBA(0, 0, 0, .22)).Children(func() {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, v.tr(c, "发送远程按键")).Bold().FontSize(13).Grow(1)
				if v.iconButton(c, v.opts.Icons.Close, v.tr(c, "收起按键面板"), "").Size(24, 24).Clicked() {
					v.keyboardOpen = false
				}
			})
			ui.Row(c).FillWidth().Gap(6).Children(func() {
				toggleMod := func(label string, held *bool, ks, xt uint32) {
					style := ButtonSecondary
					if *held {
						style = ButtonPrimary
					}
					if v.button(c, label, style).Grow(1).Height(28).Clicked() {
						*held = !*held
						if client := v.currentClient(); client != nil {
							_ = client.SendExtendedKey(ks, xt, *held)
						}
					}
				}
				toggleMod("Ctrl", &v.holdCtrl, rfb.XKControlL, 0x1d)
				toggleMod("Alt", &v.holdAlt, rfb.XKAltL, 0x38)
				toggleMod("Shift", &v.holdShift, rfb.XKShiftL, 0x2a)
				toggleMod("Win", &v.holdSuper, rfb.XKSuperL, 0x15b)
			})
			ui.Row(c).FillWidth().Gap(6).Children(func() {
				if v.button(c, "Esc", ButtonSecondary).Height(28).Grow(1).Clicked() {
					v.sendKeyTap(rfb.XKEscape, 0x01)
				}
				if v.button(c, "Tab", ButtonSecondary).Height(28).Grow(1).Clicked() {
					v.sendKeyTap(rfb.XKTab, 0x0f)
				}
				if v.button(c, "Ctrl+Alt+Del", ButtonSecondary).Height(28).Grow(2).Clicked() {
					v.sendCtrlAltDel()
				}
			})
			ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
				for _, fn := range []struct {
					label string
					ks    uint32
					xt    uint32
				}{
					{"F1", rfb.XKF1, 0x3b}, {"F2", rfb.XKF2, 0x3c}, {"F3", rfb.XKF3, 0x3d}, {"F4", rfb.XKF4, 0x3e},
					{"F5", rfb.XKF5, 0x3f}, {"F11", rfb.XKF11, 0x57}, {"F12", rfb.XKF12, 0x58}, {"Del", rfb.XKDelete, 0x153},
				} {
					if v.button(c, fn.label, ButtonSecondary).Height(26).Clicked() {
						v.sendKeyTap(fn.ks, fn.xt)
					}
				}
			})
		})
	})
}

func (v *Viewer) morePopoverView(c *ui.Context, statusText string, canResize bool) {
	t := c.Theme()
	ui.Box(c).Absolute().Bottom(8).End(8).Width(240).Padding(12).Radius(12).
		Background(t.Surface).Border(1, t.Border).Shadow(0, 8, 32, 0, ui.RGBA(0, 0, 0, .22)).Children(func() {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			ui.Text(c, statusText).FontSize(12).TextColor(t.TextMuted).Wrap()
			if v.fbW > 0 && v.fbH > 0 {
				modeNote := fmt.Sprintf("%dx%d", v.fbW, v.fbH)
				if canResize {
					modeNote += " · " + v.tr(c, "支持动态分辨率")
				}
				ui.Text(c, modeNote).FontSize(11).TextColor(t.TextMuted)
			}
			ui.Box(c).FillWidth().Height(1).Background(t.Border)
			v.mu.Lock()
			keymapOn := v.keymapMode != KeymapNative
			localOS := v.localOS
			v.mu.Unlock()
			keymapLabel := v.tr(c, "⌘ 键映射为 Ctrl")
			if localOS != "darwin" {
				keymapLabel = v.tr(c, "Ctrl 键映射为 ⌘")
			}
			if ui.Checkbox(c, &keymapOn, keymapLabel).Disabled(v.viewOnly).Changed() {
				v.mu.Lock()
				if keymapOn {
					v.keymapMode = PreferredTranslateMode(v.localOS)
				} else {
					v.keymapMode = KeymapNative
				}
				v.keymapManual = true
				v.mu.Unlock()
			}
			ui.Text(c, v.keymapPairSummary(c)).FontSize(11).TextColor(t.TextMuted).Wrap()
			if ui.Checkbox(c, &v.autoClipboard, v.tr(c, "剪贴板自动双向同步")).Disabled(v.viewOnly).Changed() && v.autoClipboard {
				v.pushLocalClipboard(c, true)
			}
			if ui.Checkbox(c, &v.scaleFit, v.tr(c, "适应窗口缩放")).Changed() {
				if !v.scaleFit {
					v.autoResize = false
				}
			}
			ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, v.tr(c, "画质")).FontSize(12).TextColor(t.TextMuted).Shrink(0)
				for _, q := range []struct {
					label string
					level int
				}{
					{v.tr(c, "流畅"), 4},
					{v.tr(c, "均衡"), 7},
					{v.tr(c, "高清"), 9},
				} {
					style := ButtonSecondary
					if v.qualityLevel == q.level {
						style = ButtonPrimary
					}
					if v.button(c, q.label, style).Height(24).Grow(1).Clicked() {
						v.qualityLevel = q.level
						if client := v.currentClient(); client != nil {
							_ = client.SetQuality(q.level)
						}
					}
				}
			})
			if v.opts.EnableAssist && v.opts.OnSetupRemote != nil {
				ui.Row(c).FillWidth().Children(func() {
					if v.button(c, v.tr(c, "配置远端 TigerVNC…"), ButtonQuiet).Clicked() {
						v.moreOpen = false
						v.opts.OnSetupRemote(v)
					}
				})
			}
		})
	})
}

func (v *Viewer) authOverlayView(c *ui.Context) {
	t := c.Theme()
	ui.Box(c).Absolute().Top(0).Bottom(0).Start(0).End(0).Background(ui.RGBA(0, 0, 0, .45)).Center().Padding(16).Children(func() {
		ui.Column(c).Width(380).MaxWidthPercent(100).Padding(20).Gap(12).Radius(12).
			Background(t.Surface).Border(1, t.Border).Shadow(0, 10, 36, 0, ui.RGBA(0, 0, 0, .28)).Children(func() {
			ui.Text(c, v.tr(c, "VNC 登录")).FontSize(16).Bold()
			submit := false
			if v.authNeedUser {
				ui.Field(c, v.tr(c, "VNC 用户名"), func() {
					in := ui.TextInput(c, &v.authUser).FillWidth().Height(v.opts.FormHeight).Label(v.tr(c, "VNC 用户名")).AutoFocus()
					submit = submit || in.Submitted()
				})
			}
			if v.authNeedPass {
				ui.Field(c, v.tr(c, "VNC 密码"), func() {
					in := ui.TextInput(c, &v.authPass).FillWidth().Height(v.opts.FormHeight).Password().Label(v.tr(c, "VNC 密码"))
					if !v.authNeedUser {
						in.AutoFocus()
					}
					submit = submit || in.Submitted()
				})
			}
			if v.opts.OnSaveCredentials != nil {
				ui.Checkbox(c, &v.authRemember, v.tr(c, "保存 VNC 密码"))
			}
			ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
				if v.button(c, v.tr(c, "取消"), ButtonSecondary).Clicked() {
					v.cancelAuth()
				}
				if v.button(c, v.tr(c, "登录"), ButtonPrimary).Clicked() || submit {
					v.submitAuth()
				}
			})
		})
	})
}

func (v *Viewer) verifyOverlayView(c *ui.Context) {
	t := c.Theme()
	ui.Box(c).Absolute().Top(0).Bottom(0).Start(0).End(0).Background(ui.RGBA(0, 0, 0, .45)).Center().Padding(16).Children(func() {
		ui.Column(c).Width(420).MaxWidthPercent(100).Padding(20).Gap(12).Radius(12).
			Background(t.Surface).Border(1, t.Border).Shadow(0, 10, 36, 0, ui.RGBA(0, 0, 0, .28)).Children(func() {
			ui.Text(c, v.tr(c, "核对 VNC 服务器身份")).FontSize(16).Bold()
			ui.Text(c, v.tr(c, "请与服务器管理员核对以下 VNC TLS 证书指纹。")).FontSize(12).TextColor(t.TextMuted).Wrap()
			v.literal(c, strings.TrimSpace(v.verifyFingerprint)).FillWidth().FontSize(11).Selectable()
			ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
				if v.button(c, v.tr(c, "取消"), ButtonSecondary).Clicked() {
					v.respondVerify(false)
				}
				if v.button(c, v.tr(c, "信任本次连接"), ButtonPrimary).Clicked() {
					v.respondVerify(true)
				}
			})
		})
	})
}
