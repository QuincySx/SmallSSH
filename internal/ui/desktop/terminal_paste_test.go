//go:build terminal_integration

package desktop

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

func TestPasteEncodingOfNewlines(t *testing.T) {
	recorder := newTerminalRecorder()
	term, err := terminal.New(terminal.Options{Conn: recorder, ClipboardRead: terminal.ClipboardDeny, NoClipboardWrite: true})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	for _, test := range []struct{ mode, want string }{
		{"", "one\rtwo\r"},
		{"\x1b[?2004h", "\x1b[200~one\ntwo\n\x1b[201~"},
		{"\x1b[?2004l\x1b[?1049h", "one\rtwo\r"},
		{"\x1b[?1049l", "one\rtwo\r"},
	} {
		term.Feed([]byte(test.mode))
		term.Paste("one\ntwo\n")
		expectTerminalInput(t, recorder, test.want)
	}
}

func TestTerminalPasteUsesNativePathOrConfirmsOnlyNewlines(t *testing.T) {
	s := &session{host: "test", name: "Web", requestID: "one"}
	s.target.Endpoint = "demo@192.0.2.8:22"
	a := &app{online: true, appTerminals: appTerminals{sessions: []*session{s}}}
	recorder := newTerminalRecorder()
	term, err := a.newWorkspaceTerminal(s, recorder)
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	s.term = term
	view := ui.NewTester(func(c *ui.Context) {
		a.nativeTerminal(c, s)
		a.promptForHost(c, dialogHostMain)
	}, 560, 450)
	paste := func(text string) {
		t.Helper()
		if err := view.Click("Terminal"); err != nil {
			t.Fatal(err)
		}
		view.SetClipboard(text)
		mods := ui.Ctrl | ui.Shift
		if runtime.GOOS == "darwin" {
			mods = ui.Super
		}
		view.Key(mods, ui.KeyV)
		view.Frame()
	}
	for _, test := range []struct{ mode, text, want string }{
		{"", "hello 中文", "hello 中文"},
		{"\x1b[?2004h", "one\ntwo\n", "\x1b[200~one\ntwo\n\x1b[201~"},
		{"\x1b[?2004l\x1b[?1049h", "one\ntwo", "one\rtwo"},
	} {
		term.Feed([]byte(test.mode))
		paste(test.text)
		if a.prompt.open {
			t.Fatal("unnecessary prompt", test.mode, view.Texts())
		}
		expectTerminalInput(t, recorder, test.want)
	}
	term.Feed([]byte("\x1b[?1049l"))
	paste("synthetic content\r\n")
	if !a.prompt.open || !view.HasText(s.target.Endpoint) || !view.HasText("共 1 行，末尾有换行") || view.HasText("synthetic content") {
		t.Fatal("incorrect target, line count, or clipboard disclosure", view.Texts())
	}
	view.Key(0, ui.KeyEscape)
	if a.prompt.open || recorder.take() != "" {
		t.Fatal("cancelled paste sent input")
	}
	paste("one\ntwo")
	if !a.prompt.open || !view.HasText("共 2 行") {
		t.Fatal(view.Texts())
	}
	view.SetClipboard("unreviewed\n")
	view.Key(0, ui.KeyEnter)
	if a.prompt.open {
		t.Fatal("Enter did not confirm paste", view.Texts())
	}
	expectTerminalInput(t, recorder, "one\rtwo")
	paste("wrong terminal\r")
	s.requestID = "two"
	if err := view.Click("确认粘贴"); err != nil {
		t.Fatal(err)
	}
	if recorder.take() != "" || a.status != "目标终端已变化，未粘贴。" {
		t.Fatal("reconnection received an old paste", a.status)
	}
	paste("remember\n")
	if err := view.Click("此终端后续粘贴不再询问"); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("确认粘贴"); err != nil {
		t.Fatal(err)
	}
	expectTerminalInput(t, recorder, "remember\r")
	paste("again\n")
	expectTerminalInput(t, recorder, "again\r")
	if a.prompt.open {
		t.Fatal("ignored the session preference")
	}
}

func TestTerminalPasteReviewEndsWithTerminal(t *testing.T) {
	for _, action := range []string{"close", "lock", "reconnect"} {
		t.Run(action, func(t *testing.T) {
			s := &session{host: "test"}
			a := &app{online: true, appTerminals: appTerminals{sessions: []*session{s}}}
			recorder := newTerminalRecorder()
			term, err := a.newWorkspaceTerminal(s, recorder)
			if err != nil {
				t.Fatal(err)
			}
			s.term = term
			defer term.Close()
			a.reviewTerminalPaste(s, []byte("old\n"), func(bool) {})
			view := ui.NewTester(a.promptView, 560, 440)
			switch action {
			case "close":
				a.closeSessionAt(0)
			case "lock":
				a.lock()
			case "reconnect":
				next := newTerminalRecorder()
				s.term, err = a.newWorkspaceTerminal(s, next)
				if err != nil {
					t.Fatal(err)
				}
				defer s.term.Close()
				if err := view.Click("确认粘贴"); err != nil || next.take() != "" {
					t.Fatal("stale prompt wrote to replacement", err)
				}
			}
			if a.prompt.open || a.prompt.paste != nil || a.prompt.confirm != nil || recorder.take() != "" {
				t.Fatal("terminal retained or sent a stale paste")
			}
		})
	}
}

func TestTerminalPasteModeWithScrollback(t *testing.T) {
	term, err := terminal.New(terminal.Options{Conn: newTerminalRecorder(), Scrollback: 32 << 20, ClipboardRead: terminal.ClipboardDeny, NoClipboardWrite: true})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	term.Feed([]byte(strings.Repeat("synthetic terminal text with some scrollback\r\n", 15000)))
	term.Feed([]byte("\x1b[?2004h"))
	start := time.Now()
	if !handlesMultilinePaste(term.Snapshot()) {
		t.Fatal("bracketed paste missed when scrollback was populated")
	}
	t.Logf("mode check with scrollback took %v", time.Since(start))
	if handlesMultilinePaste([]byte("output\x1b[?2004h")) {
		t.Fatal("screen content was mistaken for a mode header")
	}
}
