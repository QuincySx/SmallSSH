package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"sshclient/internal/core/approval"
	"sshclient/internal/model/snippet"
	"sshclient/internal/platform/localipc"
	"sshclient/internal/shared/client"
	"sshclient/internal/ui/desktop/components"
)

// --- Multi-Level Command Template Variables (公共 -> 分组 -> 服务器) ---

type templateVariablesStore struct {
	Version int                          `json:"version"`
	Global  map[string]string            `json:"global,omitempty"`
	Groups  map[string]map[string]string `json:"groups,omitempty"`
	Hosts   map[string]map[string]string `json:"hosts,omitempty"`
}

type snippetVarsDialogState struct {
	scope     int // 0: global, 1: group, 2: host
	groupName string
	hostID    string
	newKey    string
	newValue  string
	errMsg    string
}

func validTemplateVarValue(v string) bool {
	if len(v) > 4096 {
		return false
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func sanitizeVarMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		if snippet.ValidVariableName(k) && validTemplateVarValue(v) {
			out[k] = v
		}
	}
	return out
}

func (a *app) loadTemplateVariables() {
	a.templateVars = templateVariablesStore{Version: 1}
	if a.dir == "" {
		return
	}
	f, err := os.Open(filepath.Join(a.dir, "variables.json"))
	if err != nil {
		return
	}
	defer f.Close()
	var s templateVariablesStore
	if json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&s) != nil || s.Version != 1 {
		return
	}
	clean := templateVariablesStore{
		Version: 1,
		Global:  sanitizeVarMap(s.Global),
	}
	if len(s.Groups) > 0 {
		clean.Groups = make(map[string]map[string]string, len(s.Groups))
		for g, m := range s.Groups {
			if cm := sanitizeVarMap(m); len(cm) > 0 {
				clean.Groups[g] = cm
			}
		}
	}
	if len(s.Hosts) > 0 {
		clean.Hosts = make(map[string]map[string]string, len(s.Hosts))
		for h, m := range s.Hosts {
			if cm := sanitizeVarMap(m); len(cm) > 0 {
				clean.Hosts[h] = cm
			}
		}
	}
	a.templateVars = clean
}

func (a *app) saveTemplateVariables() error {
	a.templateVars.Version = 1
	if a.dir == "" {
		return nil
	}
	if err := localipc.Prepare(a.dir); err != nil {
		return err
	}
	f, err := os.CreateTemp(a.dir, ".variables-")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	err = json.NewEncoder(f).Encode(a.templateVars)
	closed := f.Close()
	if err != nil {
		return err
	}
	if closed != nil {
		return closed
	}
	return os.Rename(name, filepath.Join(a.dir, "variables.json"))
}

func (a *app) sessionTemplateContext(s *session) (builtIn map[string]string, group string, hostID string) {
	builtIn = map[string]string{}
	if s == nil {
		return builtIn, "", ""
	}
	hostID = s.host
	builtIn["name"] = s.name
	for _, conn := range a.connections {
		if conn.ID == s.host {
			group = conn.Group
			builtIn["host"] = conn.Host
			builtIn["user"] = conn.User
			builtIn["port"] = fmt.Sprint(conn.Port)
			builtIn["name"] = conn.Name
			if conn.Group != "" {
				builtIn["group"] = conn.Group
			}
			break
		}
	}
	return builtIn, group, hostID
}

func (a *app) resolveSnippetVariables(s *session, body string, overrides map[string]string) ([]snippet.ResolvedVariable, string, bool) {
	builtIn, group, hostID := a.sessionTemplateContext(s)
	var groupVars, hostVars map[string]string
	if group != "" && a.templateVars.Groups != nil {
		groupVars = a.templateVars.Groups[group]
	}
	if hostID != "" && a.templateVars.Hosts != nil {
		hostVars = a.templateVars.Hosts[hostID]
	}
	return snippet.ResolveVariables(body, builtIn, a.templateVars.Global, groupVars, hostVars, overrides)
}

