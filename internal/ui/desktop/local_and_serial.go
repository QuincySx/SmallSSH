package desktop

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/approval"
	"sshclient/internal/ui/desktop/components"
	"sshclient/pkg/serial"
)

type serialDialogState struct {
	ports    []serial.PortInfo
	path     string
	baudRate string
	dataBits int
	stopBits int
	parity   int // 0: None, 1: Odd, 2: Even
	errMsg   string
}

func (a *app) nextSessionName(base string) string {
	name := base
	for n := 2; ; n++ {
		collision := false
		for _, existing := range a.sessions {
			if existing.name == name {
				collision = true
				break
			}
		}
		if !collision {
			return name
		}
		name = fmt.Sprintf("%s (%d)", base, n)
	}
}

func (a *app) openLocalTerminal() {
	if !a.online {
		return
	}
	a.ensureTerminalGroups()
	sess := &session{
		group:  a.activeTerminalGroup,
		name:   a.nextSessionName(tr(nil, "本机终端")),
		target: approval.Operation{Kind: "local-shell"},
	}
	term, err := a.newWorkspaceTerminal(sess, nil)
	if err != nil {
		a.status = err.Error()
		return
	}
	sess.term = term
	a.sessions = append(a.sessions, sess)
	a.page = 1
	a.activateTerminal(sess, true)
	gen := a.epoch.Load()
	go func() {
		<-term.Done()
		a.postUI(func() {
			if gen == a.epoch.Load() && a.hasSession(sess) && sess.term == term {
				sess.closed = true
				a.removeBroadcastSession(sess)
			}
		})
	}()
	a.invalidateWindows()
}

func (a *app) reconnectLocalTerminal(source *session) {
	if !a.online || source == nil || !a.hasSession(source) {
		return
	}
	added := &session{
		group:  source.group,
		name:   source.name,
		target: approval.Operation{Kind: "local-shell"},
	}
	term, err := a.newWorkspaceTerminal(added, nil)
	if err != nil {
		a.status = err.Error()
		return
	}
	added.term = term
	focused := a.workspaceTerminalSelected(source) && a.page == 1
	a.replaceClosedTerminal(source, added)
	if focused {
		a.activateTerminal(added, true)
	}
	gen := a.epoch.Load()
	go func() {
		<-term.Done()
		a.postUI(func() {
			if gen == a.epoch.Load() && a.hasSession(added) && added.term == term {
				added.closed = true
				a.removeBroadcastSession(added)
			}
		})
	}()
	a.invalidateWindows()
}

func (a *app) openSerialDialog() {
	if !a.online {
		return
	}
	ports, _ := serial.ListPorts()
	defaultPath := ""
	if len(ports) > 0 {
		defaultPath = ports[0].Path
	}
	st := &serialDialogState{
		ports:    ports,
		path:     defaultPath,
		baudRate: "115200",
		dataBits: 8,
		stopBits: 1,
		parity:   0,
	}
	a.dismissPrompt()
	a.prompt = promptState{
		open:       true,
		host:       a.currentDialogHost(),
		detached:   a.toolsWindowFocused(),
		serial:     st,
		generation: a.epoch.Load(),
	}
	a.invalidateWindows()
}

