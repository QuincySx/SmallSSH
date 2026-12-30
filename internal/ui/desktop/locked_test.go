package desktop

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/vault"
	"sshclient/internal/daemon/broker"
	"sshclient/internal/platform/systemauth"
)

func TestVaultLandingCenteredAndControlsFitAcrossStates(t *testing.T) {
	for _, variant := range []string{"system", "password", "create"} {
		for _, dark := range []bool{false, true} {
			create := variant == "create"
			a := &app{ctx: context.Background(), create: create}
			if variant != "password" {
				a.authStatus = systemauth.Status{Enabled: true, Available: true, Name: "Touch ID"}
			}
			tt := ui.NewTester(a.view, 1000, 760)
			tt.SetDark(dark)
			card, ok := tt.Find("保险库卡片")
			if !ok || math.Abs(float64(card.X+card.W/2-500)) > 1 || math.Abs(float64(card.Y+card.H/2-380)) > 30 || card.W > 394 || card.X < 0 || card.Y < 0 || card.Y+card.H > 760 {
				t.Fatal("vault card is not centered or exceeds minimum window", variant, dark, card)
			}
			if variant == "system" {
				if _, inputPresent := tt.Find("主密码"); inputPresent || tt.HasText("确认解锁") || card.H > 230 {
					t.Fatal("system-ready landing did not stay compact", dark, card)
				}
				method, _ := tt.Find("触控 ID")
				if method.W != 40 || method.H != 40 {
					t.Fatal("system verification does not reserve its 40-point slot", method)
				}
				if err := tt.Click("触控 ID"); err != nil {
					t.Fatal(err)
				}
				if a.unlockState.passwordMode {
					t.Fatal("the fingerprint action opened the password form")
				}
				if err := tt.Click("改用保险库主密码"); err != nil {
					t.Fatal(err)
				}
				card, _ = tt.Find("保险库卡片")
				if !a.unlockState.passwordMode || a.busy || !tt.HasText("主密码") {
					t.Fatal("system method did not expand the password form")
				}
				action, ok := tt.Find("触控 ID")
				if !ok || math.Abs(float64(action.X+action.W-method.X-method.W)) > 1 || action.W != 40 || action.H != 40 {
					t.Fatal("expanded fingerprint action moved away from its original slot", method, action)
				}
			}
			for _, label := range []string{"主密码", "确认解锁"} {
				r, ok := tt.Find(label)
				if !ok || r.H < 36 || r.X < card.X || r.Y < card.Y || r.X+r.W > card.X+card.W || r.Y+r.H > card.Y+card.H {
					t.Fatal("unlock control outside card or too small", label, r)
				}
			}
			if err := tt.Click("确认解锁"); err != nil {
				t.Fatal(err)
			}
			if a.busy {
				t.Fatal("empty password submitted")
			}
			if create {
				if !tt.HasText("确认主密码") || !tt.HasText("请使用较长、独立的主密码") || tt.HasText("触控 ID") {
					t.Fatal("creation controls are incorrect")
				}
			} else if tt.HasText("触控 ID") != (variant == "system") {
				t.Fatal("password field system action does not match availability")
			}
			a.pass = "test-only-secret-not-visible"
			a.confirm = a.pass
			a.busy, a.unlockState.busy = true, true
			tt.Frame()
			tt.Key(0, ui.KeyEnter)
			if a.pass != "test-only-secret-not-visible" || !a.busy {
				t.Fatal("busy form submitted again")
			}
			if tt.HasText("test-only-secret-not-visible") {
				t.Fatal("password was rendered as text")
			}
		}
	}
}

func TestVaultLandingEnterExpandsPasswordWithoutAuthentication(t *testing.T) {
	a := &app{ctx: context.Background(), appAuth: appAuth{authStatus: systemauth.Status{Enabled: true, Available: true, Name: "Touch ID"}}}
	tt := ui.NewTester(a.view, 1000, 760)
	if a.busy || a.unlockState.busy || a.unlockState.systemAttempt {
		t.Fatal("offline rendering started authentication")
	}
	tt.Key(0, ui.KeyEnter)
	if !a.unlockState.passwordMode || !tt.HasText("主密码") || !tt.HasText("确认解锁") || a.busy {
		t.Fatal("Enter did not expand the password form without submitting")
	}
	tt.Type("isolated-keyboard-fallback")
	if a.pass != "isolated-keyboard-fallback" || tt.HasText(a.pass) {
		t.Fatal("expanded password field did not retain focus or hide its value")
	}
}

