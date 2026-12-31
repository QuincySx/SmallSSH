package desktop

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/approval"
	"sshclient/internal/shared/client"
	"sshclient/internal/ui/desktop/components"
)

type tmuxSessionInfo struct {
	Name     string
	Windows  int
	Attached bool
}

type tmuxDialogState struct {
	target    *session
	loading   bool
	dismissed bool
	sessions  []tmuxSessionInfo
	newName   string
	errMsg    string
}

func validTmuxSessionName(name string) bool {
	if name == "" || len(name) > 128 {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func parseTmuxSessions(output string) []tmuxSessionInfo {
	var out []tmuxSessionInfo
	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 3 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		if !validTmuxSessionName(name) {
			continue
		}
		wins, _ := strconv.Atoi(strings.TrimSpace(parts[1]))
		attached := strings.TrimSpace(parts[2]) != "0" && strings.TrimSpace(parts[2]) != ""
		out = append(out, tmuxSessionInfo{Name: name, Windows: wins, Attached: attached})
	}
	return out
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (a *app) openTmuxPicker(s *session) {
	if s == nil {
		s = a.currentTerminal()
	}
	if !a.online || s == nil || s.closed || s.host == "" || s.target.Kind == "local-shell" || s.target.Kind == "serial" {
		a.status = tr(nil, "请先打开一个已连接的 SSH 终端")
		return
	}
	owner, err := a.unlockedOwner()
	if err != nil {
		a.status = err.Error()
		return
	}
	st := &tmuxDialogState{target: s, loading: true}
	a.dismissPrompt()
	a.prompt = promptState{
		open:       true,
		host:       a.currentDialogHost(),
		detached:   a.toolsWindowFocused(),
		tmux:       st,
		generation: a.epoch.Load(),
	}
	cli := a.client
	ctx := client.WithAuthChallenge(client.WithRoute(a.operationContext(), s.host, s.target.Route), a.promptSSHAuthChallenge(s.host))
	gen := a.epoch.Load()
	hostID := s.host
	endpoint := s.target.Endpoint
	fingerprint := s.target.HostFingerprint
	dialogHost := a.currentDialogHost()
	detached := a.toolsWindowFocused()
	go func() {
		cmd := `if ! command -v tmux >/dev/null 2>&1; then printf 'NO_TMUX\n'; else tmux list-sessions -F '#{session_name}	#{session_windows}	#{session_attached}' 2>/dev/null || true; fi`
		stream, err := cli.StartWithOwner(ctx, approval.Operation{
			Host:            hostID,
			Endpoint:        endpoint,
			HostFingerprint: fingerprint,
			Kind:            "exec",
			Command:         cmd,
			Client:          tr(nil, "读取 tmux 会话列表"),
		}, owner)
		var out, errOut bytes.Buffer
		if err == nil {
			defer stream.Close()
			_, _, err = stream.Copy(&out, &errOut)
		}
		a.postUI(func() {
			if gen != a.epoch.Load() || !a.online || st.dismissed {
				return
			}
			// If an MFA prompt temporarily replaced the tmux dialog and then closed,
			// restore the tmux picker cleanly without clobbering any other active dialog.
			if a.prompt.tmux != st {
				if a.prompt.open {
					return
				}
				a.prompt = promptState{
					open:       true,
					host:       dialogHost,
					detached:   detached,
					tmux:       st,
					generation: gen,
				}
			}
			st.loading = false
			if err != nil {
				st.errMsg = connectionError(err)
				a.invalidateWindows()
				return
			}
			text := out.String()
			if strings.Contains(text, "NO_TMUX") {
				st.errMsg = tr(nil, "远端服务器未安装 tmux")
				a.invalidateWindows()
				return
			}
			st.sessions = parseTmuxSessions(text)
			a.invalidateWindows()
		})
	}()
	a.invalidateWindows()
}

func (a *app) tmuxDialogView(c *ui.Context) {
	st := a.prompt.tmux
	if st == nil {
		return
	}
	targetLabel := ""
	if st.target != nil {
		targetLabel = sessionDisplayName(c, st.target)
	}
	components.Dialog(c, &a.prompt.open, components.DialogOptions{
		Title:  tr(c, "tmux 会话管理"),
		Target: targetLabel,
		Width:  460,
	}, func() {
		if st.loading {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c).Size(16, 16)
				ui.Text(c, tr(c, "正在获取远端 tmux 会话…")).FontSize(12).TextColor(c.Theme().TextMuted)
			})
			return
		}
		if st.errMsg != "" {
			ui.Text(c, reviewText(st.errMsg)).FillWidth().FontSize(12).TextColor(c.Theme().Danger)
			return
		}
		if len(st.sessions) == 0 {
			ui.Text(c, tr(c, "当前服务器没有运行中的 tmux 会话，可在下方新建。")).FontSize(12).TextColor(c.Theme().TextMuted)
		} else {
			for _, item := range st.sessions {
				item := item
				c.Key("tmux:" + item.Name)
				ui.Row(c).FillWidth().Padding(8, 10).Gap(8).AlignItems(ui.Center).Radius(6).
					Background(c.Theme().Background).Border(1, c.Theme().Border).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, reviewText(item.Name)).FontSize(13).Bold().SingleLine()
						stateText := tr(c, "已分离")
						if item.Attached {
							stateText = tr(c, "已附着")
						}
						ui.Text(c, fmt.Sprintf(tr(c, "%d 个窗口 · %s"), item.Windows, stateText)).FontSize(11).TextColor(c.Theme().TextMuted)
					})
					if components.Button(c, tr(c, "附着"), components.ButtonOptions{Variant: components.Primary}).Clicked() {
						if st.target != nil && st.target.term != nil && !st.target.closed && validTmuxSessionName(item.Name) {
							st.target.term.Send([]byte("tmux attach-session -t " + shellSingleQuote(item.Name) + "\n"))
							a.activateTerminal(st.target, true)
						}
						st.dismissed = true
						a.dismissPrompt()
					}
				})
			}
		}
		ui.Divider(c)
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			input := ui.TextInput(c, &st.newName).Grow(1).MinWidth(0).Height(components.FormHeight).
				Placeholder(tr(c, "新建会话名称（可选）")).Label(tr(c, "新建 tmux 会话名称"))
			create := components.Button(c, tr(c, "新建会话")).Height(components.FormHeight).Clicked() || input.Submitted()
			if create && st.target != nil && st.target.term != nil && !st.target.closed {
				name := strings.TrimSpace(st.newName)
				if name != "" && !validTmuxSessionName(name) {
					st.errMsg = tr(nil, "会话名称不能包含控制字符")
					return
				}
				cmd := "tmux new-session\n"
				if name != "" {
					cmd = "tmux new-session -s " + shellSingleQuote(name) + "\n"
				}
				st.target.term.Send([]byte(cmd))
				a.activateTerminal(st.target, true)
				st.dismissed = true
				a.dismissPrompt()
			}
		})
	}, func() {
		if components.Button(c, tr(c, "关闭")).Height(components.FormHeight).Clicked() {
			st.dismissed = true
			a.dismissPrompt()
		}
	})
}

