//go:build terminal_integration

package desktop

import (
	"reflect"
	"strings"
	"testing"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"sshclient/internal/daemon/broker"
	"sshclient/internal/model/monitor"
	"sshclient/internal/model/snippet"
)

// The headless UI tests stop at the dialog and the closed-terminal guard. This
// one exercises the real Ghostty input path used by a double click.
func TestSavedCommandsRunInTheActiveTerminal(t *testing.T) {
	recorder := newTerminalRecorder()
	term, err := terminal.New(terminal.Options{Conn: recorder, ClipboardRead: terminal.ClipboardDeny, NoClipboardWrite: true})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	a := &app{online: true, appTerminals: appTerminals{sessions: []*session{{host: "web", name: "Web", term: term}}}}
	a.runSnippet(snippet.Command{ID: "uptime", Name: "uptime", Body: "uptime", SkipConfirm: true})
	expectTerminalInput(t, recorder, "uptime\r")

	a.runSnippet(snippet.Command{ID: "restart", Name: "restart", Body: "systemctl restart $1",
		Args: []snippet.Arg{{Type: snippet.TypeText, Preset: "nginx"}}})
	if a.snippetRun == nil || recorder.take() != "" {
		t.Fatal("the confirmation dialog sent the command before it was confirmed")
	}
	a.snippetRun.values[0] = "curl"
	a.executeSnippetRun(a.snippetRun)
	expectTerminalInput(t, recorder, "systemctl restart curl\r")

	a.sessions[0].stats = &monitor.Stats{Inventory: &monitor.Inventory{OS: "Fedora Linux 41"}}
	a.runSnippet(snippet.Command{ID: "update", Name: "update", Body: "sudo apt upgrade -y",
		Variants: []snippet.Variant{{OS: snippet.OSRedHat, Body: "sudo dnf upgrade -y"}}})
	if a.snippetRun == nil || a.snippetRun.system != snippet.OSRedHat {
		t.Fatal("the detected system did not select the Red Hat variant")
	}
	a.executeSnippetRun(a.snippetRun)
	expectTerminalInput(t, recorder, "sudo dnf upgrade -y\r")
}