// renderSnippetWithVars resolves {{var}} templates and positional $1 arguments
// independently in a single logical pass so neither a $1 value containing {{...}}
// nor a {{var}} value containing $1 / ${1} can trigger double expansion.
func (a *app) renderSnippetWithVars(target *session, command snippet.Command, system string, values []string, overrides map[string]string) ([]snippet.ResolvedVariable, string, error) {
	rawBody, ok := snippet.BodyFor(command, system)
	if !ok {
		return nil, "", fmt.Errorf("%s", tr(nil, "请选择模板"))
	}
	resolvedVars, _, missingVars := a.resolveSnippetVariables(target, rawBody, overrides)
	// Build sentinel placeholders guaranteed absent from rawBody and user values.
	sentinelPrefix := "__SMALLSSH_VAR_"
	for strings.Contains(rawBody, sentinelPrefix) || sliceContainsPrefix(values, sentinelPrefix) {
		sentinelPrefix += "X"
	}
	placeholderOverrides := make(map[string]string, len(resolvedVars))
	sentinelToVal := make(map[string]string, len(resolvedVars))
	for i, rv := range resolvedVars {
		if rv.Scope == snippet.ScopeUnresolved {
			continue
		}
		tok := fmt.Sprintf("%s%d__", sentinelPrefix, i)
		placeholderOverrides[rv.Name] = tok
		sentinelToVal[tok] = rv.Value
	}
	_, withSentinels, _ := snippet.ResolveVariables(rawBody, nil, nil, nil, nil, placeholderOverrides)

	resolvedCmd := command.Clone()
	if system == "" || system == snippet.OSDefault {
		resolvedCmd.Body = withSentinels
	} else {
		replaced := false
		for i := range resolvedCmd.Variants {
			key := resolvedCmd.Variants[i].OS
			if resolvedCmd.Variants[i].Version != "" {
				key += "@" + resolvedCmd.Variants[i].Version
			}
			if key == system {
				resolvedCmd.Variants[i].Body = withSentinels
				replaced = true
				break
			}
		}
		if !replaced {
			resolvedCmd.Body = withSentinels
		}
	}
	rendered, err := snippet.Render(resolvedCmd, system, values)
	// Replace sentinels back with resolved {{var}} values in one pass.
	pairs := make([]string, 0, len(sentinelToVal)*2)
	for tok, val := range sentinelToVal {
		pairs = append(pairs, tok, val)
	}
	body := rendered
	if len(pairs) > 0 {
		body = strings.NewReplacer(pairs...).Replace(rendered)
	}
	if err != nil {
		return resolvedVars, body, err
	}
	if missingVars {
		return resolvedVars, body, fmt.Errorf("%s", tr(nil, "仍有未定义的模板变量，请填写后再发送"))
	}
	return resolvedVars, body, nil
}

