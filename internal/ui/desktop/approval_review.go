package desktop

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"sshclient/docs/design"
	"sshclient/internal/core/approval"
	"sshclient/internal/core/operationrisk"
	"sshclient/internal/ui/desktop/components"
)

// Keep the decision separate from protocol diagnostics. Caller labels remain
// visibly self-reported; only the pairing fingerprint identifies a grant key.
func reviewRow(c *ui.Context, label, value string) {
	reviewValueRow(c, label, value, ui.Text)
}

func reviewLiteral(c *ui.Context, value string) ui.Element {
	return styleReviewLiteral(ui.Text(c, value))
}

func styleReviewLiteral(text ui.Element) ui.Element {
	return text.Font("JetBrains Mono, monospace").FontFeatures("liga=0", "calt=0")
}

func reviewLiteralRow(c *ui.Context, label, value string) {
	reviewValueRow(c, label, value, reviewLiteral)
}

func reviewValueRow(c *ui.Context, label, value string, text func(*ui.Context, string) ui.Element) {
	if value == "" {
		return
	}
	ui.Row(c).FillWidth().MinWidth(0).Gap(12).AlignItems(ui.Start).Children(func() {
		ui.Text(c, label).Width(76).Shrink(0).FontSize(12).TextColor(c.Theme().TextMuted)
		text(c, reviewText(value)).Grow(1).MinWidth(0).Selectable().FontSize(13)
	})
}

// Every current approval request authorizes a server operation. Key-use
// authorization has its own signing flow and must never inherit these grants.
func serverOperationAuthorizationLabel(c *ui.Context) ui.Element {
	return ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Label(tr(c, "授权类型：服务器操作")).Children(func() {
		ui.Icon(c, components.ShieldIcon).Size(16, 16).TextColor(c.Theme().Accent)
		ui.Text(c, tr(c, "服务器操作授权")).FontSize(12).Bold().TextColor(c.Theme().Accent)
	})
}

// Only guarded, delegated operations enter the pending queue. Their decision
// authorizes this immutable operation, never the remaining session.
func operationReview(r approval.Request) bool {
	return r.ParentID != "" && r.Status == "pending" && r.Operation.Kind != "grant" && !r.OwnerIssued
}

func approvalHeading(r approval.Request) string {
	if operationReview(r) {
		return tr(nil, "本次操作确认")
	}
	if r.Operation.Kind == "grant" {
		if r.Operation.Grant.Permission == approval.MaintenancePermission {
			return tr(nil, "维护准备授权")
		}
		if r.Status != "pending" {
			return tr(nil, "服务器操作会话授权")
		}
		if r.Renewal {
			// An authority that has been extended many times deserves to say so.
			if r.Renewals > 1 {
				return fmt.Sprintf(tr(nil, "会话已过期，允许续期？（连续第 %d 次）"), r.Renewals)
			}
			return tr(nil, "会话已过期，允许续期？")
		}
		return tr(nil, "允许持续访问服务器？")
	}
	return operationTitle(r.Operation.Kind)
}

func approvalAuthReason(r approval.Request) string {
	title := operationTitle(r.Operation.Kind)
	if operationReview(r) {
		title = tr(nil, "允许本次操作")
	}
	if r.Operation.Kind == "grant" {
		title = approvalActionLabel(r)
	}
	// The broker supplies this endpoint from the stored connection. Do not put
	// self-reported caller names or opaque request IDs into the OS prompt.
	target := []rune(reviewText(r.Operation.Endpoint))
	title = tr(nil, "服务器操作授权") + " · " + title
	if len(target) == 0 {
		return title
	}
	limit := min(96, max(1, 120-len([]rune(title))-3))
	if len(target) > limit {
		target = append(target[:limit-1], '…')
	}
	return title + " · " + string(target)
}

