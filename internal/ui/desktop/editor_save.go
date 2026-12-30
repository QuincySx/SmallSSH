package desktop

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"sshclient/internal/core/approval"
	"sshclient/internal/model/connectcfg"
	"sshclient/internal/shared/client"
	"sshclient/internal/ui/desktop/components"
)

type fileLocation struct {
	endpoint, path string
	route          connectcfg.RouteSelection
}

func (d *editorDocument) matches(loc fileLocation) bool {
	return d.editHost == loc.endpoint && d.editRoute == loc.route && (d.editPath == loc.path || d.saveTarget == loc.path)
}

func (a *app) parkedEditor(loc fileLocation, target fileTarget) *editorDocument {
	for _, d := range a.backgroundEditors {
		if d.matches(loc) && d.editTarget.matches(target) {
			return d
		}
	}
	return nil
}

// The native window shows one document. An outstanding write or recoverable
// draft keeps its own buffer and destination when the window moves on.
func (a *app) openFileDocument(loc fileLocation, target fileTarget) {
	if a.editorDocument.matches(loc) && a.editTarget.matches(target) && a.keepEditorForSave() {
		a.openEditorWindow()
		return
	}
	previous := a.edit
	open := func(string) {
		if a.edit != previous {
			return
		}
		if a.keepEditorForSave() {
			if a.backgroundEditors == nil {
				a.backgroundEditors = make(map[*editor.State]*editorDocument)
			}
			d := a.editorDocument
			d.editorSaveHidden = true
			a.backgroundEditors[d.edit] = &d
		}
		if d := a.parkedEditor(loc, target); d != nil {
			a.cancelEditorRead()
			delete(a.backgroundEditors, d.edit)
			a.editorDocument = *d
			a.status = ""
			a.openEditorWindow()
			return
		}
		a.readEditor(target, loc.path)
	}
	if !a.keepEditorForSave() && a.editPath != "" && a.editorModified() {
		a.ask(tr(nil, "打开另一个文件？"), a.editPath, tr(nil, "当前修改尚未保存。继续会放弃这些修改。"), "", "", tr(nil, "放弃并打开"), open)
	} else {
		open("")
	}
}

func (a *app) keepEditorForSave() bool {
	return a.saveTarget != "" || a.editorSaveHidden || a.editorSaveError != ""
}

func (a *app) saveEditorFile(name string, create bool) {
	if a.edit == nil || a.saveTarget != "" || a.editorRead != nil {
		return
	}
	if a.editLocal {
		if !filepath.IsAbs(name) {
			a.editorSaveError = tr(nil, "请填写本机绝对路径")
			return
		}
		name = filepath.Clean(name)
	} else {
		if !path.IsAbs(name) {
			a.editorSaveError = tr(nil, "请输入远程绝对目录路径")
			return
		}
		name = path.Clean(name)
	}
	loc := fileLocation{a.editHost, name, a.editRoute}
	if a.mutationAt(loc) || a.isRemoving(loc) || a.parkedEditor(loc, a.editTarget) != nil {
		a.editorSaveError = tr(nil, "目标文件已有待处理的操作")
		return
	}
	var owner client.OwnerProof
	if !a.editLocal {
		var err error
		if owner, err = a.unlockedOwner(); err != nil {
			a.editorSaveError, a.status = err.Error(), err.Error()
			return
		}
	}
	a.saveTarget, a.editorSaveError, a.editorSaveMessage = name, "", ""
	document, snapshot := a.edit, a.edit.Buffer.Snapshot()
	old, cli, gen := a.editHash, a.client, a.epoch.Load()
	target := a.editTarget
	target.route = loc.route
	ctx := client.WithRoute(a.operationContext(), loc.endpoint, loc.route)
	a.invalidateWindows()
	go func() {
		var content bytes.Buffer
		_, _ = snapshot.WriteTo(&content)
		hash := textHash(content.Bytes())
		var backup string
		err := ctx.Err()
		if err == nil {
			if loc.endpoint == localEndpoint {
				err = saveLocalText(name, content.Bytes(), old, create)
			} else {
				op := target.bind(approval.Operation{Kind: "put", Path: name, ContentHash: hash})
				if !create {
					op.Kind, op.OriginalHash = "replace", old
				}
				backup, err = writeRemoteEditor(ctx, cli, owner, op, content.Bytes())
			}
		}
		a.postUI(func() {
			if gen == a.epoch.Load() {
				a.finishEditorSave(document, loc, content.Bytes(), hash, backup, create, err)
			}
		})
	}()
}

