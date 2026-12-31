package desktop

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/approval"
	"sshclient/internal/core/vault"
	"sshclient/internal/model/connectcfg"
	"sshclient/internal/shared/client"
	"sshclient/internal/ui/desktop/components"
	"sshclient/pkg/rfb/linuxassist"
	"sshclient/pkg/rfbui"
)

type vncAssistState struct {
	open           bool
	mode           string // "diagnose" or "tigervnc"
	host           string
	viewer         *rfbui.Viewer
	busy           bool
	cancel         context.CancelFunc
	generation     uint64
	error          string
	summary        string
	details        string
	hasVT8Lock     bool
	hasDPMSOff     bool
	hasTigerVNC    bool
	tigerPort      string
	tigerPortInput string
	tigerDone      bool
	actionMessage  string
}

type vncDiagnosis struct {
	linuxassist.Diagnosis
	Summary string
}

func parseVNCAssistDiagnosis(output string) vncDiagnosis {
	parsed := linuxassist.ParseDiagnosis(output)
	var parts []string
	if parsed.HasVT8Lock {
		parts = append(parts, tr(nil, "桌面被锁屏切走了，所以看到黑屏"))
	}
	if parsed.HasDPMSOff {
		parts = append(parts, tr(nil, "远端屏幕处于熄屏休眠状态"))
	}
	if parsed.HasTigerVNC {
		port := parsed.TigerPort
		if port == "" {
			port = "5901"
		}
		parts = append(parts, fmt.Sprintf(tr(nil, "远端已开 TigerVNC（端口 %s），推荐直接用方案三"), port))
	}
	if len(parts) == 0 {
		parts = append(parts, tr(nil, "没查到明显异常，可以按下面顺序挨个试试"))
	}
	return vncDiagnosis{
		Diagnosis: parsed,
		Summary:   strings.Join(parts, "；"),
	}
}

func (a *app) openVNCAssist(host string, viewer *rfbui.Viewer) {
	a.closeVNCAssist()
	a.vnc.assist = vncAssistState{
		open:           true,
		mode:           "diagnose",
		host:           host,
		viewer:         viewer,
		generation:     a.epoch.Load(),
		tigerPortInput: "5901",
	}
	a.invalidateWindows()
	a.runVNCAssistExec(linuxassist.DiagnoseCommand, func(out string, err error) {
		if err != nil {
			a.vnc.assist.error = err.Error()
			return
		}
		diag := parseVNCAssistDiagnosis(out)
		a.vnc.assist.summary = diag.Summary
		a.vnc.assist.details = diag.Details
		a.vnc.assist.hasVT8Lock = diag.HasVT8Lock
		a.vnc.assist.hasDPMSOff = diag.HasDPMSOff
		a.vnc.assist.hasTigerVNC = diag.HasTigerVNC
		a.vnc.assist.tigerPort = diag.TigerPort
	})
}

func (a *app) openVNCTigerSetup(host string) {
	a.closeVNCAssist()
	a.vnc.assist = vncAssistState{
		open:           true,
		mode:           "tigervnc",
		host:           host,
		generation:     a.epoch.Load(),
		tigerPortInput: "5901",
	}
	a.invalidateWindows()
}

func (a *app) closeVNCAssist() {
	if a.vnc.assist.cancel != nil {
		a.vnc.assist.cancel()
	}
	a.vnc.assist = vncAssistState{}
}

