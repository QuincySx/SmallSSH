// Package rdpui provides a reusable, zero-internal-dependency MyGo UI viewer
// widget for pkg/rdp sessions with 512x512 tiled GPU dirty-rect rendering.
package rdpui

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"image"
	"net"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"
	"sshclient/pkg/rdp"
)

const rdpTileSize = 512

type rdpTile struct {
	rect image.Rectangle
	rgba *image.RGBA
	bmp  *ui.Bitmap
}

// Config configures a standalone RDP viewer widget.
type Config struct {
	Title        string
	Host         string
	Domain       string
	Username     string
	Password     string
	Width        int
	Height       int
	PinnedCert   string
	DialConn     func(ctx context.Context) (net.Conn, error)
	OnCertPinned func(fp string)
	OnInvalidate func()
	OnDisconnect func()
	OnClose      func()
	Translate    func(string) string
}

// Viewer owns one live RDP client and its tiled GPU framebuffer.
type Viewer struct {
	cfg       Config
	mu        sync.Mutex
	gen       uint64
	client    *rdp.Client
	ctx       context.Context
	cancel    context.CancelFunc
	status    string
	errMsg    string
	connected bool
	closed    atomic.Bool

	// Tiled GPU framebuffer (UI thread only)
	frameBuf      *image.RGBA
	frameVer      uint64
	tiles         []rdpTile
	tileGridW     int
	tileGridH     int
	canvasRect    ui.Rect
	mapShortcuts  bool
	pendingCertFP string
	pendingCertCh chan bool
}

// NewViewer creates a new RDP viewer and begins connecting immediately.
func NewViewer(cfg Config) *Viewer {
	if cfg.Width <= 0 {
		cfg.Width = 1280
	}
	if cfg.Height <= 0 {
		cfg.Height = 800
	}
	v := &Viewer{
		cfg:          cfg,
		status:       "connecting",
		mapShortcuts: runtime.GOOS == "darwin",
	}
	v.Start()
	return v
}

func (v *Viewer) tr(s string) string {
	if v.cfg.Translate != nil {
		return v.cfg.Translate(s)
	}
	return s
}

func (v *Viewer) invalidate() {
	if v.cfg.OnInvalidate != nil {
		v.cfg.OnInvalidate()
	}
}

// Start connects (or reconnects) the RDP session asynchronously.
func (v *Viewer) Start() {
	if v.closed.Load() {
		return
	}
	v.mu.Lock()
	if v.closed.Load() {
		v.mu.Unlock()
		return
	}
	v.gen++
	gen := v.gen
	oldCancel := v.cancel
	oldClient := v.client
	oldCertCh := v.pendingCertCh
	v.pendingCertFP, v.pendingCertCh = "", nil
	ctx, cancel := context.WithCancel(context.Background())
	v.ctx, v.cancel = ctx, cancel
	v.client = nil
	v.status, v.errMsg, v.connected = "connecting", "", false
	v.mu.Unlock()
	if oldCertCh != nil {
		select {
		case oldCertCh <- false:
		default:
		}
	}
	if oldCancel != nil {
		oldCancel()
	}
	if oldClient != nil {
		_ = oldClient.Close()
	}
	v.invalidate()

	v.mu.Lock()
	domain, username, password := v.cfg.Domain, v.cfg.Username, v.cfg.Password
	width, height, host := v.cfg.Width, v.cfg.Height, v.cfg.Host
	v.mu.Unlock()

	go func() {
		if v.cfg.DialConn == nil {
			v.setError(gen, errors.New("rdpui: missing DialConn"))
			return
		}
		raw, err := v.cfg.DialConn(ctx)
		if err != nil {
			v.setError(gen, err)
			return
		}
		cli, err := rdp.Dial(ctx, raw, rdp.Config{
			Domain:     domain,
			Username:   username,
			Password:   password,
			Width:      width,
			Height:     height,
			ServerName: host,
			VerifyServerCert: func(fp string, cert *x509.Certificate) error {
				return v.verifyCert(ctx, gen, fp)
			},
			OnFrame: v.invalidate,
			OnDisconnect: func(err error) {
				v.mu.Lock()
				if v.gen != gen {
					v.mu.Unlock()
					return
				}
				v.connected = false
				v.status = "disconnected"
				if err != nil && !v.closed.Load() {
					v.errMsg = err.Error()
				}
				v.mu.Unlock()
				v.invalidate()
				if v.cfg.OnDisconnect != nil {
					v.cfg.OnDisconnect()
				}
			},
		})
		if err != nil {
			_ = raw.Close()
			v.setError(gen, err)
			return
		}
		v.mu.Lock()
		if v.gen != gen || ctx.Err() != nil || v.closed.Load() {
			v.mu.Unlock()
			_ = cli.Close()
			return
		}
		v.client = cli
		v.connected = true
		v.status = "connected"
		v.errMsg = ""
		v.mu.Unlock()
		v.invalidate()
	}()
}

