//go:build service_integration

package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/approval"
	"sshclient/internal/core/auditlog"
	"sshclient/internal/core/vault"
	"sshclient/internal/platform/localipc"
	"sshclient/internal/shared/client"
	"sshclient/internal/testkit/testserver"
)

// Only the synthetic companion identity changes. The CLI and daemon are the
// signed release executables, and the only SSH target is the loopback fixture.
func packagedReviewFixture(t *testing.T) (*vaultUnlockHarness, context.Context, string, string, string, <-chan struct{}) {
	t.Helper()
	cli, daemon := os.Getenv("SSH_CLIENT_TEST_CLI"), os.Getenv("SSH_CLIENT_TEST_DAEMON")
	if cli == "" || daemon == "" {
		t.Skip("requires packaged CLI and daemon")
	}
	h := newVaultUnlockHarness(t)
	dir := h.a.dir
	me, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	stage := t.TempDir()
	stagedDaemon := filepath.Join(stage, "smallsshd")
	if out, err := exec.Command("/bin/cp", "-p", daemon, stagedDaemon).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	if err = os.Symlink(me, filepath.Join(stage, "SmallSSH")); err != nil {
		t.Fatal(err)
	}
	pass := "synthetic locked command test"
	v, err := vault.New([]byte(pass))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	ssh := testserver.New(t)
	profile := ssh.Profile()
	if err = v.Put(profile); err != nil {
		t.Fatal(err)
	}
	if err = vault.Save(vault.Path(dir), v, true); err != nil {
		t.Fatal(err)
	}
	v.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	background := exec.CommandContext(ctx, stagedDaemon, "--data-dir", dir)
	if err = background.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if h.a.server != nil {
			h.a.server.Close()
		}
		_ = background.Process.Signal(os.Interrupt)
		_ = background.Wait()
	})
	sdk := client.ServiceClient{Dir: dir, Executable: stagedDaemon}
	for {
		if _, err = sdk.Status(ctx); err == nil {
			break
		}
		if ctx.Err() != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}

	h.a.unlockService = sdk
	h.a.startup = newStartup(true) // suppress all native windows
	h.a.pollWake = make(chan struct{}, 1)
	h.state.passwordMode = true
	h.state.authenticate = nil // exercise the real vault/password path
	h.state.openBroker = func(ctx context.Context, _ string, v *vault.Session, g *unlockedReview) (*desktopSession, error) {
		return attachDesktopSession(ctx, sdk, v, g, nil)
	}
	stopped := make(chan struct{})
	go func() { defer close(stopped); h.a.poll() }()
	t.Cleanup(func() { h.cancel(); <-stopped })
	return h, ctx, cli, profile.ID, pass, ssh.Started
}

// Drive the same explicit decision row as the real popup without creating
// a native window. A waiting client must still have a pending broker request.
func decideAfterUnlock(t *testing.T, h *vaultUnlockHarness, ctx context.Context, command, decision string) {
	t.Helper()
	for {
		select {
		case fn := <-h.ui:
			fn()
		case <-ctx.Done():
			t.Fatalf("no review after unlocking: %v %s", ctx.Err(), h.a.unlockError)
		}
		g := h.a.reviewAfterUnlock
		if g == nil || g.requestKey == "" {
			continue
		}
		r, ok := h.a.reviewedApproval(h.a.selectedRequest)
		if !ok || !h.a.online || !g.boundTo(r, time.Now()) || r.Operation.Command != command {
			t.Fatal("unlock lost the original pending request")
		}
		state := &approvalPromptState{}
		h.a.bindApprovalFlow(r, state, h.a.postUI, func() bool { return h.a.pendingApproval(r) }, h.a.wakePoll)
		card := ui.NewTester(func(c *ui.Context) {
			h.a.approvalPrompt(c, r, state, func(allow, system bool) { state.start(r, allow, system, false) }, func() {})
		}, 420, h.a.approvalPromptHeight(r, state))
		for _, text := range []string{"Local test fixture", r.Operation.Endpoint, r.Operation.HostFingerprint, "同意", "拒绝"} {
			if text == "" || !card.HasText(text) {
				t.Fatal("review missing", text, card.Texts())
			}
		}
		if command != "" && !card.HasText(command) {
			t.Fatal("command missing from decision", card.Texts())
		}
		if !state.direct || state.busy || !state.canAllow(r) {
			t.Fatal("unlock did not wait for explicit decision")
		}
		if err := card.Click(decision); err != nil {
			t.Fatal(err)
		}
		for h.a.reviewAfterUnlock != nil {
			select {
			case fn := <-h.ui:
				fn()
				if state.status != "" {
					t.Fatal(state.status)
				}
			case <-ctx.Done():
				t.Fatalf("decision not consumed: %v", ctx.Err())
			}
		}
		return
	}
}