func (a *app) runVNCAssistExec(command string, done func(string, error)) {
	owner, err := a.unlockedOwner()
	if err != nil {
		a.vnc.assist.error = err.Error()
		return
	}
	var target vault.Summary
	for _, p := range a.connections {
		if p.ID == a.vnc.assist.host {
			target = p
			break
		}
	}
	if target.ID == "" {
		a.vnc.assist.error = tr(nil, "未找到对应的 SSH 服务器配置")
		return
	}
	if a.vnc.assist.cancel != nil {
		a.vnc.assist.cancel()
	}
	ctx, cancel := context.WithTimeout(client.WithRoute(a.operationContext(), target.ID, connectcfg.RouteSelection{}), 90*time.Second)
	a.vnc.assist.cancel = cancel
	a.vnc.assist.busy = true
	a.vnc.assist.error = ""
	a.vnc.assist.actionMessage = ""
	gen, cli := a.vnc.assist.generation, a.client
	op := approval.Operation{
		Host:            target.ID,
		Kind:            "exec",
		Command:         command,
		Endpoint:        target.User + "@" + net.JoinHostPort(target.Host, strconv.Itoa(target.Port)),
		HostFingerprint: target.Fingerprint,
	}
	go func() {
		defer cancel()
		stream, err := cli.StartWithOwner(ctx, op, owner)
		var outBuf, errBuf limitBuffer
		outBuf.limit, errBuf.limit = 256<<10, 64<<10
		if err == nil {
			code, _, readErr := stream.Copy(&outBuf, &errBuf)
			stream.Close()
			err = readErr
			if err == nil && code != 0 {
				msg := strings.TrimSpace(errBuf.String())
				if msg == "" {
					msg = fmt.Sprintf(tr(nil, "远端命令退出码 %d"), code)
				}
				err = fmt.Errorf("%s", msg)
			}
		}
		output := outBuf.String()
		a.postUI(func() {
			if gen != a.epoch.Load() || !a.vnc.assist.open || a.vnc.assist.generation != gen {
				return
			}
			a.vnc.assist.busy = false
			a.vnc.assist.cancel = nil
			done(output, err)
			a.invalidateWindows()
		})
	}()
}