func (v *Viewer) verifyCert(ctx context.Context, gen uint64, fp string) error {
	ch := make(chan bool, 1)
	v.mu.Lock()
	if v.gen != gen {
		v.mu.Unlock()
		return context.Canceled
	}
	if v.cfg.PinnedCert != "" && v.cfg.PinnedCert == fp {
		v.mu.Unlock()
		return nil
	}
	v.pendingCertFP = fp
	v.pendingCertCh = ch
	v.mu.Unlock()
	v.invalidate()

	clearPending := func() {
		v.mu.Lock()
		if v.pendingCertCh == ch {
			v.pendingCertFP = ""
			v.pendingCertCh = nil
		}
		v.mu.Unlock()
		v.invalidate()
	}

	select {
	case <-ctx.Done():
		clearPending()
		return ctx.Err()
	case ok := <-ch:
		clearPending()
		if !ok {
			return errors.New("rdp: certificate rejected by user")
		}
		v.mu.Lock()
		if !v.closed.Load() {
			v.cfg.PinnedCert = fp
		}
		v.mu.Unlock()
		if v.cfg.OnCertPinned != nil {
			v.cfg.OnCertPinned(fp)
		}
		return nil
	}
}

func (v *Viewer) setError(gen uint64, err error) {
	v.mu.Lock()
	if v.gen != gen {
		v.mu.Unlock()
		return
	}
	v.connected = false
	v.status = "error"
	if err != nil {
		v.errMsg = err.Error()
	}
	v.mu.Unlock()
	v.invalidate()
}

// Close shuts down the RDP viewer and closes the active connection.
func (v *Viewer) Close() {
	v.closed.Store(true)
	v.mu.Lock()
	cancel := v.cancel
	cli := v.client
	ch := v.pendingCertCh
	v.cancel, v.client, v.pendingCertCh = nil, nil, nil
	v.cfg.Password = ""
	v.cfg.PinnedCert = ""
	v.mu.Unlock()
	if ch != nil {
		select {
		case ch <- false:
		default:
		}
	}
	if cancel != nil {
		cancel()
	}
	if cli != nil {
		_ = cli.Close()
	}
}

func (v *Viewer) syncTiles(cli *rdp.Client) (w, h int, ready bool) {
	if cli == nil {
		return 0, 0, false
	}
	ver, dirty, updated := cli.CopyDirtyFramebuffer(&v.frameBuf, v.frameVer)
	if v.frameBuf == nil {
		return 0, 0, false
	}
	fb := v.frameBuf
	w, h = fb.Bounds().Dx(), fb.Bounds().Dy()
	if w <= 0 || h <= 0 {
		return 0, 0, false
	}
	if v.tileGridW != w || v.tileGridH != h || len(v.tiles) == 0 {
		v.tiles = nil
		for ty := 0; ty < h; ty += rdpTileSize {
			for tx := 0; tx < w; tx += rdpTileSize {
				r := image.Rect(tx, ty, min(tx+rdpTileSize, w), min(ty+rdpTileSize, h))
				tr := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
				copyTilePixels(tr, fb, r)
				v.tiles = append(v.tiles, rdpTile{rect: r, rgba: tr, bmp: ui.NewBitmap(tr)})
			}
		}
		v.tileGridW, v.tileGridH = w, h
		v.frameVer = ver
		return w, h, true
	}
	if updated {
		v.frameVer = ver
		for i := range v.tiles {
			t := &v.tiles[i]
			if t.rect.Overlaps(dirty) {
				copyTilePixels(t.rgba, fb, t.rect)
				t.bmp.Update(t.rgba)
			}
		}
	}
	return w, h, true
}

func copyTilePixels(dst, src *image.RGBA, r image.Rectangle) {
	rowBytes := r.Dx() * 4
	for y := 0; y < r.Dy(); y++ {
		sOff := src.PixOffset(r.Min.X, r.Min.Y+y)
		dOff := y * dst.Stride
		copy(dst.Pix[dOff:dOff+rowBytes], src.Pix[sOff:sOff+rowBytes])
	}
}