func approvalPermission(r approval.Request) (label, actions, caution string) {
	switch r.Operation.Kind {
	case "tunnel":
		return tr(nil, "SSH 隧道"), tr(nil, "转发 TCP 网络流量"), tr(nil, "监听端口可被同机其他进程使用；动态 SOCKS5 能连接任意 TCP 目标")
	case "grant":
		if r.Operation.Grant.Permission == approval.MaintenancePermission {
			actions := tr(nil, "系统检查 · APT 升级预览")
			if r.Operation.Grant.ReadRoot != "" {
				actions = tr(nil, "系统检查 · 备份下载 · APT 升级预览")
			}
			return tr(nil, "维护准备"), actions, tr(nil, "安装更新、重启及写入需另行授权")
		}
		if r.Operation.Grant.Permission == "guarded" {
			caution := ""
			if r.Operation.Grant.ReadRoot != "" || r.Operation.Grant.WriteRoot != "" {
				caution = tr(nil, "仅限授权目录；不含命令、终端、状态采样或容器日志")
			}
			if !r.ConfirmsMediumReview() {
				if r.Status == "pending" {
					return tr(nil, "限时受控"), "", caution
				}
				return tr(nil, "限时受控"), tr(nil, mediumReviewOffNotice), caution
			}
			return tr(nil, "限时受控"), tr(nil, "低风险放行 · 中风险确认 · 高风险拒绝"), caution
		}
		if r.Operation.Grant.ReadRoot != "" || r.Operation.Grant.WriteRoot != "" {
			return tr(nil, "限定目录访问"), tr(nil, "仅开放授权目录内的文件操作"), tr(nil, "不含命令、终端、状态采样或容器日志")
		}
		if r.Operation.Grant.Permission == "full" {
			if r.Operation.PathProtection {
				return tr(nil, "读写（受服务器策略限制）"), "", tr(nil, "护栏只拦常见破坏性命令，不能替代核对；交互终端不开放")
			}
			return tr(nil, "完整控制"), "", tr(nil, "可使用此 SSH 账户的全部权限，包括任意命令和文件修改")
		}
		caution := tr(nil, "可读取此账户有权访问的所有路径")
		if r.Operation.PathProtection {
			caution = tr(nil, "保护路径不可读取；其余路径仍受账户权限限制")
		}
		return tr(nil, "只读访问"), tr(nil, "浏览、下载文件，读取状态和容器日志"), caution
	case "exec":
		return tr(nil, "执行命令"), "", tr(nil, "使用此 SSH 账户的权限执行")
	case "shell":
		return tr(nil, "交互终端"), "", tr(nil, "可执行任意命令和修改文件")
	case "docker-terminal":
		return tr(nil, "容器终端"), "", tr(nil, "可在容器内执行任意命令")
	case "compose-update":
		return tr(nil, "更新项目"), "", tr(nil, "下载镜像并重建所选服务，可能短暂中断")
	case "remove":
		return tr(nil, "删除文件"), "", tr(nil, "删除后无法从此工具恢复")
	case "put", "put-resume", "replace", "mkdir", "rename", "chmod", "file-attributes":
		return tr(nil, "修改文件"), "", ""
	case "compose-plan", "list", "file-info", "get", "get-resume", "monitor", "docker-logs", "upgrade-preview":
		return tr(nil, "只读操作"), "", ""
	default:
		return tr(nil, "未知操作"), "", tr(nil, "请先核对请求详情")
	}
}

func requestReview(c *ui.Context, r approval.Request, serverNames ...string) {
	requestReviewWithLifetime(c, r, 0, serverNames...)
}

// requestReviewWithLifetime shows the duration the owner is about to grant,
// rather than the one the caller suggested.
func requestReviewWithLifetime(c *ui.Context, r approval.Request, lifetime int, serverNames ...string) {
	requestReviewWithTerms(c, r, lifetime, 0, serverNames...)
}

func grantTermsText(c *ui.Context, lifetime, idle int) string {
	if idle >= lifetime {
		return fmt.Sprintf(tr(c, "最长 %s · 闲置不断开"), grantDuration(lifetime))
	}
	return fmt.Sprintf(tr(c, "最长 %s · 闲置 %s 后失效"), grantDuration(lifetime), grantDuration(idle))
}

