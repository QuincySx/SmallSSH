package desktop

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"sshclient/internal/core/vault"
	"sshclient/internal/model/snippet"
)

func departureFixture() (*app, *[]string) {
	a := &app{ctx: context.Background(), online: true, page: 1}
	var events []string
	fakePresence(a, &events)
	a.presence.effects.mainNeedsRestore = func() bool { return a.presence.backgrounded }
	a.installEditor(localEndpoint, "/synthetic/file", "original", "")
	a.edit.Insert("private draft")
	return a, &events
}

func manualLockMenu(t *testing.T, a *app) {
	t.Helper()
	for _, group := range a.menuGroups() {
		for _, action := range group.actions {
			if action.label == "立即锁定" {
				a.runHostedWindowMenuAction(action, a.captureWindowMenuOrigin())
				return
			}
		}
	}
	t.Fatal("no menu lock action")
}

func TestManualDepartureProtectsAllDraftsAndCancelRestoresPrompt(t *testing.T) {
	for _, source := range []string{"menu", "tray", "main close", "quit"} {
		t.Run(source, func(t *testing.T) {
			a, _ := departureFixture()
			a.backgroundEditors = map[*editor.State]*editorDocument{{}: {editorSaveError: "synthetic error"}}
			a.newConnection()
			a.form.Password = "private password"
			a.serverNotes = &serverNotesState{draft: vault.ServerNote{Manual: "private note"}}
			a.backgroundNotes = map[string]*serverNotesState{"parked": {error: "save failed"}}
			a.newSnippet()
			a.snippetForm.Body = "private command"
			a.editSavedRoute(nil, false)
			route := a.prompt.route
			route.importText = "private route"
			a.busy = true
			accept := "放弃并锁定"
			switch source {
			case "menu":
				manualLockMenu(t, a)
			case "tray":
				a.confirmLock()
			case "main close":
				e := &mygo.CloseEvent{}
				a.mainWindowClosing(e)
				if !e.DefaultPrevented() {
					t.Fatal("main window closed")
				}
				accept = "放弃并退出"
			case "quit":
				e := &mygo.QuitEvent{}
				a.beforeQuit(e)
				if !e.DefaultPrevented() || a.presence.quitting {
					t.Fatal("quit continued before decision")
				}
				a.quitCanceled()
				accept = "放弃并退出"
			}
			if !a.online || a.departure == nil || a.prompt.route != route {
				t.Fatal("draft prompt was replaced")
			}
			tt := ui.NewTester(func(c *ui.Context) { a.promptForHost(c, dialogHostMain) }, 700, 530)
			for _, label := range []string{"当前文件", "后台文件 (1)", "服务器备注 (2)", "连接资料", "连接线路", "命令编辑", accept} {
				if !tt.HasText(label) {
					t.Fatal(label, tt.Texts())
				}
			}
			if tt.HasText("private") {
				t.Fatal("draft content exposed by confirmation")
			}
			if err := tt.Click("取消"); err != nil {
				t.Fatal(err)
			}
			if a.departure != nil || !a.online || !a.edit.Buffer.Modified() || a.serverNotes.draft.Manual != "private note" || a.serverNotes.discard || a.snippetForm.Body != "private command" || a.form.Password != "private password" || a.prompt.route != route || route.importText != "private route" {
				t.Fatal("cancel discarded a draft")
			}
		})
	}
}

