package desktop

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"sshclient/docs/design"
	"sshclient/internal/core/approval"
	"sshclient/internal/core/auditlog"
	"sshclient/internal/platform/systemauth"
	"sshclient/internal/ui/desktop/components"
)

type approvalPromptState struct {
	password, status      string
	busy, submitting      bool
	direct                bool
	resumed               bool
	passwordMode          bool
	cancel                context.CancelFunc
	sequence              uint64
	requestKey            string
	closed, autoAttempted bool
	autoQueued            bool
	flow                  *approvalAuthFlow
	host                  *mygo.Window
	presentation          *systemauth.EmbeddedPresentation
	anchor                anchorTracker
	autoRetryUsed         bool
	autoRetryAt           time.Time
	systemAttempt         bool
	// lifetime is the owner-chosen session duration in seconds. A caller only
	// suggests one; the owner decides before approving.
	lifetime    int
	idleSeconds int
	grantKey    string
	// noIdle keeps the grant alive for its whole lifetime: the owner unticks
	// the idle disconnect.
	noIdle           bool
	skipMediumReview bool
	focusPassword    bool
}

// grantLifetimeOptions are the durations the owner can hand out. The requester
// cannot pick one of its own.
func grantLifetimeOptions() []int {
	return []int{15 * 60, 30 * 60, 60 * 60, 2 * 60 * 60, 3 * 60 * 60,
		6 * 60 * 60, 9 * 60 * 60, 12 * 60 * 60, 24 * 60 * 60}
}

// grantLifetimeChipLabel keeps five durations inside one row of the popup.
func grantLifetimeChipLabel(seconds int) string {
	if seconds < 3600 {
		return fmt.Sprintf(tr(nil, "%d 分"), seconds/60)
	}
	return fmt.Sprintf(tr(nil, "%d 小时"), seconds/3600)
}

func defaultGrantLifetime(r approval.Request) int {
	requested := r.Operation.Grant.LifetimeSeconds
	for _, option := range grantLifetimeOptions() {
		if requested == option {
			return option
		}
	}
	return 6 * 60 * 60
}

func (s *approvalPromptState) chosenLifetime(r approval.Request) int {
	if s.lifetime > 0 {
		return s.lifetime
	}
	return defaultGrantLifetime(r)
}

type approvalTerms struct {
	lifetime, idleSeconds    int
	noIdle, skipMediumReview bool
}

func (s *approvalPromptState) chosenIdle(r approval.Request) int {
	lifetime := s.chosenLifetime(r)
	if s.noIdle {
		return lifetime
	}
	idle := s.idleSeconds
	if idle <= 0 {
		idle = 15 * 60
	}
	return min(idle, lifetime)
}

func (s *approvalPromptState) initializeGrant(r approval.Request) {
	s.initializeGrantWithDefault(r, 15*60)
}

func (s *approvalPromptState) initializeGrantWithDefault(r approval.Request, idle int) {
	if r.Operation.Kind != "grant" || r.Status != "pending" {
		return
	}
	key := approvalRequestKey(r)
	if s.grantKey == key {
		return
	}
	s.grantKey = key
	s.skipMediumReview = false
	s.lifetime = defaultGrantLifetime(r)
	s.noIdle = idle == 0
	s.idleSeconds = idle
	if r.Renewal {
		s.lifetime = r.Operation.Grant.LifetimeSeconds
		s.noIdle = r.Operation.Grant.IdleSeconds >= s.lifetime
		if !s.noIdle {
			s.idleSeconds = r.Operation.Grant.IdleSeconds
		} else {
			s.idleSeconds = 15 * 60
		}
	}
	if s.idleSeconds <= 0 {
		s.idleSeconds = 15 * 60
	}
}

