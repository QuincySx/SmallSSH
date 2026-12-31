package desktop

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/vault"
	"sshclient/internal/ui/desktop/components"
	"sshclient/pkg/rfb"
	"sshclient/pkg/rfbui"
)

func (a *app) newDesktopVNCViewer(run *vncRun, host, dialAddr, target, mode string, viaSSH, viewOnly bool, saved vault.VNCSettings) *rfbui.Viewer {
	connectedLabel := tr(nil, "已连接 · 直连 VNC")
	if viaSSH {
		connectedLabel = tr(nil, "已连接 · 经 SSH")
	}
	return rfbui.New(rfbui.Options{
		Context:          run.ctx,
		DialAddr:         dialAddr,
		ConnectedLabel:   connectedLabel,
		ViewOnly:         viewOnly,
		SavedCredentials: rfb.Credentials{Username: saved.Username, Password: saved.Password},
		RemoteOSHint:     a.vncRemoteOSHint(host),
		EnableAssist:     host != "",
		FormHeight:       components.FormHeight,
		Translate:        tr,
		Icons: rfbui.Icons{
			Keyboard:       components.KeyboardIcon,
			ClipboardPaste: components.ClipboardPasteIcon,
			FitScreen:      components.FitScreenIcon,
			CommandMap:     components.CommandMapIcon,
			Fullscreen:     components.ExpandPanelIcon,
			ViewOnly:       components.EyeIcon,
			WakeScreen:     components.WakeScreenIcon,
			Refresh:        components.RefreshIcon,
			Close:          components.CloseIcon,
			More:           components.MoreIcon,
		},
		Button: func(c *ui.Context, label string, style rfbui.ButtonStyle) ui.Element {
			variant := components.Secondary
			switch style {
			case rfbui.ButtonPrimary:
				variant = components.Primary
			case rfbui.ButtonQuiet:
				variant = components.Quiet
			}
			return components.Button(c, label, components.ButtonOptions{Variant: variant})
		},
		IconButton: func(c *ui.Context, icon *ui.SVG, label, tip string) ui.Element {
			if tip != "" {
				return components.SVGButton(c, icon, label, tip)
			}
			return components.SVGButton(c, icon, label)
		},
		Literal: func(c *ui.Context, text string) ui.Element {
			return reviewLiteral(c, text)
		},
		OnInvalidate: func() {
			run.invalidateHost(a)
		},
		OnCursorHidden: func(hidden bool) {
			if hidden {
				a.vnc.hideNativeCursor = true
			}
			// Detached VNC windows render outside a.view, so apply cursor
			// visibility directly when this run is hosted in its own window.
			run.winMu.Lock()
			detached := run.window != nil
			run.winMu.Unlock()
			if detached {
				setNativeCursorHidden(hidden)
			}
		},
		OnWriteClipboard: func(text string) {
			a.postUI(func() {
				if a.vnc.writeClipboard != nil {
					a.vnc.writeClipboard(text)
					return
				}
				if a.win != nil {
					_ = mygo.Clipboard.Write(transfer.TextData(text))
				}
			})
		},
		OnSaveCredentials: func(creds rfb.Credentials) error {
			if host == "" {
				return nil
			}
			done := make(chan error, 1)
			a.postUI(func() {
				owner, err := a.unlockedOwner()
				if err != nil {
					done <- err
					return
				}
				settings := vault.VNCSettings{Address: target, Mode: mode, Username: creds.Username, Password: creds.Password}
				cli, ctx := a.client, a.operationContext()
				go func() {
					done <- cli.SaveVNCSettings(ctx, host, settings, owner)
				}()
			})
			return <-done
		},
		IsFullscreen: func() bool {
			return a.vnc.fullscreen == run
		},
		OnToggleFullscreen: func() {
			a.toggleVNCFullscreen(run)
		},
		OnClose: func() {
			a.stopVNC(run)
		},
		OnDiagnoseWake: func(v *rfbui.Viewer) {
			a.openVNCAssist(host, v)
		},
		OnSetupRemote: func(_ *rfbui.Viewer) {
			a.openVNCTigerSetup(host)
		},
	})
}

func (a *app) vncRemoteOSHint(host string) rfb.RemoteOS {
	if host == "" {
		return rfb.RemoteOSUnknown
	}
	for _, s := range a.sessions {
		if s == nil || s.host != host || s.stats == nil || s.stats.Inventory == nil {
			continue
		}
		if detected := rfb.ParseRemoteOS(s.stats.Inventory.OS); detected != rfb.RemoteOSUnknown {
			return detected
		}
	}
	return rfb.RemoteOSUnknown
}
