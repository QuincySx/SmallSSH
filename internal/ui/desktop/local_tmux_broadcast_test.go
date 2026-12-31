package desktop

import (
	"bytes"
	"io"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/ui/desktop/components"
)

func TestParseTmuxSessionsAndQuote(t *testing.T) {
	raw := "main\t3\t1\nwork-2\t1\t0\nevil\x03id\r#\t1\t0\n\ninvalid-line\n"
	sessions := parseTmuxSessions(raw)
	if len(sessions) != 2 {
		t.Fatalf("got %d tmux sessions, want 2 (control-char session must be dropped): %+v", len(sessions), sessions)
	}
	if validTmuxSessionName("foo\x03bar") || validTmuxSessionName("foo\x1bbar") {
		t.Fatal("validTmuxSessionName must reject control characters")
	}
	if sessions[0].Name != "main" || sessions[0].Windows != 3 || !sessions[0].Attached {
		t.Fatalf("unexpected session 0: %+v", sessions[0])
	}
	if sessions[1].Name != "work-2" || sessions[1].Windows != 1 || sessions[1].Attached {
		t.Fatalf("unexpected session 1: %+v", sessions[1])
	}
	if got := shellSingleQuote("a'b"); got != `'a'\''b'` {
		t.Fatalf("shellSingleQuote = %q", got)
	}
}

func TestBroadcastInputFansOutAndShowsWarningBanner(t *testing.T) {
	r1, w1 := io.Pipe()
	r2, w2 := io.Pipe()
	defer r1.Close()
	defer w1.Close()
	defer r2.Close()
	defer w2.Close()

	var buf1, buf2 bytes.Buffer
	c1 := &recordingConn{r: r1, w: &buf1}
	c2 := &recordingConn{r: r2, w: &buf2}

	a := &app{online: true, page: 1}
	s1 := &session{host: "h1", name: "Host 1"}
	s2 := &session{host: "h2", name: "Host 2"}
	t1, err := a.newWorkspaceTerminal(s1, c1)
	if err != nil {
		t.Fatal(err)
	}
	defer t1.Close()
	t2, err := a.newWorkspaceTerminal(s2, c2)
	if err != nil {
		t.Fatal(err)
	}
	defer t2.Close()
	s1.term, s2.term = t1, t2
	a.sessions = []*session{s1, s2}
	a.active = 0

	// Enable broadcast across both terminals.
	a.toggleBroadcastAll()
	if !a.isBroadcastActive(s1) || !a.isBroadcastActive(s2) {
		t.Fatal("expected both terminals to be in active broadcast")
	}

	// Render sessionTerminal and verify unmistakable warning banner appears.
	tt := ui.NewTester(func(c *ui.Context) {
		components.ApplyTheme(c, false)
		ui.Column(c).Fill().Children(func() { a.sessionTerminal(c, s1) })
	}, 800, 480)
	if _, ok := tt.Find("同步广播警告栏"); !ok {
		t.Fatal("broadcast warning banner did not render")
	}

	// Send keystroke through broadcastKey on UI thread and verify fan-out via term.Send (zero races).
	a.broadcastKey(s1, 0, ui.KeyU)
	a.broadcastKey(s1, 0, ui.KeyEnter)
	a.broadcastPaste(s1, "uptime\n")
	// Give terminal input goroutines a moment to flush to recordingConn.
	for i := 0; i < 40 && !bytes.Contains(c2.Bytes(), []byte("uptime")); i++ {
		tt.Frame()
	}
	if !bytes.Contains(c2.Bytes(), []byte("uptime")) {
		t.Fatalf("broadcast did not reach s2: buf2=%q", string(c2.Bytes()))
	}

	// Stopping broadcast halts fan-out.
	if err := tt.Click("全部停止"); err != nil {
		t.Fatal(err)
	}
	if a.broadcastCount() != 0 {
		t.Fatal("stopBroadcast did not clear broadcast sessions")
	}
	before := len(c2.Bytes())
	a.broadcastPaste(s1, "id\n")
	tt.Frame()
	if len(c2.Bytes()) != before {
		t.Fatalf("broadcast still wrote to s2 after stop: %q", string(c2.Bytes()))
	}
}

func TestSerialDialogRendersCleanly(t *testing.T) {
	a := &app{online: true, page: 1}
	a.openSerialDialog()
	if !a.prompt.open || a.prompt.serial == nil {
		t.Fatal("openSerialDialog did not open modal")
	}
	tt := ui.NewTester(func(c *ui.Context) {
		components.ApplyTheme(c, false)
		a.promptForHost(c, dialogHostMain)
	}, 820, 640)
	if !tt.HasText("串口终端") || !tt.HasText("连接串口") {
		t.Fatal("serial dialog missing expected controls")
	}
}

type recordingConn struct {
	r  io.ReadCloser
	mu sync.Mutex
	w  *bytes.Buffer
}

func (c *recordingConn) Read(p []byte) (int, error) { return c.r.Read(p) }
func (c *recordingConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.w.Write(p)
}
func (c *recordingConn) Bytes() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.w.Bytes()...)
}
func (c *recordingConn) Close() error { return c.r.Close() }
