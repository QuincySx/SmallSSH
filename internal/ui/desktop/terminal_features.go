package desktop

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"sshclient/internal/shared/client"
	"sshclient/internal/ui/desktop/components"
)

const maxAutoReconnectAttempts = 5

var autoReconnectBackoffs = []time.Duration{
	2 * time.Second,
	4 * time.Second,
	8 * time.Second,
	15 * time.Second,
	30 * time.Second,
}

func terminalFindKey() string { return terminalFindKeyFor(runtime.GOOS) }

func terminalFindKeyFor(goos string) string {
	if goos == "darwin" {
		return "Cmd+F"
	}
	return "Ctrl+Shift+F"
}

func (a *app) terminalCopyOnSelect() terminal.CopyOnSelect {
	if a.behavior.TerminalCopyOnSelect {
		return terminal.CopyOnSelectClipboard
	}
	return terminal.CopyOnSelectNone
}

func (a *app) terminalClipboardRead() terminal.ClipboardAccess {
	if a.behavior.TerminalOSC52Read == "ask" {
		return terminal.ClipboardAsk
	}
	return terminal.ClipboardDeny
}

func (a *app) applyTerminalBehavior(next behaviorPreferences) error {
	if next.TerminalOSC52Read != "ask" {
		next.TerminalOSC52Read = "deny"
	}
	var err error
	if a.dir != "" {
		err = a.applyBehaviorPreferences(next)
	} else {
		a.behavior = next
	}
	if err != nil {
		a.status = err.Error()
		return err
	}
	mode := a.terminalCopyOnSelect()
	for _, s := range a.sessions {
		if s != nil && s.term != nil {
			s.term.SetCopyOnSelect(mode)
		}
	}
	return nil
}

func (a *app) openTerminalSearch(s *session) {
	if s == nil {
		s = a.currentTerminal()
	}
	if s == nil || s.term == nil || !a.hasSession(s) {
		return
	}
	s.searchOpen = true
	s.searchFocus = true
	if s.searchQuery != "" {
		s.term.Search(s.searchQuery)
		s.searchLastSent = s.searchQuery
		s.searchStatus = s.term.SearchStatus()
	}
	a.invalidateWindows()
}

func (a *app) closeTerminalSearch(s *session) {
	if s == nil || !s.searchOpen {
		return
	}
	s.searchOpen = false
	s.searchFocus = false
	s.searchLastSent = ""
	s.searchStatus = terminal.SearchStatus{}
	if s.term != nil {
		s.term.EndSearch()
	}
	if s == a.currentTerminal() {
		a.contentFocus = true
	}
	a.invalidateWindows()
}

func (a *app) terminalSearchBar(c *ui.Context, s *session) {
	if s == nil || !s.searchOpen || s.term == nil {
		return
	}
	bar := ui.Row(c).FillWidth().Padding(6, 10).Gap(6).AlignItems(ui.Center).
		Background(c.Theme().Surface).Label(tr(c, "终端查找栏"))
	bar.Children(func() {
		input := ui.TextInput(c, &s.searchQuery).Width(220).MinWidth(120).Height(28).
			Placeholder(tr(c, "查找终端内容")).Label(tr(c, "终端查找输入"))
		if s.searchFocus {
			input.Focus()
			s.searchFocus = false
		}
		if s.searchQuery != s.searchLastSent {
			s.term.Search(s.searchQuery)
			s.searchLastSent = s.searchQuery
			s.searchStatus = s.term.SearchStatus()
		}
		if bar.Shortcut(ui.Shift, ui.KeyEnter) {
			if s.searchQuery != "" {
				s.term.SearchPrevious()
				s.searchStatus = s.term.SearchStatus()
			}
		} else if input.Submitted() {
			if s.searchQuery != "" {
				s.term.SearchNext()
				s.searchStatus = s.term.SearchStatus()
			}
		}
		if bar.Shortcut(0, ui.KeyEscape) {
			a.closeTerminalSearch(s)
			return
		}

		status := s.searchStatus
		if s.searchQuery != "" {
			var label string
			switch {
			case status.Total > 0:
				label = fmt.Sprintf("%d / %d", status.Selected, status.Total)
			case status.Searching:
				label = tr(c, "搜索中…")
			default:
				label = tr(c, "无匹配")
			}
			ui.Text(c, label).FontSize(12).TextColor(c.Theme().TextMuted).SingleLine().Label(tr(c, "终端查找结果"))
		}

		hasMatches := status.Total > 0
		if components.Button(c, tr(c, "上一个"), components.ButtonOptions{Variant: components.Quiet, Disabled: !hasMatches}).
			Height(26).Label(tr(c, "上一个匹配")).Clicked() {
			s.term.SearchPrevious()
			s.searchStatus = s.term.SearchStatus()
		}
		if components.Button(c, tr(c, "下一个"), components.ButtonOptions{Variant: components.Quiet, Disabled: !hasMatches}).
			Height(26).Label(tr(c, "下一个匹配")).Clicked() {
			s.term.SearchNext()
			s.searchStatus = s.term.SearchStatus()
		}
		ui.Spacer(c).Grow(1)
		if components.SVGButton(c, components.CloseIcon, tr(c, "关闭终端查找"), "").Clicked() {
			a.closeTerminalSearch(s)
		}
	})
}