func (a *app) initializeApprovalGrant(r approval.Request, s *approvalPromptState) {
	if r.Operation.Kind != "grant" || r.Status != "pending" || s.grantKey == approvalRequestKey(r) {
		return
	}
	s.initializeGrantWithDefault(r, a.sessionIdleSeconds())
	if s.noIdle && !r.Renewal {
		s.idleSeconds = behaviorMinutes(a.behavior.SessionIdleMinutes, true) * 60
	}
	if terms, ok := a.approvalTerms[approvalRequestKey(r)]; ok {
		s.lifetime, s.idleSeconds, s.noIdle = terms.lifetime, terms.idleSeconds, terms.noIdle
		s.skipMediumReview = terms.skipMediumReview
	}
}

func (a *app) changeApprovalTerms(r approval.Request, s *approvalPromptState, change func()) {
	if s.submitting {
		return
	}
	s.stopAttempt()
	s.autoAttempted, s.autoRetryAt = true, time.Time{}
	key := approvalRequestKey(r)
	if a.approvalAutoAttempted == nil {
		a.approvalAutoAttempted = make(map[string]bool)
	}
	a.approvalAutoAttempted[key] = true
	change()
	if a.approvalTerms == nil {
		a.approvalTerms = make(map[string]approvalTerms)
	}
	a.approvalTerms[key] = approvalTerms{s.lifetime, s.idleSeconds, s.noIdle, s.skipMediumReview}
}

func (a *app) pruneApprovalTerms() {
	pending := make(map[string]bool)
	for _, r := range a.requests {
		if r.Status == "pending" {
			pending[approvalRequestKey(r)] = true
		}
	}
	for key := range a.approvalTerms {
		if !pending[key] {
			delete(a.approvalTerms, key)
		}
	}
	for key := range a.approvalAutoAttempted {
		if !pending[key] {
			delete(a.approvalAutoAttempted, key)
		}
	}
}

var approvalWindowHeight = int(design.Length("size-approval-prompt-height"))

func (a *app) approvalPromptHeight(r approval.Request, state *approvalPromptState) int {
	height := approvalWindowHeight
	if state.resumed || !state.direct && (state.passwordMode || !a.approvalSystemReady()) {
		height = int(design.Length("size-approval-password-height"))
	}
	// Scope rows and contextual evidence must fit above the fixed controls.
	op := r.Operation
	switch {
	case operationReview(r) && r.ContextRisk != nil:
		height += int(design.Length("size-approval-context-extra"))
	case op.Kind == "grant" && op.Grant.Permission != approval.MaintenancePermission && (op.Grant.ReadRoot != "" || op.Grant.WriteRoot != ""):
		height += int(design.Length("size-approval-scope-extra"))
	case operationReview(r) && op.Command != "":
		height += int(design.Length("size-approval-command-height")) - approvalWindowHeight
	}
	return height
}

// Authentication stays below the scroll area so long commands cannot hide the
// decision. Rendering this view never starts system authentication.
func (a *app) approvalPrompt(c *ui.Context, r approval.Request, state *approvalPromptState, decide func(bool, bool), close func()) {
	components.ApplyTheme(c, false)
	applicant := peerName(r)
	if applicant == "" {
		applicant = tr(c, "本机客户端")
	}
	a.initializeApprovalGrant(r, state)
	ui.Column(c).Fill().Background(c.Theme().Background).Padding(design.Length("spacing-space-lg"), design.Length("spacing-approval-prompt-inline")).Gap(design.Length("spacing-space-sm")).Children(func() {
		a.approvalHeader(c, r, applicant)
		if state.status != "" {
			ui.Text(c, reviewText(state.status)).FillWidth().Shrink(0).MaxLines(2).FontSize(11).TextColor(c.Theme().Danger)
		}
		ui.Scroll(c).FillWidth().Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				review := r
				if r.Status == "pending" && r.Operation.Kind == "grant" {
					review.Operation.Grant.SkipMediumReview = state.skipMediumReview
				}
				a.approvalCard(c, review)
				if r.Operation.Kind != "grant" {
					requestOperationReview(c, r, false)
				}
			})
		})
		if r.Operation.Kind == "grant" && r.Status == "pending" {
			a.approvalGrantChoices(c, r, state)
		}
		ui.Box(c).FillWidth().Height(design.Length("size-review-divider")).Shrink(0).Background(c.Theme().Border)
		a.approvalDecisionControls(c, r, state, decide, close)
	})
}