// --- Multi-Terminal Synchronized Broadcast Input ---

func (a *app) broadcastCount() int {
	n := 0
	for s := range a.broadcastSessions {
		if s != nil && !s.closed && a.hasSession(s) && s.term != nil {
			n++
		}
	}
	return n
}

func (a *app) isBroadcastMember(s *session) bool {
	return s != nil && a.broadcastSessions != nil && a.broadcastSessions[s]
}

func (a *app) isBroadcastActive(s *session) bool {
	return a.isBroadcastMember(s) && a.broadcastCount() >= 2
}

func (a *app) toggleBroadcastSession(s *session) {
	if s == nil || s.closed || !a.hasSession(s) {
		return
	}
	if a.broadcastSessions == nil {
		a.broadcastSessions = make(map[*session]bool)
	}
	if a.broadcastSessions[s] {
		delete(a.broadcastSessions, s)
	} else {
		a.broadcastSessions[s] = true
	}
	a.pruneBroadcastSessions()
	a.invalidateWindows()
}

func (a *app) toggleBroadcastAll() {
	if a.broadcastCount() >= 2 {
		a.stopBroadcast()
		return
	}
	if a.broadcastSessions == nil {
		a.broadcastSessions = make(map[*session]bool)
	}
	count := 0
	for _, s := range a.sessions {
		if s != nil && !s.closed && s.term != nil {
			a.broadcastSessions[s] = true
			count++
		}
	}
	if count < 2 {
		clear(a.broadcastSessions)
		a.status = tr(nil, "至少需要 2 个已打开的终端才能开启同步广播")
	}
	a.invalidateWindows()
}

func (a *app) removeBroadcastSession(s *session) {
	if a.broadcastSessions != nil && s != nil {
		delete(a.broadcastSessions, s)
		a.pruneBroadcastSessions()
	}
}

func (a *app) stopBroadcast() {
	if a.broadcastSessions != nil {
		clear(a.broadcastSessions)
	}
	a.invalidateWindows()
}

func (a *app) pruneBroadcastSessions() {
	for s := range a.broadcastSessions {
		if s == nil || s.closed || !a.hasSession(s) || s.term == nil {
			delete(a.broadcastSessions, s)
		}
	}
}

func (a *app) broadcastPeers(source *session) []*session {
	if !a.isBroadcastActive(source) {
		return nil
	}
	targets := make([]*session, 0, len(a.broadcastSessions))
	for s := range a.broadcastSessions {
		if s != nil && s != source && !s.closed && a.hasSession(s) && s.term != nil {
			targets = append(targets, s)
		}
	}
	return targets
}