func requestReviewWithTerms(c *ui.Context, r approval.Request, lifetime, idle int, serverNames ...string) {
	op := r.Operation
	panel := ui.Column(c).Key(r.ID).FillWidth().MinWidth(0).Gap(12)
	details := ui.Local(panel, "details", func() bool { return false })
	panel.Children(func() {
		ui.Text(c, approvalHeading(r)).FontSize(design.TypeSize("type-approval-review-title")).Bold().FillWidth()
		ui.Column(c).FillWidth().MinWidth(0).Padding(12).Gap(12).Radius(12).Background(c.Theme().Surface).Border(1, c.Theme().Border).Children(func() {
			ui.Row(c).FillWidth().MinWidth(0).Gap(12).AlignItems(ui.Start).Children(func() {
				ui.Text(c, tr(c, "申请方")).Width(76).Shrink(0).FontSize(12).TextColor(c.Theme().TextMuted)
				ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					ui.Text(c, peerName(r)).FillWidth().Selectable().FontSize(15).Bold()
					if r.Peer.Bundle != "" {
						reviewLiteral(c, reviewText(r.Peer.Bundle)).FillWidth().Selectable().FontSize(12)
					}
					if !r.OwnerIssued && r.Peer == (approval.Peer{}) {
						ui.Text(c, tr(c, "自报名称 · 未验证软件身份")).FillWidth().FontSize(11).TextColor(c.Theme().TextMuted)
					}
				})
			})
			target := op.Endpoint
			if target == "" {
				target = op.Host
			}
			ui.Row(c).FillWidth().MinWidth(0).Gap(12).AlignItems(ui.Start).Children(func() {
				ui.Text(c, tr(c, "服务器")).Width(76).Shrink(0).FontSize(12).TextColor(c.Theme().TextMuted)
				ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					if len(serverNames) > 0 && serverNames[0] != "" && serverNames[0] != target {
						ui.Text(c, reviewText(serverNames[0])).FillWidth().FontSize(14).Bold()
					}
					reviewLiteral(c, reviewText(target)).FillWidth().Selectable().FontSize(13)
				})
			})
			if followsUnlock(r) {
				reviewTargetFingerprint(c, r)
			}
			ui.Box(c).FillWidth().Height(1).Background(c.Theme().Border)
			permission, actions, caution := approvalPermission(r)
			ui.Row(c).FillWidth().MinWidth(0).Gap(12).AlignItems(ui.Start).Children(func() {
				ui.Text(c, tr(c, "授权范围")).Width(76).Shrink(0).FontSize(12).TextColor(c.Theme().TextMuted)
				ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
					color := c.Theme().Accent
					if caution != "" && !(op.Kind == "grant" && op.Grant.Permission == "read") {
						color = c.Theme().Warning
					}
					if permission != approvalHeading(r) {
						ui.Text(c, permission).FontSize(14).Bold().TextColor(color)
					}
					if actions != "" {
						ui.Text(c, actions).FillWidth().FontSize(12)
					}
					if caution != "" {
						ui.Text(c, caution).FillWidth().FontSize(12).TextColor(color)
					}
				})
			})
			if op.Kind == "grant" {
				requestGrantRoots(c, op.Grant)
				if lifetime <= 0 || r.Status != "pending" {
					lifetime = op.Grant.LifetimeSeconds
				}
				if idle <= 0 || r.Status != "pending" {
					idle = min(lifetime, op.Grant.IdleSeconds)
				}
				term := grantTermsText(c, lifetime, idle)
				if r.Status == "approved" {
					term = r.Expires.Local().Format(tr(c, "01-02 15:04 到期"))
					if idle >= lifetime {
						term += tr(c, " · 闲置不断开")
					} else {
						term += tr(c, " · 闲置 ") + grantDuration(idle) + tr(c, " 后失效")
					}
				}
				reviewRow(c, tr(c, "授权期限"), term)
				ui.Text(c, tr(c, "锁定、退出或撤销后失效")).FillWidth().FontSize(11).TextColor(c.Theme().TextMuted)
			} else {
				lifetime := tr(c, "本次操作 · 有效至 ") + r.Expires.Local().Format("01-02 15:04:05")
				if r.OwnerSession {
					lifetime = tr(c, "关闭终端、锁定或退出时结束")
				}
				reviewRow(c, tr(c, "有效期"), lifetime)
			}
			requestOperationReview(c, r, true)
		})
		ui.Collapsible(c, tr(c, "技术详情"), details, func() {
			requestTechnicalReview(c, r)
		})
	})
}