func approvalRefusal(c *ui.Context) ui.Element {
	return components.Button(c, tr(c, "拒绝")).Height(design.Length("size-approval-decision")).Border(1, c.Theme().Border)
}

// Both approval surfaces share one password field, decision row and native anchor.
func (a *app) approvalDecisionControls(c *ui.Context, r approval.Request, state *approvalPromptState, decide func(bool, bool), close func()) {
	if state.direct {
		canAllow := state.canAllow(r)
		if missingUnlockTarget(r) {
			ui.Text(c, tr(c, "请先连接并核对主机指纹，再重新申请。")).FillWidth().FontSize(12).TextColor(c.Theme().Warning)
		} else if !canAllow {
			ui.Text(c, tr(c, "申请已失效，请重新发起。")).FillWidth().FontSize(12).TextColor(c.Theme().Danger)
		}
		ui.Row(c).FillWidth().Shrink(0).Gap(8).Children(func() {
			if approvalRefusal(c).Disabled(state.busy).Clicked() || !state.busy && c.Shortcut(0, ui.KeyEscape) {
				decide(false, false)
			}
			ui.Spacer(c).Grow(1)
			if components.PrimaryButton(c, tr(c, "同意")).Height(design.Length("size-approval-decision")).Disabled(state.busy || !canAllow).Clicked() {
				decide(true, false)
			}
		})
		return
	}
	if delay := time.Until(state.autoRetryAt); delay > 0 {
		c.After(delay)
	}
	systemReady := a.approvalSystemReady()
	showField := state.passwordMode || !systemReady
	verifying := state.busy && !state.submitting
	nativeIcon := state.presentation != nil && verifying && state.systemAttempt
	method := a.systemAuthenticationMethod(c)
	var anchor ui.Element
	hasAnchor := false
	if showField {
		var input ui.Element
		input, anchor = components.AuthenticationPasswordWithAnchor(c.Key("approval-password"), &state.password,
			tr(c, "保险库主密码"), method, systemReady, state.submitting, nativeIcon)
		hasAnchor = systemReady
		input.Placeholder(tr(c, "保险库主密码")).AutoFocus()
		if state.focusPassword {
			input.Focus()
			state.focusPassword = false
		}
		if input.Changed() {
			state.status = ""
			if nativeIcon {
				password := state.password
				state.stopAttempt()
				state.password = password
			}
		}
		if (input.Submitted() || approvalEnter(c)) && state.password != "" && !state.busy && !state.submitting {
			decide(true, false)
		}
	} else if !state.busy && !state.submitting && approvalEnter(c) {
		state.expandPassword()
		showField = true
	}
	ui.Row(c).FillWidth().Shrink(0).Gap(8).AlignItems(ui.Center).Justify(ui.End).Wrap().Children(func() {
		if approvalRefusal(c).Disabled(state.submitting).Clicked() {
			if state.busy {
				state.stopAttempt()
			}
			decide(false, false)
			return
		}
		ui.Spacer(c).Grow(1)
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if systemReady && !showField && masterPasswordAction(c.Key("approval-password-action"), state.submitting).Clicked() {
				state.expandPassword()
			}
			if state.submitting || showField {
				label := approvalConsentLabel(r)
				if state.submitting {
					label = tr(c, "正在提交…")
				}
				allow := components.Button(c, label, components.ButtonOptions{Variant: components.Primary, Busy: state.submitting,
					Disabled: state.password == "" || verifying}).Height(design.Length("size-approval-decision"))
				if allow.Clicked() {
					decide(true, false)
				}
			}
			if systemReady && !showField {
				anchor = components.SystemAuthenticationButton(c.Key("approval-system-action"), method, state.submitting, verifying && state.systemAttempt, nativeIcon).
					Background(ui.Hex(design.Color(c.Theme().Dark, "color-accentsoft")))
				hasAnchor = true
			}
		})
	})
	if state.presentation != nil {
		var bounds ui.Rect
		if hasAnchor {
			bounds = anchor.Bounds()
		}
		state.placeAuthentication(bounds)
		if state.anchor.follow(bounds, state.presentation.Ready(), nativeIcon, systemReady) {
			c.After(33 * time.Millisecond)
		}
	}
	if hasAnchor && anchor.Clicked() && !state.submitting {
		if state.busy {
			state.stopAttempt()
		}
		state.password = ""
		decide(true, true)
	}
	if c.Shortcut(0, ui.KeyEscape) || c.Shortcut(ui.Cmd, ui.KeyPeriod) {
		if state.submitting {
			return
		}
		if state.busy {
			state.cancelVerification()
		} else {
			state.password = ""
			close()
		}
	}
}