func TestPackagedLockedCommandDeniedAfterPasswordEnter(t *testing.T) {
	h, ctx, cli, host, pass, started := packagedReviewFixture(t)
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, cli, "--data-dir", h.a.dir, "exec", host, "uname -a")
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	for h.a.lockedGrant == nil {
		select {
		case fn := <-h.ui:
			fn()
		case err := <-exited:
			t.Fatal("CLI exited before unlock", err, stderr.String())
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	h.a.pass = pass
	view := ui.NewTester(h.a.lockedView, 900, 700)
	view.Frame()
	view.Key(0, ui.KeyEnter)
	decideAfterUnlock(t, h, ctx, "uname -a", "拒绝")
	select {
	case err := <-exited:
		if err == nil || ctx.Err() != nil || stdout.Len() != 0 {
			t.Fatal("command did not return a denial", err, stdout.String(), stderr.String())
		}
	case <-ctx.Done():
		t.Fatal("CLI did not observe the denial")
	}
	select {
	case <-started:
		t.Fatal("SSH command ran without explicit consent")
	default:
	}
}

func TestPackagedLockedCommandResumesAfterExplicitReview(t *testing.T) {
	h, ctx, cli, host, pass, _ := packagedReviewFixture(t)
	dir := h.a.dir
	var err error
	var stdout, stderr bytes.Buffer
	command := exec.CommandContext(ctx, cli, "--data-dir", dir, "exec", host, "uname -a")
	command.Stdout, command.Stderr = &stdout, &stderr
	if err = command.Start(); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- command.Wait() }()
	for h.a.lockedGrant == nil {
		select {
		case fn := <-h.ui:
			fn()
		case err := <-finished:
			t.Fatalf("CLI ended before consent: %v %s", err, stderr.String())
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	h.a.pass = pass
	view := ui.NewTester(h.a.lockedView, 900, 700)
	if _, ok := view.Find("uname -a"); !ok {
		t.Fatal("complete command missing before consent")
	}
	if err = view.Click("解锁并查看"); err != nil {
		t.Fatal(err)
	}
	decideAfterUnlock(t, h, ctx, "uname -a", "同意")
waitForCommand:
	for {
		select {
		case fn := <-h.ui:
			fn()
		case err := <-finished:
			if err != nil || strings.Count(stdout.String(), "fixture stdout: uname -a") != 1 {
				t.Fatalf("CLI result: %v %q %q", err, stdout.String(), stderr.String())
			}
			if !h.a.online || h.a.reviewAfterUnlock != nil {
				t.Fatal("unlock consent not consumed")
			}
			break waitForCommand
		case <-ctx.Done():
			t.Fatalf("original command did not resume: %v, desktop error %q", ctx.Err(), h.a.unlockError)
		}
	}
	// Make the packaged continuous CLI ask for a review, then use its next
	// line to establish that a desktop denial leaves this very session usable.
	session := exec.CommandContext(ctx, cli, "--data-dir", dir, "exec", host)
	session.Stdin = strings.NewReader("systemctl restart nginx\nuname -a\n:quit\n")
	stdout.Reset()
	stderr.Reset()
	session.Stdout, session.Stderr = &stdout, &stderr
	if err = session.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { finished <- session.Wait() }()
	clicked := map[string]bool{}
	for {
		select {
		case fn := <-h.ui:
			fn()
			for _, r := range h.a.requests {
				if r.Status != "pending" || r.LockedCommand() || clicked[r.ID] {
					continue
				}
				if !r.InitialGrant() && !(r.ParentID != "" && r.Operation.Command == "systemctl restart nginx") {
					t.Fatalf("unexpected request: %#v", r)
				}
				clicked[r.ID] = true
				state := &approvalPromptState{}
				h.a.bindApprovalFlow(r, state, h.a.postUI, func() bool { return h.a.pendingApproval(r) }, h.a.wakePoll)
				card := ui.NewTester(func(c *ui.Context) {
					h.a.approvalPrompt(c, r, state, func(allow, system bool) { state.start(r, allow, system, false) }, func() {})
				}, 420, 376)
				label := "拒绝"
				if r.InitialGrant() {
					label = "同意"
				}
				if err := card.Click(label); err != nil {
					t.Fatal(err)
				}
			}
		case err := <-finished:
			if err != nil || len(clicked) != 2 || strings.Contains(stdout.String(), "restart") || strings.Count(stdout.String(), "fixture stdout: uname -a") != 1 || !strings.Contains(stderr.String(), "本次操作已拒绝") {
				t.Fatalf("session after denial: %v, clicks %d, %q %q", err, len(clicked), stdout.String(), stderr.String())
			}
			return
		case <-ctx.Done():
			t.Fatalf("CLI stalled after %d decisions: %v", len(clicked), ctx.Err())
		}
	}

}

func TestPackagedLockedAndUnlockedAgentResumeAfterOneConsent(t *testing.T) {
	h, ctx, cli, host, pass, _ := packagedReviewFixture(t)
	code, err := localipc.ExecutableCodeID(cli)
	if err != nil {
		t.Fatal(err)
	}
	for _, locked := range []bool{true, false} {
		args := []string{"--data-dir", h.a.dir, "--client", "self-reported test name"}
		if locked {
			args = append(args, "session", "serve", "--pair", host)
		} else {
			args = append(args, "mcp")
		}
		cmd := exec.CommandContext(ctx, cli, args...)
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err = cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { stdin.Close() })
		type reply struct {
			ID, Status, PairingCode string
			Stdout                  []byte
			Result, Error           json.RawMessage
		}
		replies := make(chan reply)
		readErr := make(chan error, 1)
		go func() {
			dec := json.NewDecoder(stdout)
			for {
				var r reply
				if err := dec.Decode(&r); err != nil {
					readErr <- err
					return
				}
				select {
				case replies <- r:
				case <-ctx.Done():
					return
				}
			}
		}()
		send := func(line string) {
			t.Helper()
			if _, err := fmt.Fprintln(stdin, line); err != nil {
				t.Fatal(err)
			}
		}
		next := func(id string) reply {
			t.Helper()
			for {
				select {
				case fn := <-h.ui:
					fn()
				case r := <-replies:
					if r.ID != id || len(r.Error) != 0 {
						t.Fatal(id, r)
					}
					return r
				case err := <-readErr:
					t.Fatal(err)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
		}
		if locked {
			send(`{"id":"first","action":"connect"}`)
		} else {
			send(`{"jsonrpc":"2.0","id":"init","method":"initialize","params":{"protocolVersion":"2025-11-25"}}`)
			next("init")
			send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
			send(fmt.Sprintf(`{"jsonrpc":"2.0","id":"first","method":"tools/call","params":{"name":"connect","arguments":{"host":%q}}}`, host))
		}
		var view *ui.Tester
		var pairing, button string
		var peer approval.Peer
		for view == nil {
			select {
			case fn := <-h.ui:
				fn()
			case r := <-replies:
				t.Fatal("connect ended before consent", r)
			case err := <-readErr:
				t.Fatal(err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if locked {
				if g := h.a.lockedGrant; g != nil {
					peer = g.info.Peer
					pairing, button = g.info.Scope.PairingCode(), "解锁并查看"
					h.a.pass = pass
					view = ui.NewTester(h.a.lockedView, 512, 600)
				}
			} else {
				for _, r := range h.a.requests {
					if r.Status != "pending" || !r.InitialGrant() {
						continue
					}
					peer = r.Peer
					pairing, button = r.Operation.Grant.PairingCode(), "同意"
					state := &approvalPromptState{}
					h.a.bindApprovalFlow(r, state, h.a.postUI, func() bool { return h.a.pendingApproval(r) }, h.a.wakePoll)
					view = ui.NewTester(func(c *ui.Context) {
						h.a.approvalPrompt(c, r, state, func(allow, system bool) { state.start(r, allow, system, false) }, func() {})
					}, 420, 332)
					break
				}
			}
		}
		if peer.PID != cmd.Process.Pid || peer.CodeID != code || peer.Bundle == "" || peer.Instance == "" || peer.Path != cli {
			t.Fatalf("review has wrong executable or signature: %+v", peer)
		}
		if !view.HasText("「smallssh」") || view.HasText("self-reported test name") {
			t.Fatal(view.Texts())
		}
		if view.HasText(pairing) {
			t.Fatal("pairing code visible by default")
		}
		if err = view.Click("详情"); err != nil || !view.HasText(pairing) || !view.HasText(cli) || !view.HasText(code) || !view.HasText(peer.Bundle) {
			t.Fatal("details missing this grant's code", err)
		}
		if err = view.Click("详情"); err != nil {
			t.Fatal(err)
		}
		if err = view.Click(button); err != nil {
			t.Fatal(err)
		}
		if locked {
			decideAfterUnlock(t, h, ctx, "", "同意")
		}
		r := next("first")
		if locked {
			if r.Status != "connected" || r.PairingCode != "" {
				t.Fatal(r)
			}
			send(`{"id":"read","operation":{"kind":"exec","command":"uname -a"}}`)
		} else {
			if !strings.Contains(string(r.Result), "已连接") || strings.Contains(string(r.Result), pairing) {
				t.Fatal(string(r.Result))
			}
			send(fmt.Sprintf(`{"jsonrpc":"2.0","id":"read","method":"tools/call","params":{"name":"exec","arguments":{"host":%q,"command":"uname -a"}}}`, host))
		}
		r = next("read")
		if strings.Count(string(r.Stdout)+string(r.Result), "fixture stdout: uname -a") != 1 {
			t.Fatal("original connection did not run the command", r)
		}
		owner, err := h.a.unlockedOwner()
		if err != nil {
			t.Fatal(err)
		}
		page, err := h.a.client.History(ctx, auditlog.Query{Application: cli, Limit: 100}, owner)
		if err != nil {
			t.Fatal(err)
		}
		approved, executed := false, false
		for _, event := range page.Events {
			if event.PeerPID != cmd.Process.Pid {
				continue
			}
			if event.Executable != cli || event.Bundle != peer.Bundle || event.ExecutableID != code || event.ProcessInstance != peer.Instance {
				t.Fatal("audit identity differs from reviewed process", event)
			}
			approved = approved || event.Kind == "grant" && event.Event == "approved"
			executed = executed || event.Event == "ended" && event.Command == "uname -a"
		}
		if !approved || !executed {
			t.Fatalf("missing grant or command outcome: %+v", page.Events)
		}
		stdin.Close()
		if err = cmd.Wait(); err != nil {
			t.Fatal(err, stderr.String())
		}
	}
}