// View renders the RDP framebuffer canvas and right-side control rail.
func (v *Viewer) View(c *ui.Context) {
	v.mu.Lock()
	cli := v.client
	status := v.status
	errMsg := v.errMsg
	connected := v.connected
	certFP := v.pendingCertFP
	certCh := v.pendingCertCh
	v.mu.Unlock()

	ui.Row(c).Fill().Gap(0).Background(ui.Hex("#111317")).Label(v.tr("RDP 远程桌面")).Children(func() {
		// Main canvas area
		canvas := ui.Box(c).Grow(1).FillHeight().MinWidth(0).MinHeight(0).Background(ui.Hex("#111317"))
		v.canvasRect = canvas.Bounds()
		canvas.Children(func() {
			if certFP != "" && certCh != nil {
				v.certVerifyOverlay(c, certFP, certCh)
				return
			}
			if !connected || cli == nil {
				ui.Column(c).Fill().Center().Gap(10).Padding(24).Children(func() {
					if status == "connecting" {
						ui.Spinner(c).Size(24, 24)
						ui.Text(c, v.tr("正在连接 RDP 远程桌面…")).FontSize(14).Bold().TextColor(ui.Hex("#FFFFFF"))
					} else {
						ui.Text(c, v.tr("RDP 连接已断开")).FontSize(15).Bold().TextColor(ui.Hex("#FFFFFF"))
						if errMsg != "" {
							ui.Text(c, errMsg).FontSize(12).TextColor(ui.Hex("#F87171")).MaxWidth(480)
						}
						if ui.Button(c, v.tr("重新连接")).Clicked() {
							v.Start()
						}
					}
				})
				return
			}

			w, h, ready := v.syncTiles(cli)
			if !ready {
				ui.Column(c).Fill().Center().Gap(8).Children(func() {
					ui.Spinner(c).Size(22, 22)
					ui.Text(c, v.tr("等待远端桌面画面…")).FontSize(13).TextColor(ui.Hex("#CBD5E1"))
				})
				return
			}

			// Compute aspect-fit viewport inside canvas.
			cw, ch := v.canvasRect.W, v.canvasRect.H
			if cw <= 0 {
				cw = float32(w)
			}
			if ch <= 0 {
				ch = float32(h)
			}
			scale := min(cw/float32(w), ch/float32(h))
			drawW := float32(w) * scale
			drawH := float32(h) * scale
			offX := (cw - drawW) / 2
			offY := (ch - drawH) / 2

			surface := ui.Box(c).Absolute().Left(offX).Top(offY).Size(drawW, drawH).Focusable().Label(v.tr("RDP 画面"))
			surface.HandleInput(func(ev ui.InputEvent) bool {
				return v.handleSurfaceInput(surface, ev, cli, w, h, scale)
			})
			surface.Children(func() {
				for i := range v.tiles {
					t := &v.tiles[i]
					x0 := float32(int(float32(t.rect.Min.X)*scale + 0.5))
					y0 := float32(int(float32(t.rect.Min.Y)*scale + 0.5))
					x1 := float32(int(float32(t.rect.Max.X)*scale + 0.5))
					y1 := float32(int(float32(t.rect.Max.Y)*scale + 0.5))
					ui.Image(c, t.bmp).Absolute().Left(x0).Top(y0).Size(max(1, x1-x0), max(1, y1-y0))
				}
			})
		})

		// Slim right toolbar rail (consistent with VNC viewer)
		ui.Column(c).Width(42).FillHeight().Shrink(0).Padding(8, 4).Gap(8).AlignItems(ui.Center).
			Background(c.Theme().Surface).Border(1, c.Theme().Border).Label(v.tr("RDP 工具栏")).Children(func() {
			dotColor := ui.Hex("#94A3B8")
			if connected {
				dotColor = ui.Hex("#22C55E")
			} else if status == "error" {
				dotColor = ui.Hex("#EF4444")
			}
			ui.Box(c).Size(8, 8).Radius(4).Background(dotColor)

			if ui.Button(c, "CAD").Size(32, 28).Disabled(!connected).Tooltip(v.tr("发送 Ctrl+Alt+Del")).Clicked() {
				if cli != nil {
					cli.SendCtrlAltDel()
				}
			}
			if runtime.GOOS == "darwin" {
				label := "⌘"
				tip := v.tr("Mac Command 映射为 Windows Ctrl（已开启）")
				if !v.mapShortcuts {
					tip = v.tr("Mac Command 映射为 Windows Ctrl（已关闭）")
				}
				btn := ui.Button(c, label).Size(32, 28).Tooltip(tip)
				if v.mapShortcuts {
					btn.Background(c.Theme().Accent.Alpha(0.18))
				}
				if btn.Clicked() {
					v.mapShortcuts = !v.mapShortcuts
				}
			}
			if ui.Button(c, "↻").Size(32, 28).Tooltip(v.tr("重新连接")).Clicked() {
				v.Start()
			}
			ui.Spacer(c).Grow(1)
			if ui.Button(c, "×").Size(32, 28).Tooltip(v.tr("断开并关闭")).Clicked() {
				v.Close()
				if v.cfg.OnClose != nil {
					v.cfg.OnClose()
				}
			}
		})
	})
}