// peerName is the process the broker saw, which is what can be checked. The
// caller's own label is only a fallback when the platform cannot report one.
func peerName(r approval.Request) string {
	p := r.Peer
	if p.Path != "" || p.Bundle != "" || p.CodeID != "" {
		return reviewText(auditlog.ApplicationName(auditlog.Event{Executable: p.Path, Bundle: p.Bundle, ExecutableID: p.CodeID}))
	}
	if p.PID > 0 {
		return fmt.Sprintf("PID %d", p.PID)
	}
	applicant, _ := approvalApplicant(r)
	return applicant
}

func approvalQuestion(c *ui.Context, r approval.Request, applicant string) string {
	op := r.Operation
	if r.Renewal {
		return compactApprovalTitle(r)
	}
	switch op.Kind {
	case "replace":
		return fmt.Sprintf(tr(c, "允许「%s」覆盖这个文件？"), applicant)
	case "remove":
		return fmt.Sprintf(tr(c, "允许「%s」删除这个文件？"), applicant)
	case "exec":
		return fmt.Sprintf(tr(c, "允许「%s」执行这条命令？"), applicant)
	}
	if op.Kind != "grant" {
		return fmt.Sprintf(tr(c, "允许「%s」%s？"), applicant, operationTitle(op.Kind))
	}
	var question string
	switch {
	case op.Grant.Permission == approval.MaintenancePermission:
		question = tr(c, "允许「%s」为服务器准备维护？")
	case op.Grant.ReadRoot != "" || op.Grant.WriteRoot != "":
		question = tr(c, "允许「%s」访问指定目录？")
	case op.Grant.Permission == "guarded":
		question = tr(c, "允许「%s」受控访问这台服务器？")
	case op.Grant.Permission == "full" && op.PathProtection:
		question = tr(c, "允许「%s」按服务器策略读写？")
	case op.Grant.Permission == "full":
		question = tr(c, "允许「%s」完整控制这台服务器？")
	default:
		question = tr(c, "允许「%s」只读访问这台服务器？")
	}
	return fmt.Sprintf(question, applicant)
}

func (a *app) approvalHeader(c *ui.Context, r approval.Request, applicant string) {
	ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(10).DragWindow().Children(func() {
		mark := design.Length("size-approval-mark")
		ui.Image(c, vaultLogo).Size(mark, mark).Shrink(0)
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			note := tr(c, "服务器操作授权")
			if r.Renewal {
				permission, _, _ := approvalPermission(r)
				note = boundedExcerpt(applicant, 40) + " · " + permission
			} else if r.Peer == (approval.Peer{}) && !r.OwnerIssued {
				_, note = approvalApplicant(r)
			}
			ui.Text(c, note).FillWidth().FontSize(design.TypeSize("type-native-hint")).TextColor(c.Theme().TextMuted)
			ui.Text(c, approvalQuestion(c, r, boundedExcerpt(applicant, 40))).FillWidth().FontSize(design.TypeSize("type-native-dialog")).Bold()
		})
	})
}

var approvalCardToggleSize = design.Length("size-approval-card-toggle")