func TestPlatformAuthenticationActionsUseTheirOwnLabels(t *testing.T) {
	t.Setenv("MYGO_LOCALE", "en")
	for _, platform := range []struct {
		name, action, hint string
	}{
		{name: "Windows Hello", action: "Windows Hello"},
		{name: systemauth.LinuxFingerprintName, action: "Fingerprint", hint: "Place your finger on the fingerprint reader"},
	} {
		t.Run(platform.name, func(t *testing.T) {
			a, request := reviewFixture("full")
			a.authStatus = systemauth.Status{Enabled: true, Available: true, Name: platform.name}
			state := &approvalPromptState{}
			calls := 0
			approval := ui.NewTester(func(c *ui.Context) {
				a.approvalPrompt(c, request, state, func(allow, system bool) {
					if !allow || !system {
						t.Fatal("system action selected the vault password")
					}
					calls++
					state.busy, state.systemAttempt = true, true
				}, func() {})
			}, 380, approvalWindowHeight)
			approval.SetLocale("en")
			for _, label := range []string{"Use Password", platform.action, "Deny"} {
				bounds, ok := approval.Find(label)
				if !ok || bounds.X < 0 || bounds.Y < 0 || bounds.X+bounds.W > 380 || bounds.Y+bounds.H > float32(approvalWindowHeight) {
					t.Fatalf("%s is outside the approval window: %v", label, bounds)
				}
			}
			if err := approval.Click(platform.action); err != nil || calls != 1 || state.passwordMode {
				t.Fatalf("system action did not start the selected method: calls=%d, %v", calls, err)
			}
			if platform.hint != "" && approval.HasText(platform.hint) {
				t.Fatal("the approval should keep the selected authentication action visible without an extra instruction")
			}
			if err := approval.Click("Use the vault password instead"); err != nil || !state.passwordMode || state.systemAttempt {
				t.Fatalf("approval could not switch to its vault password: %v", err)
			}

			locked := ui.NewTester(a.lockedView, 1000, 760)
			locked.SetLocale("en")
			if !locked.HasText(platform.action) || locked.HasText("Touch ID") {
				t.Fatal("the lock screen did not offer the platform's system action")
			}
			if err := locked.Click("Use the vault password instead"); err != nil || !a.unlockState.passwordMode || !locked.HasText(platform.action) {
				t.Fatalf("unlock did not offer both routes after opening the password field: %v", err)
			}
		})
	}
}

func TestVaultLandingPasswordChoiceSurvivesSystemStatusArrival(t *testing.T) {
	a := &app{ctx: context.Background()}
	tt := ui.NewTester(a.view, 1000, 760)
	tt.Type("isolated-password-choice")
	a.authStatus = systemauth.Status{Enabled: true, Available: true, Name: "Touch ID"}
	tt.Frame()
	if !a.unlockState.passwordMode || !tt.HasText("主密码") || a.pass != "isolated-password-choice" {
		t.Fatal("asynchronous system status hid or reset an edited password")
	}
}

func TestVaultLandingCancelStopsVerificationAndLeavesVaultLocked(t *testing.T) {
	a := &app{ctx: context.Background(), appAuth: appAuth{authStatus: systemauth.Status{Enabled: true, Available: true, Name: "Touch ID"}}}
	state := a.ensureUnlockState()
	cancelled := 0
	state.busy, state.systemAttempt, a.busy = true, true, true
	state.cancel = func() { cancelled++ }
	tt := ui.NewTester(a.view, 1000, 760)
	if err := tt.Click("取消验证"); err != nil {
		t.Fatal(err)
	}
	if cancelled != 1 || a.busy || a.online || !state.autoAttempted || !tt.HasText("触控 ID") || tt.HasText("取消验证") {
		t.Fatal("cancel did not return to the lock screen with manual authentication available")
	}
}

func TestVaultLandingTypingCancelsEmbeddedTouchIDInPlace(t *testing.T) {
	a := &app{ctx: context.Background(), appAuth: appAuth{authStatus: systemauth.Status{Enabled: true, Available: true, Name: "Touch ID"}}}
	state := a.ensureUnlockState()
	cancelled := 0
	state.passwordMode, state.busy, state.systemAttempt = true, true, true
	state.cancel = func() { cancelled++ }
	state.presentation = systemauth.NewEmbeddedPresentation(func(fn func()) { fn() })
	t.Cleanup(state.presentation.Close)
	a.busy = true
	tt := ui.NewTester(a.view, 1000, 760)
	if err := tt.Click("主密码"); err != nil {
		t.Fatal(err)
	}
	tt.Type("isolated-native-password-fallback")
	if cancelled != 1 || a.busy || state.busy || state.systemAttempt || !state.passwordMode || a.pass != "isolated-native-password-fallback" {
		t.Fatal("typing required a separate cancellation or lost the fallback password")
	}
	if !tt.HasText("主密码") || !tt.HasText("触控 ID") || tt.HasText(a.pass) {
		t.Fatal("native cancellation hid the password route or exposed its value")
	}
}

func TestVaultLandingEnterShowsWrongPasswordErrorInsideCard(t *testing.T) {
	dir := t.TempDir()
	v, err := vault.New([]byte("isolated landing test master password"))
	if err != nil {
		t.Fatal(err)
	}
	if err = vault.Save(broker.VaultPath(dir), v, true); err != nil {
		t.Fatal(err)
	}
	v.Close()
	updates := make(chan func(), 4)
	a := &app{ctx: context.Background(), dir: dir, dispatch: func(fn func()) { updates <- fn }}
	tt := ui.NewTester(a.view, 1280, 900)
	if err = tt.Click("主密码"); err != nil {
		t.Fatal(err)
	}
	tt.Type("incorrect synthetic password")
	tt.Key(0, ui.KeyEnter)
	if !a.busy {
		t.Fatal("Enter did not submit the password field")
	}
	select {
	case update := <-updates:
		update()
	case <-time.After(15 * time.Second):
		t.Fatal("unlock error did not return")
	}
	tt.Frame()
	card, _ := tt.Find("保险库卡片")
	feedback, ok := tt.Find("解锁错误")
	if a.online || a.busy || a.pass != "" || !ok || a.unlockError == "" || feedback.Y < card.Y || feedback.Y+feedback.H > card.Y+card.H {
		t.Fatal("failed unlock did not show inline error or clear input")
	}
	if err = tt.Click("主密码"); err != nil {
		t.Fatal(err)
	}
	tt.Type("correcting input")
	if a.unlockError != "" {
		t.Fatal("editing did not clear stale error")
	}
	a.dir = filepath.Join(t.TempDir(), "ssh-client-workbench-preview-qa")
	tt.Frame()
	if !tt.HasText("测试保险库 · 不要录入真实凭据") {
		t.Fatal("test vault marker hidden")
	}
}
