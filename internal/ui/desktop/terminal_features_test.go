package desktop

import (
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"sshclient/internal/ui/desktop/components"
)

func TestTerminalFindKeyFollowsPlatformWithoutBareCtrlF(t *testing.T) {
	if got := terminalFindKeyFor("darwin"); got != "Cmd+F" {
		t.Fatalf("darwin find key = %q, want Cmd+F", got)
	}
	for _, goos := range []string{"linux", "windows"} {
		if got := terminalFindKeyFor(goos); got != "Ctrl+Shift+F" {
			t.Fatalf("%s find key = %q, want Ctrl+Shift+F", goos, got)
		}
	}
}

func TestTerminalSettingsKeepOSC52ReadAndWriteIndependent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	a := &app{dir: dir, page: 4}
	a.loadBehavior()
	if a.behavior.TerminalCopyOnSelect || a.behavior.TerminalOSC52Write || (a.behavior.TerminalOSC52Read != "" && a.behavior.TerminalOSC52Read != "deny") || a.behavior.TerminalAutoReconnect {
		t.Fatalf("unexpected default terminal behavior: %+v", a.behavior)
	}
	if a.terminalCopyOnSelect() != terminal.CopyOnSelectNone || a.terminalClipboardRead() != terminal.ClipboardDeny {
		t.Fatal("default terminal clipboard/select policy is not maximally safe")
	}

	tt := settingsTester(a, 900, 1000)
	if node, ok := tt.Find("远端剪贴板写入开关"); !ok {
		t.Fatal("OSC 52 switch not found")
	} else if node.Y+node.H > 1000 {
		t.Fatalf("OSC 52 switch out of viewport: %+v", node)
	}
	if err := tt.Click("远端剪贴板写入开关"); err != nil {
		t.Fatal(err)
	}
	if !a.behavior.TerminalOSC52Write {
		t.Fatalf("expected OSC 52 write switch to enable write (status=%q)", a.status)
	}
	if a.behavior.TerminalOSC52Read != "deny" || a.terminalClipboardRead() != terminal.ClipboardDeny {
		t.Fatal("enabling OSC 52 write implicitly enabled clipboard read")
	}
	if err := tt.Click("终端选中即复制开关"); err != nil {
		t.Fatal(err)
	}
	if !a.behavior.TerminalCopyOnSelect || a.terminalCopyOnSelect() != terminal.CopyOnSelectClipboard {
		t.Fatal("copy-on-select switch did not update preference")
	}
	if err := tt.Click("终端断线自动重连开关"); err != nil {
		t.Fatal(err)
	}
	if !a.behavior.TerminalAutoReconnect {
		t.Fatal("auto-reconnect switch did not update preference")
	}
	if err := tt.Click("每次询问"); err != nil {
		t.Fatal(err)
	}
	if a.behavior.TerminalOSC52Read != "ask" || a.terminalClipboardRead() != terminal.ClipboardAsk {
		t.Fatal("OSC 52 read mode did not switch to ask")
	}

	// Reload from disk to verify persistence.
	b := &app{dir: dir}
	b.loadBehavior()
	if !b.behavior.TerminalAutoReconnect || !b.behavior.TerminalCopyOnSelect || !b.behavior.TerminalOSC52Write || b.behavior.TerminalOSC52Read != "ask" {
		t.Fatalf("reloaded terminal behavior mismatch: %+v", b.behavior)
	}
}

func TestAutoReconnectErrorClassificationAndBackoff(t *testing.T) {
	if isNonRetryableReconnectError(errors.New("dial tcp 10.0.0.2:22: i/o timeout")) {
		t.Fatal("network timeout should remain retryable")
	}
	for _, msg := range []string{
		"ssh: unable to authenticate",
		"Permission denied (publickey)",
		"vault is locked",
		"host key mismatch",
	} {
		if !isNonRetryableReconnectError(errors.New(msg)) {
			t.Fatalf("expected %q to stop auto-reconnect", msg)
		}
	}
	if autoReconnectDelay(1) != 2*time.Second || autoReconnectDelay(5) != 30*time.Second || autoReconnectDelay(99) != 30*time.Second {
		t.Fatalf("unexpected backoff sequence: %v %v %v", autoReconnectDelay(1), autoReconnectDelay(5), autoReconnectDelay(99))
	}
}

func TestTerminalSearchBarOpenNavigateAndClose(t *testing.T) {
	r, w := io.Pipe()
	defer r.Close()
	defer w.Close()
	a := &app{online: true, page: 1}
	s := &session{host: "demo", name: "demo"}
	term, err := a.newWorkspaceTerminal(s, fakeReadWriteCloser{r, w})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	s.term = term
	a.sessions = []*session{s}
	a.active = 0

	_, _ = w.Write([]byte("alpha line\r\nbeta target\r\ngamma target\r\n"))
	time.Sleep(40 * time.Millisecond)

	a.openTerminalSearch(s)
	if !s.searchOpen {
		t.Fatal("openTerminalSearch did not open search bar")
	}

	tt := ui.NewTester(func(c *ui.Context) {
		components.ApplyTheme(c, false)
		ui.Column(c).Fill().Children(func() { a.sessionTerminal(c, s) })
	}, 800, 500)
	if _, ok := tt.Find("终端查找栏"); !ok {
		t.Fatal("search bar did not render")
	}
	if err := tt.Click("终端查找输入"); err != nil {
		t.Fatal(err)
	}
	tt.Type("target")
	if s.searchLastSent != "target" {
		t.Fatalf("search query was not sent to terminal: %q", s.searchLastSent)
	}
	if err := tt.Click("关闭终端查找"); err != nil {
		t.Fatal(err)
	}
	if s.searchOpen {
		t.Fatal("clicking close did not close search bar")
	}
}

type fakeReadWriteCloser struct {
	r *io.PipeReader
	w *io.PipeWriter
}

func (f fakeReadWriteCloser) Read(p []byte) (int, error)  { return f.r.Read(p) }
func (f fakeReadWriteCloser) Write(p []byte) (int, error) { return f.w.Write(p) }
func (f fakeReadWriteCloser) Close() error {
	_ = f.w.Close()
	return f.r.Close()
}
