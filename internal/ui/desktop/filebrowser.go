package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"sshclient/internal/core/approval"
	"sshclient/internal/model/connectcfg"
	"sshclient/internal/model/sshdata"
	"sshclient/internal/shared/client"
	"sshclient/internal/shared/transfer"
)

const (
	localEndpoint          = "@local"
	followTerminalEndpoint = "@terminal"
)

type directoryBrowser struct {
	route                    connectcfg.RouteSelection
	target                   fileTarget
	dir, address             string
	cache                    map[string][]sshdata.File
	open                     map[string]*bool
	chosen                   ui.Selection[string]
	table                    ui.ListState
	tableWidth               float32
	fileSort                 ui.SortOrder
	indexedSort              ui.SortOrder
	fileRows                 []sshdata.File
	selected                 int
	rangeAnchor              string
	keyRange                 bool
	seq                      uint64
	tree                     *directoryTreeIndex
	filesByName              map[string]int
	loading                  map[string]*directoryLoad
	loadError                map[string]string
	moveFeedback             string
	removeDir, removeMessage string
}
type directoryLoad struct {
	ctx      context.Context
	cancel   context.CancelFunc
	navigate bool
	seq      uint64
}
type filePane struct {
	route        connectcfg.RouteSelection
	id           uint64
	endpoint     string
	states       map[string]*directoryBrowser
	treeWidth    float32
	treeHidden   bool
	follow       bool
	contextPopup *fileContextPopup
	focusList    bool
}