func (a *app) vncAssistDialog(c *ui.Context) {
	st := &a.vnc.assist
	if !a.online || !st.open {
		return
	}
	title := tr(c, "VNC 黑屏诊断与唤醒")
	if st.mode == "tigervnc" {
		title = tr(c, "一键配置远端 TigerVNC")
	}
	components.Dialog(c, &st.open, components.DialogOptions{Title: title, Width: 500, Close: a.closeVNCAssist}, func() {
		ui.Column(c).FillWidth().Gap(10).Children(func() {
			if st.mode == "diagnose" {
				ui.Text(c, tr(c, "按顺序挨个试，每点一次等 2–3 秒看画面有没有亮。")).FillWidth().FontSize(12).TextColor(c.Theme().TextMuted).Wrap()
				if st.busy && st.summary == "" {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Spinner(c).Size(14, 14)
						ui.Text(c, tr(c, "正在检查远端状态…")).FontSize(12)
					})
				}
				if st.summary != "" {
					ui.Box(c).FillWidth().Padding(10, 12).Radius(8).Background(c.Theme().Background).Border(1, c.Theme().Border).Children(func() {
						ui.Text(c, st.summary).FillWidth().FontSize(12).Wrap()
					})
				}
				if st.busy && st.summary != "" {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Spinner(c).Size(14, 14)
						ui.Text(c, tr(c, "正在执行，请稍候…")).FontSize(12)
					})
				}
				if st.actionMessage != "" {
					ui.Text(c, st.actionMessage).FillWidth().FontSize(12).TextColor(c.Theme().Success).Wrap()
				}
				if st.error != "" {
					ui.Text(c, reviewText(st.error)).FillWidth().FontSize(12).TextColor(c.Theme().Danger).Wrap()
				}

				planRow := func(planTitle, desc, btnLabel string, variant components.ButtonVariant, onClick func()) {
					ui.Row(c).FillWidth().Padding(10, 12).Gap(12).AlignItems(ui.Center).Radius(8).
						Background(c.Theme().Background).Border(1, c.Theme().Border).Children(func() {
						ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							ui.Text(c, planTitle).FontSize(13).Bold()
							ui.Text(c, desc).FillWidth().FontSize(12).TextColor(c.Theme().TextMuted).Wrap()
						})
						if components.Button(c, btnLabel, components.ButtonOptions{Variant: variant, Disabled: st.busy}).Shrink(0).Clicked() {
							onClick()
						}
					})
				}

				planRow(
					tr(c, "方案一 · 唤醒屏幕"),
					tr(c, "只唤醒和解锁，不改系统设置"),
					tr(c, "试试方案一"),
					components.Primary,
					func() {
						a.runVNCAssistExec(linuxassist.WakeCommand, func(_ string, err error) {
							if err != nil {
								st.error = err.Error()
								return
							}
							st.actionMessage = tr(nil, "已尝试唤醒，等 2–3 秒看画面；没亮再试方案二")
							if st.viewer != nil {
								st.viewer.ResetBlankTimer()
							}
						})
					},
				)

				planRow(
					tr(c, "方案二 · 关闭自动熄屏和锁屏"),
					tr(c, "关掉熄屏和自动锁屏，以后不再黑屏"),
					tr(c, "试试方案二"),
					components.Secondary,
					func() {
						a.runVNCAssistExec(linuxassist.DisableBlankCommand, func(_ string, err error) {
							if err != nil {
								st.error = err.Error()
								return
							}
							st.actionMessage = tr(nil, "已关闭熄屏和锁屏，等 2–3 秒看画面；没亮再试方案三")
							if st.viewer != nil {
								st.viewer.ResetBlankTimer()
							}
						})
					},
				)

				if st.hasTigerVNC {
					port := st.tigerPort
					if port == "" {
						port = "5901"
					}
					planRow(
						tr(c, "方案三 · 换用 TigerVNC"),
						fmt.Sprintf(tr(c, "改连独立桌面（端口 %s），彻底不黑屏"), port),
						tr(c, "切换连接"),
						components.Secondary,
						func() {
							host := st.host
							a.closeVNCAssist()
							a.openVNCWithPreset(host, "127.0.0.1", port, "ssh")
						},
					)
				} else {
					planRow(
						tr(c, "方案三 · 换用 TigerVNC"),
						tr(c, "装一个独立虚拟桌面，彻底不黑屏"),
						tr(c, "开始配置…"),
						components.Secondary,
						func() {
							st.mode = "tigervnc"
							st.error, st.actionMessage = "", ""
						},
					)
				}
			} else {
				ui.Text(c, tr(c, "在远端装一个独立虚拟桌面，走 SSH 通道连接，彻底不黑屏，还支持窗口缩放和中文剪贴板。")).FillWidth().FontSize(12).TextColor(c.Theme().TextMuted).Wrap()
				ui.Form(c, func() {
					ui.Field(c, tr(c, "端口"), func() {
						ui.TextInput(c, &st.tigerPortInput).Width(96).Height(components.FormHeight).Label(tr(c, "TigerVNC 端口"))
					})
				}).FillWidth().Disabled(st.busy)
				if st.busy {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Spinner(c).Size(14, 14)
						ui.Text(c, tr(c, "正在配置 TigerVNC…")).FontSize(12)
					})
				}
				if st.actionMessage != "" {
					ui.Text(c, st.actionMessage).FillWidth().FontSize(12).TextColor(c.Theme().Success).Wrap()
				}
				if st.error != "" {
					ui.Text(c, reviewText(st.error)).FillWidth().FontSize(12).TextColor(c.Theme().Danger).Wrap()
				}
			}
		})
	}, func() {
		if components.Button(c, tr(c, "关闭")).Clicked() {
			a.closeVNCAssist()
		}
		if st.mode == "tigervnc" {
			if st.tigerDone {
				if components.Button(c, tr(c, "使用 TigerVNC 连接"), components.ButtonOptions{Variant: components.Primary}).Clicked() {
					host, port := st.host, strings.TrimSpace(st.tigerPortInput)
					a.closeVNCAssist()
					a.openVNCWithPreset(host, "127.0.0.1", port, "ssh")
				}
			} else if components.Button(c, tr(c, "开始配置"), components.ButtonOptions{Variant: components.Primary, Disabled: st.busy}).Clicked() {
				portNum, err := strconv.Atoi(strings.TrimSpace(st.tigerPortInput))
				if err != nil || portNum < 1024 || portNum > 65535 {
					st.error = tr(nil, "端口需在 1024–65535 之间")
					return
				}
				a.runVNCAssistExec(linuxassist.TigerVNCSetupCommand(portNum), func(_ string, err error) {
					if err != nil {
						st.error = err.Error()
						return
					}
					st.tigerDone = true
					st.actionMessage = fmt.Sprintf(tr(nil, "TigerVNC 已就绪（127.0.0.1:%d），支持动态分辨率与 UTF-8 剪贴板"), portNum)
				})
			}
		}
	})
}