func (a *app) cancelAutoReconnect(s *session, stop bool) {
	if s == nil {
		return
	}
	if s.autoReconnectCancel != nil {
		s.autoReconnectCancel()
		s.autoReconnectCancel = nil
	}
	s.autoReconnectNext = time.Time{}
	s.autoReconnectBusy = false
	if stop {
		s.autoReconnectStopped = true
	}
}

func (a *app) cancelAllAutoReconnects() {
	for _, s := range a.sessions {
		a.cancelAutoReconnect(s, true)
	}
}

func isNonRetryableReconnectError(err error) bool {
	if err == nil {
		return false
	}
	if isHostKeyMismatch(err) || errors.Is(err, context.Canceled) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, token := range []string{
		"unable to authenticate",
		"permission denied",
		"authentication failed",
		"auth failed",
		"locked",
		"vault is locked",
		"not unlocked",
		"host key",
		"revoked",
		"disabled",
		"unauthorized",
	} {
		if strings.Contains(msg, token) {
			return true
		}
	}
	return false
}

func autoReconnectDelay(attempt int) time.Duration {
	if attempt <= 0 {
		return autoReconnectBackoffs[0]
	}
	if attempt-1 < len(autoReconnectBackoffs) {
		return autoReconnectBackoffs[attempt-1]
	}
	return autoReconnectBackoffs[len(autoReconnectBackoffs)-1]
}

func (a *app) scheduleAutoReconnect(s *session) {
	if s == nil || !a.online || !a.hasSession(s) || !s.closed || s.autoReconnectStopped {
		return
	}
	if !a.behavior.TerminalAutoReconnect || s.host == "" || s.connectionMismatch || s.target.Kind == "docker-terminal" {
		return
	}
	if s.autoReconnectAttempt >= maxAutoReconnectAttempts {
		s.autoReconnectStopped = true
		return
	}
	a.cancelAutoReconnect(s, false)
	s.autoReconnectAttempt++
	attempt := s.autoReconnectAttempt
	delay := autoReconnectDelay(attempt)
	deadline := time.Now().Add(delay)
	s.autoReconnectNext = deadline

	baseCtx := a.operationContext()
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(baseCtx)
	s.autoReconnectCancel = cancel
	gen := a.epoch.Load()

	go func() {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				if now.Before(deadline) {
					a.postUI(func() {
						if gen == a.epoch.Load() && a.hasSession(s) && s.closed {
							a.invalidateWindows()
						}
					})
					continue
				}
				a.postUI(func() {
					if gen != a.epoch.Load() || !a.online || !a.hasSession(s) || !s.closed || s.autoReconnectStopped {
						return
					}
					a.runAutoReconnectAttempt(s, attempt)
				})
				return
			}
		}
	}()
}

func (a *app) runAutoReconnectAttempt(s *session, attempt int) {
	if s == nil || !a.online || !a.hasSession(s) || !s.closed || s.autoReconnectStopped {
		return
	}
	owner, err := a.unlockedOwner()
	if err != nil {
		a.cancelAutoReconnect(s, true)
		return
	}
	if a.connecting[s.host] != nil {
		// Another connect is in flight for the same host; retry on the next tick.
		s.autoReconnectAttempt = max(0, attempt-1)
		a.scheduleAutoReconnect(s)
		return
	}
	ctx, cancel := context.WithCancel(client.WithAuthChallenge(client.WithRoute(a.operationContext(), s.host, s.target.Route), a.promptSSHAuthChallenge(s.host)))
	if a.connecting == nil {
		a.connecting = map[string]context.CancelFunc{}
	}
	a.connecting[s.host] = cancel
	s.autoReconnectCancel = cancel
	s.autoReconnectNext = time.Time{}
	s.autoReconnectBusy = true
	s.autoReconnectError = ""
	gen, cli := a.epoch.Load(), a.client
	a.invalidateWindows()

	go func() {
		stream, err := cli.ConnectWithOwner(ctx, s.host, owner)
		a.postUI(func() {
			if gen != a.epoch.Load() || !a.online {
				cancel()
				if stream != nil {
					stream.Close()
				}
				return
			}
			delete(a.connecting, s.host)
			defer a.openNextShell(s.host)
			if !a.hasSession(s) || !s.closed {
				cancel()
				if stream != nil {
					stream.Close()
				}
				return
			}
			s.autoReconnectBusy = false
			s.autoReconnectCancel = nil
			if err != nil {
				cancel()
				if errors.Is(err, context.Canceled) || s.autoReconnectStopped {
					return
				}
				s.autoReconnectError = connectionError(err)
				if isNonRetryableReconnectError(err) || attempt >= maxAutoReconnectAttempts {
					s.autoReconnectStopped = true
					a.invalidateWindows()
					return
				}
				a.scheduleAutoReconnect(s)
				a.invalidateWindows()
				return
			}
			focused := a.workspaceTerminalSelected(s) && a.page == 1
			s.autoReconnectAttempt = 0
			s.autoReconnectError = ""
			s.autoReconnectStopped = false
			attached := a.attachTerminalInGroup(stream, s.host, cancel, false, s.group, s)
			if attached != nil && focused {
				a.activateTerminal(attached, true)
			}
			a.invalidateWindows()
		})
	}()
}