func sliceContainsPrefix(items []string, sub string) bool {
	for _, s := range items {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func varScopeLabel(c *ui.Context, scope snippet.VariableScope) string {
	switch scope {
	case snippet.ScopeBuiltIn:
		return tr(c, "内置")
	case snippet.ScopeGlobal:
		return tr(c, "公共")
	case snippet.ScopeGroup:
		return tr(c, "分组")
	case snippet.ScopeHost:
		return tr(c, "服务器")
	case snippet.ScopeOverride:
		return tr(c, "本次覆盖")
	default:
		return tr(c, "未定义")
	}
}

func (a *app) openTemplateVarsDialog() {
	if !a.online {
		return
	}
	st := &snippetVarsDialogState{}
	if s := a.currentTerminal(); s != nil && s.host != "" {
		_, grp, hid := a.sessionTemplateContext(s)
		st.groupName = grp
		st.hostID = hid
	}
	if st.hostID == "" && len(a.connections) > 0 {
		st.hostID = a.connections[0].ID
	}
	a.dismissPrompt()
	a.prompt = promptState{
		open:       true,
		host:       a.currentDialogHost(),
		detached:   a.toolsWindowFocused(),
		vars:       st,
		generation: a.epoch.Load(),
	}
	a.invalidateWindows()
}

func (a *app) activeVarMap(st *snippetVarsDialogState, create bool) (map[string]string, string) {
	switch st.scope {
	case 1:
		if st.groupName == "" {
			return nil, ""
		}
		if a.templateVars.Groups == nil && create {
			a.templateVars.Groups = map[string]map[string]string{}
		}
		if a.templateVars.Groups != nil {
			if a.templateVars.Groups[st.groupName] == nil && create {
				a.templateVars.Groups[st.groupName] = map[string]string{}
			}
			return a.templateVars.Groups[st.groupName], st.groupName
		}
		return nil, st.groupName
	case 2:
		if st.hostID == "" {
			return nil, ""
		}
		if a.templateVars.Hosts == nil && create {
			a.templateVars.Hosts = map[string]map[string]string{}
		}
		if a.templateVars.Hosts != nil {
			if a.templateVars.Hosts[st.hostID] == nil && create {
				a.templateVars.Hosts[st.hostID] = map[string]string{}
			}
			return a.templateVars.Hosts[st.hostID], st.hostID
		}
		return nil, st.hostID
	default:
		if a.templateVars.Global == nil && create {
			a.templateVars.Global = map[string]string{}
		}
		return a.templateVars.Global, "global"
	}
}

func (a *app) templateVarsDialogView(c *ui.Context) {
	st := a.prompt.vars
	if st == nil {
		return
	}
	components.Dialog(c, &a.prompt.open, components.DialogOptions{
		Title:       tr(c, "命令模板变量"),
		Description: tr(c, "按 公共 → 分组 → 服务器 逐级覆盖模板变量（请勿存放密码或密钥）。") + " ({{name}})",
		Width:       540,
	}, func() {
		if components.Segmented(c, &st.scope, tr(c, "公共"), tr(c, "分组"), tr(c, "服务器")).Height(32).Label(tr(c, "变量作用域")).Changed() {
			st.errMsg = ""
		}
		if st.scope == 1 {
			groups := a.connectionGroupNames()
			if len(groups) == 0 {
				ui.Text(c, tr(c, "暂无服务器分组")).FontSize(12).TextColor(c.Theme().TextMuted)
			} else {
				if st.groupName == "" {
					st.groupName = groups[0]
				}
				ui.Select(c, &st.groupName, groups).FillWidth().Label(tr(c, "选择变量分组"))
			}
		} else if st.scope == 2 {
			targets := a.sshTargetConnections()
			if len(targets) == 0 {
				ui.Text(c, tr(c, "暂无 SSH 服务器")).FontSize(12).TextColor(c.Theme().TextMuted)
			} else {
				labels := make([]string, len(targets))
				selected := ""
				for i, t := range targets {
					labels[i] = t.Name
					if t.ID == st.hostID {
						selected = labels[i]
					}
				}
				if selected == "" {
					selected = labels[0]
					st.hostID = targets[0].ID
				}
				if ui.Select(c, &selected, labels).FillWidth().Label(tr(c, "选择变量服务器")).Changed() {
					for i, l := range labels {
						if l == selected {
							st.hostID = targets[i].ID
							break
						}
					}
				}
			}
		}

		curMap, scopeKey := a.activeVarMap(st, false)
		keys := make([]string, 0, len(curMap))
		for k := range curMap {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if len(keys) == 0 {
			ui.Text(c, tr(c, "当前作用域暂无自定义变量。")).FontSize(12).TextColor(c.Theme().TextMuted)
		} else {
			ui.Scroll(c).FillWidth().MaxHeight(180).Children(func() {
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					for _, k := range keys {
						k := k
						v := curMap[k]
						c.Key("var:" + scopeKey + ":" + k)
						ui.Row(c).FillWidth().Padding(4, 8).Gap(8).AlignItems(ui.Center).Radius(4).Background(c.Theme().Background).Children(func() {
							ui.Text(c, "{{"+k+"}}").Font("monospace").FontSize(12).Bold().Shrink(0)
							ui.Text(c, reviewText(v)).FontSize(12).TextColor(c.Theme().TextMuted).SingleLine().Grow(1)
							if components.Button(c, tr(c, "删除"), components.ButtonOptions{Variant: components.Quiet}).TextColor(c.Theme().Danger).Height(24).Clicked() {
								delete(curMap, k)
								_ = a.saveTemplateVariables()
							}
						})
					}
				})
			})
		}

		ui.Divider(c)
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.TextInput(c, &st.newKey).Width(150).Height(components.FormHeight).Placeholder(tr(c, "变量名，如 app_dir")).Label(tr(c, "新增变量名"))
			ui.TextInput(c, &st.newValue).Grow(1).MinWidth(0).Height(components.FormHeight).Placeholder(tr(c, "变量值")).Label(tr(c, "新增变量值"))
			if components.Button(c, tr(c, "添加"), components.ButtonOptions{Variant: components.Primary, Disabled: strings.TrimSpace(st.newKey) == ""}).Height(components.FormHeight).Clicked() {
				key := strings.TrimSpace(st.newKey)
				if !snippet.ValidVariableName(key) {
					st.errMsg = tr(c, "变量名仅支持字母、数字、下划线、点或短横线，且以字母或下划线开头")
					return
				}
				if !validTemplateVarValue(st.newValue) {
					st.errMsg = tr(c, "变量值不能包含换行或控制字符，且不超过 4096 字节")
					return
				}
				target, _ := a.activeVarMap(st, true)
				if target == nil {
					st.errMsg = tr(c, "请先选择目标分组或服务器")
					return
				}
				target[key] = st.newValue
				st.newKey, st.newValue, st.errMsg = "", "", ""
				if err := a.saveTemplateVariables(); err != nil {
					st.errMsg = err.Error()
				}
			}
		})
		if st.errMsg != "" {
			ui.Text(c, reviewText(st.errMsg)).FillWidth().FontSize(12).TextColor(c.Theme().Danger)
		}
	}, func() {
		if components.Button(c, tr(c, "关闭")).Height(components.FormHeight).Clicked() {
			a.dismissPrompt()
		}
	})
}