// approvalCard reports whether the user has expanded the technical details.
func (a *app) approvalCard(c *ui.Context, r approval.Request) bool {
	op := r.Operation
	permission, actions, caution := approvalPermission(r)
	target := op.Endpoint
	if target == "" {
		target = op.Host
	}
	name := a.approvalServerName(r)
	if name == "" {
		name = target
	}
	if followsUnlock(r) && op.Endpoint != "" && name == target {
		name = tr(c, "服务器")
	}
	if followsUnlock(r) && op.Endpoint == "" {
		name = tr(c, "连接 ID") + " · " + op.Host
		target = name
		if op.Kind == "grant" {
			actions = permission
			// Policy details are known only after unlocking.
			caution = ""
		}
	}

	card := ui.Column(c).Key(r.ID).FillWidth().Gap(design.Length("spacing-native-field")).Padding(design.Length("spacing-approval-panel"), design.Length("spacing-space-md")).Radius(design.Length("radius-window-panel")).
		Background(c.Theme().Surface).Border(1, c.Theme().Border)
	expanded := ui.Local(card, "details", func() bool { return false })
	card.Children(func() {
		ui.Row(c).FillWidth().Gap(2).AlignItems(ui.Center).Children(func() {
			label := components.Button(c, "", components.ButtonOptions{Variant: components.Quiet}).Grow(1).MinWidth(0).Height(design.Length("size-approval-card-heading")).
				Padding(0).Justify(ui.Start).Label(reviewText(name))
			label.Children(func() {
				text := ui.Text
				if name == target {
					text = reviewLiteral
				}
				text(c, reviewText(name)).FontSize(design.TypeSize("type-native-detail-title")).Bold().SingleLine()
			})
			if label.Clicked() {
				*expanded = !*expanded
				c.Invalidate()
			}
			chevron := components.SVGButton(c, components.ChevronRightIcon, tr(c, "详情")).Size(approvalCardToggleSize, approvalCardToggleSize)
			if *expanded {
				chevron.Rotate(90)
			}
			if chevron.Clicked() {
				*expanded = !*expanded
				c.Invalidate()
			}
		})
		if target != name {
			address := reviewLiteral(c, reviewText(target)).FillWidth().Selectable().FontSize(design.TypeSize("type-native-small")).TextColor(c.Theme().TextMuted)
			if op.Kind == "grant" && !followsUnlock(r) && (actions != "" || caution != "") {
				address.Margin(0, 0, design.Length("spacing-native-field"), 0)
			}
		}
		if followsUnlock(r) && op.Endpoint != "" {
			reviewTargetFingerprint(c, r)
			if r.LockedCommand() {
				ui.Text(c, tr(c, "本次操作 · 有效至 ")+a.reviewExpiry(r).Local().Format("01-02 15:04:05")).FillWidth().FontSize(11).TextColor(c.Theme().TextMuted)
			}
		}
		if op.Kind == "grant" && (op.Grant.ReadRoot != "" || op.Grant.WriteRoot != "") {
			requestGrantRoots(c, op.Grant)
		}
		if actions != "" {
			ui.Text(c, actions).FillWidth().FontSize(design.TypeSize("type-native-small"))
		}
		if caution != "" {
			color := c.Theme().Warning
			if (op.Kind == "grant" && op.Grant.Permission == "read") || (op.Kind == "exec" && operationReview(r)) {
				color = c.Theme().TextMuted
			}
			ui.Text(c, caution).FillWidth().FontSize(design.TypeSize("type-native-small")).TextColor(color)
		}
		if *expanded {
			ui.Box(c).FillWidth().Height(design.Length("size-review-divider")).Background(c.Theme().Border)
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				reviewRow(c, tr(c, "申请方"), peerName(r))
				requestTechnicalReview(c, r)
			})
		}
	})
	return *expanded
}

// approvalGrantChoices are the owner's limits for the approved session.
func (a *app) approvalGrantChoices(c *ui.Context, r approval.Request, state *approvalPromptState) {
	a.approvalDurationChoices(c, r, state)
	a.approvalRiskChoice(c, r, state)
}