func requestGrantRoots(c *ui.Context, scope approval.GrantScope) {
	if scope.Permission == approval.MaintenancePermission {
		reviewLiteralRow(c, tr(c, "备份来源"), scope.ReadRoot)
		return
	}
	if scope.ReadRoot == "" && scope.WriteRoot == "" {
		return
	}
	readRoot, writeRoot := scope.ReadRoot, scope.WriteRoot
	if readRoot == "" {
		readRoot = tr(c, "不开放")
	}
	if writeRoot == "" {
		writeRoot = tr(c, "不开放")
	}
	reviewLiteralRow(c, tr(c, "读取根目录"), readRoot)
	reviewLiteralRow(c, tr(c, "写入根目录"), writeRoot)
}

func reviewTargetFingerprint(c *ui.Context, r approval.Request) {
	if r.Operation.HostFingerprint == "" {
		ui.Text(c, tr(c, "尚未验证主机指纹")).FillWidth().FontSize(12).TextColor(c.Theme().Warning)
		return
	}
	ui.Column(c).FillWidth().Gap(2).Children(func() {
		ui.Text(c, tr(c, "主机指纹")).FontSize(11).TextColor(c.Theme().TextMuted)
		reviewLiteral(c, reviewText(r.Operation.HostFingerprint)).FillWidth().Selectable().FontSize(11)
	})
}

func (a *app) approvalServerName(r approval.Request) string {
	if g := a.reviewAfterUnlock; g != nil && g.requestKey == approvalRequestKey(r) {
		return g.serverName
	}
	for _, connection := range a.connections {
		if connection.ID == r.Operation.Host {
			return connection.Name
		}
	}
	return ""
}

func (a *app) reviewedApproval(id string) (approval.Request, bool) {
	for _, r := range a.requests {
		if r.ID == id {
			return r, true
		}
	}
	return approval.Request{}, false
}