func (a *app) connectionGroupNames() []string {
	seen := map[string]bool{}
	var out []string
	for _, conn := range a.connections {
		if g := strings.TrimSpace(conn.Group); g != "" && !seen[g] {
			seen[g] = true
			out = append(out, g)
		}
	}
	sort.Strings(out)
	return out
}

// --- Rich File / Image / Large-File Preview ---

const maxImagePreviewBytes = 16 << 20

type editorImagePreview struct {
	bitmap *ui.Bitmap
	width  int
	height int
	format string
	bytes  int
	zoom   float32
}

func isPreviewableImageName(name string) bool {
	switch strings.ToLower(path.Ext(strings.ReplaceAll(name, `\`, "/"))) {
	case ".png", ".jpg", ".jpeg", ".gif":
		return true
	default:
		return false
	}
}

const maxImagePreviewPixels = 32_000_000

func decodeEditorImage(data []byte) (*editorImagePreview, error) {
	// Validate header dimensions BEFORE decoding pixels to prevent decompression bombs.
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 8192 || cfg.Height > 8192 || int64(cfg.Width)*int64(cfg.Height) > maxImagePreviewPixels {
		return nil, fmt.Errorf("图片尺寸超出预览范围 (%dx%d)", cfg.Width, cfg.Height)
	}
	img, decodedFmt, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if decodedFmt != "" {
		format = decodedFmt
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 || w > 8192 || h > 8192 || int64(w)*int64(h) > maxImagePreviewPixels {
		return nil, fmt.Errorf("图片尺寸超出预览范围 (%dx%d)", w, h)
	}
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(rgba, rgba.Bounds(), img, bounds.Min, draw.Src)
	bmp := ui.NewBitmap(rgba)
	return &editorImagePreview{
		bitmap: bmp,
		width:  w,
		height: h,
		format: strings.ToUpper(format),
		bytes:  len(data),
		zoom:   1.0,
	}, nil
}

// detectEditorLanguage improves syntax detection for common server configs,
// logs, dotfiles, and extensionless files with shebangs or structured headers.
func detectEditorLanguage(name string, data []byte) *editor.Language {
	if lang := editor.LanguageFor(name); lang != nil {
		return lang
	}
	fallback := func(ext string) *editor.Language {
		if l := editor.LanguageFor("file" + ext); l != nil {
			return l
		}
		return editor.LanguageFor("file.toml")
	}
	base := strings.ToLower(path.Base(strings.ReplaceAll(name, `\`, "/")))
	switch base {
	case "dockerfile", "containerfile":
		return editor.LanguageFor("Dockerfile")
	case "makefile", "gnumakefile":
		return editor.LanguageFor("Makefile")
	case ".bashrc", ".zshrc", ".profile", ".bash_profile", ".zprofile", "crontab":
		return fallback(".sh")
	case ".gitconfig", ".editorconfig", "sshd_config", "ssh_config", "hosts", "fstab", "sysctl.conf", "nginx.conf", "caddyfile":
		return fallback(".ini")
	}
	if strings.HasPrefix(base, ".env") || strings.HasSuffix(base, ".env") || strings.HasSuffix(base, ".conf") || strings.HasSuffix(base, ".cfg") || strings.HasSuffix(base, ".service") || strings.HasSuffix(base, ".timer") || strings.HasSuffix(base, ".socket") || strings.HasSuffix(base, ".ini") {
		return fallback(".ini")
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 {
		if bytes.HasPrefix(trimmed, []byte("#!")) {
			firstLine := trimmed
			if i := bytes.IndexByte(firstLine, '\n'); i >= 0 {
				firstLine = firstLine[:i]
			}
			line := string(firstLine)
			switch {
			case strings.Contains(line, "python"):
				return fallback(".py")
			case strings.Contains(line, "node"):
				return fallback(".js")
			case strings.Contains(line, "sh"), strings.Contains(line, "zsh"), strings.Contains(line, "bash"):
				return fallback(".sh")
			}
		}
		if (trimmed[0] == '{' || trimmed[0] == '[') && json.Valid(trimmed) {
			return fallback(".json")
		}
		if bytes.HasPrefix(trimmed, []byte("[Unit]")) || bytes.HasPrefix(trimmed, []byte("[Service]")) {
			return fallback(".ini")
		}
	}
	return nil
}

func (a *app) previewRemoteTail(target fileTarget, remotePath string) {
	if target.host == "" || target.host == localEndpoint || a.isFTPHost(target.host) || !path.IsAbs(remotePath) {
		return
	}
	owner, err := a.unlockedOwner()
	if err != nil {
		a.status = err.Error()
		return
	}
	a.cancelEditorRead()
	a.editorSequence++
	seq, gen := a.editorSequence, a.epoch.Load()
	a.installEditor(target.host, remotePath, "", "")
	a.editImage = nil
	a.editReadOnly = true
	a.editRoute, a.editTarget = target.route, target
	cli := a.client
	ctx, cancel := context.WithTimeout(client.WithAuthChallenge(client.WithRoute(a.operationContext(), target.host, target.route), a.promptSSHAuthChallenge(target.host)), 30*time.Second)
	load := &fileReadState{target: target, name: remotePath, loading: true, cancel: cancel, editor: a.edit}
	a.editorRead = load
	go func() {
		defer cancel()
		// Portable POSIX tail without "--" (remotePath is verified absolute "/...").
		cmd := "tail -n 200 " + shellSingleQuote(remotePath)
		op := target.bind(approval.Operation{
			Kind:    "exec",
			Command: cmd,
			Client:  tr(nil, "预览大文件末尾"),
		})
		stream, err := cli.StartWithOwner(ctx, op, owner)
		out := &limitBuffer{limit: 4 << 20}
		errOut := &limitBuffer{limit: 64 << 10}
		if err == nil {
			defer stream.Close()
			code, _, copyErr := stream.Copy(out, errOut)
			if copyErr != nil {
				if out.Len() >= out.limit {
					err = fmt.Errorf("%s", tr(nil, "末尾 200 行内容超过 4 MiB，请下载后查看"))
				} else {
					err = copyErr
				}
			} else if code != 0 {
				msg := strings.TrimSpace(string(errOut.Bytes()))
				if msg == "" {
					msg = fmt.Sprintf(tr(nil, "远端命令退出码 %d"), code)
				}
				err = fmt.Errorf("%s", msg)
			} else if textErr := validText(out.Bytes()); textErr != nil {
				err = textErr
			}
		}
		a.postUI(func() {
			if a.editorRead != load || a.editorSequence != seq || a.epoch.Load() != gen {
				return
			}
			load.loading = false
			if err != nil {
				load.error = err.Error()
				a.invalidateWindows()
				return
			}
			header := tr(nil, "# [大文件末尾 200 行只读预览 · 完整内容请下载]\n")
			content := header + string(out.Bytes())
			buf := editor.NewBuffer(content)
			buf.SetLanguage(detectEditorLanguage(remotePath, out.Bytes()))
			buf.MarkSaved()
			load.editor.Buffer = buf
			a.editReadOnly = true
			a.editHash = textHash([]byte(content))
			a.editorRead = nil
			a.invalidateWindows()
		})
	}()
}

func (a *app) renderEditorImagePreview(c *ui.Context, preview *editorImagePreview) {
	ui.Column(c).FillWidth().Grow(1).MinHeight(0).Gap(0).Label(tr(c, "图片预览视图")).Children(func() {
		ui.Row(c).FillWidth().Padding(6, 10).Gap(8).AlignItems(ui.Center).Background(c.Theme().Surface).Children(func() {
			info := fmt.Sprintf("%s · %d × %d · %s", preview.format, preview.width, preview.height, size(uint64(preview.bytes)))
			ui.Text(c, info).FontSize(12).TextColor(c.Theme().TextMuted).Grow(1)
			if components.Button(c, "-", components.ButtonOptions{Variant: components.Quiet}).Height(24).Clicked() {
				preview.zoom = max(0.25, preview.zoom*0.8)
			}
			ui.Text(c, fmt.Sprintf("%d%%", int(preview.zoom*100+0.5))).FontSize(12).TextColor(c.Theme().TextMuted)
			if components.Button(c, "+", components.ButtonOptions{Variant: components.Quiet}).Height(24).Clicked() {
				preview.zoom = min(4.0, preview.zoom*1.25)
			}
			if components.Button(c, "100%", components.ButtonOptions{Variant: components.Quiet}).Height(24).Clicked() {
				preview.zoom = 1.0
			}
		})
		ui.Scroll(c).FillWidth().Grow(1).MinHeight(0).Background(c.Theme().Background).Children(func() {
			ui.Column(c).Fill().Center().Padding(16).Children(func() {
				w := float32(preview.width) * preview.zoom
				h := float32(preview.height) * preview.zoom
				ui.Image(c, preview.bitmap).Size(w, h)
			})
		})
	})
}