func newFilePane(endpoint string, follow bool) *filePane {
	return &filePane{endpoint: endpoint, states: map[string]*directoryBrowser{}, treeWidth: 180, follow: follow}
}
func (p *filePane) browser() *directoryBrowser {
	if p.states == nil {
		p.states = map[string]*directoryBrowser{}
	}
	key := fileRouteKey(p.endpoint, p.route)
	b := p.states[key]
	if b == nil {
		dir := "/"
		if p.endpoint == localEndpoint {
			dir, _ = os.UserHomeDir()
			if dir == "" {
				dir = string(filepath.Separator)
			}
		}
		b = &directoryBrowser{dir: dir, address: dir, cache: map[string][]sshdata.File{}, open: map[string]*bool{}, selected: -1}
		b.route = p.route
		p.states[key] = b
		b.reveal(p.endpoint == localEndpoint, dir)
	}
	return b
}
func (b *directoryBrowser) reveal(local bool, dir string) {
	for {
		if b.open[dir] == nil {
			v := true
			b.open[dir] = &v
		} else {
			*b.open[dir] = true
		}
		parent := parentDir(local, dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	b.treeLocation(local)
}
func parentDir(local bool, p string) string {
	if local {
		return filepath.Dir(p)
	}
	return path.Dir(p)
}
func joinPath(local bool, p, n string) string {
	if local {
		return filepath.Join(p, n)
	}
	return path.Join(p, n)
}
func baseName(local bool, p string) string {
	if local {
		return filepath.Base(p)
	}
	return path.Base(p)
}
func (a *app) ensurePanes() {
	if a.directorySlots == nil {
		a.directorySlots = make(chan struct{}, 2)
	}
	if a.localFilePane == nil {
		a.localFilePane = newFilePane(localEndpoint, false)
	}
	if a.primaryFilePane == nil {
		a.primaryFilePane = newFilePane(a.activeFileEndpoint(), true)
		a.primaryFilePane.route = a.activeFileRoute()
	}
	if a.edit == nil {
		a.edit = &editor.State{Buffer: editor.NewBuffer("")}
	}
}

func (a *app) activeFileEndpoint() string {
	if tool := a.workspaceTools[toolFiles]; tool != nil && tool.source != nil && tool.source.host != "" {
		if a.hasSession(tool.source) {
			return tool.source.host
		}
		for _, profile := range a.connections {
			if profile.ID == tool.source.host {
				return profile.ID
			}
		}
		return localEndpoint
	}
	if a.active >= 0 && a.active < len(a.sessions) && a.sessions[a.active].host != "" {
		return a.sessions[a.active].host
	}
	return localEndpoint
}

func (a *app) setFileEndpoint(p *filePane, endpoint string, follow bool) {
	route := connectcfg.RouteSelection{}
	if follow {
		route = a.activeFileRoute()
	}
	if p.endpoint != endpoint || p.route != route {
		cancelPaneLoads(p)
		p.endpoint = endpoint
		p.route = route
	}
	p.follow = follow
}

func (a *app) syncFollowingFilePanes() {
	for _, p := range a.allFilePanes() {
		if p != nil && p.follow {
			a.setFileEndpoint(p, a.activeFileEndpoint(), true)
		}
	}
}

func (a *app) chooseFileEndpoint(p *filePane, choice string) {
	a.activeFilePane = p
	if choice == followTerminalEndpoint {
		a.setFileEndpoint(p, a.activeFileEndpoint(), true)
	} else {
		a.setFileEndpoint(p, choice, false)
	}
}
func (a *app) initializeWorkspace() {
	a.ensurePanes()
	a.loadSnippets()
	if a.primaryFilePane.endpoint == "" {
		a.primaryFilePane.endpoint = localEndpoint
	}
	if a.primaryFilePane.endpoint == localEndpoint {
		a.loadDirectory(a.primaryFilePane, a.primaryFilePane.browser().dir, true)
	}
}
func sortedFiles(fs []sshdata.File) []sshdata.File {
	valid := fs[:0]
	for _, f := range fs {
		if f.Name != "" && f.Name != "." && f.Name != ".." && !strings.ContainsAny(f.Name, "/\\\x00") {
			valid = append(valid, f)
		}
	}
	fs = valid
	sort.SliceStable(fs, func(i, j int) bool {
		if fs[i].Directory != fs[j].Directory {
			return fs[i].Directory
		}
		return strings.ToLower(fs[i].Name) < strings.ToLower(fs[j].Name)
	})
	return fs
}
func localDirectory(dir string) ([]sshdata.File, error) {
	return localDirectoryContext(context.Background(), dir)
}
func localDirectoryContext(ctx context.Context, dir string) ([]sshdata.File, error) {
	file, e := os.Open(dir)
	if e != nil {
		return nil, e
	}
	defer file.Close()
	out := make([]sshdata.File, 0, 256)
	for {
		if e = ctx.Err(); e != nil {
			return nil, e
		}
		items, readErr := file.ReadDir(256)
		for _, item := range items {
			info, e := item.Info()
			if e != nil {
				continue
			}
			out = append(out, sshdata.File{Name: item.Name(), Directory: info.IsDir(), Size: info.Size(), Mode: info.Mode().String(), Modified: info.ModTime()})
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, readErr
		}
	}
	return sortedFiles(out), nil
}
func canonicalDirectory(local bool, p string) (string, error) {
	if local {
		return filepath.Abs(p)
	}
	if !strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\x00\r\n") {
		return "", errors.New(tr(nil, "请输入远程绝对目录路径"))
	}
	return path.Clean(p), nil
}
func (a *app) applyDirectory(b *directoryBrowser, local bool, dir string, fs []sshdata.File, seq uint64, navigate bool) {
	b.cache[dir] = fs
	b.indexDirectory(local, dir)
	if navigate && seq == b.seq && b.dir != dir {
		b.showDirectory(local, dir)
	}
}

func (b *directoryBrowser) showDirectory(local bool, dir string) {
	if b.dir != dir {
		b.moveFeedback = ""
	}
	b.dir = dir
	b.address = dir
	b.chosen.Clear()
	b.rangeAnchor, b.keyRange = "", false
	b.selected = -1
	b.reveal(local, dir)
}

// friendlyDirectoryError turns the common SFTP refusals into something the
// owner can act on, without hiding the rest of the message.
func friendlyDirectoryError(err error) string {
	if err == nil {
		return ""
	}
	message := err.Error()
	lower := strings.ToLower(message)
	switch {
	case strings.Contains(lower, "permission denied"):
		return tr(nil, "没有权限访问此目录") + "（" + message + "）"
	case strings.Contains(lower, "no such file"):
		return tr(nil, "目录不存在") + "（" + message + "）"
	case strings.Contains(lower, "not a directory"):
		return tr(nil, "这不是目录") + "（" + message + "）"
	}
	return message
}

func (a *app) loadDirectory(p *filePane, dir string, navigate bool) {
	endpoint, b := p.endpoint, p.browser()
	local := endpoint == localEndpoint
	dir, e := canonicalDirectory(local, dir)
	if e != nil {
		a.status = e.Error()
		return
	}
	if a.win == nil && a.dispatch == nil {
		return
	}
	if a.directorySlots == nil {
		a.directorySlots = make(chan struct{}, 2)
	}
	if navigate {
		b.seq++
	}
	if b.loading == nil {
		b.loading = map[string]*directoryLoad{}
		b.loadError = map[string]string{}
	}
	if pending := b.loading[dir]; pending != nil {
		if navigate {
			pending.navigate = true
			pending.seq = b.seq
		}
		return
	}
	if navigate {
		for other, pending := range b.loading {
			if pending.navigate {
				pending.cancel()
				delete(b.loading, other)
			}
		}
	}
	parent := a.operationContext()
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(client.WithRoute(parent, endpoint, p.route))
	request := &directoryLoad{ctx: ctx, cancel: cancel, navigate: navigate, seq: b.seq}
	b.loading[dir] = request
	delete(b.loadError, dir)
	gen, slots := a.epoch.Load(), a.directorySlots
	finish := func(fs []sshdata.File, target fileTarget, e error) {
		if b.loading[dir] != request {
			return
		}
		delete(b.loading, dir)
		defer cancel()
		if gen != a.epoch.Load() || ctx.Err() != nil {
			return
		}
		if e != nil {
			// Keep the failure on the pane instead of the previous listing:
			// showing stale rows made a permission error look like a refresh
			// that never happened.
			delete(b.cache, dir)
			b.indexDirectory(local, dir)
			b.loadError[dir] = friendlyDirectoryError(e)
			if request.navigate && request.seq == b.seq {
				b.showDirectory(local, dir)
			}
			a.status = b.loadError[dir]
			if !local && isHostKeyMismatch(e) {
				a.offerHostKeyUpdate(endpoint, p.route, func() {
					a.loadDirectory(p, dir, navigate)
				})
			}
			return
		}
		if target.host != "" && b.target != target {
			if b.target.host != "" {
				for name, load := range b.loading {
					load.cancel()
					delete(b.loading, name)
				}
				clear(b.cache)
				clear(b.loadError)
				clear(b.open)
				b.tree = nil
				b.moveFeedback, b.removeDir, b.removeMessage = "", "", ""
				b.showDirectory(false, b.dir)
				b.indexFiles()
			}
			b.target = target
		}
		a.applyDirectory(b, local, dir, fs, request.seq, request.navigate)
	}
	if local {
		go func() {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				return
			}
			fs, e := localDirectoryContext(ctx, dir)
			a.postUI(func() { finish(fs, fileTarget{}, e) })
		}()
		return
	}
	runList := func() {
		a.beginContext(ctx, approval.Operation{Host: endpoint, Kind: "list", Path: dir}, func(s *client.Stream) (func(), error) {
			defer s.Close()
			_, fs, e := s.Copy(io.Discard, io.Discard)
			if e == nil {
				fs = sortedFiles(fs)
			}
			target := fileTargetFromOperation(s.Operation)
			return func() { finish(fs, target, nil) }, e
		}, func(e error) { finish(nil, fileTarget{}, e) })
	}
	if summary, ok := a.summaryByID(endpoint); ok && summary.Fingerprint == "" && (!summary.IsFTP() || summary.UsesFTPTLS() || !a.ftpPlainConfirmed[summary.ID]) {
		a.ensureConnectionTrusted(ctx, endpoint, p.route, runList, func(e error) { finish(nil, fileTarget{}, e) })
		return
	}
	runList()
}