// Security-relevant operation data is shared by compact prompts and the review center.
func requestOperationReview(c *ui.Context, r approval.Request, showHashes bool) {
	op := r.Operation
	if operationReview(r) {
		assessment := operationrisk.Assess(op.Kind, op.Command, op.Path, op.Destination)
		reason := assessment.Reason
		if r.ContextRisk != nil && r.ContextRisk.Reason != "" {
			reason = r.ContextRisk.Reason
		}
		ui.Column(c).FillWidth().MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, tr(c, reason)).FillWidth().FontSize(design.TypeSize("type-native-label")).Bold().TextColor(c.Theme().Warning)
			requestContextRiskReview(c, r.ContextRisk)
			ui.Text(c, tr(c, "仅本次，不扩大或续期会话权限")).FillWidth().FontSize(11).TextColor(c.Theme().TextMuted)
		})
	}
	if op.Kind == "tunnel" {
		reviewLiteralRow(c, tr(c, "隧道方向"), op.Tunnel.Kind)
		reviewLiteralRow(c, tr(c, "监听地址"), op.Tunnel.Listen)
		target := op.Tunnel.Target
		if target == "" {
			target = tr(c, "任意 TCP 目标（SOCKS5）")
		}
		reviewLiteralRow(c, tr(c, "转发目标"), target)
	}
	if op.Command != "" {
		ui.Column(c).FillWidth().MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, tr(c, "完整命令")).FontSize(12).TextColor(c.Theme().TextMuted)
			ui.Scroll(c).FillWidth().MaxHeight(144).Children(func() {
				reviewLiteral(c, reviewText(op.Command)).FillWidth().Padding(8, 12).Radius(8).
					Background(c.Theme().Surface).Border(1, c.Theme().Border).FontSize(12).Selectable()
			})
		})
	}
	reviewLiteralRow(c, tr(c, "路径"), op.Path)
	reviewLiteralRow(c, tr(c, "目标路径"), op.Destination)
	// Keep the exact operation above secondary diagnostic metadata.
	if risk := r.ContextRisk; operationReview(r) && risk != nil {
		steps, tags := contextRelatedStepsLabel(c, risk.RelatedSteps), contextRiskTagLine(c, risk)
		if steps != "" || tags != "" {
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				for _, label := range []string{steps, tags} {
					if label != "" {
						ui.Text(c, label).FillWidth().FontSize(11).TextColor(c.Theme().TextMuted)
					}
				}
			})
		}
	}
	if showHashes && operationReview(r) {
		reviewLiteralRow(c, tr(c, "内容摘要"), op.ContentHash)
		reviewLiteralRow(c, tr(c, "原内容摘要"), op.OriginalHash)
	}
	if op.Kind == "docker-logs" || op.Kind == "docker-terminal" {
		reviewLiteralRow(c, tr(c, "容器 ID"), op.Docker.Target.ID)
		if op.Kind == "docker-terminal" {
			reviewLiteralRow(c, tr(c, "容器 Shell"), op.Docker.Shell)
		} else {
			reviewLiteralRow(c, tr(c, "日志行数"), fmt.Sprint(op.Docker.Tail))
		}
	}
	if op.Kind == "compose-plan" || op.Kind == "compose-update" {
		reviewLiteralRow(c, tr(c, "项目"), op.Compose.Project)
		reviewLiteralRow(c, tr(c, "服务"), op.Compose.Services)
	}
	if op.Kind == "chmod" {
		reviewLiteralRow(c, tr(c, "权限"), fmt.Sprintf("%03o", op.Mode))
	}
	if op.Kind == "file-attributes" {
		if op.Attributes.SetMode {
			reviewLiteralRow(c, tr(c, "权限"), fmt.Sprintf("%03o → %03o", op.Attributes.Expected.Mode&0777, op.Attributes.Mode))
		}
		if op.Attributes.SetUID {
			reviewLiteralRow(c, tr(c, "用户 UID"), fmt.Sprintf("%d → %d", op.Attributes.Expected.UID, op.Attributes.UID))
		}
		if op.Attributes.SetGID {
			reviewLiteralRow(c, tr(c, "组 GID"), fmt.Sprintf("%d → %d", op.Attributes.Expected.GID, op.Attributes.GID))
		}
	}
	if op.ServerStatus {
		ui.Text(c, tr(c, "含自动读取 CPU、内存、进程、服务和 Docker 状态")).FillWidth().FontSize(11).TextColor(c.Theme().TextMuted)
	}
}

// requestContextRiskReview surfaces multi-step taint / correctness hints without
// replacing the original command text shown below.
func requestContextRiskReview(c *ui.Context, risk *approval.ContextRiskSummary) {
	if risk == nil {
		return
	}
	if risk.JudgeDegraded {
		// One soft-fail line only; do not stack Brief + degraded notice.
		ui.Text(c, tr(c, "智能核查未就绪，请核对完整命令")).FillWidth().FontSize(11).TextColor(c.Theme().TextMuted)
	} else if risk.Brief != "" && risk.Brief != risk.Reason {
		ui.Text(c, tr(c, risk.Brief)).FillWidth().FontSize(12)
	}
}

