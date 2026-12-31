package desktop

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"sshclient/internal/core/approval"
	"sshclient/internal/model/sshdata"
	"sshclient/internal/shared/client"
	"sshclient/internal/ui/desktop/components"
)

type fileReadState struct {
	target  fileTarget
	name    string
	loading bool
	error   string
	cancel  context.CancelFunc
	editor  *editor.State
}

// The file can grow after readLocalText's size check. A full limited read of
// 4 MiB plus one byte is an oversized file, not a complete document.
func validateLocalEditorRead(data []byte, err error) error {
	if err != nil {
		return err
	}
	if len(data) > 4<<20 {
		return errors.New(tr(nil, "文本超过 4 MiB，请使用本地编辑器"))
	}
	return validText(data)
}

func (a *app) cancelEditorRead() {
	if a.editorRead != nil {
		a.editorRead.cancel()
		a.editorRead = nil
	}
}

// The document exists before any disk or SSH work begins. Completion only
// populates that document; it never selects a tab after the user moved away.
func (a *app) readEditor(target fileTarget, name string) {
	a.cancelEditorRead()
	a.editorSequence++
	seq, gen := a.editorSequence, a.epoch.Load()
	a.installEditor(target.host, name, "", "")
	a.editImage = nil
	a.editReadOnly = false
	a.editRoute, a.editTarget = target.route, target
	isImage := isPreviewableImageName(name)
	ctx, cancel := context.WithTimeout(client.WithRoute(a.operationContext(), target.host, target.route), 30*time.Second)
	load := &fileReadState{target: target, name: name, loading: true, cancel: cancel, editor: a.edit}
	a.editorRead = load
	current := func() bool {
		return a.editorRead == load && a.editorSequence == seq && a.epoch.Load() == gen && a.edit == load.editor
	}
	finish := func(data []byte, observed fileTarget, img *editorImagePreview, err error) {
		if !current() || !load.loading {
			return
		}
		load.loading = false
		defer cancel()
		if err != nil {
			load.error = err.Error()
			return
		}
		if img != nil {
			a.editImage = img
			a.editReadOnly = true
			a.editHash = textHash(data)
			a.editTarget = observed
			a.editorRead = nil
			return
		}
		buffer := editor.NewBuffer(string(data))
		buffer.SetLanguage(detectEditorLanguage(name, data))
		buffer.MarkSaved()
		load.editor.Buffer = buffer
		a.editHash = textHash(data)
		a.editTarget = observed
		a.editorRead = nil
	}
	go func() {
		<-ctx.Done()
		a.postUI(func() {
			if !current() || !load.loading {
				return
			}
			load.loading = false
			load.error = tr(nil, "读取已取消")
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				load.error = tr(nil, "读取超时，请重试或下载文件")
			}
		})
	}()
	if target.host == localEndpoint {
		go func() {
			if isImage {
				st, err := os.Lstat(name)
				if err != nil {
					a.postUI(func() { finish(nil, target, nil, err) })
					return
				}
				if !st.Mode().IsRegular() {
					a.postUI(func() { finish(nil, target, nil, errors.New(tr(nil, "只能预览普通图片文件"))) })
					return
				}
				if st.Size() > maxImagePreviewBytes {
					a.postUI(func() {
						finish(nil, target, nil, errors.New(tr(nil, "图片超过 16 MiB，请使用系统查看器打开")))
					})
					return
				}
				f, err := os.Open(name)
				if err != nil {
					a.postUI(func() { finish(nil, target, nil, err) })
					return
				}
				data, err := io.ReadAll(io.LimitReader(f, maxImagePreviewBytes+1))
				_ = f.Close()
				if err != nil {
					a.postUI(func() { finish(nil, target, nil, err) })
					return
				}
				if len(data) > maxImagePreviewBytes {
					a.postUI(func() {
						finish(nil, target, nil, errors.New(tr(nil, "图片超过 16 MiB，请使用系统查看器打开")))
					})
					return
				}
				img, err := decodeEditorImage(data)
				a.postUI(func() { finish(data, target, img, err) })
				return
			}
			data, err := readLocalText(name)
			err = validateLocalEditorRead(data, err)
			a.postUI(func() { finish(data, target, nil, err) })
		}()
		return
	}
	a.beginContext(ctx, target.bind(approval.Operation{Kind: "get", Path: name}), func(stream *client.Stream) (func(), error) {
		defer stream.Close()
		limit := 4 << 20
		if isImage {
			limit = maxImagePreviewBytes
		}
		data := &limitBuffer{limit: limit}
		_, _, err := stream.Copy(data, io.Discard)
		if err != nil {
			if data.Len() >= limit {
				if isImage {
					err = errors.New(tr(nil, "图片超过 16 MiB，请下载后查看"))
				} else {
					err = errors.New(tr(nil, "文件超过 4 MiB，请下载后打开"))
				}
			}
			return nil, err
		}
		observed := fileTargetFromOperation(stream.Operation)
		if isImage {
			img, imgErr := decodeEditorImage(data.Bytes())
			if imgErr != nil {
				return nil, imgErr
			}
			return func() { finish(data.Bytes(), observed, img, nil) }, nil
		}
		if err := validText(data.Bytes()); err != nil {
			return nil, err
		}
		return func() { finish(data.Bytes(), observed, nil, nil) }, nil
	}, func(err error) { finish(nil, target, nil, err) })
}

