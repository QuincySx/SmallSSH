package desktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
	"sshclient/internal/core/approval"
	"sshclient/internal/core/vault"
	"sshclient/internal/model/identitymodel"
	"sshclient/internal/model/sshdata"
	"sshclient/internal/shared/client"
	"sshclient/internal/ui/desktop/components"
)

type keyDeployState struct {
	keyID      string
	hostID     string
	busy       bool
	message    string
	errMsg     string
	deployedTo string
}

// promptSSHAuthChallenge returns a transient keyboard-interactive (MFA/OTP)
// handler bound to the live owner UI. Responses are never persisted.
func (a *app) promptSSHAuthChallenge(host string) client.AuthChallengeHandler {
	return func(ctx context.Context, ch sshdata.AuthChallenge) ([]string, error) {
		if len(ch.Questions) == 0 {
			return nil, nil
		}
		answers := make([]string, len(ch.Questions))
		gen := a.epoch.Load()
		for i, question := range ch.Questions {
			echo := i < len(ch.Echos) && ch.Echos[i]
			resultCh := make(chan struct {
				val string
				ok  bool
			}, 1)

			title := tr(nil, "二次验证 (MFA)")
			if name := strings.TrimSpace(ch.Name); name != "" {
				title = reviewText(name)
			}
			subject := a.hostName(host)
			if hop := strings.TrimSpace(ch.Host); hop != "" {
				subject = reviewText(hop)
			}
			msg := reviewText(strings.TrimSpace(ch.Instruction))
			if msg == "" {
				msg = tr(nil, "请输入服务器要求的一次性验证码或交互口令（不会保存到本地）。")
			}
			field := reviewText(strings.TrimSpace(question))
			if field == "" {
				field = tr(nil, "验证码")
			}

			var promptCancel func()
			a.postUI(func() {
				if gen != a.epoch.Load() || !a.online {
					resultCh <- struct {
						val string
						ok  bool
					}{"", false}
					return
				}
				a.ask(title, subject, msg, field, "", tr(nil, "验证并继续"), func(value string) {
					resultCh <- struct {
						val string
						ok  bool
					}{value, true}
				})
				a.prompt.secret = !echo
				cancelFn := func() {
					select {
					case resultCh <- struct {
						val string
						ok  bool
					}{"", false}:
					default:
					}
				}
				promptCancel = cancelFn
				a.prompt.cancel = cancelFn
				a.invalidateWindows()
			})

			select {
			case <-ctx.Done():
				a.postUI(func() {
					// Only dismiss if this exact MFA prompt is still the active dialog.
					if gen == a.epoch.Load() && a.prompt.open && promptCancel != nil && a.prompt.cancel != nil && a.prompt.title == title && a.prompt.target == subject {
						a.dismissPrompt()
					}
				})
				return nil, ctx.Err()
			case res := <-resultCh:
				if !res.ok {
					return nil, errors.New(tr(nil, "已取消二次验证"))
				}
				answers[i] = res.val
			}
		}
		return answers, nil
	}
}

// buildDeployPublicKeyScript validates an OpenSSH public key line and builds a
// portable, shell-injection-proof POSIX sh command (no base64 dependency) that
// ensures a trailing newline before idempotently appending to ~/.ssh/authorized_keys
// with 0700/0600 permissions.
func buildDeployPublicKeyScript(publicKey, comment string) (string, error) {
	line := strings.TrimSpace(publicKey)
	if line == "" {
		return "", errors.New("公钥内容为空")
	}
	parsed, parsedComment, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return "", fmt.Errorf("无效的 SSH 公钥格式: %w", err)
	}
	authorized := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(parsed)))
	cleanComment := strings.TrimSpace(comment)
	if cleanComment == "" {
		cleanComment = strings.TrimSpace(parsedComment)
	}
	cleanComment = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '\r' || r == '\n' {
			return -1
		}
		return r
	}, cleanComment)
	if cleanComment != "" {
		authorized += " " + cleanComment
	}
	quotedKey := shellSingleQuote(authorized)
	script := fmt.Sprintf(
		`set -e; mkdir -p "$HOME/.ssh" && chmod 700 "$HOME/.ssh"; `+
			`AK="$HOME/.ssh/authorized_keys"; touch "$AK" && chmod 600 "$AK"; `+
			`KEY=%s; `+
			`if grep -Fqx -- "$KEY" "$AK"; then printf 'ALREADY_PRESENT\n'; `+
			`else if [ -s "$AK" ] && [ -n "$(tail -c 1 "$AK")" ]; then printf '\n' >> "$AK"; fi; `+
			`printf '%%s\n' "$KEY" >> "$AK"; printf 'DEPLOYED\n'; fi`,
		quotedKey,
	)
	return script, nil
}

func (a *app) sshTargetConnections() []vault.Summary {
	out := make([]vault.Summary, 0, len(a.connections))
	for _, s := range a.connections {
		if !s.IsFTP() {
			out = append(out, s)
		}
	}
	return out
}