func TestCommandHistorySelectionEnterAndFillNeverExecute(t *testing.T) {
	recorder := newTerminalRecorder()
	term, err := terminal.New(terminal.Options{Conn: recorder, ClipboardRead: terminal.ClipboardDeny, NoClipboardWrite: true})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	target := &session{host: "web", name: "Web", term: term}
	a := &app{online: true, appTerminals: appTerminals{sessions: []*session{target}}}
	a.runSnippet(snippet.Command{ID: "container", Name: "查看容器", Body: "pct config $1", Args: []snippet.Arg{{Name: "ContainerID", Type: snippet.TypeInt, Preset: "100"}}})
	state := a.snippetRun
	state.histories = [][]string{{"101"}}
	tt := ui.NewTester(a.snippetRunDialog, 720, 620)
	if err := tt.Click("参数 1 历史"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("101"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("参数 1 输入"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnter)
	if recorder.take() != "" || a.snippetRun != state {
		t.Fatal("history or parameter Enter executed a command")
	}
	if err := tt.Click("填入终端"); err != nil {
		t.Fatal(err)
	}
	expectTerminalInput(t, recorder, "pct config 101")
	state.command.Body = "echo one\necho two"
	a.submitSnippetRun(state, false)
	if state.error == "" || recorder.take() != "" {
		t.Fatal("multiline fill could execute a line")
	}
}

func TestCommandSendMatchesVisiblePreviewAcrossInventoryChange(t *testing.T) {
	recorder := newTerminalRecorder()
	term, err := terminal.New(terminal.Options{Conn: recorder})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	target := &session{host: "web", name: "Web", term: term, requestID: "first"}
	target.target.Endpoint = "tester@192.0.2.42:2222"
	a := &app{online: true, appTerminals: appTerminals{sessions: []*session{target}}}
	command := snippet.Command{Name: "check", Body: "echo $1", Args: []snippet.Arg{{Type: snippet.TypeText, Preset: "reviewed"}}, Variants: []snippet.Variant{{OS: "ubuntu", Body: "echo changed"}}}
	a.runSnippet(command)
	view := ui.NewTester(a.snippetRunDialog, 420, 620)
	if !view.HasText(target.target.Endpoint) || !view.HasText("echo reviewed") {
		t.Fatal(view.Texts())
	}
	target.stats = &monitor.Stats{Inventory: &monitor.Inventory{OSID: "ubuntu"}}
	if err := view.Click("发送并执行"); err != nil {
		t.Fatal(err)
	}
	if a.snippetRun != nil {
		t.Fatalf("send did not close the preview: error %q, text %v", a.snippetRun.error, view.Texts())
	}
	expectTerminalInput(t, recorder, "echo reviewed\r")
	a.runSnippet(command)
	view.Frame()
	target.requestID = "reconnected"
	if err := view.Click("发送并执行"); err != nil {
		t.Fatal(err)
	}
	if recorder.take() != "" || a.snippetRun == nil || a.snippetRun.error == "" {
		t.Fatal("reconnected tab received the previous command")
	}
	if err := view.Click("命令目标会话"); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("Web · " + target.target.Endpoint); err != nil {
		t.Fatal(err)
	}
	if a.snippetRun.destination != destinationOf(target) || a.snippetRun.error != "" {
		t.Fatal("could not reselect a reconnected tab")
	}
}

func TestExplicitCommandTargetResetsInputsAndUsesOnlyThatTerminal(t *testing.T) {
	one, two := newTerminalRecorder(), newTerminalRecorder()
	first, err := terminal.New(terminal.Options{Conn: one, ClipboardRead: terminal.ClipboardDeny, NoClipboardWrite: true})
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := terminal.New(terminal.Options{Conn: two, ClipboardRead: terminal.ClipboardDeny, NoClipboardWrite: true})
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	a := &app{online: true, appTerminals: appTerminals{sessions: []*session{{host: "a", name: "Server A", term: first}, {host: "b", name: "Server B", term: second}}}}
	a.runSnippet(snippet.Command{ID: "container", Name: "查看容器", Body: "pct config $1", Args: []snippet.Arg{{Name: "ContainerID", Preset: "100"}}})
	state := a.snippetRun
	state.values[0], state.histories = "200", [][]string{{"200"}}
	a.active = 1
	if state.target != a.sessions[0] {
		t.Fatal("changing focus silently redirected the command")
	}
	tt := ui.NewTester(a.snippetRunDialog, 720, 620)
	if err := tt.Click("命令目标会话"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Server B"); err != nil {
		t.Fatal(err)
	}
	if state.target != a.sessions[1] || state.values[0] != "100" || len(state.histories[0]) != 0 {
		t.Fatal("explicit target change retained another server's input/history")
	}
	a.executeSnippetRun(state)
	expectTerminalInput(t, two, "pct config 100\r")
	if one.take() != "" {
		t.Fatal("command also reached the original terminal")
	}
}

func TestDetachedCommandDialogKeepsItsTargetAndDraftWhenToolsClose(t *testing.T) {
	a := managementApp()
	a.dock = toolCommands
	a.snippets = commandFixture()
	for _, s := range a.sessions {
		term, err := terminal.New(terminal.Options{Conn: newTerminalRecorder(), ClipboardRead: terminal.ClipboardDeny, NoClipboardWrite: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { term.Close() })
		s.term = term
	}
	windows := fakeToolsFactory(a)
	main := ui.NewTester(a.view, 1000, 760)
	detachFromMenu(t, main)
	tools := ui.NewTester(a.detachedToolsView, 900, 700)
	if err := tools.RightClick("命令 系统更新"); err != nil {
		t.Fatal(err)
	}
	if err := tools.ChooseMenuItem("执行"); err != nil {
		t.Fatal(err)
	}
	main.Frame()
	title := "发送常用命令对话框"
	if !tools.HasText(title) || main.HasText(title) {
		t.Fatal("command did not open only in the initiating window")
	}
	if err := tools.Click("参数 1 输入"); err != nil {
		t.Fatal(err)
	}
	tools.Type("-tools")
	run := a.snippetRun
	draft := run.values[0]
	a.activateWorkspaceTab(a.sessions[1].group, workspaceTab{session: a.sessions[1]})
	(*windows)[0].Close()
	main.Frame()
	if !main.HasText(title) || a.snippetRun != run || run.target != a.sessions[0] || run.values[0] != draft {
		t.Fatal("moving the dialog to the main window lost the target or draft")
	}
	if err := main.Click("关闭发送常用命令"); err != nil || a.snippetRun != nil {
		t.Fatal("close did not dismiss the migrated dialog", err)
	}
}

func TestCommandUsesLateInventoryAndSendsSwitchedVersionToSelectedTerminal(t *testing.T) {
	a := &app{online: true}
	recorders := make([]*terminalRecorder, 0, 2)
	for _, host := range []string{"Server A", "Server B"} {
		rec := newTerminalRecorder()
		term, err := terminal.New(terminal.Options{Conn: rec, ClipboardRead: terminal.ClipboardDeny, NoClipboardWrite: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { term.Close() })
		recorders = append(recorders, rec)
		a.sessions = append(a.sessions, &session{host: host, name: host, term: term})
	}
	command := snippet.Command{ID: "service", Name: "service", SkipConfirm: true, Variants: []snippet.Variant{
		{OS: "ubuntu", Version: "22.04", Body: "echo legacy $1"},
		{OS: "ubuntu", Version: "24.04", Body: "echo current $1"},
	}, Args: []snippet.Arg{{Name: "instance", Preset: "blue"}}}
	a.runSnippetFor(command, a.sessions[0])
	state := a.snippetRun
	if state == nil || state.system != "" {
		t.Fatal("missing inventory must require a template")
	}
	a.submitSnippetRun(state, true)
	if state.error == "" || recorders[0].take() != "" {
		t.Fatal("submission without a match was not blocked")
	}
	tt := ui.NewTester(a.snippetRunDialog, 960, 760)
	a.sessions[0].stats = &monitor.Stats{Inventory: &monitor.Inventory{OSID: "ubuntu", OSVersion: "22.04.5"}}
	tt.Frame()
	if state.error != "" || !tt.HasText("echo legacy blue") {
		t.Fatal("late inventory did not select the 22.04 template", state.system, tt.Texts())
	}
	state.values[0] = "only-on-a"
	a.sessions[1].stats = &monitor.Stats{Inventory: &monitor.Inventory{OSID: "ubuntu", OSVersion: "24.04.1"}}
	if err := tt.Click("命令目标会话"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Server B"); err != nil {
		t.Fatal(err)
	}
	if state.system != "ubuntu@24.04" || !tt.HasText("echo current blue") {
		t.Fatal("switched target did not update template, values and preview", state.system, tt.Texts())
	}
	if err := tt.Click("发送并执行"); err != nil {
		t.Fatal(err)
	}
	expectTerminalInput(t, recorders[1], "echo current blue\r")
	if recorders[0].take() != "" {
		t.Fatal("command reached the previous target")
	}
}

func TestSnippetRunConfirmationSavesOnlyAfterExecution(t *testing.T) {
	for _, tc := range []struct {
		name      string
		initial   bool
		wantSkip  bool
		retryBusy bool
		action    string
		wantInput string
		wantError string
	}{
		{name: "disable confirmation", wantSkip: true, action: "发送并执行", wantInput: "echo 100\r"},
		{name: "restore confirmation", initial: true, action: "发送并执行", wantInput: "echo 100\r"},
		{name: "disable confirmation after busy", wantSkip: true, retryBusy: true, action: "发送并执行", wantInput: "echo 100\r"},
		{name: "restore confirmation after busy", initial: true, retryBusy: true, action: "发送并执行", wantInput: "echo 100\r"},
		{name: "unchanged confirmation", action: "发送并执行", wantInput: "echo 100\r"},
		{name: "fill only", wantSkip: true, action: "填入终端", wantInput: "echo 100"},
		{name: "cancel", wantSkip: true, action: "关闭发送常用命令"},
		{name: "invalid parameter", wantSkip: true, action: "发送并执行", wantError: "需要整数"},
		{name: "closed target", wantSkip: true, action: "发送并执行", wantError: "原终端已关闭"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newConnectionFlowHarness(t)
			a := h.a
			t.Cleanup(a.stopSnippetHistoryWrites)
			recorder := newTerminalRecorder()
			term, err := terminal.New(terminal.Options{Conn: recorder, ClipboardRead: terminal.ClipboardDeny, NoClipboardWrite: true})
			if err != nil {
				t.Fatal(err)
			}
			target := &session{host: "confirmation-fixture", name: "Confirmation fixture", term: term}
			a.sessions = []*session{target}
			command := snippet.Command{ID: "confirmation-run", Name: "confirmation run", Body: "echo $1", SkipConfirm: tc.initial,
				Args: []snippet.Arg{{Type: snippet.TypeInt, Preset: "100", NoHistory: true}}}
			other := snippet.Command{ID: "confirmation-other", Name: "other command", Body: "uptime", SkipConfirm: !tc.initial}
			for _, saved := range []snippet.Command{command, other} {
				if err := h.server.OwnerVault().SaveSnippet(broker.VaultPath(h.dir), saved, false); err != nil {
					t.Fatal(err)
				}
			}
			a.snippets = []snippet.Command{command, other}
			// A separate tool window can keep editing a different command.
			a.toolsDetached = true
			restore := a.toolsWin.enterRender()
			a.editSnippet(snippet.Command{ID: "draft", Name: "unrelated draft", Body: "echo draft"})
			restore()
			draft := a.snippetForm.Clone()
			a.runSnippet(command)
			state := a.snippetRun
			if state == nil || recorder.take() != "" {
				t.Fatal("the parameter guard did not keep the command in its dialog")
			}
			tt := ui.NewTester(a.snippetRunDialog, 720, 620)
			if tc.wantSkip != tc.initial {
				if err := tt.Click("发送时询问"); err != nil {
					t.Fatal(err)
				}
			}
			if state.skip != tc.wantSkip {
				t.Fatal("run dialog confirmation did not change", state.skip, tc.wantSkip)
			}
			if tc.retryBusy {
				a.snippetSaving = true
				a.submitSnippetRun(state, true)
				if !a.snippetSaving || a.snippetRun != state || state.skip != tc.wantSkip || state.values[0] != "100" {
					t.Fatal("busy submission lost the pending confirmation or inputs", a.prompt, state)
				}
				if !strings.Contains(state.error, "正在保存其他更改") || recorder.take() != "" {
					t.Fatal("busy submission sent input or lost its explanation", state.error)
				}
				stored, ok := snippetWithID(h.server.OwnerVault().Snippets(), command.ID)
				if !ok || stored.SkipConfirm != tc.initial {
					t.Fatal("busy submission persisted the confirmation before execution", stored)
				}
				a.snippetSaving = false
				// The direct submit added an error row; refresh button bounds before clicking.
				tt.Frame()
			}
			if tc.name == "invalid parameter" {
				state.values[0] = "invalid"
			}
			if tc.name == "closed target" {
				target.closed = true
			}
			if err := tt.Click(tc.action); err != nil {
				t.Fatal(err)
			}
			shouldSave := tc.action == "发送并执行" && tc.wantError == "" && tc.wantSkip != tc.initial
			if a.snippetSaving != shouldSave {
				t.Fatal("confirmation persistence did not match successful execution", a.snippetSaving, shouldSave)
			}
			if shouldSave {
				h.wait(func() bool { return !a.snippetSaving })
			}
			wantStored := tc.initial
			if shouldSave {
				wantStored = tc.wantSkip
			}
			stored, ok := snippetWithID(h.server.OwnerVault().Snippets(), command.ID)
			if !ok || stored.SkipConfirm != wantStored || state.command.SkipConfirm != tc.initial {
				t.Fatal("run confirmation changed the wrong command state", stored, state.command.SkipConfirm, wantStored)
			}
			untouched, ok := snippetWithID(h.server.OwnerVault().Snippets(), other.ID)
			if !ok || !reflect.DeepEqual(untouched, other) || !a.snippetOpen || !reflect.DeepEqual(a.snippetForm, draft) {
				t.Fatal("run confirmation changed another command or editor draft", untouched, a.snippetForm)
			}
			if tc.wantError != "" {
				if !strings.Contains(state.error, tc.wantError) || a.snippetRun != state {
					t.Fatal("failed execution lost the dialog or its error", state.error)
				}
			} else if a.snippetRun != nil {
				t.Fatal("completed action left the run dialog open")
			}
			if tc.wantInput != "" {
				expectTerminalInput(t, recorder, tc.wantInput)
			} else if got := recorder.take(); got != "" {
				t.Fatal("unsuccessful action sent terminal input", got)
			}
		})
	}
}