func (a *app) serialDialogView(c *ui.Context) {
	st := a.prompt.serial
	if st == nil {
		return
	}
	components.Dialog(c, &a.prompt.open, components.DialogOptions{
		Title:       tr(c, "串口终端"),
		Description: tr(c, "直接打开本机串口设备（UART / USB-Serial），支持自定义波特率与帧格式。"),
		Width:       480,
	}, func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			if len(st.ports) > 0 {
				labels := make([]string, len(st.ports))
				selected := ""
				for i, p := range st.ports {
					labels[i] = p.Path
					if p.Path == st.path {
						selected = p.Path
					}
				}
				if ui.Select(c, &selected, labels).Grow(1).MinWidth(0).Label(tr(c, "已发现串口设备")).Changed() {
					st.path = selected
					st.errMsg = ""
				}
			} else {
				ui.Text(c, tr(c, "未自动发现串口设备，可手动输入设备路径。")).FontSize(12).TextColor(c.Theme().TextMuted).Grow(1)
			}
			if components.Button(c, tr(c, "刷新"), components.ButtonOptions{Variant: components.Quiet}).Clicked() {
				ports, err := serial.ListPorts()
				if err != nil {
					st.errMsg = err.Error()
				} else {
					st.ports = ports
					if st.path == "" && len(ports) > 0 {
						st.path = ports[0].Path
					}
					st.errMsg = ""
				}
			}
		})
		ui.Field(c, tr(c, "串口路径"), func() {
			ui.TextInput(c, &st.path).FillWidth().Height(components.FormHeight).
				Placeholder("/dev/cu.usbserial-0001").Label(tr(c, "串口设备路径"))
		})
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			baudOptions := make([]string, len(serial.StandardBaudRates))
			for i, b := range serial.StandardBaudRates {
				baudOptions[i] = strconv.Itoa(b)
			}
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Field(c, tr(c, "波特率"), func() {
					ui.Select(c, &st.baudRate, baudOptions).FillWidth().Label(tr(c, "串口波特率"))
				})
			})
			ui.Column(c).Width(110).Shrink(0).Children(func() {
				ui.Field(c, tr(c, "数据位"), func() {
					bitsIdx := 1
					if st.dataBits == 7 {
						bitsIdx = 0
					}
					if components.Segmented(c, &bitsIdx, "7", "8").Height(components.FormHeight).Label(tr(c, "串口数据位")).Changed() {
						if bitsIdx == 0 {
							st.dataBits = 7
						} else {
							st.dataBits = 8
						}
					}
				})
			})
			ui.Column(c).Width(110).Shrink(0).Children(func() {
				ui.Field(c, tr(c, "停止位"), func() {
					stopIdx := 0
					if st.stopBits == 2 {
						stopIdx = 1
					}
					if components.Segmented(c, &stopIdx, "1", "2").Height(components.FormHeight).Label(tr(c, "串口停止位")).Changed() {
						st.stopBits = stopIdx + 1
					}
				})
			})
		})
		ui.Field(c, tr(c, "校验位"), func() {
			components.Segmented(c, &st.parity, tr(c, "无"), tr(c, "奇校验"), tr(c, "偶校验")).Height(components.FormHeight).Label(tr(c, "串口校验位"))
		})
		if st.errMsg != "" {
			ui.Text(c, reviewText(st.errMsg)).FillWidth().FontSize(12).TextColor(c.Theme().Danger)
		}
	}, func() {
		if components.Button(c, tr(c, "取消")).Height(components.FormHeight).Clicked() {
			a.dismissPrompt()
		}
		if components.Button(c, tr(c, "连接串口"), components.ButtonOptions{Variant: components.Primary, Disabled: strings.TrimSpace(st.path) == ""}).Height(components.FormHeight).Clicked() {
			baud, err := strconv.Atoi(strings.TrimSpace(st.baudRate))
			if err != nil {
				st.errMsg = tr(c, "波特率格式无效")
				return
			}
			cfg := serial.Config{
				Path:     strings.TrimSpace(st.path),
				BaudRate: baud,
				DataBits: st.dataBits,
				StopBits: st.stopBits,
				Parity:   serial.Parity(st.parity),
			}
			if err := a.openSerialTerminal(cfg); err != nil {
				st.errMsg = err.Error()
				return
			}
			a.dismissPrompt()
		}
	})
}

func (a *app) openSerialTerminal(cfg serial.Config) error {
	port, err := serial.Open(cfg)
	if err != nil {
		return err
	}
	a.ensureTerminalGroups()
	sess := &session{
		group:  a.activeTerminalGroup,
		name:   a.nextSessionName(tr(nil, "串口 · ") + filepath.Base(cfg.Path)),
		target: approval.Operation{Kind: "serial", Endpoint: fmt.Sprintf("%s@%d", cfg.Path, cfg.BaudRate)},
	}
	term, err := a.newWorkspaceTerminal(sess, port)
	if err != nil {
		_ = port.Close()
		return err
	}
	sess.term = term
	a.sessions = append(a.sessions, sess)
	a.page = 1
	a.activateTerminal(sess, true)
	gen := a.epoch.Load()
	go func() {
		<-term.Done()
		_ = port.Close()
		a.postUI(func() {
			if gen == a.epoch.Load() && a.hasSession(sess) && sess.term == term {
				sess.closed = true
				a.removeBroadcastSession(sess)
			}
		})
	}()
	a.invalidateWindows()
	return nil
}