func (a *app) approvalDurationChoices(c *ui.Context, r approval.Request, state *approvalPromptState) {
	lifetime := state.chosenLifetime(r)
	lifetimes := grantLifetimeOptions()
	durationLabels := make([]string, len(lifetimes))
	for i, seconds := range lifetimes {
		durationLabels[i] = grantLifetimeChipLabel(seconds)
	}
	idles := []int{0, 5, 10, 15, 20, 30}
	idleLabels := []string{tr(c, "闲置不断开")}
	for _, minutes := range idles[1:] {
		if minutes*60 > lifetime {
			break
		}
		idleLabels = append(idleLabels, fmt.Sprintf(tr(c, "%d 分钟"), minutes))
	}
	idle := idleLabels[0]
	if !state.noIdle {
		idle = fmt.Sprintf(tr(c, "%d 分钟"), state.chosenIdle(r)/60)
	}
	ui.Row(c).FillWidth().Shrink(0).Gap(12).Disabled(state.submitting).Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, tr(c, "最长授权")).FontSize(12).TextColor(c.Theme().TextMuted)
			if i := approvalTermSelect(c, tr(c, "授权时长"), grantLifetimeChipLabel(lifetime), durationLabels); i >= 0 {
				a.changeApprovalTerms(r, state, func() { state.lifetime = lifetimes[i] })
			}
		})
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, tr(c, "闲置断开")).FontSize(12).TextColor(c.Theme().TextMuted)
			if i := approvalTermSelect(c, tr(c, "会话闲置时长"), idle, idleLabels); i >= 0 {
				a.changeApprovalTerms(r, state, func() {
					state.noIdle = idles[i] == 0
					if !state.noIdle {
						state.idleSeconds = idles[i] * 60
					}
				})
			}
		})
	})
}

func approvalTermSelect(c *ui.Context, label, value string, choices []string) int {
	menu := ui.SelectBase(c, &value)
	menu.Trigger.FillWidth().Height(design.Length("size-approval-duration")).Radius(6).Padding(0, 8).Gap(5).
		Background(c.Theme().Surface).Border(1, c.Theme().Border).Label(label).Children(func() {
		ui.Text(c, value).FontSize(12).SingleLine().Grow(1).MinWidth(0)
		ui.Icon(c, components.ChevronDownIcon).Size(10, 10).TextColor(c.Theme().TextMuted)
	})
	menu.Popup(func(panel ui.Element) {
		panel.MinWidth(86).Padding(3).Background(c.Theme().Surface).Border(1, c.Theme().Border).Radius(8)
		for _, choice := range choices {
			item := menu.Item(choice).Height(26).Padding(0, 8)
			if item.Highlighted() {
				item.Background(c.Theme().Accent.Alpha(.12))
			}
			item.Children(func() { ui.Text(c, choice).FontSize(12) })
		}
	})
	if menu.Trigger.Changed() {
		return slices.Index(choices, value)
	}
	return -1
}

func (a *app) approvalRiskChoice(c *ui.Context, r approval.Request, state *approvalPromptState) {
	if r.Operation.Grant.Permission == "guarded" {
		mediumReviewControl(c, tr(c, "确认中风险文件操作"), !state.skipMediumReview, state.submitting, func(confirm bool) {
			a.changeApprovalTerms(r, state, func() { state.skipMediumReview = !confirm })
		})
	}
}

const mediumReviewOffNotice = "授权范围内符合条件的文件操作将跳过逐项确认。未知命令仍需确认，高风险操作仍会被拒绝。"

func mediumReviewControl(c *ui.Context, label string, confirmed, disabled bool, change func(bool)) {
	ui.Column(c).FillWidth().MinWidth(0).Shrink(0).Gap(design.Length("spacing-native-field")).Children(func() {
		ui.Row(c).FillWidth().MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, label).Grow(1).MinWidth(0).FontSize(11)
			confirm := confirmed
			if ui.Switch(c, &confirm).Label(tr(c, "中风险文件操作确认开关")).Shrink(0).Disabled(disabled).Changed() && confirm != confirmed {
				change(confirm)
			}
		})
		if !confirmed {
			ui.Text(c, tr(c, mediumReviewOffNotice)).FillWidth().FontSize(11).TextColor(c.Theme().Warning)
		}
	})
}

