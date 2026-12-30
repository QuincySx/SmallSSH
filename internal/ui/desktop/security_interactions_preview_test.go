//go:build preview_qa

package desktop

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/approval"
	"sshclient/internal/core/vault"
)

func TestSecurityInteractionSnapshotsWithoutWindows(t *testing.T) {
	if os.Getenv("SSH_CLIENT_PREVIEW_QA") != "1" {
		t.Skip("opt-in offline snapshots")
	}
	dir := os.Getenv("SSH_CLIENT_UI_SNAPSHOT_DIR")
	base, _ := filepath.Abs("../../../build")
	rel, err := filepath.Rel(base, dir)
	if err != nil || !filepath.IsAbs(dir) || !filepath.IsLocal(rel) {
		t.Fatal("output must be inside build")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	// The local pane seeds its expanded tree from the home directory before
	// the first frame. Keep both the address and its ancestors synthetic.
	t.Setenv("HOME", "/Users/demo")
	t.Setenv("USERPROFILE", `C:\Users\demo`)
	for _, locale := range []string{"zh-Hans", "en"} {
		t.Run(locale, func(t *testing.T) {
			t.Setenv("MYGO_LOCALE", locale)
			save := func(name string, tt *ui.Tester) {
				t.Helper()
				tt.SetLocale(locale)
				tt.SetDark(locale == "en")
				f, err := os.OpenFile(filepath.Join(dir, name+"-"+locale+".png"), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
				if err != nil {
					t.Fatal(err)
				}
				err = png.Encode(f, tt.Image())
				if closeErr := f.Close(); err != nil || closeErr != nil {
					t.Fatal(err, closeErr)
				}
			}
			paste := &app{online: true}
			target := &session{host: "fixture", name: "Web", target: approval.Operation{Endpoint: "demo@192.0.2.8:22"}}
			paste.reviewTerminalPaste(target, []byte("synthetic\ntext\n"), func(bool) {})
			save("terminal-paste", ui.NewTester(paste.promptView, 560, 420))
			for _, command := range []bool{false, true} {
				a, r := resumedApprovalFixture(command)
				r.Operation.HostFingerprint = "SHA256:abcdefghijklmnop0123456789ZABCDEFGHIJKLMNOP"
				r.Expires = time.Date(2099, 1, 1, 7, 15, 0, 0, time.UTC)
				a.reviewAfterUnlock.expected = r
				a.reviewAfterUnlock.serverName = "Data server"
				a.requests = []approval.Request{r}
				a.syncUnlockedReview(time.Now())
				state := &approvalPromptState{}
				a.bindApprovalFlow(r, state, a.postUI, func() bool { return a.pendingApproval(r) }, func() {})
				width := 420
				if locale == "en" {
					width = 380
				}
				save("review-"+r.Operation.Kind, ui.NewTester(func(c *ui.Context) {
					a.approvalPrompt(c, r, state, func(bool, bool) {}, func() {})
				}, width, a.approvalPromptHeight(r, state)))
			}
			locked := &app{ctx: context.Background()}
			locked.lockReceipt = &serviceLockReceipt{completed: true, failed: true}
			save("lock-unconfirmed", ui.NewTester(locked.lockedView, 640, 480))
			for _, quit := range []bool{false, true} {
				a, _ := departureFixture()
				a.serverNotes = &serverNotesState{draft: vault.ServerNote{Manual: "synthetic"}}
				a.newSnippet()
				a.snippetForm.Body = "synthetic"
				name := "lock"
				if quit {
					name = "quit"
					a.beforeQuit(&mygo.QuitEvent{})
				} else {
					a.confirmLock()
				}
				save("draft-"+name, ui.NewTester(a.view, 960, 650))
			}
		})
	}
}