func writeRemoteEditor(ctx context.Context, cli client.Client, owner client.OwnerProof, op approval.Operation, content []byte) (string, error) {
	s, err := cli.StartWithOwner(ctx, op, owner)
	if err != nil {
		return "", err
	}
	defer s.Close()
	if _, err = s.Write(content); err != nil {
		return "", err
	}
	if err = s.End(); err != nil {
		return "", err
	}
	var backup bytes.Buffer
	_, _, err = s.Copy(&backup, io.Discard)
	return backup.String(), err
}

func (a *app) finishEditorSave(document *editor.State, loc fileLocation, content []byte, hash, backup string, create bool, err error) {
	d := &a.editorDocument
	current := document == d.edit
	if !current {
		d = a.backgroundEditors[document]
	}
	if d == nil || d.saveTarget != loc.path {
		return
	}
	d.saveTarget = ""
	if err != nil {
		d.editorSaveError = err.Error()
		a.status = tr(nil, "保存失败 · ") + a.endpointName(loc.endpoint) + " · " + loc.path + " · " + err.Error()
		return
	}
	d.editPath, d.editHash = loc.path, hash
	switch {
	case d.editLocal:
		a.status = tr(nil, "已保存本机文件 · ") + loc.path
	case create:
		a.status = tr(nil, "已另存为 · ") + a.hostName(loc.endpoint) + " · " + loc.path
	default:
		a.status = tr(nil, "已保存 · ") + a.hostName(loc.endpoint) + " · " + loc.path + tr(nil, "；旧副本: ") + backup
	}
	d.editorSaveMessage = a.status
	if current {
		a.refreshEditorWindowTitle()
	}
	d.editorSaveDiverged = editorBufferText(document.Buffer) != string(content)
	if !d.editorSaveDiverged {
		document.Buffer.MarkSaved()
		if !current {
			delete(a.backgroundEditors, document)
		} else if d.editorSaveHidden {
			a.clearEditorDocument()
		}
	}
}

func (a *app) backgroundEditorMenu(c *ui.Context, endpoint string, route connectcfg.RouteSelection) {
	var docs []*editorDocument
	for _, d := range a.backgroundEditors {
		if d.editHost == endpoint && d.editRoute == route {
			docs = append(docs, d)
		}
	}
	if len(docs) == 0 {
		return
	}
	slices.SortFunc(docs, func(a, b *editorDocument) int { return strings.Compare(a.editPath, b.editPath) })
	label := fmt.Sprintf(tr(c, "后台文件 (%d)"), len(docs))
	failed := 0
	for _, d := range docs {
		if d.editorSaveError != "" {
			failed++
		}
	}
	if failed > 0 {
		label += " · " + fmt.Sprintf(tr(c, "%d 项失败"), failed)
	}
	components.Button(c, label).Menu(func(m *ui.Menu) {
		for _, d := range docs {
			label := tr(c, "尚未保存 · ")
			if d.saveTarget != "" {
				label = tr(c, "正在保存 · ")
			} else if d.editorSaveError != "" {
				label = tr(c, "保存失败 · ")
			}
			if m.Item(label + reviewText(d.editPath)).Chosen() {
				a.openFileDocument(fileLocation{endpoint, d.editPath, route}, d.editTarget)
			}
		}
	})
}