// broadcastPaste sends an approved pasted string to all other broadcast peers
// using each terminal's thread-safe Paste encoder (works for SSH, Serial, Docker, and Local Shell).
func (a *app) broadcastPaste(source *session, text string) {
	if text == "" {
		return
	}
	for _, target := range a.broadcastPeers(source) {
		target.term.Paste(text)
	}
}

// broadcastKey encodes explicit user keyboard input on the UI thread and sends
// it to all other broadcast peers via term.Send — immune to VT auto-reply echo-bombs
// and completely race-free (all reads/writes stay on UI thread + MyGo's thread-safe Send).
func (a *app) broadcastKey(source *session, mods ui.Modifiers, key ui.Key) {
	peers := a.broadcastPeers(source)
	if len(peers) == 0 {
		return
	}
	seq := encodeBroadcastKey(mods, key)
	if len(seq) == 0 {
		return
	}
	for _, target := range peers {
		target.term.Send(seq)
	}
}

func encodeBroadcastKey(mods ui.Modifiers, key ui.Key) []byte {
	// Ignore Super (macOS Cmd) shortcuts so local app shortcuts never leak to peers.
	if mods&ui.Super != 0 {
		return nil
	}
	// Ctrl+A..Z -> 0x01..0x1A
	if mods == ui.Ctrl {
		s := strings.ToUpper(fmt.Sprint(key))
		if len(s) == 1 && s[0] >= 'A' && s[0] <= 'Z' {
			return []byte{s[0] - 'A' + 1}
		}
	}
	switch key {
	case ui.KeyEnter:
		return []byte{'\r'}
	case ui.KeyBackspace:
		return []byte{0x7f}
	case ui.KeyTab:
		if mods&ui.Shift != 0 {
			return []byte("\x1b[Z")
		}
		return []byte{'\t'}
	case ui.KeyEscape:
		return []byte{0x1b}
	case ui.KeySpace:
		return []byte{' '}
	case ui.KeyUp:
		return []byte("\x1b[A")
	case ui.KeyDown:
		return []byte("\x1b[B")
	case ui.KeyRight:
		return []byte("\x1b[C")
	case ui.KeyLeft:
		return []byte("\x1b[D")
	case ui.KeyHome:
		return []byte("\x1b[H")
	case ui.KeyEnd:
		return []byte("\x1b[F")
	case ui.KeyDelete:
		return []byte("\x1b[3~")
	}
	if mods == 0 || mods == ui.Shift {
		s := fmt.Sprint(key)
		if len(s) == 1 {
			ch := s[0]
			if ch >= 'a' && ch <= 'z' {
				if mods&ui.Shift != 0 {
					ch = ch - 'a' + 'A'
				}
				return []byte{ch}
			}
			if ch >= 'A' && ch <= 'Z' {
				if mods&ui.Shift == 0 {
					ch = ch - 'A' + 'a'
				}
				return []byte{ch}
			}
			if ch >= 0x20 && ch <= 0x7E {
				if mods&ui.Shift != 0 {
					shifted := map[byte]byte{
						'1': '!', '2': '@', '3': '#', '4': '$', '5': '%',
						'6': '^', '7': '&', '8': '*', '9': '(', '0': ')',
						'-': '_', '=': '+', '[': '{', ']': '}', '\\': '|',
						';': ':', '\'': '"', ',': '<', '.': '>', '/': '?', '`': '~',
					}
					if rep, ok := shifted[ch]; ok {
						ch = rep
					}
				}
				return []byte{ch}
			}
		}
	}
	return nil
}

func (a *app) sendBroadcastCommand(cmd string) {
	if cmd == "" {
		return
	}
	payload := []byte(cmd + "\r")
	for s := range a.broadcastSessions {
		if s != nil && !s.closed && a.hasSession(s) && s.term != nil {
			s.term.Send(payload)
		}
	}
}

func (a *app) broadcastBanner(c *ui.Context, s *session) {
	if !a.isBroadcastMember(s) {
		return
	}
	count := a.broadcastCount()
	bg := c.Theme().Warning.Alpha(0.18)
	var text string
	if count >= 2 {
		text = fmt.Sprintf(tr(c, "同步广播已开启（共 %d 个终端）· 按键与粘贴将同时发送到所有已选终端"), count)
	} else {
		text = tr(c, "已加入广播组 · 再加入至少 1 个终端后开始同步输入")
	}
	ui.Row(c).FillWidth().Padding(5, 10).Gap(8).AlignItems(ui.Center).Background(bg).Label(tr(c, "同步广播警告栏")).Children(func() {
		ui.Text(c, text).FontSize(12).Bold().TextColor(c.Theme().Warning).Grow(1)
		if components.Button(c, tr(c, "退出广播"), components.ButtonOptions{Variant: components.Quiet}).Height(24).Clicked() {
			a.toggleBroadcastSession(s)
		}
		if count >= 2 {
			if components.Button(c, tr(c, "全部停止"), components.ButtonOptions{Variant: components.Destructive}).Height(24).Clicked() {
				a.stopBroadcast()
			}
		}
	})
}
