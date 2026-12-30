//go:build preview_qa

package desktop

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/vault"
	"sshclient/internal/daemon/sshconn"
)

// Explicit, offline visual QA. It never starts MyGo.App, native dialogs, SSH or
// a production vault; all labels and paths below are documentation examples.
func TestConnectionFormSnapshotsWithoutWindows(t *testing.T) {
	if os.Getenv("SSH_CLIENT_PREVIEW_QA") != "1" {
		t.Skip("opt-in offline form snapshots")
	}
	dir := os.Getenv("SSH_CLIENT_UI_SNAPSHOT_DIR")
	if !filepath.IsAbs(dir) {
		t.Fatal("absolute snapshot directory required")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, variant := range []string{"password", "private-key", "managed-key", "usb-key", "usb-unavailable", "edit", "small-window", "identity", "groups", "tabs", "dark"} {
		t.Run(variant, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			a := &app{ctx: ctx, online: true, appConnections: appConnections{groups: map[string]*bool{}, sidebarWidth: 190}, appLayout: appLayout{toolsHidden: true}}
			a.newConnection()
			a.form.Name, a.form.Host, a.form.User = "示例服务器", "192.0.2.10", "root"
			a.connections = []vault.Summary{{ID: "prod", Name: "生产服务器", Group: "生产环境"}, {ID: "dev", Name: "测试服务器", Group: "开发测试"}}
			if variant == "identity" {
				a.page = 1
				a.showHostIdentityPrompt(vault.Summary{Host: a.form.Host, Port: 22, User: a.form.User}, sshconn.HostIdentity{Host: "192.0.2.10", Port: 22, Algorithm: "ssh-ed25519", Fingerprint: "SHA256:w1H85gE9C7qRE4zP0O4Wp5vM7Tg5J2Gr8RcbX6cVxfk"}, func() {})
			}
			if variant == "tabs" {
				a.page = 1
				a.sessions = []*session{{name: "生产服务器", host: "prod"}, {name: "开发测试", host: "dev"}}
			}
			if variant == "private-key" {
				a.form.Auth = "key"
				a.connection.authLabel = "已有私钥"
				a.keyFile = filepath.Join("example", "ssh-key.pem")
			}
			if variant == "usb-key" || variant == "usb-unavailable" {
				a.form.Auth, a.connection.authLabel = "managed", "SmallSSH 密钥"
				a.connection.managed = managedConnectionKeys{usb: true, loaded: true, creating: variant == "usb-key", name: "工作密钥"}
				if variant == "usb-unavailable" {
					a.connection.managed.reason = "请连接一把支持 U2F 的 YubiKey，再重试。"
				}
			}
			if variant == "managed-key" {
				if runtime.GOOS != "darwin" {
					t.Skip("Secure Enclave is macOS-only")
				}
				a.form.Auth, a.connection.authLabel = "managed", "SmallSSH 密钥"
				a.connection.managed.creating = true
			}
			if variant == "edit" {
				a.connections = []vault.Summary{{ID: "example", Name: "示例服务器", Host: "192.0.2.10", Port: 22, User: "root", Auth: "password", Fingerprint: "SHA256:EXAMPLE_PUBLIC_FINGERPRINT"}}
				a.selected = "example"
				a.editConnection()
			}
			width, height := 1280, 900
			if variant == "usb-key" || variant == "usb-unavailable" {
				width, height = 1100, 760
			}
			if variant == "small-window" {
				width, height = 1000, 760
			}
			tt := ui.NewTester(a.view, width, height)
			tt.SetDark(variant == "dark")
			if variant == "groups" {
				if err := tt.Click("分组输入"); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(dir, "connection-"+variant+".png")
			f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
			if err != nil {
				t.Fatal(err)
			}
			err = png.Encode(f, tt.Image())
			closeErr := f.Close()
			if err != nil || closeErr != nil {
				t.Fatal(err, closeErr)
			}
			t.Log(path)
		})
	}
}

func TestIdentityConfirmationSnapshotsWithoutWindows(t *testing.T) {
	if os.Getenv("SSH_CLIENT_PREVIEW_QA") != "1" {
		t.Skip("opt-in offline identity snapshots")
	}
	dir := os.Getenv("SSH_CLIENT_UI_SNAPSHOT_DIR")
	if !filepath.IsAbs(dir) {
		t.Fatal("absolute snapshot directory required")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"review", "first-use", "pair"} {
		for _, style := range []struct {
			name, locale string
			width        int
			dark         bool
		}{{"wide", "zh-Hans", 1000, false}, {"narrow", "zh-Hans", 560, false}, {"dark", "zh-Hans", 560, true}, {"english", "en", 560, false}} {
			t.Run(kind+"-"+style.name, func(t *testing.T) {
				// The prompt stores translated actions before the tester is built.
				t.Setenv("MYGO_LOCALE", style.locale)
				a := &app{ctx: context.Background(), online: true, appConnections: appConnections{groups: map[string]*bool{}}, appLayout: appLayout{toolsHidden: true}}
				a.newConnection()
				a.form.Name, a.form.User = "示例服务器", "demo"
				identity := sshconn.HostIdentity{Host: "192.0.2.10", Port: 22, Algorithm: "ssh-ed25519", Fingerprint: "SHA256:w1H85gE9C7qRE4zP0O4Wp5vM7Tg5J2Gr8RcbX6cVxfk"}
				a.page = 1
				fingerprints := []string{identity.Fingerprint}
				switch kind {
				case "review":
					const next = "SHA256:L9tKp8QaMsYx2ZdBvC7NeJq0XfR5UhW3GoE6FiS1NmQ"
					a.showChangedIdentityPrompt(a.form.Name, identity.Fingerprint, next, func(string) {})
					fingerprints = append(fingerprints, next)
				case "pair":
					const pin = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
					a.showBrokerPairingPrompt(pin, func(string) {})
					fingerprints = []string{pin}
				case "first-use":
					a.showHostIdentityPrompt(vault.Summary{Host: identity.Host, Port: identity.Port, User: a.form.User}, identity, func() {})
				}
				tt := ui.NewTester(a.view, style.width, 640)
				tt.SetLocale(style.locale)
				tt.SetDark(style.dark)
				action, ok := tt.Find(a.prompt.accept)
				if !ok || action.Y+action.H > 640 {
					t.Fatal("missing identity action", action)
				}
				for _, fingerprint := range fingerprints {
					if box, ok := tt.Find(fingerprint); !ok || box.X < 0 || box.X+box.W > float32(style.width) || box.Y < 0 || box.Y+box.H > action.Y {
						t.Fatal("identity fingerprint outside review area", box)
					}
				}
				f, err := os.OpenFile(filepath.Join(dir, "identity-"+kind+"-"+style.name+".png"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
				if err != nil {
					t.Fatal(err)
				}
				err = png.Encode(f, tt.Image())
				closeErr := f.Close()
				if err != nil || closeErr != nil {
					t.Fatal(err, closeErr)
				}
			})
		}
	}
}
