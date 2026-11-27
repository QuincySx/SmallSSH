package desktop

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/approval"
	"sshclient/internal/core/operationrisk"
	"sshclient/internal/ui/desktop/components"
)

// Keep the decision separate from protocol diagnostics. Caller labels remain
// visibly self-reported; only the pairing fingerprint identifies a grant key.
func reviewRow(c *ui.Context, label, value string) {
	if value == "" {
		return
	}
	ui.Row(c).FillWidth().MinWidth(0).Gap(12).AlignItems(ui.Start).Children(func() {
		ui.Text(c, label).Width(76).Shrink(0).FontSize(12).TextColor(c.Theme().TextMuted)
		ui.Text(c, reviewText(value)).Grow(1).MinWidth(0).Selectable().FontSize(13)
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
	requestReviewWithTerms(c, r, lifetime, 0, true, serverNames...)
}

func grantTermsText(c *ui.Context, lifetime, idle int) string {
	if idle >= lifetime {
		return fmt.Sprintf(tr(c, "最长 %s · 闲置不断开"), grantDuration(lifetime))
	}
	return fmt.Sprintf(tr(c, "最长 %s · 闲置 %s 后失效"), grantDuration(lifetime), grantDuration(idle))
}

func requestReviewWithTerms(c *ui.Context, r approval.Request, lifetime, idle int, showPairing bool, serverNames ...string) {
	op := r.Operation
	panel := ui.Column(c).Key(r.ID).FillWidth().MinWidth(0).Gap(16)
	details := ui.Local(panel, "details", func() bool { return false })
	panel.Children(func() {
		ui.Text(c, approvalHeading(r)).FontSize(22).Bold().FillWidth()
		ui.Column(c).FillWidth().MinWidth(0).Gap(14).Children(func() {
			caller := op.Client
			if r.OwnerIssued {
				caller = tr(c, "本机所有者")
			}
			ui.Row(c).FillWidth().MinWidth(0).Gap(12).AlignItems(ui.Start).Children(func() {
				ui.Text(c, tr(c, "申请方")).Width(76).Shrink(0).FontSize(12).TextColor(c.Theme().TextMuted)
				ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					ui.Text(c, reviewText(caller)).FillWidth().Selectable().FontSize(15).Bold()
					if r.Peer.Bundle != "" {
						ui.Text(c, reviewText(r.Peer.Bundle)).FillWidth().Selectable().FontSize(12)
					}
					if !r.OwnerIssued {
						note := tr(c, "自报名称 · 未验证软件身份")
						if op.Kind == "grant" {
							note = tr(c, "自报名称 · 用配对码核对申请端")
						}
						ui.Text(c, note).FillWidth().FontSize(11).TextColor(c.Theme().TextMuted)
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
					ui.Text(c, reviewText(target)).FillWidth().Selectable().FontSize(13)
				})
			})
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
				if showPairing {
					operationPairingCode(c, r, false)
				}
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
		reviewRow(c, tr(c, "备份来源"), scope.ReadRoot)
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
	reviewRow(c, tr(c, "读取根目录"), readRoot)
	reviewRow(c, tr(c, "写入根目录"), writeRoot)
}

func (a *app) approvalServerName(r approval.Request) string {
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
		ui.Text(c, tr(c, "本次操作确认")+" · "+tr(c, assessment.Reason)).FillWidth().FontSize(12).Bold().TextColor(c.Theme().Warning)
		ui.Text(c, tr(c, "仅本次，不扩大或续期会话权限")).FillWidth().FontSize(11).TextColor(c.Theme().TextMuted)
	}
	if op.Kind == "tunnel" {
		reviewRow(c, tr(c, "隧道方向"), op.Tunnel.Kind)
		reviewRow(c, tr(c, "监听地址"), op.Tunnel.Listen)
		target := op.Tunnel.Target
		if target == "" {
			target = tr(c, "任意 TCP 目标（SOCKS5）")
		}
		reviewRow(c, tr(c, "转发目标"), target)
	}
	if op.Command != "" {
		ui.Column(c).FillWidth().MinWidth(0).Gap(6).Children(func() {
			ui.Text(c, tr(c, "完整命令")).FontSize(12).TextColor(c.Theme().TextMuted)
			ui.Scroll(c).FillWidth().MaxHeight(144).Children(func() {
				ui.Text(c, reviewText(op.Command)).FillWidth().Padding(10).Radius(6).Background(c.Theme().Surface).Font("monospace").FontSize(12).Selectable()
			})
		})
	}
	reviewRow(c, tr(c, "路径"), op.Path)
	reviewRow(c, tr(c, "目标路径"), op.Destination)
	if showHashes && operationReview(r) {
		reviewRow(c, tr(c, "内容摘要"), op.ContentHash)
		reviewRow(c, tr(c, "原内容摘要"), op.OriginalHash)
	}
	if op.Kind == "docker-logs" || op.Kind == "docker-terminal" {
		reviewRow(c, tr(c, "容器 ID"), op.Docker.Target.ID)
		if op.Kind == "docker-terminal" {
			reviewRow(c, tr(c, "容器 Shell"), op.Docker.Shell)
		} else {
			reviewRow(c, tr(c, "日志行数"), fmt.Sprint(op.Docker.Tail))
		}
	}
	if op.Kind == "compose-plan" || op.Kind == "compose-update" {
		reviewRow(c, tr(c, "项目"), op.Compose.Project)
		reviewRow(c, tr(c, "服务"), op.Compose.Services)
	}
	if op.Kind == "chmod" {
		reviewRow(c, tr(c, "权限"), fmt.Sprintf("%03o", op.Mode))
	}
	if op.Kind == "file-attributes" {
		if op.Attributes.SetMode {
			reviewRow(c, tr(c, "权限"), fmt.Sprintf("%03o → %03o", op.Attributes.Expected.Mode&0777, op.Attributes.Mode))
		}
		if op.Attributes.SetUID {
			reviewRow(c, tr(c, "用户 UID"), fmt.Sprintf("%d → %d", op.Attributes.Expected.UID, op.Attributes.UID))
		}
		if op.Attributes.SetGID {
			reviewRow(c, tr(c, "组 GID"), fmt.Sprintf("%d → %d", op.Attributes.Expected.GID, op.Attributes.GID))
		}
	}
	if op.ServerStatus {
		ui.Text(c, tr(c, "含自动读取 CPU、内存、进程、服务和 Docker 状态")).FillWidth().FontSize(11).TextColor(c.Theme().TextMuted)
	}
}

func requestTechnicalReview(c *ui.Context, r approval.Request) {
	op := r.Operation
	if r.Peer.PID > 0 {
		reviewRow(c, tr(c, "进程 ID"), fmt.Sprint(r.Peer.PID))
	}
	reviewRow(c, tr(c, "进程路径"), pathTail(r.Peer.Path, 72))
	reviewRow(c, tr(c, "应用 ID"), r.Peer.Bundle)
	reviewRow(c, tr(c, "进程实例"), r.Peer.Instance)
	reviewRow(c, tr(c, "程序摘要"), r.Peer.CodeID)
	reviewRow(c, tr(c, "操作类型"), operationTitle(op.Kind))
	reviewRow(c, tr(c, "连接目标"), op.Endpoint)
	reviewRow(c, tr(c, "命令"), boundedExcerpt(op.Command, 512))
	reviewRow(c, tr(c, "路径"), op.Path)
	reviewRow(c, tr(c, "目标路径"), op.Destination)
	reviewRow(c, tr(c, "主机指纹"), op.HostFingerprint)
	reviewRow(c, tr(c, "内容摘要"), op.ContentHash)
	reviewRow(c, tr(c, "原内容摘要"), op.OriginalHash)
	if op.Docker.Target.Engine != "" {
		reviewRow(c, tr(c, "Docker 实例"), op.Docker.Target.Engine)
	}
	if op.Compose.Project != "" {
		reviewRow(c, tr(c, "工作目录"), op.Compose.Directory)
		reviewRow(c, tr(c, "配置文件"), op.Compose.Files)
		reviewRow(c, tr(c, "计划摘要"), op.Compose.ConfigHash)
	}
	if op.TransferID != "" {
		reviewRow(c, tr(c, "续传"), fmt.Sprintf(tr(c, "%s · %d / %d 字节"), op.TransferID, op.Offset, op.Size))
	}
	reviewRow(c, tr(c, "请求 ID"), r.ID)
	reviewRow(c, tr(c, "父授权 ID"), r.ParentID)
}

// pathTail keeps the end of a long executable path, where the app name is.
func pathTail(path string, limit int) string {
	runes := []rune(reviewText(path))
	if len(runes) <= limit {
		return string(runes)
	}
	return "…" + string(runes[len(runes)-limit:])
}

// boundedExcerpt keeps one row readable; the full value stays in the request.
func boundedExcerpt(value string, limit int) string {
	runes := []rune(reviewText(value))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "…"
}