func contextRelatedStepsLabel(c *ui.Context, steps []int) string {
	if len(steps) == 0 {
		return ""
	}
	parts := make([]string, 0, len(steps))
	for _, step := range steps {
		if step > 0 {
			parts = append(parts, fmt.Sprint(step))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return fmt.Sprintf(tr(c, "关联第 %s 步"), strings.Join(parts, tr(c, "、")))
}

func contextRiskTagLine(c *ui.Context, risk *approval.ContextRiskSummary) string {
	var tags []string
	for _, pattern := range risk.Patterns {
		if label := contextRiskPatternLabel(pattern); label != "" {
			tags = append(tags, tr(c, label))
		}
	}
	for _, item := range risk.Correctness {
		if label := contextRiskCorrectnessLabel(item); label != "" {
			tags = append(tags, tr(c, label))
		}
	}
	if len(tags) == 0 {
		return ""
	}
	return strings.Join(tags, " · ")
}

func contextRiskPatternLabel(pattern string) string {
	switch pattern {
	case "exfiltration_chain":
		return "模式 · 外泄链"
	case "staged_execution":
		return "模式 · 落地执行"
	case "cwd_path_bypass":
		return "模式 · 相对路径绕过"
	case "obfuscated_exec":
		return "模式 · 混淆执行"
	case "dynamic_exec":
		return "模式 · 动态执行"
	case "blind_retry_loop":
		return "模式 · 盲目重试"
	default:
		return ""
	}
}

func contextRiskCorrectnessLabel(item string) string {
	switch item {
	case "missing_precheck":
		return "正确性 · 缺少配置校验"
	default:
		return ""
	}
}

func requestTechnicalReview(c *ui.Context, r approval.Request) {
	op := r.Operation
	if op.Kind == "grant" && op.Grant.PublicKey != "" {
		reviewLiteralRow(c, tr(c, "配对码"), op.Grant.PairingCode())
	}
	if r.Peer.PID > 0 {
		reviewLiteralRow(c, tr(c, "进程 ID"), fmt.Sprint(r.Peer.PID))
	}
	reviewLiteralRow(c, tr(c, "进程路径"), r.Peer.Path)
	reviewLiteralRow(c, tr(c, "签名标识"), r.Peer.Bundle)
	reviewLiteralRow(c, tr(c, "进程实例"), r.Peer.Instance)
	reviewLiteralRow(c, tr(c, executableDigestLabel(r.Peer.CodeID)), r.Peer.CodeID)
	if r.Peer != (approval.Peer{}) && op.Client != "" {
		reviewRow(c, tr(c, "自报名称"), op.Client)
	}
	reviewRow(c, tr(c, "操作类型"), operationTitle(op.Kind))
	reviewLiteralRow(c, tr(c, "连接目标"), op.Endpoint)
	reviewLiteralRow(c, tr(c, "命令"), boundedExcerpt(op.Command, 512))
	reviewLiteralRow(c, tr(c, "路径"), op.Path)
	reviewLiteralRow(c, tr(c, "目标路径"), op.Destination)
	reviewLiteralRow(c, tr(c, "主机指纹"), op.HostFingerprint)
	reviewLiteralRow(c, tr(c, "内容摘要"), op.ContentHash)
	reviewLiteralRow(c, tr(c, "原内容摘要"), op.OriginalHash)
	if op.Docker.Target.Engine != "" {
		reviewLiteralRow(c, tr(c, "Docker 实例"), op.Docker.Target.Engine)
	}
	if op.Compose.Project != "" {
		reviewLiteralRow(c, tr(c, "工作目录"), op.Compose.Directory)
		reviewLiteralRow(c, tr(c, "配置文件"), op.Compose.Files)
		reviewLiteralRow(c, tr(c, "计划摘要"), op.Compose.ConfigHash)
	}
	if op.TransferID != "" {
		reviewLiteralRow(c, tr(c, "续传"), fmt.Sprintf(tr(c, "%s · %d / %d 字节"), op.TransferID, op.Offset, op.Size))
	}
	reviewLiteralRow(c, tr(c, "请求 ID"), r.ID)
	reviewLiteralRow(c, tr(c, "父授权 ID"), r.ParentID)
}

func executableDigestLabel(codeID string) string {
	if strings.HasPrefix(codeID, "cdhash:") {
		return "签名指纹"
	}
	return "程序摘要"
}

// boundedExcerpt keeps one row readable; the full value stays in the request.
func boundedExcerpt(value string, limit int) string {
	runes := []rune(reviewText(value))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "…"
}
