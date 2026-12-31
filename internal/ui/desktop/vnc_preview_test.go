//go:build preview_qa

package desktop

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/vault"
	"sshclient/internal/ui/desktop/components"
)

func TestVNCSnapshotsWithoutWindows(t *testing.T) {
	if os.Getenv("SSH_CLIENT_PREVIEW_QA") != "1" {
		t.Skip("opt-in offline VNC dialog snapshots")
	}
	dir := os.Getenv("SSH_CLIENT_UI_SNAPSHOT_DIR")
	if !filepath.IsAbs(dir) {
		t.Fatal("absolute snapshot directory required")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	writePNG := func(t *testing.T, name string, img image.Image) {
		t.Helper()
		file, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		err = png.Encode(file, img)
		closeErr := file.Close()
		if err != nil || closeErr != nil {
			t.Fatal(err, closeErr)
		}
	}

	for _, mode := range []string{"direct", "ssh"} {
		for _, style := range []struct {
			name, locale  string
			width, height int
			dark          bool
		}{
			{"light", "zh-Hans", 680, 720, false}, {"dark", "zh-Hans", 680, 720, true}, {"english", "en", 560, 760, false},
		} {
			t.Run(mode+"-"+style.name, func(t *testing.T) {
				a := &app{online: true, appConnections: appConnections{connections: []vault.Summary{{ID: "fixture", Name: "示例服务器", Host: "192.0.2.10", User: "demo", Port: 22}}}}
				a.openVNC("fixture")
				a.vnc.mode = mode
				tt := ui.NewTester(func(c *ui.Context) { components.ApplyTheme(c, false); a.vncDialog(c) }, style.width, style.height)
				tt.SetLocale(style.locale)
				tt.SetDark(style.dark)
				writePNG(t, "vnc-"+mode+"-"+style.name+".png", tt.Image())
			})
		}
	}

	// Native GPU VNC workspace snapshots (seamless 0px canvas + 40px rail, keyboard popover, black-screen wake banner).
	makeDemoFrame := func(w, h int, solidBlack bool) *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		if solidBlack {
			for i := 3; i < len(img.Pix); i += 4 {
				img.Pix[i] = 255
			}
			return img
		}
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if y < 28 {
					img.SetRGBA(x, y, color.RGBA{34, 42, 54, 255})
				} else if x > 80 && x < 540 && y > 72 && y < 380 {
					if y < 102 {
						img.SetRGBA(x, y, color.RGBA{46, 56, 72, 255})
					} else {
						img.SetRGBA(x, y, color.RGBA{26, 32, 42, 255})
					}
				} else {
					r := uint8(30 + (y*28)/h)
					g := uint8(74 + (x*38)/w)
					b := uint8(112 + (y*46)/h)
					img.SetRGBA(x, y, color.RGBA{r, g, b, 255})
				}
			}
		}
		return img
	}

	for _, sc := range []struct {
		name       string
		dark       bool
		keyboard   bool
		solidBlack bool
	}{
		{"native-light", false, false, false},
		{"native-dark", true, false, false},
		{"native-keyboard-light", false, true, false},
		{"native-blank-dark", true, false, true},
	} {
		t.Run(sc.name, func(t *testing.T) {
			a := &app{online: true, appConnections: appConnections{connections: []vault.Summary{{ID: "fixture", Name: "Proxy-Linux-Desktop", Host: "192.0.2.21", User: "demo", Port: 22}}}}
			run := &vncRun{name: "Proxy-Linux-Desktop · VNC", host: "fixture"}
			v := a.newDesktopVNCViewer(run, "fixture", "127.0.0.1:5901", "127.0.0.1:5901", "ssh", true, false, vault.VNCSettings{})
			frame := makeDemoFrame(960, 600, sc.solidBlack)
			blankFor := time.Duration(0)
			if sc.solidBlack {
				blankFor = 5 * time.Second
			}
			v.SetPreviewState(frame, "已连接 · 经 SSH", true, sc.keyboard, sc.keyboard, blankFor)
			tt := ui.NewTester(func(c *ui.Context) {
				components.ApplyTheme(c, false)
				ui.Box(c).Fill().Padding(6).Background(c.Theme().Background).Children(func() {
					ui.Box(c).Fill().Radius(10).Clip().Children(func() {
						v.View(c)
					})
				})
			}, 1040, 640)
			tt.SetLocale("zh-Hans")
			tt.SetDark(sc.dark)
			writePNG(t, "vnc-"+sc.name+".png", tt.Image())
		})
	}

	// Native VNC assist dialogs (black-screen diagnose & TigerVNC wizard).
	for _, sc := range []struct {
		name, mode string
		dark       bool
	}{
		{"assist-diagnose-light", "diagnose", false},
		{"assist-diagnose-dark", "diagnose", true},
		{"assist-tigervnc-dark", "tigervnc", true},
	} {
		t.Run(sc.name, func(t *testing.T) {
			a := &app{online: true, appConnections: appConnections{connections: []vault.Summary{{ID: "fixture", Name: "Proxy-Linux-Desktop", Host: "192.0.2.21", User: "demo", Port: 22}}}}
			a.vnc.assist = vncAssistState{
				open:           true,
				mode:           sc.mode,
				host:           "fixture",
				summary:        "桌面被锁屏切走了，所以看到黑屏；远端屏幕处于熄屏休眠状态；远端已开 TigerVNC（端口 5901），推荐直接用方案三",
				hasVT8Lock:     true,
				hasDPMSOff:     true,
				hasTigerVNC:    true,
				tigerPort:      "5901",
				tigerPortInput: "5901",
			}
			tt := ui.NewTester(func(c *ui.Context) { components.ApplyTheme(c, false); a.vncAssistDialog(c) }, 680, 620)
			tt.SetLocale("zh-Hans")
			tt.SetDark(sc.dark)
			writePNG(t, "vnc-"+sc.name+".png", tt.Image())
		})
	}
}