func TestDepartureSeparatesResidenceCloseAndConfirmedQuit(t *testing.T) {
	a, events := departureFixture()
	a.behavior.BackgroundMode = "application"
	close := &mygo.CloseEvent{}
	a.mainWindowClosing(close)
	if !close.DefaultPrevented() || !a.presence.backgrounded || a.departure != nil || !a.edit.Buffer.Modified() {
		t.Fatal("resident close must only hide")
	}
	e := &mygo.QuitEvent{}
	a.beforeQuit(e)
	a.quitCanceled()
	if !e.DefaultPrevented() || a.departure == nil || a.presence.backgrounded || !slices.Contains(*events, "show") {
		t.Fatal("hidden quit has no visible confirmation", *events)
	}
	tt := ui.NewTester(func(c *ui.Context) { a.promptForHost(c, dialogHostMain) }, 660, 440)
	if err := tt.Click("放弃并退出"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(*events, "quit") {
		t.Fatal("quit was not resumed")
	}
	second := &mygo.QuitEvent{}
	a.beforeQuit(second)
	if second.DefaultPrevented() || !a.presence.quitting || a.departure != nil {
		t.Fatal("second confirmation loop")
	}
	close = &mygo.CloseEvent{}
	a.mainWindowClosing(close)
	if close.DefaultPrevented() {
		t.Fatal("residence vetoed confirmed quit")
	}
	a.quitCanceled()
	retry := &mygo.QuitEvent{}
	a.beforeQuit(retry)
	if !retry.DefaultPrevented() || a.departure == nil {
		t.Fatal("stale quit permission survived cancellation")
	}
}

func TestDepartureOnlyProtectsDirtyOrPendingWork(t *testing.T) {
	a, _ := departureFixture()
	a.edit.Buffer.MarkSaved()
	a.newConnection()
	a.editSnippet(snippet.Command{ID: "example", Body: "echo", Variants: []snippet.Variant{{OS: "debian", Body: "echo"}}})
	a.serverNotes = &serverNotesState{}
	a.editSavedRoute(nil, false)
	if got := a.unsavedWork(); len(got) != 0 {
		t.Fatal("unchanged forms", got)
	}
	a.snippetForm.Variants[0].Body = "edited"
	a.serverNotes.saving = true
	a.saveTarget = "pending"
	a.connection.phase = "save"
	a.prompt.route.saving = true
	a.snippetRun = &snippetRunState{values: []string{"secret argument"}}
	if got := a.unsavedWork(); len(got) != 6 || strings.Contains(strings.Join(got, " "), "secret") {
		t.Fatal("changed and pending work", got)
	}
	a.snippetForm.Variants[0].Body = "echo"
	a.snippetRun = nil
	a.serverNotes.saving = false
	a.saveTarget = ""
	a.connection.phase = ""
	a.prompt.route.saving = false
	if got := a.unsavedWork(); len(got) != 0 {
		t.Fatal("reverted drafts still prompt", got)
	}
	a.confirmLock()
	if a.online || a.departure != nil {
		t.Fatal("clean manual lock did not complete")
	}
}

func TestDepartureEscapeAndForcedLockPreserveSecurityBoundary(t *testing.T) {
	a, _ := departureFixture()
	a.editorWin.handle = &fakeToolsWindow{focused: true, visible: true, onClosed: func() {}}
	a.confirmLock()
	tt := ui.NewTester(a.editorWindowView, 820, 590)
	if !tt.HasText("放弃并锁定") {
		t.Fatal("detached editor cannot respond", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	if a.departure != nil || !a.online || !a.edit.Buffer.Modified() {
		t.Fatal("escape lost the draft")
	}
	a.confirmLock()
	if a.departure == nil {
		t.Fatal("no manual prompt")
	}
	previous := idleTime
	defer func() { idleTime = previous }()
	idleTime = func() time.Duration { return 6 * time.Hour }
	a.idleUnlockedAt = time.Now().Add(-6 * time.Hour)
	a.checkIdle()
	if a.departure != nil || a.online || a.editPath != "" {
		t.Fatal("pending confirmation delayed automatic lock")
	}

	a, _ = departureFixture()
	a.confirmLock()
	a.server = &desktopSession{}
	ending := &mygo.QuitEvent{SessionEnding: true}
	a.beforeQuit(ending)
	if ending.DefaultPrevented() || !a.presence.quitting || a.departure != nil || !a.server.closed.Load() {
		t.Fatal("OS session ending was vetoed")
	}
}

func TestDepartureRechecksChangesAndExplicitLock(t *testing.T) {
	a, _ := departureFixture()
	a.confirmLock()
	tt := ui.NewTester(func(c *ui.Context) { a.promptForHost(c, dialogHostMain) }, 600, 430)
	a.newSnippet()
	a.snippetForm.Body = "new"
	if err := tt.Click("放弃并锁定"); err != nil {
		t.Fatal(err)
	}
	if !a.online || a.departure == nil || !tt.HasText("命令编辑") {
		t.Fatal("new draft was not presented")
	}
	if err := tt.Click("放弃并锁定"); err != nil {
		t.Fatal(err)
	}
	if a.online || a.editPath != "" || a.snippetOpen || a.snippetForm.Body != "" || a.snippetOriginal.ID != "" || a.departure != nil {
		t.Fatal("explicit discard left draft material")
	}
}

func TestForcedLockDropsDraftReferencesWithoutAnotherFrame(t *testing.T) {
	a, _ := departureFixture()
	a.revealedWorkspaceTab = workspaceTab{document: a.edit}.id()
	a.workspaceHeaderTabsWidth = 580
	a.newConnection()
	a.form.Host, a.form.User, a.form.PrivateKey = "synthetic.invalid", "user", "synthetic-key"
	a.formNote.Manual = "synthetic note"
	a.editSnippet(snippet.Command{ID: "fixture", Body: "synthetic body"})
	a.snippetForm.Body = "edited"
	parked := &serverNotesState{draft: vault.ServerNote{Manual: "private"}, summary: "private"}
	a.backgroundNotes = map[string]*serverNotesState{"fixture": parked}
	a.confirmLock()
	if a.departure == nil {
		t.Fatal("missing draft confirmation")
	}
	a.lock()
	if a.revealedWorkspaceTab != (workspaceTabID{}) || a.workspaceHeaderTabsWidth != 0 || a.editPath != "" ||
		a.form.Host != "" || a.form.User != "" || a.form.PrivateKey != "" || a.formNote.Manual != "" ||
		a.snippetOriginal.Body != "" || a.snippetForm.Body != "" || a.backgroundNotes != nil || parked.draft.Manual != "" || parked.summary != "" || a.departure != nil {
		t.Fatal("forced lock retained draft or editor references")
	}
}
