package desktop

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"sshclient/docs/design"
	"sshclient/internal/ui/desktop/components"
)

var vaultLogo = ui.MustParseSVG(design.VaultLogo)

func (a *app) lockedView(c *ui.Context) {
	a.lockedContent(c, nil)
}

// Only the main window needs a backdrop around the card. A standalone
// approval panel is itself the card, clipped by the native window.
func (a *app) lockedContent(c *ui.Context, panel *unlockPanelLayout) {
	t := c.Theme()
	state := a.ensureUnlockState()
	if !state.autoRetryAt.IsZero() {
		if delay := time.Until(state.autoRetryAt); delay > 0 {
			c.After(delay)
		}
	}
	systemReady := !a.create && a.unlockSystemReady()
	usePassword := a.create || state.passwordMode || !systemReady
	verifying := state.busy
	nativeIcon := state.presentation != nil && verifying && state.systemAttempt
	backdrop, surface := t.Surface.Mix(t.Background, 0.4), t.Background
	if t.Dark {
		backdrop, surface = t.Background, t.Surface
	}
	title, button := tr(c, "解锁保险库"), tr(c, "解锁")
	review := a.lockedGrant
	if review != nil {
		r := review.request()
		template := tr(c, "「%s」请求访问服务器")
		if r.LockedCommand() {
			template = tr(c, "「%s」请求执行命令")
		}
		title = fmt.Sprintf(template, boundedExcerpt(peerName(r), 40))
		button = tr(c, "解锁并查看")
	}
	if a.create {
		title, button = tr(c, "创建本机保险库"), tr(c, "创建保险库")
	}
	var details bool
	content := func() {
		header := ui.Column(c).FillWidth().AlignItems(ui.Center).Gap(10)
		if panel != nil {
			header.DragWindow()
		}
		header.Children(func() {
			size := design.Length("size-vault-logo")
			ui.Image(c, vaultLogo).Size(size, size).Shrink(0)
			ui.Text(c, title).FontSize(22).Bold().TextAlign(ui.Center)
			if review != nil {
				ui.Text(c, tr(c, "解锁后核对服务器，再决定是否同意。")).FontSize(13).TextColor(t.TextMuted).FillWidth().TextAlign(ui.Center)
			}
			if a.create {
				ui.Text(c, tr(c, "为这台电脑上的连接资料设置一个主密码。")).FontSize(13).TextColor(t.TextMuted).FillWidth().TextAlign(ui.Center)
			}
		})
		if review != nil {
			r := review.request()
			details = a.approvalCard(c, r)
			if r.LockedCommand() {
				requestOperationReview(c, r, false)
			}
		}
		submitted, systemClicked, cancelClicked := false, false, false
		var anchor ui.Rect
		ui.Column(c).FillWidth().Gap(12).Children(func() {
			if usePassword {
				// Mode-specific keys prevent a newly expanded field from
				// reusing the method row's previously committed bounds.
				input, action := components.AuthenticationPasswordWithAnchor(c.Key("vault-unlock-password"), &a.pass, tr(c, "主密码"), a.systemAuthenticationMethod(c), systemReady, a.busy && !nativeIcon, nativeIcon)
				input.Placeholder(tr(c, "输入主密码")).Tooltip(tr(c, "本机保险库主密码，与服务器登录密码不同")).AutoFocus()
				action.Disabled(a.busy)
				submitted, systemClicked = input.Submitted(), systemReady && action.Clicked()
				if systemReady {
					anchor = action.Bounds()
				}
				if nativeIcon && (input.Changed() || submitted) {
					password := a.pass
					a.cancelUnlockAttempt()
					a.pass = password
				}
				if input.Changed() {
					state.passwordMode = true
					a.unlockError = ""
				}
				if a.create {
					input, _ := components.AuthenticationPasswordWithAnchor(c.Key("vault-unlock-confirm"), &a.confirm, tr(c, "确认主密码"), components.SystemAuthenticationMethod{}, false, a.busy, false)
					input.Placeholder(tr(c, "再次输入主密码"))
					if input.Changed() {
						state.passwordMode = true
						a.unlockError = ""
					}
					submitted = submitted || input.Submitted()
					ui.Text(c, tr(c, "请使用较长、独立的主密码，用于保护已保存的连接。")).FillWidth().FontSize(12).TextColor(t.TextMuted)
				}
			} else {
				useMasterPassword := false
				ui.Row(c).FillWidth().Gap(8).Height(design.Length("size-authentication-action")).AlignItems(ui.Center).Children(func() {
					useMasterPassword = masterPasswordAction(c.Key("vault-password-action"), false).AutoFocus().Clicked()
					ui.Spacer(c).Grow(1)
					if verifying {
						cancelClicked = cancelVerificationButton(c.Key("vault-cancel-verification")).Clicked()
					}
					action := components.SystemAuthenticationButton(c.Key("vault-unlock-system"), a.systemAuthenticationMethod(c), a.busy, a.busy, nativeIcon).
						Background(ui.Hex(design.Color(t.Dark, "color-accentsoft")))
					anchor, systemClicked = action.Bounds(), action.Clicked()
				})
				if useMasterPassword || !systemClicked && c.Shortcut(0, ui.KeyEnter) {
					a.expandUnlockPassword()
				}
			}
			a.authenticationHint(c, state.systemAttempt)
			if r := a.lockReceipt; r != nil && !r.completed {
				ui.Text(c, r.message()).FillWidth().FontSize(12).TextColor(t.TextMuted)
			} else if r != nil && r.failed {
				ui.Box(c).FillWidth().Padding(10, 12).Radius(8).Background(t.Danger.Alpha(0.07)).Children(func() {
					ui.Text(c, r.message()).FillWidth().FontSize(12).TextColor(t.Danger).Label(tr(c, "锁定错误"))
				})
			}
			if a.unlockError != "" {
				ui.Box(c).FillWidth().Padding(10, 12).Radius(8).Background(t.Danger.Alpha(0.07)).Children(func() {
					ui.Text(c, a.unlockError).FillWidth().FontSize(12).TextColor(t.Danger).Label(tr(c, "解锁错误"))
				})
			}
		})
		if state.presentation != nil {
			a.placeUnlockAuthentication(anchor)
			// Ask for one more frame only while no usable anchor exists yet
			// or right after the anchor moved; a stable anchor during an
			// authentication asked for 30 rebuilds a second before.
			if state.anchor.follow(anchor, state.presentation.Ready(), nativeIcon, systemReady) {
				c.After(33 * time.Millisecond)
			}
		}
		if usePassword || review != nil {
			ready := !a.busy && (a.pass != "" || !usePassword) && (!a.create || a.confirm != "") && (review == nil || !review.submitting)
			label := button
			if a.busy && !state.systemAttempt {
				label = tr(c, "正在解锁…")
				if a.create {
					label = tr(c, "正在创建…")
				}
			}
			clicked := false
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				if review != nil && approvalRefusal(c).Height(38).Disabled(review.submitting).Clicked() {
					a.refuseInitialGrant(review)
				}
				if verifying {
					cancelClicked = cancelVerificationButton(c.Key("vault-cancel-verification")).Clicked()
				}
				actionLabel := tr(c, "确认解锁")
				if review != nil {
					actionLabel = button
				}
				clicked = components.PrimaryButton(c, label).Grow(1).MinWidth(0).
					Height(38).Label(actionLabel).Disabled(!ready).Clicked()
			})
			if ready && (clicked || submitted) {
				if review != nil {
					a.beginReviewedUnlock(!usePassword, false, review)
				} else {
					a.unlock()
				}
			}
		}
		if verifying && (cancelClicked || c.Shortcut(0, ui.KeyEscape)) {
			a.cancelUnlockVerification()
		} else if panel != nil && !verifying && (c.Shortcut(0, ui.KeyEscape) || c.Shortcut(ui.Cmd, ui.KeyPeriod)) {
			panel.close()
		} else if systemClicked {
			if review != nil {
				a.beginReviewedUnlock(true, false, review)
			} else {
				a.systemUnlock()
			}
		}
	}
	testWarning := func() {
		if a.isTestVault() {
			ui.Text(c, tr(c, "测试保险库 · 不要录入真实凭据")).FillWidth().TextAlign(ui.Center).FontSize(12).TextColor(t.Warning)
		}
	}
	card := func() ui.Element {
		return ui.Column(c).FillWidth().Padding(design.Length("spacing-vault-card")).Gap(design.Length("spacing-vault-section")).
			Background(surface).Label(tr(c, "保险库卡片"))
	}
	if panel != nil {
		ui.Scroll(c).Fill().Background(surface).Children(func() {
			card().Shrink(0).Bind(&panel.body).Children(func() {
				content()
				testWarning()
				if review == nil && components.SVGButton(c, components.CloseIcon, tr(c, "关闭")).Absolute().Top(8).Right(8).Size(28, 28).Clicked() {
					panel.close()
				}
			})
		})
		panel.observe(c, unlockPanelShape{password: usePassword, verifying: verifying, details: details, message: a.unlockError, receipt: a.lockReceipt.message()})
		return
	}
	body := func() {
		frame := ui.Column(c).Grow(1).FillWidth().Center().Padding(28).Background(backdrop)
		if review != nil {
			_, height := c.Size()
			frame.MinHeight(height)
		}
		frame.Children(func() {
			ui.Column(c).FillWidth().MaxWidth(float32(unlockCardWidth(review))).Gap(16).Children(func() {
				card().Radius(16).Border(1, t.Border.Alpha(0.7)).Shadow(0, 8, 32, 0, ui.RGBA(0, 0, 0, 0.06)).Children(content)
				testWarning()
			})
		})
	}
	if review != nil {
		ui.Scroll(c).Fill().Background(backdrop).Children(body)
	} else {
		body()
	}
}