func (a *app) disconnectedTerminalBanner(c *ui.Context, s *session) {
	ui.Row(c).FillWidth().Padding(5, 10).Gap(10).AlignItems(ui.Center).
		Background(c.Theme().Surface).Children(func() {
		switch {
		case s.autoReconnectBusy:
			ui.Text(c, fmt.Sprintf(tr(c, "连接已断开 · 正在自动重连（第 %d/%d 次）…"), s.autoReconnectAttempt, maxAutoReconnectAttempts)).
				FontSize(12).TextColor(c.Theme().TextMuted).Grow(1)
			if components.Button(c, tr(c, "取消自动重连"), components.ButtonOptions{Variant: components.Quiet}).Clicked() {
				a.cancelAutoReconnect(s, true)
			}
		case s.autoReconnectCancel != nil && !s.autoReconnectNext.IsZero():
			secs := max(1, int(time.Until(s.autoReconnectNext).Seconds()+0.9))
			ui.Text(c, fmt.Sprintf(tr(c, "连接已断开 · %d 秒后自动重连（第 %d/%d 次）"), secs, s.autoReconnectAttempt, maxAutoReconnectAttempts)).
				FontSize(12).TextColor(c.Theme().TextMuted).Grow(1)
			if components.Button(c, tr(c, "取消自动重连"), components.ButtonOptions{Variant: components.Quiet}).Clicked() {
				a.cancelAutoReconnect(s, true)
			}
			if components.Button(c, tr(c, "立即重连")).Disabled(a.connecting[s.host] != nil).Clicked() {
				a.cancelAutoReconnect(s, true)
				a.reconnectTerminal(s)
			}
		default:
			msg := tr(c, "连接已断开")
			if s.autoReconnectError != "" {
				msg = tr(c, "连接已断开 · ") + reviewText(s.autoReconnectError)
			}
			ui.Text(c, msg).FontSize(12).TextColor(c.Theme().TextMuted).Grow(1)
			if components.Button(c, tr(c, "重新连接")).Disabled(a.connecting[s.host] != nil).Clicked() {
				a.cancelAutoReconnect(s, true)
				a.reconnectTerminal(s)
			}
		}
	})
}

func (a *app) terminalSettingsGroup(c *ui.Context) {
	settingsGroup(c).Padding(8, 16, 12, 16).Label(tr(c, "终端与剪贴板设置")).Children(func() {
		settingsParameter(c, tr(c, "断线自动重连"), func() {
			enabled := a.behavior.TerminalAutoReconnect
			if ui.Switch(c, &enabled).Label(tr(c, "终端断线自动重连开关")).Shrink(0).Changed() {
				next := a.behavior
				next.TerminalAutoReconnect = enabled
				_ = a.applyTerminalBehavior(next)
			}
		})
		settingsParameter(c, tr(c, "选中即复制"), func() {
			enabled := a.behavior.TerminalCopyOnSelect
			if ui.Switch(c, &enabled).Label(tr(c, "终端选中即复制开关")).Shrink(0).Changed() {
				next := a.behavior
				next.TerminalCopyOnSelect = enabled
				_ = a.applyTerminalBehavior(next)
			}
		})
		settingsParameter(c, tr(c, "允许远端写入剪贴板 (OSC 52)"), func() {
			enabled := a.behavior.TerminalOSC52Write
			if ui.Switch(c, &enabled).Label(tr(c, "远端剪贴板写入开关")).Shrink(0).Changed() {
				next := a.behavior
				next.TerminalOSC52Write = enabled
				_ = a.applyTerminalBehavior(next)
			}
		})
		settingsParameter(c, tr(c, "远端读取剪贴板 (OSC 52)"), func() {
			mode := 0
			if a.behavior.TerminalOSC52Read == "ask" {
				mode = 1
			}
			if components.Segmented(c, &mode, tr(c, "拒绝"), tr(c, "每次询问")).Height(32).Label(tr(c, "远端剪贴板读取策略")).Changed() {
				next := a.behavior
				if mode == 1 {
					next.TerminalOSC52Read = "ask"
				} else {
					next.TerminalOSC52Read = "deny"
				}
				_ = a.applyTerminalBehavior(next)
			}
		})
		ui.Text(c, tr(c, "剪贴板读写权限相互独立，修改后对新打开的终端生效；自动重连仅在网络异常断开时尝试。")).
			FillWidth().FontSize(12).TextColor(c.Theme().TextMuted)
	})
}