func (a *app) editorReadView(c *ui.Context, load *fileReadState) {
	ui.Column(c).Fill().MinHeight(0).Padding(24).Gap(12).Center().Label(tr(c, "文件加载状态")).Children(func() {
		if load.loading {
			ui.Spinner(c).Size(24, 24)
			ui.Text(c, tr(c, "正在读取文件…")).FontSize(15).Bold()
		} else {
			ui.Text(c, tr(c, "文件暂未打开")).FontSize(15).Bold()
			ui.Text(c, reviewText(load.error)).FillWidth().TextColor(c.Theme().Danger)
		}
		ui.Text(c, a.endpointName(load.target.host)+" · "+reviewText(load.name)).FillWidth().FontSize(12).TextColor(c.Theme().TextMuted)
		ui.Row(c).Gap(8).Children(func() {
			if load.loading {
				if components.Button(c, tr(c, "取消读取")).Clicked() {
					load.loading, load.error = false, tr(nil, "读取已取消")
					load.cancel()
				}
			} else if components.Button(c, tr(c, "重试读取")).Clicked() {
				a.readEditor(load.target, load.name)
			}
			if load.target.host != localEndpoint && !a.isFTPHost(load.target.host) && !load.loading && strings.Contains(load.error, "4 MiB") {
				if components.Button(c, tr(c, "预览末尾 200 行"), components.ButtonOptions{Variant: components.Primary}).Clicked() {
					a.previewRemoteTail(load.target, load.name)
				}
			}
			if load.target.host != localEndpoint && components.Button(c, tr(c, "下载此文件…")).Clicked() {
				a.promptDownload(load.target, path.Dir(load.name), []sshdata.File{{Name: path.Base(load.name)}})
			}
		})
	})
}

// Keep feedback beside the originating list even when the editor is behind
// another window. The action only shows the existing document, without I/O.
func (a *app) fileOpenFeedback(c *ui.Context, p *filePane, dir string) {
	if a.editPath == "" || a.editHost != p.endpoint || a.editRoute != p.route ||
		!a.editTarget.matches(p.browser().target) || parentDir(p.endpoint == localEndpoint, a.editPath) != dir {
		return
	}
	name := reviewText(baseName(p.endpoint == localEndpoint, a.editPath))
	label := tr(c, "已打开 · ") + name
	load := a.editorRead
	if load != nil {
		if load.loading {
			ui.Spinner(c).Size(14, 14).Shrink(0).Label(tr(c, "正在打开文件"))
			label = tr(c, "正在打开 · ") + name
		} else {
			label = tr(c, "打开失败 · ") + name
		}
	} else if a.saveTarget != "" {
		ui.Spinner(c).Size(14, 14).Shrink(0).Label(tr(c, "正在保存"))
		label = tr(c, "正在保存 · ") + name
	} else if a.editorSaveError != "" {
		label = tr(c, "保存失败 · ") + name
	} else if a.editorSaveHidden && a.editorModified() {
		label = tr(c, "尚未保存 · ") + name
	}
	message := ui.Text(c, label).SingleLine().MinWidth(0).Shrink(1).FontSize(11).TextColor(c.Theme().TextMuted).Tooltip(label)
	if load != nil && !load.loading {
		message.TextColor(c.Theme().Danger).Tooltip(reviewText(load.error))
	} else if a.editorSaveError != "" {
		message.TextColor(c.Theme().Danger).Tooltip(reviewText(a.editorSaveError))
	}
	if components.SVGButton(c, components.DetachPanelIcon, tr(c, "显示文件窗口")).Size(24, 24).Shrink(0).Clicked() {
		a.openEditorWindow()
	}
}
