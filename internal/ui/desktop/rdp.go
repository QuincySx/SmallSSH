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
	"sshclient/internal/model/connectcfg"
	"sshclient/internal/shared/client"
	"sshclient/internal/ui/desktop/components"
	"sshclient/pkg/rdp"
	"sshclient/pkg/rdpui"
)

type rdpDialogState struct {
	viaSSH   bool
	sshHost  string
	host     string
	port     string
	user     string
	password string
	width    string
	height   string
	errMsg   string
}

const toolRDPBase = 2000

type rdpRun struct {
	id     string
	name   string
	viewer *rdpui.Viewer
	tool   *workspaceToolTab
}

func (a *app) openRDPDialog(hostID string) {
	if !a.online {
		return
	}
	st := &rdpDialogState{
		port:   "3389",
		width:  "1280",
		height: "800",
	}
	for _, conn := range a.connections {
		if conn.ID == hostID && !conn.IsFTP() {
			st.sshHost = conn.ID
			st.host = conn.Host
			st.user = conn.User
			break
		}
	}
	a.dismissPrompt()
	a.prompt = promptState{
		open:       true,
		host:       a.currentDialogHost(),
		detached:   a.toolsWindowFocused(),
		rdp:        st,
		generation: a.epoch.Load(),
	}
	a.invalidateWindows()
}

func (a *app) rdpDialogView(c *ui.Context) {
	st := a.prompt.rdp
	if st == nil {
		return
	}
	components.Dialog(c, &a.prompt.open, components.DialogOptions{
		Title:       tr(c, "RDP 远程桌面"),
		Description: tr(c, "连接 Windows 或 xrdp 远程桌面，支持 TLS / CredSSP (NLA) 及经由 SSH 隧道转发。"),
		Width:       480,
	}, func() {
		mode := 0
		if st.viaSSH {
			mode = 1
		}
		ui.Field(c, tr(c, "连接方式"), func() {
			if components.Segmented(c, &mode, tr(c, "直连"), tr(c, "通过 SSH 隧道")).Height(components.FormHeight).Label(tr(c, "RDP 连接方式")).Changed() {
				st.viaSSH = mode == 1
				if st.viaSSH && st.host == "" {
					st.host = "127.0.0.1"
				}
			}
		})
		if st.viaSSH {
			targets := a.sshTargetConnections()
			if len(targets) == 0 {
				ui.Text(c, tr(c, "暂无可用的 SSH 隧道主机")).FontSize(12).TextColor(c.Theme().Danger)
			} else {
				labels := make([]string, len(targets))
				selected := ""
				for i, t := range targets {
					labels[i] = t.Name
					if t.ID == st.sshHost {
						selected = labels[i]
					}
				}
				if selected == "" {
					selected = labels[0]
					st.sshHost = targets[0].ID
				}
				ui.Field(c, tr(c, "SSH 跳板主机"), func() {
					if ui.Select(c, &selected, labels).FillWidth().Label(tr(c, "RDP 隧道主机")).Changed() {
						for i, l := range labels {
							if l == selected {
								st.sshHost = targets[i].ID
								break
							}
						}
					}
				})
			}
		}
		ui.Row(c).FillWidth().Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Field(c, tr(c, "目标地址"), func() {
					ui.TextInput(c, &st.host).FillWidth().Height(components.FormHeight).Placeholder("192.168.1.10").Label(tr(c, "RDP 服务器地址"))
				})
			})
			ui.Column(c).Width(90).Shrink(0).Children(func() {
				ui.Field(c, tr(c, "端口"), func() {
					ui.TextInput(c, &st.port).FillWidth().Height(components.FormHeight).Placeholder("3389").Label(tr(c, "RDP 端口"))
				})
			})
		})
		ui.Row(c).FillWidth().Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Field(c, tr(c, "用户名"), func() {
					ui.TextInput(c, &st.user).FillWidth().Height(components.FormHeight).Placeholder(tr(c, "Administrator 或 DOMAIN\\user")).Label(tr(c, "RDP 用户名"))
				})
			})
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Field(c, tr(c, "密码"), func() {
					ui.TextInput(c, &st.password).Password().FillWidth().Height(components.FormHeight).Label(tr(c, "RDP 密码"))
				})
			})
		})
		ui.Row(c).FillWidth().Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Field(c, tr(c, "桌面宽度"), func() {
					ui.TextInput(c, &st.width).FillWidth().Height(components.FormHeight).Label(tr(c, "RDP 分辨率宽度"))
				})
			})
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Field(c, tr(c, "桌面高度"), func() {
					ui.TextInput(c, &st.height).FillWidth().Height(components.FormHeight).Label(tr(c, "RDP 分辨率高度"))
				})
			})
		})
		if st.errMsg != "" {
			ui.Text(c, reviewText(st.errMsg)).FillWidth().FontSize(12).TextColor(c.Theme().Danger)
		}
	}, func() {
		if components.Button(c, tr(c, "取消")).Height(components.FormHeight).Clicked() {
			a.dismissPrompt()
		}
		if components.Button(c, tr(c, "连接 RDP"), components.ButtonOptions{Variant: components.Primary, Disabled: strings.TrimSpace(st.host) == ""}).Height(components.FormHeight).Clicked() {
			if err := a.launchRDPSession(*st); err != nil {
				st.errMsg = err.Error()
				return
			}
			st.password = ""
			a.dismissPrompt()
		}
	})
}