func (a *app) navigateDirectory(p *filePane, dir string) {
	b := p.browser()
	dir, e := canonicalDirectory(p.endpoint == localEndpoint, dir)
	if e != nil {
		a.status = e.Error()
		return
	}
	if _, ok := b.cache[dir]; ok {
		for name, pending := range b.loading {
			if pending.navigate {
				pending.cancel()
				delete(b.loading, name)
			}
		}
		b.seq++
		b.showDirectory(p.endpoint == localEndpoint, dir)
		return
	}
	// Move to the requested location before I/O, so the list can show its
	// loading state and old rows cannot be acted on as if navigation finished.
	b.showDirectory(p.endpoint == localEndpoint, dir)
	a.loadDirectory(p, dir, true)
}
func (a *app) endpointName(endpoint string) string {
	if endpoint == localEndpoint {
		return tr(nil, "本机")
	}
	return a.hostName(endpoint)
}
func chosenFiles(b *directoryBrowser) []sshdata.File {
	fs := b.displayedFiles()
	out := make([]sshdata.File, 0, b.chosen.Len())
	for name := range b.chosen.All() {
		if i, ok := b.filesByName[name]; ok && i < len(fs) {
			out = append(out, fs[i])
		}
	}
	sort.Slice(out, func(i, j int) bool { return b.filesByName[out[i].Name] < b.filesByName[out[j].Name] })
	return out
}
func treeChildren(b *directoryBrowser, local bool, dir string) []string {
	return b.directoryChildren(dir)
}
func (a *app) openPaneFile(p *filePane) {
	b := p.browser()
	a.openEntries(p, b.dir, chosenFiles(b))
}
func (a *app) installEditor(endpoint, name, text, hash string) {
	a.cancelEditorRead()
	a.resetDocument()
	buffer := editor.NewBuffer(text)
	buffer.SetLanguage(editor.LanguageFor(name))
	buffer.MarkSaved()
	a.edit = &editor.State{Buffer: buffer}
	a.editPath = name
	a.editHash = hash
	a.editHost = endpoint
	a.editRoute = connectcfg.RouteSelection{}
	a.editTarget = a.fileTarget(endpoint, a.editRoute, nil)
	a.editLocal = endpoint == localEndpoint
	a.editShown = false
	a.openEditorWindow()
	a.status = ""
}
func validText(data []byte) error {
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return errors.New(tr(nil, "仅编辑不含 NUL 的 UTF-8 文本，请下载该文件"))
	}
	return nil
}
func textHash(data []byte) string { h := sha256.Sum256(data); return hex.EncodeToString(h[:]) }
func (a *app) saveEditor() {
	if a.editReadOnly || a.editImage != nil || a.editorRead != nil || a.edit == nil || a.editPath == "" || !a.editorModified() || a.saveTarget != "" || a.busy {
		return
	}
	a.saveEditorFile(a.editPath, false)
}
func (a *app) saveEditorAs() {
	if a.editReadOnly || a.editImage != nil || a.edit == nil || a.editorRead != nil || a.busy || a.saveTarget != "" {
		return
	}
	document := a.edit
	endpoint, original := a.editHost, a.editPath
	a.ask(tr(nil, "另存为"), a.endpointName(endpoint), tr(nil, "保存到新路径；已有文件不会被覆盖。"), tr(nil, "完整目标路径"), original+".edited", tr(nil, "保存"), func(value string) {
		if document != a.edit || endpoint != a.editHost || original != a.editPath {
			a.status = tr(nil, "编辑目标已变化，请重新另存为")
			return
		}
		a.saveEditorFile(value, true)
	})
}
func saveLocalText(name string, content []byte, original string, create bool) error {
	if !filepath.IsAbs(name) {
		return errors.New(tr(nil, "请填写本机绝对路径"))
	}
	var mode os.FileMode = 0600
	if !create {
		info, e := os.Lstat(name)
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() {
			return errors.New(tr(nil, "请选择普通文件；不覆盖符号链接"))
		}
		mode = info.Mode().Perm()
		old, e := readLocalText(name)
		if e != nil {
			return e
		}
		if textHash(old) != original {
			return errors.New(tr(nil, "文件已被外部修改，请重新读取或另存为"))
		}
	}
	f, e := os.CreateTemp(filepath.Dir(name), ".ssh-edit-")
	if e != nil {
		return e
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if e = f.Chmod(mode); e == nil {
		_, e = f.Write(content)
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if create {
		return os.Link(tmp, name)
	}
	old, e := readLocalText(name)
	if e != nil {
		return e
	}
	if textHash(old) != original {
		return errors.New(tr(nil, "文件在保存前发生变化，请另存为"))
	}
	return os.Rename(tmp, name)
}
func (a *app) nativeTerminal(c *ui.Context, s *session) {
	view := terminal.View(c, s.term).FillWidth().Grow(1).MinHeight(0)
	active := a.terminalLayout == nil || s == a.currentTerminal()
	if a.renderingTerminalGroup != nil {
		active = !a.editShown && s == a.currentTerminal() && a.renderingTerminalGroup == a.activeTerminalGroup
	}
	if active && (a.snippetRun == nil || a.snippetRun.detached) {
		view.AutoFocus()
	}
	// A layout toggle can change the parent layout during this frame. Keep
	// the focus request for the replacement tree rather than the outgoing one.
	if a.contentFocus && active && a.contentLayoutReady() {
		view.Focus()
		a.contentFocus = false
	}
	if view.FocusWithin() && !active && !a.applyingTerminalFocus && !a.contentFocus {
		a.activateTerminal(s, false)
	}
}

func (a *app) fileOperation(p *filePane, kind string) {
	a.fileOperationAt(p, p.browser().dir, chosenFiles(p.browser()), kind)
}
func (a *app) fileOperationAt(p *filePane, dir string, fs []sshdata.File, kind string) {
	b, endpoint := p.browser(), p.endpoint
	local := endpoint == localEndpoint
	if kind == "remove" {
		a.confirmRemoveFiles(endpoint, b, dir, fs)
		return
	}
	operationTarget := a.fileTarget(endpoint, b.route, b)
	target := dir
	if len(fs) == 1 && kind != "new" && kind != "mkdir" {
		target = joinPath(local, dir, fs[0].Name)
	}
	if kind != "new" && kind != "mkdir" && len(fs) != 1 {
		return
	}
	if kind == "chmod" {
		a.openFileProperties(p, target)
		return
	}
	if kind != "new" && kind != "mkdir" && parentDir(local, target) == target {
		a.status = tr(nil, "不能修改或删除根目录")
		return
	}
	title, message, field, value, accept := "", "", "", "", tr(nil, "确认")
	switch kind {
	case "new":
		title = tr(nil, "新建文本文件")
		field = tr(nil, "文件名")
	case "mkdir":
		title = tr(nil, "新建文件夹")
		field = tr(nil, "文件夹名称")
	case "rename":
		title = tr(nil, "重命名 / 移动")
		field = tr(nil, "完整目标路径")
		value = target
	case "remove":
		title = tr(nil, "删除文件或空文件夹？")
		message = tr(nil, "删除后无法从客户端恢复；目录必须为空。")
		accept = tr(nil, "删除")
	case "chmod":
		title = tr(nil, "权限 / 属性")
		field = tr(nil, "权限（八进制）")
		value = permissionValue(fs[0])
		message = fmt.Sprintf("%s · %s · %s", fs[0].Mode, size(uint64(max(fs[0].Size, 0))), fs[0].Modified.Local().Format("2006-01-02 15:04"))
	}
	a.ask(title, a.endpointName(endpoint)+" · "+target, message, field, value, accept, func(value string) {
		name, dest, mode := target, "", uint32(0)
		if kind == "new" || kind == "mkdir" {
			if value == "" || value == "." || value == ".." || strings.ContainsAny(value, "/\\\x00\r\n") {
				a.status = tr(nil, "请输入单个有效名称")
				return
			}
			name = joinPath(local, dir, value)
		}
		if kind == "rename" {
			var e error
			dest, e = canonicalDirectory(local, value)
			if e != nil {
				a.status = e.Error()
				return
			}
		}
		if kind == "chmod" {
			v, e := strconv.ParseUint(value, 8, 32)
			if e != nil || v > 0777 {
				a.status = tr(nil, "请输入 000 到 777 的权限")
				return
			}
			mode = uint32(v)
		}
		paths := []fileLocation{{endpoint, name, b.route}}
		if dest != "" {
			paths = append(paths, fileLocation{endpoint, dest, b.route})
		}
		if kind == "rename" && fs[0].Directory && a.changingBelow(paths[0]) {
			a.status = tr(nil, "目标文件已有待处理的操作")
			return
		}
		m := a.startFileMutation(paths)
		if m == nil {
			return
		}
		finish := func(err error) {
			if !a.finishFileMutation(m) {
				return
			}
			if err != nil {
				a.status = reviewText(name) + " · " + reviewText(err.Error())
				if b.dir == dir {
					b.moveFeedback = a.status
				}
				return
			}
			isDir := len(fs) == 1 && fs[0].Directory
			a.fileMutationCompleted(operationTarget, b, dir, kind, name, dest, mode, isDir)
			if b.dir == dir {
				b.moveFeedback = ""
			}
			if local && p.endpoint == endpoint && p.browser() == b && b.dir == dir {
				a.loadDirectory(p, dir, false)
			}
		}
		if local {
			go func() {
				err := m.ctx.Err()
				if err == nil {
					err = mutateLocal(kind, name, dest, mode)
				}
				a.postUI(func() { finish(err) })
			}()
			return
		}
		op := operationTarget.bind(approval.Operation{Kind: kind, Path: name, Destination: dest, Mode: mode})
		if kind == "new" {
			op.Kind = "put"
			op.ContentHash = textHash(nil)
		}
		a.beginContext(m.ctx, op, func(s *client.Stream) (func(), error) {
			defer s.Close()
			if kind == "new" {
				if e := s.End(); e != nil {
					return nil, e
				}
			}
			_, _, e := s.Copy(io.Discard, io.Discard)
			return func() { finish(nil) }, e
		}, finish)
	})
	a.prompt.danger = kind == "remove"
	a.prompt.validate = func(value string) error { return validateFileInput(local, kind, value) }
}
func updateMutationCache(b *directoryBrowser, local bool, dir, kind, name, dest string, mode uint32) {
	fs := append([]sshdata.File(nil), b.cache[dir]...)
	base := baseName(local, name)
	if kind == "new" || kind == "mkdir" {
		// A concurrent refresh may already have observed the new entry on disk.
		if !slices.ContainsFunc(fs, func(f sshdata.File) bool { return f.Name == base }) {
			fs = append(fs, sshdata.File{Name: base, Directory: kind == "mkdir", Modified: time.Now()})
		}
	}
	for i := 0; i < len(fs); i++ {
		if fs[i].Name != base {
			continue
		}
		switch kind {
		case "remove":
			fs = append(fs[:i], fs[i+1:]...)
			i--
		case "rename":
			f := fs[i]
			f.Name = baseName(local, dest)
			fs = append(fs[:i], fs[i+1:]...)
			i--
			parent := parentDir(local, dest)
			if parent == dir {
				fs = append(fs, f)
				kind = "renamed"
			} else if target, loaded := b.cache[parent]; loaded {
				if at := slices.IndexFunc(target, func(entry sshdata.File) bool { return entry.Name == f.Name }); at >= 0 {
					target[at] = f
				} else {
					target = append(target, f)
				}
				b.cache[parent] = sortedFiles(target)
				b.indexDirectory(local, parent)
			}
		case "chmod":
			prefix := "-"
			if fs[i].Directory {
				prefix = "d"
			}
			bits := ""
			for shift := 6; shift >= 0; shift -= 3 {
				n := (mode >> shift) & 7
				for j, ch := range "rwx" {
					if n&(4>>j) != 0 {
						bits += string(ch)
					} else {
						bits += "-"
					}
				}
			}
			fs[i].Mode = prefix + bits
		}
	}
	b.cache[dir] = sortedFiles(fs)
	b.indexDirectory(local, dir)
}

func mutateLocal(kind, name, dest string, mode uint32) error {
	switch kind {
	case "new":
		f, e := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return e
		}
		return f.Close()
	case "mkdir":
		return os.Mkdir(name, 0700)
	case "remove":
		err := os.Remove(name)
		if err != nil {
			if st, statErr := os.Lstat(name); statErr == nil && st.IsDir() {
				if entries, readErr := os.ReadDir(name); readErr == nil && len(entries) > 0 {
					return fmt.Errorf("%w: %w", sshdata.ErrDirectoryNotEmpty, err)
				}
			}
		}
		return err
	case "rename":
		err := renameLocalExclusive(name, dest)
		if errors.Is(err, os.ErrExist) {
			return errors.New(tr(nil, "目标已存在，请使用新名称"))
		}
		if err != nil {
			return &os.LinkError{Op: "rename", Old: name, New: dest, Err: err}
		}
		return nil
	case "chmod":
		st, e := os.Lstat(name)
		if e != nil {
			return e
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return errors.New(tr(nil, "不修改符号链接权限"))
		}
		return os.Chmod(name, os.FileMode(mode))
	default:
		return errors.New(tr(nil, "未知文件操作"))
	}
}
func (a *app) canTransfer(from, to *filePane) bool {
	if from == nil || to == nil {
		return false
	}
	if (from.endpoint == localEndpoint) == (to.endpoint == localEndpoint) {
		return false
	}
	if from.endpoint == "" || to.endpoint == "" {
		return false
	}
	return len(chosenFiles(from.browser())) > 0
}
func (a *app) transferBetween(from, to *filePane) {
	if !a.canTransfer(from, to) {
		return
	}
	source, destination := from.browser(), to.browser()
	a.transferPaneEntries(from, source.dir, chosenFiles(source), to, destination.dir)
}

func (a *app) transferPaneEntries(from *filePane, dir string, entries []sshdata.File, to *filePane, destination string) {
	source := from.browser()
	target := a.fileTarget(from.endpoint, from.route, source)
	if from.endpoint == localEndpoint {
		target = a.fileTarget(to.endpoint, to.route, to.browser())
	}
	a.transferEntries(from.endpoint, dir, entries, to.endpoint, destination, target)
}
func (a *app) transferEntries(fromEndpoint, sourceDir string, entries []sshdata.File, toEndpoint, destinationDir string, target fileTarget) {
	if fromEndpoint == "" || toEndpoint == "" || (fromEndpoint == localEndpoint) == (toEndpoint == localEndpoint) || len(entries) == 0 {
		return
	}
	hasDir := false
	for _, f := range entries {
		if f.Directory {
			hasDir = true
		}
		if f.Name == "" || f.Name == "." || f.Name == ".." || strings.ContainsAny(f.Name, "/\\\x00") {
			a.status = tr(nil, "文件名称无效")
			return
		}
	}
	names := []string{}
	for _, f := range entries {
		names = append(names, reviewText(f.Name))
	}
	entries = append([]sshdata.File(nil), entries...)
	message := strings.Join(names, "\n") + tr(nil, "\n\n已有目标不会覆盖；下载文件夹会保留层级，符号链接和特殊文件会报错。")
	if fromEndpoint == localEndpoint {
		message = strings.Join(names, "\n")
		if hasDir {
			message += tr(nil, "\n\n文件夹将递归上传，保留层级和空目录。已有同名文件不会覆盖；符号链接和特殊文件会报错。")
		}
	}
	a.ask(tr(nil, "传输文件"), a.endpointName(fromEndpoint)+" · "+sourceDir+"\n→ "+a.endpointName(toEndpoint)+" · "+destinationDir, message, "", "", tr(nil, "加入队列"), func(string) {
		a.queueFileEntries(fromEndpoint, sourceDir, entries, destinationDir, target)
	})
}

func (a *app) transferArrived(job transfer.Job) {
	endpoint, local, name := job.Host, false, job.Remote
	target := fileTarget{host: job.Host, endpoint: job.Endpoint, fingerprint: job.HostFingerprint, route: job.Route}
	if job.Direction == "download" {
		endpoint, local, name = localEndpoint, true, job.Local
		target = fileTarget{host: localEndpoint}
	}
	dir, base := parentDir(local, name), baseName(local, name)
	for _, pane := range a.allFilePanes() {
		if pane == nil {
			continue
		}
		b := pane.states[fileRouteKey(endpoint, target.route)]
		if b == nil || !target.matches(b.target) {
			continue
		}
		files, loaded := b.cache[dir]
		if !loaded {
			continue
		}
		files = append([]sshdata.File(nil), files...)
		found := false
		for i := range files {
			if files[i].Name == base {
				files[i].Size = job.Size
				files[i].Directory = job.Directory
				if job.Backup != "" {
					files[i].Modified = time.Now()
				}
				found = true
				break
			}
		}
		if !found {
			files = append(files, sshdata.File{Name: base, Size: job.Size, Directory: job.Directory, Modified: time.Now()})
		}
		b.cache[dir] = sortedFiles(files)
		b.indexDirectory(local, dir)
	}
}

func readLocalText(name string) ([]byte, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New(tr(nil, "只能编辑普通文件；符号链接请打开目标文件"))
	}
	if info.Size() > 4<<20 {
		return nil, errors.New(tr(nil, "文本超过 4 MiB，请使用本地编辑器"))
	}
	file, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !actual.Mode().IsRegular() || !os.SameFile(info, actual) {
		return nil, errors.New(tr(nil, "文件类型已变化，请重新打开"))
	}
	return io.ReadAll(io.LimitReader(file, (4<<20)+1))
}
func permissionValue(f sshdata.File) string {
	if len(f.Mode) < 10 {
		if f.Directory {
			return "755"
		}
		return "644"
	}
	mode := uint32(0)
	for i, ch := range f.Mode[1:10] {
		if ch == 'r' || ch == 'w' || ch == 'x' || ch == 's' || ch == 't' {
			mode |= 1 << uint(8-i)
		}
	}
	return fmt.Sprintf("%03o", mode)
}
func validateFileInput(local bool, kind, value string) error {
	switch kind {
	case "new", "mkdir":
		if strings.TrimSpace(value) == "" || value == "." || value == ".." || strings.ContainsAny(value, "/\\\x00\r\n") {
			return errors.New(tr(nil, "请输入有效名称，不要包含路径分隔符"))
		}
	case "rename":
		if strings.TrimSpace(value) == "" {
			return errors.New(tr(nil, "请输入完整目标路径"))
		}
		_, err := canonicalDirectory(local, value)
		return err
	case "chmod":
		n, err := strconv.ParseUint(value, 8, 32)
		if err != nil || n > 0777 {
			return errors.New(tr(nil, "请输入 000 到 777 的八进制权限"))
		}
	}
	return nil
}
