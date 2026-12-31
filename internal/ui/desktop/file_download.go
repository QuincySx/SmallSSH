package desktop

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"

	"sshclient/internal/model/sshdata"
	"sshclient/internal/shared/transfer"
)

func (a *app) promptDownload(target fileTarget, dir string, entries []sshdata.File) {
	endpoint := target.host
	if endpoint == "" || endpoint == localEndpoint || len(entries) == 0 {
		return
	}
	entries = append([]sshdata.File(nil), entries...)
	home, err := os.UserHomeDir()
	if err != nil {
		a.status = err.Error()
		return
	}
	destination := filepath.Join(home, "Downloads")
	for _, pane := range a.fileLayout.panes() {
		if pane.endpoint == localEndpoint {
			destination = pane.browser().dir
			break
		}
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, reviewText(entry.Name))
	}
	a.ask(tr(nil, "下载到本机"), a.endpointName(endpoint)+" · "+dir,
		strings.Join(names, "\n")+tr(nil, "\n\n文件夹将递归下载，保留层级和空目录。已有目标不会覆盖；符号链接和特殊文件会明确报错。"),
		tr(nil, "本地目标文件夹（完整路径）"), destination, tr(nil, "开始下载"), func(value string) {
			if !filepath.IsAbs(value) {
				a.status = tr(nil, "请输入本地目标文件夹的完整路径")
				return
			}
			a.queueFileEntries(endpoint, dir, entries, filepath.Clean(value), target)
		})
}

type fileTransferItem struct {
	name, source string
	directory    bool
}

func (a *app) queueFileEntries(fromEndpoint, sourceDir string, entries []sshdata.File, destinationDir string, target fileTarget) {
	upload := fromEndpoint == localEndpoint
	direction := "download"
	if upload {
		direction = "upload"
	}
	items := make([]fileTransferItem, 0, len(entries))
	for _, entry := range entries {
		source := joinPath(upload, sourceDir, entry.Name)
		items = append(items, fileTransferItem{name: entry.Name, source: source, directory: entry.Directory})
	}
	a.queueFileTransfers(target, direction, destinationDir, items)
}

func (a *app) queueFileTransfers(target fileTarget, direction, destinationDir string, entries []fileTransferItem) {
	upload := direction == "upload"
	gen, manager, ctx := a.epoch.Load(), a.transfers, a.operationContext()
	if manager == nil || len(entries) == 0 {
		return
	}
	a.preparingTransfers += len(entries)
	go func() {
		var setupErr error
		if !upload {
			if target.endpoint == "" || target.fingerprint == "" {
				setupErr = errors.New(tr(nil, "连接身份不可用，请刷新连接后重试"))
			} else if st, err := os.Stat(destinationDir); err != nil {
				setupErr = err
			} else if !st.IsDir() {
				setupErr = errors.New(tr(nil, "本地目标必须是文件夹"))
			}
		}
		var jobs []transfer.Job
		var failures []string
		for _, entry := range entries {
			if setupErr != nil || ctx.Err() != nil {
				break
			}
			var job transfer.Job
			var err error
			switch {
			case entry.name == "" || entry.name == "." || entry.name == ".." || strings.ContainsAny(entry.name, "/\\\x00"):
				err = errors.New(tr(nil, "文件名称无效"))
			case upload:
				job, err = queueUploadFile(ctx, manager, target, destinationDir, entry)
			default:
				job, err = manager.AddDownloadContext(ctx, target.host, filepath.Join(destinationDir, entry.name), entry.source, target.endpoint, target.fingerprint, entry.directory, target.route)
			}
			if err != nil {
				failures = append(failures, reviewText(entry.name)+": "+reviewText(err.Error()))
				continue
			}
			jobs = append(jobs, job)
		}
		a.postUI(func() {
			if a.epoch.Load() != gen || a.transfers != manager {
				return
			}
			a.preparingTransfers -= len(entries)
			a.startPreparedTransfers(jobs)
			if setupErr != nil {
				failures = append(failures, reviewText(setupErr.Error()))
			}
			if len(failures) > 0 {
				a.transferHistoryError = a.endpointName(target.host) + " · " + reviewText(destinationDir) + " · " + strings.Join(failures, " · ")
				a.status = a.transferHistoryError
			}
		})
	}()
}

func queueUploadFile(ctx context.Context, manager *transfer.Manager, target fileTarget, destination string, item fileTransferItem) (transfer.Job, error) {
	if !filepath.IsAbs(item.source) {
		return transfer.Job{}, errors.New(tr(nil, "请选择普通文件"))
	}
	info, err := os.Lstat(item.source)
	if err != nil {
		return transfer.Job{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return transfer.Job{}, errors.New(tr(nil, "请选择普通文件"))
	}
	if item.directory || info.IsDir() {
		return manager.AddUploadDirectoryContext(ctx, target.host, item.source, path.Join(destination, item.name), target.endpoint, target.fingerprint, target.route)
	}
	if !info.Mode().IsRegular() {
		return transfer.Job{}, errors.New(tr(nil, "请选择普通文件"))
	}
	return manager.AddUploadContext(ctx, target.host, item.source, path.Join(destination, item.name), target.endpoint, target.fingerprint, target.route)
}