func approvalConsentLabel(r approval.Request) string {
	if operationReview(r) {
		return tr(nil, "允许本次操作")
	}
	if r.Renewal {
		return tr(nil, "续期操作授权")
	}
	return tr(nil, "允许操作")
}

func (a *app) approvalSystemReady() bool {
	if !a.authStatus.Enabled || !a.authStatus.Available {
		return false
	}
	// An embedded biometric view cannot display the macOS login-password
	// fallback. Without Touch ID the app uses its own vault-password field.
	return a.auth == nil || !a.auth.SupportsEmbedded() || a.authStatus.Name == "Touch ID"
}

// approvalEnter reports Enter anywhere in the prompt, so the owner can reveal
// the password field or submit it without aiming at a control.
func approvalEnter(c *ui.Context) bool { return c.Shortcut(0, ui.KeyEnter) }

func (a *app) approvalActions(c *ui.Context, r approval.Request, state *approvalPromptState, decide func(bool, bool), close func()) {
	if state.status != "" {
		ui.Scroll(c).FillWidth().MaxHeight(54).Children(func() {
			ui.Text(c, reviewText(state.status)).FillWidth().FontSize(12).TextColor(c.Theme().Danger).Label(tr(c, "授权错误"))
		})
	}
	if r.Operation.Kind == "grant" && r.Status == "pending" {
		a.initializeApprovalGrant(r, state)
		a.approvalGrantChoices(c, r, state)
	}
	a.approvalDecisionControls(c, r, state, decide, close)
}

// The broker still verifies a fresh proof for the exact reviewed request.
func (a *app) showApproval(r approval.Request) {
	if !a.startup.mayPopup() || a.presence.quitting {
		return
	}
	a.clearInlineApproval()
	state := &approvalPromptState{direct: a.directReview(r), resumed: followsUnlock(r)}
	var win *mygo.Window
	ready := false
	current := func() bool {
		return !state.closed && a.popupApproval == state && a.approvalWin == win && win != nil && !win.IsDestroyed() && a.pendingApproval(r)
	}
	queue := func() {
		if win == nil {
			return
		}
		readiness := authReadiness{windowReady: ready, visible: win.IsVisible(), focused: win.IsFocused(), active: win.IsPanel() || a.isActive(), systemReady: a.approvalSystemReady()}
		state.queueAutomatic(r, readiness, time.Now, win.Update, func() bool {
			return current() && win.IsVisible() && win.IsFocused() && (win.IsPanel() || a.isActive()) && a.approvalSystemReady()
		})
	}
	promptHeight := a.approvalPromptHeight(r, state)
	win = newReviewPanel(mygo.WindowOptions{Title: a.approvalWindowTitle(r), Width: int(design.Length("size-authorization-prompt")), Height: promptHeight, MinWidth: 380, MinHeight: approvalWindowHeight,
		Content: ui.View(func(c *ui.Context) {
			a.approvalPrompt(c, r, state, func(allow, system bool) { state.start(r, allow, system, false) }, func() { win.Close() })
			if needed := a.approvalPromptHeight(r, state); ready && needed > promptHeight {
				promptHeight = needed
				win.Update(func() {
					if current() {
						if width, height := win.ContentSize(); height < needed {
							win.SetContentSize(width, needed)
						}
					}
				})
			}
			queue()
		})})
	state.host = win
	a.approvalWin, a.popupApproval = win, state
	a.approvalID, a.approvalNonce = r.ID, r.Nonce
	a.bindApprovalFlow(r, state, win.Update, current, win.Close)
	win.OnReadyToShow(func() {
		ready = true
		if !current() || a.presence.quitting || !a.startup.mayPopup() {
			return
		}
		showReviewPanel(win)
		queue()
	})
	win.OnFocus(queue)
	win.OnShow(queue)
	win.OnHide(func() { state.stopAttempt() })
	win.OnClosed(func() {
		state.dispose()
		if a.popupApproval == state {
			a.popupApproval = nil
		}
		if a.approvalWin == win {
			a.approvalWin, a.popupApproval = nil, nil
			a.approvalID, a.approvalNonce = "", ""
		}
	})
}
