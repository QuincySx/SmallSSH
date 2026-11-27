package desktop

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"sshclient/internal/core/approval"
	"sshclient/internal/platform/systemauth"
	"sshclient/internal/shared/client"
)

func TestT05SettingsWindowKeepsMainAuthAndDismissesItsPrompt(t *testing.T) {
	main := systemauth.New(0)
	a := &app{online: true, ctx: context.Background(), appAuth: appAuth{auth: main}}
	a.newSettingsWindow = func(o mygo.WindowOptions, closed func()) toolsWindow {
		return &fakeToolsWindow{options: o, onClosed: closed}
	}
	for round := 0; round < 2; round++ {
		a.openSettingsWindow(settingsApprovals)
		if a.settingsWin.handle == nil || a.auth != main || a.approvalAuth(nil) != main {
			t.Fatal("opening settings replaced the main window authenticator")
		}
		a.settingsWin.rendering = true
		a.ask("confirm", "target", "message", "", "", "accept", func(string) {})
		a.settingsWin.rendering = false
		cancelled := 0
		a.prompt.cancel = func() { cancelled++ }
		if a.prompt.host != dialogHostSettings {
			t.Fatal("prompt was not hosted by settings")
		}
		a.closeSettingsWindow()
		if a.auth != main || a.settingsAuth != nil {
			t.Fatal("closing settings left an authenticator bound to the destroyed window")
		}
		if a.prompt.open || cancelled != 1 {
			t.Fatal("closing settings did not dismiss its prompt through the cancel callback", a.prompt.open, cancelled)
		}
	}
}

func TestT05MainWindowPromptSurvivesSettingsClose(t *testing.T) {
	a := &app{online: true, ctx: context.Background()}
	a.newSettingsWindow = func(o mygo.WindowOptions, closed func()) toolsWindow {
		return &fakeToolsWindow{options: o, onClosed: closed}
	}
	a.openSettingsWindow(settingsWorkspace)
	a.settingsWin.handle.(*fakeToolsWindow).focused = false
	a.ask("confirm", "target", "main message", "", "", "accept", func(string) {})
	if a.prompt.host != dialogHostMain {
		t.Fatal("prompt was not hosted by the main window")
	}
	cancelled := 0
	a.prompt.cancel = func() { cancelled++ }
	a.closeSettingsWindow()
	if !a.prompt.open || cancelled != 0 {
		t.Fatal("closing settings dismissed a main window prompt")
	}
}

// The background submission must see the terms chosen when the decision was
// final, not whatever the prompt shows once the goroutine runs.
func TestT05ApprovalSubmissionSnapshotsTermsOnTheUIThread(t *testing.T) {
	h := newApprovalAuthHarness(t)
	lifetime := 3600
	bound := make(chan int, 1)
	sent := make(chan int, 1)
	release := make(chan struct{})
	h.state.flow.submit = nil
	h.state.flow.bind = func(_ approval.Request, _ bool) func(context.Context, client.OwnerProof) error {
		chosen := lifetime
		bound <- chosen
		return func(context.Context, client.OwnerProof) error {
			<-release
			sent <- chosen
			return nil
		}
	}
	h.state.passwordMode, h.state.password = true, "offline-synthetic-password"
	h.state.start(h.request, true, false, false)
	awaitApprovalValue(t, h.started)
	h.results <- approvalAuthResult{owner: generatedApprovalOwner(t)}
	(awaitApprovalValue(t, h.ui))()
	select {
	case got := <-bound:
		if got != 3600 {
			t.Fatal("bound wrong terms", got)
		}
	default:
		t.Fatal("terms were not captured before the submission goroutine started")
	}
	lifetime = 60
	close(release)
	if got := awaitApprovalValue(t, sent); got != 3600 {
		t.Fatal("submission read prompt state after it changed", got)
	}
	(awaitApprovalValue(t, h.ui))()
}

func TestT05ApprovalSubmissionFallsBackToSubmit(t *testing.T) {
	h := newApprovalAuthHarness(t)
	h.state.passwordMode, h.state.password = true, "offline-synthetic-password"
	h.state.start(h.request, true, false, false)
	awaitApprovalValue(t, h.started)
	h.results <- approvalAuthResult{owner: generatedApprovalOwner(t)}
	(awaitApprovalValue(t, h.ui))()
	if got := awaitApprovalValue(t, h.submitted); got.Nonce != h.request.Nonce {
		t.Fatal("submit fallback signed another request")
	}
}

func TestT05MonitorVisibilityPostDoesNotBlockTheFrame(t *testing.T) {
	sending := make(chan bool, 8)
	unblock := make(chan struct{})
	m := newMonitorSender(func(active bool) error {
		sending <- active
		<-unblock
		return nil
	})
	defer m.close()
	sess := &session{stream: &client.Stream{}, monitor: m}
	a := &app{}
	a.setMonitorActive(sess, true)
	if got := awaitApprovalValue(t, sending); !got {
		t.Fatal("first state was not delivered")
	}
	// The sender is now stuck in a write. Frames keep flipping the state.
	frames := make(chan struct{})
	go func() {
		for i := 0; i < 100; i++ {
			a.setMonitorActive(sess, i%2 == 0)
		}
		a.setMonitorActive(sess, false)
		close(frames)
	}()
	select {
	case <-frames:
	case <-time.After(2 * time.Second):
		t.Fatal("a blocked monitor write stalled the render frame")
	}
	close(unblock)
	if got := awaitApprovalValue(t, sending); got {
		t.Fatal("the newest visibility did not replace queued ones")
	}
	select {
	case extra := <-sending:
		t.Fatal("stale visibility was sent after the newest", extra)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestT05MonitorSenderStopsWithTheSession(t *testing.T) {
	sent := make(chan bool, 1)
	m := newMonitorSender(func(active bool) error { sent <- active; return nil })
	m.close()
	m.close()
	m.post(true)
	select {
	case <-sent:
		t.Fatal("a closed session still wrote monitor state")
	case <-time.After(50 * time.Millisecond):
	}
	var none *monitorSender
	none.close()
}