func (v *Viewer) certVerifyOverlay(c *ui.Context, fp string, ch chan bool) {
	ui.Column(c).Fill().Center().Padding(24).Children(func() {
		ui.Column(c).Width(440).Padding(20).Gap(12).Radius(12).
			Background(c.Theme().Surface).Border(1, c.Theme().Border).Label(v.tr("RDP 证书核对")).Children(func() {
			ui.Text(c, v.tr("核对 RDP 服务器 TLS 证书")).FontSize(15).Bold()
			ui.Text(c, v.tr("首次连接或证书变更时，请核对以下 SHA-256 指纹：")).FontSize(12).TextColor(c.Theme().TextMuted)
			ui.Text(c, fp).Font("monospace").FontSize(11).Selectable().Padding(8).Radius(6).Background(c.Theme().Background)
			ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
				if ui.Button(c, v.tr("拒绝")).Clicked() {
					select {
					case ch <- false:
					default:
					}
				}
				if ui.Button(c, v.tr("信任并继续")).Background(c.Theme().Accent).TextColor(ui.Hex("#FFFFFF")).Clicked() {
					select {
					case ch <- true:
					default:
					}
				}
			})
		})
	})
}

func (v *Viewer) handleSurfaceInput(surface ui.Element, ev ui.InputEvent, cli *rdp.Client, w, h int, scale float32) bool {
	if scale <= 0 || cli == nil {
		return false
	}
	toRemote := func(lx, ly float32) (uint16, uint16) {
		rx := int(lx / scale)
		ry := int(ly / scale)
		if rx < 0 {
			rx = 0
		} else if rx >= w {
			rx = w - 1
		}
		if ry < 0 {
			ry = 0
		} else if ry >= h {
			ry = h - 1
		}
		return uint16(rx), uint16(ry)
	}
	switch ev.Kind {
	case ui.InputPointerMove:
		rx, ry := toRemote(ev.X, ev.Y)
		cli.SendPointerEvent(rdp.PtrFlagsMove, rx, ry)
		return true
	case ui.InputPointerDown:
		surface.Focus()
		rx, ry := toRemote(ev.X, ev.Y)
		cli.SendPointerEvent(rdp.PtrFlagsDown|rdpMouseButtonFlag(ev.Button), rx, ry)
		return true
	case ui.InputPointerUp:
		rx, ry := toRemote(ev.X, ev.Y)
		cli.SendPointerEvent(rdpMouseButtonFlag(ev.Button), rx, ry)
		return true
	case ui.InputScroll:
		rx, ry := toRemote(ev.X, ev.Y)
		flags := rdp.PtrFlagsWheel
		delta := int(ev.DY * 120)
		if delta < 0 {
			flags |= rdp.PtrFlagsWheelNeg
			delta = -delta
		}
		if delta == 0 {
			delta = 120
		}
		if delta > 0xFF {
			delta = 0xFF
		}
		cli.SendPointerEvent(flags|uint16(delta&0xFF), rx, ry)
		return true
	case ui.InputKeyDown, ui.InputKeyUp:
		down := ev.Kind == ui.InputKeyDown
		// Map macOS Command+key -> Windows Ctrl+key when enabled.
		if v.mapShortcuts && runtime.GOOS == "darwin" && ev.Mods&ui.Super != 0 {
			if sc, ext, ok := mapUIKeyToScancode(ev.Key); ok {
				if down {
					cli.SendKeyEvent(0x1D, true, false)
					cli.SendKeyEvent(sc, true, ext)
				} else {
					cli.SendKeyEvent(sc, false, ext)
					cli.SendKeyEvent(0x1D, false, false)
				}
				return true
			}
		}
		// Avoid double-typing: printable keys without Ctrl/Alt/Super are delivered via InputText.
		hasShortcutMod := ev.Mods&(ui.Ctrl|ui.Alt|ui.Super) != 0
		if sc, ext, printable, ok := mapUIKeyFull(ev.Key); ok {
			if !printable || hasShortcutMod {
				if down && hasShortcutMod {
					sendModifierState(cli, ev.Mods, true)
				}
				cli.SendKeyEvent(sc, down, ext)
				if !down && hasShortcutMod {
					sendModifierState(cli, ev.Mods, false)
				}
				return true
			}
		}
	case ui.InputText:
		for _, r := range ev.Text {
			if r >= 0x20 {
				cli.SendUnicodeEvent(r)
			}
		}
		return true
	}
	return false
}

