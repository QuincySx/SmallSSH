//go:build preview_qa && terminal_integration

package desktop

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"sshclient/internal/model/monitor"
	"sshclient/internal/model/snippet"
)

// Exercise the modal and the underlying workspace using in-memory PTYs.
func TestCommandDialogAtTerminal(t *testing.T) {
	a := &app{online: true, page: 1}
	recorders := make([]*terminalRecorder, 0, 2)
	for i, host := range []string{"web-01", "web-02"} {
		rec := newTerminalRecorder()
		term, err := terminal.New(terminal.Options{Conn: rec, ClipboardRead: terminal.ClipboardDeny, NoClipboardWrite: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { term.Close() })
		version := []string{"24.04.1", "22.04.5"}[i]
		s := &session{host: host, name: host, term: term, stats: &monitor.Stats{Inventory: &monitor.Inventory{OSID: "ubuntu", OSVersion: version}}}
		a.sessions = append(a.sessions, s)
		recorders = append(recorders, rec)
		term.Feed([]byte("ops@" + host + ":~$ "))
	}
	a.ensureTerminalGroups()
	tt := ui.NewTester(a.view, 960, 660)
	terminalBounds, ok := tt.Find("Terminal")
	if !ok || terminalBounds.H <= 0 {
		t.Fatal("missing terminal", terminalBounds)
	}
	open := func() {
		a.runSnippetFor(serviceCommandPreview(), a.sessions[0])
		tt.Frame()
	}
	open()
	dialog, shown := tt.Find("发送常用命令对话框")
	centerY := dialog.Y + dialog.H/2
	if !shown || dialog.W != 680 || dialog.X != (960-dialog.W)/2 || centerY < 329 || centerY > 331 {
		t.Fatal("send dialog is not centered inside its window", dialog)
	}
	if got, ok := tt.Find("Terminal"); !ok || got != terminalBounds {
		t.Fatal("opening the dialog resized the terminal", terminalBounds, got)
	}
	if err := tt.Click("web-02"); err == nil || a.snippetRun.target != a.sessions[0] {
		t.Fatal("background terminal tab received a click through the modal")
	}
	tt.Key(0, ui.KeyEscape)
	if a.snippetRun != nil || recorders[0].take() != "" || recorders[1].take() != "" {
		t.Fatal("Escape did not cancel without sending")
	}
	open()
	if err := tt.Click("编辑模板"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("编辑命令对话框") || tt.HasText("发送常用命令对话框") {
		t.Fatal("template editor must be the only modal while editing")
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("发送常用命令对话框") {
		t.Fatal("canceling the template editor lost the send dialog")
	}
	a.snippetRun.sets = []snippet.ParameterSet{{Name: "生产蓝组", Values: map[int]string{1: "orders", 2: "blue"}}, {Name: "预发布绿组", Values: map[int]string{1: "orders", 2: "green"}}}
	tt.Frame()
	if err := tt.Click("选择参数组"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("生产蓝组"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("sudo systemctl start orders@blue.service") || tt.HasText("参数 1 输入") {
		t.Fatal(tt.Texts())
	}
	if os.Getenv("SSH_CLIENT_PREVIEW_QA") == "1" {
		dir := os.Getenv("SSH_CLIENT_UI_SNAPSHOT_DIR")
		if !filepath.IsAbs(dir) {
			t.Fatal("absolute snapshot directory required")
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(dir, "commands-terminal-dialog.png"))
		if err != nil {
			t.Fatal(err)
		}
		err = png.Encode(f, tt.Image())
		if closeErr := f.Close(); err != nil || closeErr != nil {
			t.Fatal(err, closeErr)
		}
	}
	if err := tt.Click("命令目标会话"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("web-02"); err != nil {
		t.Fatal(err)
	}
	if a.snippetRun.target != a.sessions[1] || !tt.HasText("sudo service orders-blue start") {
		t.Fatal("dialog target selection did not update the target and preview", tt.Texts())
	}
	if err := tt.Click("填入终端"); err != nil {
		t.Fatal(err)
	}
	expectTerminalInput(t, recorders[1], "sudo service orders-blue start")
	if a.snippetRun != nil || recorders[0].take() != "" {
		t.Fatal("fill reached the wrong terminal or kept the dialog open")
	}
}