func (a *app) launchRDPSession(st rdpDialogState) error {
	host := strings.TrimSpace(st.host)
	port, err := strconv.Atoi(strings.TrimSpace(st.port))
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("%s", tr(nil, "RDP 端口无效"))
	}
	w, err := strconv.Atoi(strings.TrimSpace(st.width))
	if err != nil || w < 640 || w > 4096 {
		w = 1280
	}
	h, err := strconv.Atoi(strings.TrimSpace(st.height))
	if err != nil || h < 480 || h > 2160 {
		h = 800
	}
	domain, user := rdp.SplitDomainUser(st.user)
	addr := net.JoinHostPort(host, strconv.Itoa(port))

	viaSSH := st.viaSSH
	sshHost := st.sshHost
	cli := a.client
	var owner func() (any, error)
	_ = owner
	ownerProof, ownerErr := a.unlockedOwner()
	if viaSSH && ownerErr != nil {
		return ownerErr
	}
	if viaSSH && sshHost == "" {
		return fmt.Errorf("%s", tr(nil, "请选择 SSH 跳板主机"))
	}

	dialFn := func(ctx context.Context) (net.Conn, error) {
		if !viaSSH {
			d := net.Dialer{Timeout: 15 * time.Second}
			return d.DialContext(ctx, "tcp", addr)
		}
		// Open a temporary local TCP forward through the broker's SSH tunnel.
		tunnelCtx := client.WithAuthChallenge(ctx, a.promptSSHAuthChallenge(sshHost))
		stream, err := cli.StartWithOwner(tunnelCtx, approval.Operation{
			Host: sshHost,
			Kind: "tunnel",
			Tunnel: connectcfg.Tunnel{
				Kind:   "local",
				Listen: "127.0.0.1:0",
				Target: addr,
			},
			Client: tr(nil, "RDP SSH 隧道"),
		}, ownerProof)
		if err != nil {
			return nil, err
		}
		d := net.Dialer{Timeout: 15 * time.Second}
		conn, err := d.DialContext(ctx, "tcp", stream.ListenAddress)
		if err != nil {
			_ = stream.Close()
			return nil, err
		}
		return &rdpTunnelConn{Conn: conn, closeStream: func() { _ = stream.Close() }}, nil
	}

	a.ensureTerminalGroups()
	run := &rdpRun{
		id:   fmt.Sprintf("rdp-%d", time.Now().UnixNano()),
		name: "RDP · " + host,
	}
	if a.rdpPinnedCerts == nil {
		a.rdpPinnedCerts = map[string]string{}
	}
	certKey := addr
	if viaSSH {
		certKey = sshHost + "|" + addr
	}
	pinnedCert := a.rdpPinnedCerts[certKey]
	run.viewer = rdpui.NewViewer(rdpui.Config{
		Title:      run.name,
		Host:       host,
		Domain:     domain,
		Username:   user,
		Password:   st.password,
		Width:      w,
		Height:     h,
		PinnedCert: pinnedCert,
		DialConn:   dialFn,
		OnCertPinned: func(fp string) {
			a.postUI(func() {
				if a.rdpPinnedCerts == nil {
					a.rdpPinnedCerts = map[string]string{}
				}
				a.rdpPinnedCerts[certKey] = fp
			})
		},
		OnInvalidate: a.invalidateWindows,
		OnClose: func() {
			a.postUI(func() { a.closeRDPRun(run) })
		},
		Translate: func(s string) string { return tr(nil, s) },
	})

	if a.workspaceTools == nil {
		a.workspaceTools = make(map[int]*workspaceToolTab)
	}
	a.rdpSequence++
	tool := &workspaceToolTab{
		kind:  toolRDPBase + a.rdpSequence,
		rdp:   run,
		group: a.activeTerminalGroup,
	}
	run.tool = tool
	a.rdpRuns = append(a.rdpRuns, run)
	a.workspaceTools[tool.kind] = tool
	tool.group.tools = append(tool.group.tools, tool)
	a.placeCanvasTab(workspaceTab{tool: tool}, tool.group)
	a.activateWorkspaceTab(tool.group, workspaceTab{tool: tool})
	a.page = 1
	a.workspaceRevision++
	a.invalidateWindows()
	return nil
}

type rdpTunnelConn struct {
	net.Conn
	closeStream func()
}

func (c *rdpTunnelConn) Close() error {
	err := c.Conn.Close()
	if c.closeStream != nil {
		c.closeStream()
	}
	return err
}

func (a *app) closeRDPRun(run *rdpRun) {
	if run == nil {
		return
	}
	if run.viewer != nil {
		run.viewer.Close()
	}
	tool := run.tool
	run.tool = nil
	if tool != nil {
		a.closeWorkspaceTab(workspaceTab{tool: tool})
	}
	kept := a.rdpRuns[:0]
	for _, r := range a.rdpRuns {
		if r != run {
			kept = append(kept, r)
		}
	}
	a.rdpRuns = kept
}

func (a *app) closeAllRDPRuns() {
	for _, r := range a.rdpRuns {
		if r.viewer != nil {
			r.viewer.Close()
		}
	}
	a.rdpRuns = nil
}