func rdpMouseButtonFlag(btn int) uint16 {
	switch btn {
	case 1:
		return rdp.PtrFlagsButton2
	case 2:
		return rdp.PtrFlagsButton3
	default:
		return rdp.PtrFlagsButton1
	}
}

func sendModifierState(cli *rdp.Client, mods ui.Modifiers, down bool) {
	if mods&ui.Ctrl != 0 {
		cli.SendKeyEvent(0x1D, down, false)
	}
	if mods&ui.Alt != 0 {
		cli.SendKeyEvent(0x38, down, false)
	}
	if mods&ui.Shift != 0 {
		cli.SendKeyEvent(0x2A, down, false)
	}
}

func mapUIKeyToScancode(k ui.Key) (byte, bool, bool) {
	sc, ext, _, ok := mapUIKeyFull(k)
	return sc, ext, ok
}

func mapUIKeyFull(k ui.Key) (scancode byte, extended bool, printable bool, ok bool) {
	switch k {
	case ui.KeyEscape:
		return 0x01, false, false, true
	case ui.KeyBackspace:
		return 0x0E, false, false, true
	case ui.KeyTab:
		return 0x0F, false, false, true
	case ui.KeyEnter:
		return 0x1C, false, false, true
	case ui.KeySpace:
		return 0x39, false, true, true
	case ui.KeyUp:
		return 0x48, true, false, true
	case ui.KeyDown:
		return 0x50, true, false, true
	case ui.KeyLeft:
		return 0x4B, true, false, true
	case ui.KeyRight:
		return 0x4D, true, false, true
	case ui.KeyHome:
		return 0x47, true, false, true
	case ui.KeyEnd:
		return 0x4F, true, false, true
	case ui.KeyPageUp:
		return 0x49, true, false, true
	case ui.KeyPageDown:
		return 0x51, true, false, true
	case ui.KeyDelete:
		return 0x53, true, false, true
	case ui.KeyF1:
		return 0x3B, false, false, true
	case ui.KeyF2:
		return 0x3C, false, false, true
	case ui.KeyF3:
		return 0x3D, false, false, true
	case ui.KeyF4:
		return 0x3E, false, false, true
	case ui.KeyF5:
		return 0x3F, false, false, true
	case ui.KeyF6:
		return 0x40, false, false, true
	case ui.KeyF7:
		return 0x41, false, false, true
	case ui.KeyF8:
		return 0x42, false, false, true
	case ui.KeyF9:
		return 0x43, false, false, true
	case ui.KeyF10:
		return 0x44, false, false, true
	case ui.KeyF11:
		return 0x57, false, false, true
	case ui.KeyF12:
		return 0x58, false, false, true
	default:
		s := strings.ToUpper(fmt.Sprint(k))
		if len(s) == 1 {
			table := map[byte]byte{
				'1': 0x02, '2': 0x03, '3': 0x04, '4': 0x05, '5': 0x06, '6': 0x07, '7': 0x08, '8': 0x09, '9': 0x0A, '0': 0x0B,
				'-': 0x0C, '=': 0x0D, '[': 0x1A, ']': 0x1B, ';': 0x27, '\'': 0x28, '`': 0x29, '\\': 0x2B, ',': 0x33, '.': 0x34, '/': 0x35,
				'Q': 0x10, 'W': 0x11, 'E': 0x12, 'R': 0x13, 'T': 0x14, 'Y': 0x15, 'U': 0x16, 'I': 0x17, 'O': 0x18, 'P': 0x19,
				'A': 0x1E, 'S': 0x1F, 'D': 0x20, 'F': 0x21, 'G': 0x22, 'H': 0x23, 'J': 0x24, 'K': 0x25, 'L': 0x26,
				'Z': 0x2C, 'X': 0x2D, 'C': 0x2E, 'V': 0x2F, 'B': 0x30, 'N': 0x31, 'M': 0x32,
			}
			if sc, found := table[s[0]]; found {
				return sc, false, true, true
			}
		}
		return 0, false, false, false
	}
}
