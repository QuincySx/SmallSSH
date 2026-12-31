package desktop

import (
	"bytes"
	"fmt"
	"io"
	"runtime"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/approval"
)

// A tab may reconnect in place. A command or paste under review belongs to
// the original terminal instance and its selected route.
type terminalDestination struct {
	session *session
	term    *terminal.Terminal
	request string
	target  approval.Operation
}

func destinationOf(s *session) terminalDestination {
	if s == nil {
		return terminalDestination{}
	}
	return terminalDestination{s, s.term, s.requestID, s.target}
}

func terminalTargetLabel(s *session) string {
	label := sessionDisplayName(nil, s)
	if s.target.Endpoint != "" {
		label += " · " + s.target.Endpoint
	}
	return reviewText(label)
}

type terminalPasteReview struct {
	target   *session
	remember bool
}

func (a *app) newWorkspaceTerminal(s *session, conn io.ReadWriteCloser) (*terminal.Terminal, error) {
	light, dark := workspaceTerminalColors()
	var term *terminal.Terminal
	var err error
	// The preference belongs to this terminal, not its host or next login.
	var direct bool
	term, err = terminal.New(terminal.Options{
		Conn: conn, Theme: light, DarkTheme: dark, Padding: workspaceTerminalPadding(),
		ShellIntegration: conn == nil,
		Scrollback:       32 << 20, OptionAsAlt: true,
		CopyOnSelect:     a.terminalCopyOnSelect(),
		ClipboardRead:    a.terminalClipboardRead(),
		NoClipboardWrite: !a.behavior.TerminalOSC52Write,
		OnSearch: func(st terminal.SearchStatus) {
			if s.term == term {
				s.searchStatus = st
				a.invalidateWindows()
			}
		},
		OnKey: func(mods ui.Modifiers, key ui.Key) bool {
			if !a.online || s.term != term || !a.hasSession(s) {
				return false
			}
			if key == ui.KeyF {
				if (runtime.GOOS == "darwin" && mods == ui.Super) || (runtime.GOOS != "darwin" && mods == ui.Ctrl|ui.Shift) {
					a.openTerminalSearch(s)
					return true
				}
			}
			if key == ui.KeyEscape && mods == 0 && s.searchOpen {
				a.closeTerminalSearch(s)
				return true
			}
			a.broadcastKey(s, mods, key)
			return false
		},
		OnPaste: func(data transfer.Data) bool {
			if !a.online || s.closed || s.term != term || !a.hasSession(s) {
				return true
			}
			text, _ := data.Read(transfer.Text)
			if direct {
				a.broadcastPaste(s, string(text))
				return false
			}
			if !bytes.ContainsAny(text, "\r\n") || handlesMultilinePaste(term.Snapshot()) {
				a.broadcastPaste(s, string(text))
				return false
			}
			a.reviewTerminalPaste(s, text, func(remember bool) { direct = remember })
			return true
		},
	})
	return term, err
}

// MyGo's VT snapshot starts with the active DEC private modes. Only inspect
// that header, never terminal output, titles, paths or scrollback. Leave
// bracketed paste, alternate screens and native clipboard offers to MyGo.
func handlesMultilinePaste(snapshot []byte) bool {
	for bytes.HasPrefix(snapshot, []byte("\x1b[?")) {
		snapshot = snapshot[3:]
		i := bytes.IndexAny(snapshot, "hl")
		if i < 0 {
			break
		}
		switch string(snapshot[:i+1]) {
		case "2004h", "1049h", "1047h", "47h", "5522h":
			return true
		}
		snapshot = snapshot[i+1:]
	}
	return false
}

func (a *app) reviewTerminalPaste(s *session, text []byte, remember func(bool)) {
	if len(text) == 0 || a.prompt.open || a.departure != nil {
		return
	}
	lines := bytes.Count(text, []byte("\n")) + bytes.Count(text, []byte("\r")) - bytes.Count(text, []byte("\r\n"))
	var message string
	if last := text[len(text)-1]; last == '\r' || last == '\n' {
		message = fmt.Sprintf(tr(nil, "共 %d 行，末尾有换行。粘贴后命令可能立即执行。"), lines)
	} else {
		message = fmt.Sprintf(tr(nil, "共 %d 行。换行可能让终端直接执行前面的命令。"), lines+1)
	}
	dest := destinationOf(s)
	review := &terminalPasteReview{target: s}
	payload := string(text)
	a.ask(tr(nil, "粘贴到终端？"), terminalTargetLabel(s), message, "", "", tr(nil, "确认粘贴"), func(string) {
		if !a.hasSession(s) || s.closed || dest.term == nil || dest != destinationOf(s) {
			a.status = tr(nil, "目标终端已变化，未粘贴。")
			return
		}
		select {
		case <-dest.term.Done():
			a.status = tr(nil, "终端已断开，请重新连接")
			return
		default:
		}
		remember(review.remember)
		// Paste the exact reviewed text through the terminal's current encoder.
		dest.term.Paste(payload)
		a.broadcastPaste(s, payload)
	})
	a.prompt.paste = review
	a.prompt.host, a.prompt.detached = dialogHostMain, false
}

func (a *app) cancelTerminalPaste(s *session) {
	if p := a.prompt.paste; p != nil && p.target == s {
		a.dismissPrompt()
	}
}
