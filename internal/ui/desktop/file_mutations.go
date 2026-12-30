package desktop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"sshclient/internal/core/approval"
	"sshclient/internal/model/sshdata"
	"sshclient/internal/shared/client"
)

func directoryContains(local bool, parent, name string) bool {
	if !local {
		return name == parent || strings.HasPrefix(name, strings.TrimSuffix(parent, "/")+"/")
	}
	rel, err := filepath.Rel(parent, name)
	return err == nil && !filepath.IsAbs(rel) && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Reconcile every browser of the same endpoint, including fixed extra panes.
// Cached descendants of moved/removed directories cannot remain navigable.
func (a *app) fileMutationCompleted(target fileTarget, origin *directoryBrowser, dir, kind, name, dest string, mode uint32, isDir bool) {
	var removed map[string]bool
	if kind == "remove" {
		removed = map[string]bool{baseName(target.host == localEndpoint, name): isDir}
	}
	a.reconcileFileMutation(target, origin, dir, kind, name, dest, mode, isDir, removed)
}

// A batch filters and indexes each cached listing once, including when many
// files were deleted between two UI frames. Map values mark directories.
func (a *app) reconcileFileMutation(target fileTarget, origin *directoryBrowser, dir, kind, name, dest string, mode uint32, isDir bool, removed map[string]bool) {
	local := target.host == localEndpoint
	inSubtree := func(candidate string) bool {
		if !isDir {
			return false
		}
		if kind != "remove" {
			return kind == "rename" && directoryContains(local, name, candidate)
		}
		for p := candidate; ; {
			parent := parentDir(local, p)
			if parent == p {
				return false
			}
			if parent == dir {
				return removed[baseName(local, p)]
			}
			p = parent
		}
	}
	seen := map[*directoryBrowser]bool{}
	browsers := []*directoryBrowser{origin}
	for _, p := range a.allFilePanes() {
		if b := p.states[fileRouteKey(target.host, target.route)]; b != nil {
			browsers = append(browsers, b)
		}
	}
	for _, b := range browsers {
		if b == nil || seen[b] || !target.matches(b.target) {
			continue
		}
		seen[b] = true
		destinationParent := parentDir(local, dest)
		for path, request := range b.loading {
			if path == dir || kind == "rename" && path == destinationParent || inSubtree(path) {
				request.cancel()
				delete(b.loading, path)
			}
		}
		if kind == "rename" && dir != destinationParent {
			// A second pane or a concurrent refresh may only have loaded
			// the destination. Reload it when source metadata is missing.
			sourceName := baseName(local, name)
			if _, loaded := b.cache[destinationParent]; loaded && !slices.ContainsFunc(b.cache[dir], func(f sshdata.File) bool { return f.Name == sourceName }) {
				delete(b.cache, destinationParent)
				b.tree = nil
				b.indexFiles()
			}
		}
		for path := range b.loadError {
			if path == dir || kind == "rename" && path == destinationParent || inSubtree(path) {
				delete(b.loadError, path)
			}
		}
		if files, loaded := b.cache[dir]; loaded {
			if removed != nil {
				b.cache[dir] = slices.DeleteFunc(slices.Clone(files), func(f sshdata.File) bool {
					_, ok := removed[f.Name]
					return ok
				})
				b.indexDirectory(local, dir)
			} else {
				updateMutationCache(b, local, dir, kind, name, dest, mode)
			}
		}
		if isDir && (kind == "remove" || kind == "rename") {
			for path := range b.cache {
				if inSubtree(path) {
					delete(b.cache, path)
				}
			}
			for path := range b.open {
				if inSubtree(path) {
					delete(b.open, path)
				}
			}
			if inSubtree(b.dir) {
				current := dir
				if kind == "rename" {
					rel := strings.TrimPrefix(b.dir, name)
					current = dest + rel
				}
				for path, request := range b.loading {
					if request.navigate {
						request.cancel()
						delete(b.loading, path)
					}
				}
				b.seq++
				b.dir, b.address = current, current
				b.chosen.Clear()
				b.selected = -1
			}
			b.tree = nil
			b.reveal(local, b.dir)
		}
	}
}

// Overlapping batches in a directory share pending names and one summary,
// so a later success cannot hide a failure in the same group.
type removalBatch struct {
	ctx            context.Context
	cancel         context.CancelFunc
	pending        map[string]bool
	total, success int
	failures       []string
}

func (a *app) pendingRemovals(dir fileLocation) map[string]bool {
	if batch := a.removing[dir]; batch != nil {
		return batch.pending
	}
	return nil
}

type removalResult struct {
	file sshdata.File
	err  error
}

func (a *app) isRemoving(loc fileLocation) bool {
	if len(a.removing) == 0 {
		return false
	}
	local := loc.endpoint == localEndpoint
	for {
		name := baseName(local, loc.path)
		parent := parentDir(local, loc.path)
		if parent == loc.path {
			return false
		}
		loc.path = parent
		if a.pendingRemovals(loc)[name] {
			return true
		}
	}
}

// A mutation owns its source and destination until its result reaches the UI.
// Descendant paths stay protected while a directory is being moved.
type fileMutation struct {
	ctx    context.Context
	cancel context.CancelFunc
	paths  []fileLocation
}

func (a *app) mutationAt(loc fileLocation) bool {
	if len(a.mutating) == 0 {
		return false
	}
	for {
		if a.mutating[loc] != nil {
			return true
		}
		parent := parentDir(loc.endpoint == localEndpoint, loc.path)
		if parent == loc.path {
			return false
		}
		loc.path = parent
	}
}

// Directory operations also conflict with work already submitted below them.
func (dir fileLocation) contains(loc fileLocation) bool {
	return dir.endpoint == loc.endpoint && dir.route == loc.route && directoryContains(dir.endpoint == localEndpoint, dir.path, loc.path)
}

func (a *app) changingBelow(dir fileLocation) bool {
	for loc := range a.mutating {
		if dir.contains(loc) {
			return true
		}
	}
	for loc := range a.removing {
		if dir.contains(loc) {
			return true
		}
	}
	saving := func(d *editorDocument) bool {
		return d.saveTarget != "" && (dir.contains(fileLocation{d.editHost, d.editPath, d.editRoute}) || dir.contains(fileLocation{d.editHost, d.saveTarget, d.editRoute}))
	}
	if saving(&a.editorDocument) {
		return true
	}
	for _, d := range a.backgroundEditors {
		if saving(d) {
			return true
		}
	}
	return false
}

func (a *app) directoryMutating(dir fileLocation) bool {
	for loc := range a.mutating {
		if loc.endpoint == dir.endpoint && loc.route == dir.route && parentDir(dir.endpoint == localEndpoint, loc.path) == dir.path {
			return true
		}
	}
	return false
}

func (a *app) startFileMutation(paths []fileLocation) *fileMutation {
	if len(paths) == 0 {
		return nil
	}
	for _, loc := range paths {
		if a.fileChanging(loc) {
			a.status = tr(nil, "目标文件已有待处理的操作")
			return nil
		}
	}
	ctx, cancel := context.WithCancel(client.WithRoute(a.operationContext(), paths[0].endpoint, paths[0].route))
	m := &fileMutation{ctx, cancel, paths}
	if a.mutating == nil {
		a.mutating = make(map[fileLocation]*fileMutation)
	}
	for _, loc := range paths {
		a.mutating[loc] = m
	}
	return m
}

func (a *app) finishFileMutation(m *fileMutation) bool {
	if a.mutating[m.paths[0]] != m {
		return false
	}
	for _, loc := range m.paths {
		delete(a.mutating, loc)
	}
	m.cancel()
	return true
}

func (a *app) fileChanging(loc fileLocation) bool {
	if a.mutationAt(loc) || a.isRemoving(loc) || a.saveTarget != "" && a.editorDocument.matches(loc) {
		return true
	}
	d := a.parkedEditor(loc, fileTarget{})
	return d != nil && d.saveTarget != ""
}

func (loc fileLocation) child(name string) fileLocation {
	loc.path = joinPath(loc.endpoint == localEndpoint, loc.path, name)
	return loc
}

func (a *app) removalBlocked(dir fileLocation, files []sshdata.File) bool {
	return slices.ContainsFunc(files, func(f sshdata.File) bool {
		loc := dir.child(f.Name)
		return a.fileChanging(loc) || f.Directory && a.changingBelow(loc)
	})
}

// confirmRemoveFiles snapshots both the endpoint and each entry before a
// confirmation can be displayed or another pane can change selection.
func (a *app) confirmRemoveFiles(endpoint string, browser *directoryBrowser, dir string, files []sshdata.File) {
	if len(files) == 0 {
		return
	}
	location := fileLocation{endpoint, dir, browser.route}
	targetIdentity := a.fileTarget(endpoint, browser.route, browser)
	if a.removalBlocked(location, files) {
		a.status = tr(nil, "目标文件已有待处理的操作")
		return
	}
	local := endpoint == localEndpoint
	entries := append([]sshdata.File(nil), files...)
	names := make([]string, 0, len(entries))
	for _, file := range entries {
		if file.Name == "" || file.Name == "." || file.Name == ".." || strings.ContainsAny(file.Name, "/\\\x00") {
			a.status = tr(nil, "文件名称无效")
			return
		}
		target := joinPath(local, dir, file.Name)
		if parentDir(local, target) == target {
			a.status = tr(nil, "不能修改或删除根目录")
			return
		}
		names = append(names, reviewText(file.Name))
	}
	message := fmt.Sprintf(tr(nil, "将删除 %d 项；目录必须为空。"), len(entries)) + "\n" + strings.Join(names, "\n") + "\n\n" + tr(nil, "删除后无法从客户端恢复；目录必须为空。")
	target := dir
	if len(entries) == 1 {
		target = joinPath(local, dir, entries[0].Name)
	}
	a.ask(tr(nil, "删除文件或空文件夹？"), a.endpointName(endpoint)+" · "+reviewText(target), message, "", "", tr(nil, "删除"), func(string) {
		a.startRemoval(location, targetIdentity, browser, entries)
	})
	a.prompt.danger = true
}

func (a *app) startRemoval(location fileLocation, target fileTarget, browser *directoryBrowser, entries []sshdata.File) {
	endpoint, dir := location.endpoint, location.path
	local := endpoint == localEndpoint
	if a.removalBlocked(location, entries) {
		a.status = tr(nil, "目标文件已有待处理的操作")
		return
	}
	gen := a.epoch.Load()
	var owner client.OwnerProof
	if !local {
		var err error
		owner, err = a.unlockedOwner()
		if err != nil {
			a.status = err.Error()
			return
		}
	}
	batch := a.removing[location]
	if batch == nil {
		ctx, cancel := context.WithCancel(client.WithRoute(a.operationContext(), endpoint, location.route))
		batch = &removalBatch{ctx: ctx, cancel: cancel, pending: make(map[string]bool)}
		if a.removing == nil {
			a.removing = make(map[fileLocation]*removalBatch)
		}
		a.removing[location] = batch
	}
	for _, f := range entries {
		batch.pending[f.Name] = true
	}
	batch.total += len(entries)
	browser.removeMessage = ""
	ctx := batch.ctx
	cli := a.client
	a.invalidateWindows()
	go func() {
		var results []removalResult
		last := time.Now()
		for i, file := range entries {
			name := joinPath(local, dir, file.Name)
			err := ctx.Err()
			if err == nil && local {
				err = mutateLocal("remove", name, "", 0)
			} else if err == nil {
				var stream *client.Stream
				stream, err = cli.StartWithOwner(ctx, target.bind(approval.Operation{Kind: "remove", Path: name}), owner)
				if err == nil {
					_, _, err = stream.Copy(io.Discard, io.Discard)
					stream.Close()
				}
			}
			results = append(results, removalResult{file, err})
			final := i+1 == len(entries)
			if !final && time.Since(last) < 150*time.Millisecond {
				continue
			}
			group := results
			results, last = nil, time.Now()
			a.postUI(func() {
				if a.epoch.Load() == gen {
					a.applyRemoval(location, target, browser, batch, group)
				}
			})
		}
	}()
}

func (a *app) applyRemoval(location fileLocation, target fileTarget, browser *directoryBrowser, batch *removalBatch, group []removalResult) {
	if a.removing[location] != batch {
		return
	}
	endpoint, dir := location.endpoint, location.path
	removed := make(map[string]bool)
	hasDirs := false
	for _, r := range group {
		delete(batch.pending, r.file.Name)
		if r.err != nil {
			batch.failures = append(batch.failures, reviewText(r.file.Name)+": "+reviewText(fileMutationError(r.err)))
			continue
		}
		batch.success++
		removed[r.file.Name] = r.file.Directory
		hasDirs = hasDirs || r.file.Directory
	}
	if len(removed) != 0 {
		a.reconcileFileMutation(target, browser, dir, "remove", "", "", 0, hasDirs, removed)
	}
	if len(batch.pending) != 0 {
		return
	}
	delete(a.removing, location)
	batch.cancel()
	message := fmt.Sprintf(tr(nil, "已删除 %d/%d 项"), batch.success, batch.total)
	if len(batch.failures) > 0 {
		message += " · " + tr(nil, "删除失败") + ": " + strings.Join(batch.failures, "; ")
	}
	if target.matches(browser.target) {
		if browser.dir == dir && browser.selected < 0 {
			if remaining := chosenFiles(browser); len(remaining) != 0 {
				browser.selected = browser.filesByName[remaining[0].Name]
			}
		}
		browser.removeDir, browser.removeMessage = dir, message
	}
	a.status = a.endpointName(endpoint) + " · " + reviewText(dir) + " · " + message
}

func fileMutationError(err error) string {
	switch {
	case errors.Is(err, sshdata.ErrDirectoryNotEmpty), errors.Is(err, syscall.ENOTEMPTY):
		return tr(nil, "目录不是空的")
	case errors.Is(err, sshdata.ErrDirectoryNotRemovable):
		return tr(nil, "无法删除目录，请检查目录是否为空及权限")
	}
	return err.Error()
}