func (a *app) renderKeyDeployPanel(c *ui.Context, key identitymodel.Key) {
	d := &a.identities.deploy
	if d.keyID != key.ID {
		return
	}
	targets := a.sshTargetConnections()
	ui.Column(c).FillWidth().Padding(10).Gap(8).Radius(6).Background(c.Theme().Background).Border(1, c.Theme().Border).Label(tr(c, "部署公钥面板")).Children(func() {
		ui.Text(c, tr(c, "将公钥部署到服务器（写入远端 ~/.ssh/authorized_keys）")).FontSize(12).Bold()
		if len(targets) == 0 {
			ui.Text(c, tr(c, "暂无可部署的 SSH 服务器，请先新建 SSH 连接。")).FontSize(12).TextColor(c.Theme().TextMuted)
			return
		}
		if d.hostID == "" {
			d.hostID = targets[0].ID
		}
		labels := make([]string, len(targets))
		selected := ""
		for i, t := range targets {
			labels[i] = fmt.Sprintf("%s (%s@%s:%d)", t.Name, t.User, t.Host, t.Port)
			if t.ID == d.hostID {
				selected = labels[i]
			}
		}
		if selected == "" {
			selected = labels[0]
			d.hostID = targets[0].ID
		}
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			if ui.Select(c, &selected, labels).Grow(1).MinWidth(0).Label(tr(c, "选择部署目标服务器")).Changed() {
				for i, l := range labels {
					if l == selected {
						d.hostID = targets[i].ID
						d.message, d.errMsg, d.deployedTo = "", "", ""
						break
					}
				}
			}
			if components.Button(c, tr(c, "确认部署"), components.ButtonOptions{Variant: components.Primary, Disabled: d.busy || d.hostID == "", Busy: d.busy}).Clicked() {
				a.deployPublicKeyToHost(key, d.hostID)
			}
			if components.Button(c, tr(c, "关闭"), components.ButtonOptions{Variant: components.Quiet, Disabled: d.busy}).Clicked() {
				*d = keyDeployState{}
			}
		})
		if d.message != "" {
			ui.Text(c, reviewText(d.message)).FillWidth().FontSize(12).TextColor(c.Theme().Accent)
		}
		if d.deployedTo != "" && d.deployedTo == d.hostID {
			if components.Button(c, tr(c, "切换此服务器使用该密钥登录"), components.ButtonOptions{Disabled: d.busy}).Clicked() {
				hostID := d.deployedTo
				a.ask(
					tr(nil, "切换登录方式为该密钥？"),
					a.hostName(hostID),
					tr(nil, "切换后将用此 SmallSSH 密钥替代原有保存的密码或私钥。建议先确认本机密钥可正常登录。"),
					"", "", tr(nil, "确认切换"),
					func(string) { a.switchHostToManagedKey(hostID, key) },
				)
			}
		}
		if d.errMsg != "" {
			ui.Text(c, reviewText(d.errMsg)).FillWidth().FontSize(12).TextColor(c.Theme().Danger)
		}
	})
}

func (a *app) deployPublicKeyToHost(key identitymodel.Key, hostID string) {
	d := &a.identities.deploy
	owner, err := a.unlockedOwner()
	if err != nil {
		d.errMsg = err.Error()
		return
	}
	script, err := buildDeployPublicKeyScript(key.PublicKey, key.Name)
	if err != nil {
		d.errMsg = err.Error()
		return
	}
	cli := a.client
	ctx := client.WithAuthChallenge(a.operationContext(), a.promptSSHAuthChallenge(hostID))
	hostName := a.hostName(hostID)
	d.message, d.errMsg, d.deployedTo = "", "", ""

	a.work(&d.busy, func() (func(), error) {
		stream, err := cli.StartWithOwner(ctx, approval.Operation{
			Host:    hostID,
			Kind:    "exec",
			Command: script,
			Client:  tr(nil, "部署 SSH 公钥"),
		}, owner)
		if err != nil {
			return func() { d.errMsg = connectionError(err) }, nil
		}
		defer stream.Close()
		var out, errOut bytes.Buffer
		code, _, copyErr := stream.Copy(&out, &errOut)
		if copyErr != nil {
			return func() { d.errMsg = copyErr.Error() }, nil
		}
		if code != 0 {
			msg := strings.TrimSpace(errOut.String())
			if msg == "" {
				msg = fmt.Sprintf(tr(nil, "远端命令退出码 %d"), code)
			}
			return func() { d.errMsg = msg }, nil
		}
		already := strings.Contains(out.String(), "ALREADY_PRESENT")
		return func() {
			d.deployedTo = hostID
			if already {
				d.message = fmt.Sprintf(tr(nil, "该公钥已存在于 %s"), hostName)
			} else {
				d.message = fmt.Sprintf(tr(nil, "公钥已成功部署到 %s"), hostName)
			}
		}, nil
	})
}

func (a *app) switchHostToManagedKey(hostID string, key identitymodel.Key) {
	d := &a.identities.deploy
	owner, err := a.unlockedOwner()
	if err != nil {
		d.errMsg = err.Error()
		return
	}
	var summary *vault.Summary
	for i := range a.connections {
		if a.connections[i].ID == hostID {
			summary = &a.connections[i]
			break
		}
	}
	if summary == nil {
		d.errMsg = tr(nil, "找不到目标服务器")
		return
	}
	profile := vault.Profile{
		ID:               summary.ID,
		Protocol:         summary.Protocol,
		Name:             summary.Name,
		Group:            summary.Group,
		Host:             summary.Host,
		Port:             summary.Port,
		User:             summary.User,
		Auth:             "managed",
		AgentFingerprint: key.Fingerprint,
		Fingerprint:      summary.Fingerprint,
		HostKeyAlgorithm: summary.HostKeyAlgorithm,
		Policy:           summary.Policy.Clone(),
		Terminal:         summary.Terminal,
		Network:          summary.Network,
		Hardware:         summary.Hardware,
	}
	cli, ctx := a.client, a.operationContext()
	d.message, d.errMsg = "", ""
	a.work(&d.busy, func() (func(), error) {
		err := cli.SaveConnection(ctx, vault.ProfileChange{Profile: profile, KeepProxyCredential: true}, owner)
		if err != nil {
			return func() { d.errMsg = err.Error() }, nil
		}
		return func() {
			d.message = fmt.Sprintf(tr(nil, "已将 %s 切换为使用密钥 %s 登录"), summary.Name, key.Name)
			d.deployedTo = ""
			a.wakePoll()
		}, nil
	})
}
