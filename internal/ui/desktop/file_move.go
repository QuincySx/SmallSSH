package desktop

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"sshclient/internal/core/approval"
	"sshclient/internal/shared/client"
)

func (a *app) canMoveDroppedFiles(d fileDrag, p *filePane, dir string) bool {
	if !a.online || a.busy || d.endpoint == "" || d.endpoint != p.endpoint ||
		d.browser == nil || d.browser.dir != d.dir || dir == "" || dir == d.dir {
		return false
	}
	local := d.endpoint == localEndpoint
	if !local && d.browser.route != p.route {
		return false
	}
	for _, file := range d.files {
		if a.fileChanging(fileLocation{d.endpoint, joinPath(local, d.dir, file.Name), d.browser.route}) ||
			a.fileChanging(fileLocation{p.endpoint, joinPath(local, dir, file.Name), p.route}) {
			return false
		}
		if file.Name == "" || file.Name == "." || file.Name == ".." ||
			strings.ContainsAny(file.Name, "/\x00") || baseName(local, file.Name) != file.Name {
			return false
		}
		if file.Directory && a.changingBelow(fileLocation{d.endpoint, joinPath(local, d.dir, file.Name), d.browser.route}) {
			return false
		}
		if file.Directory && directoryContains(local, joinPath(local, d.dir, file.Name), dir) {
			return false
		}
	}
	return true
}

func (a *app) moveDroppedFiles(d fileDrag, p *filePane, dir string) {
	b := p.browser()
	if !d.target.matches(a.fileTarget(p.endpoint, p.route, b)) {
		a.status = tr(nil, "连接目标已变化，请重新连接后操作")
		b.moveFeedback = a.status
		return
	}
	entries := slices.Clone(d.files)
	origin := fileLocation{d.endpoint, d.dir, d.browser.route}
	target := fileLocation{d.endpoint, dir, d.browser.route}
	cli := a.client
	local := d.endpoint == localEndpoint
	var owner client.OwnerProof
	if !local {
		var err error
		owner, err = a.unlockedOwner()
		if err != nil {
			d.browser.moveFeedback = reviewText(err.Error())
			return
		}
	}
	var paths []fileLocation
	for _, f := range entries {
		paths = append(paths, origin.child(f.Name), target.child(f.Name))
	}
	m := a.startFileMutation(paths)
	if m == nil {
		return
	}
	d.browser.moveFeedback = tr(nil, "正在移动…")
	a.work(nil, func() (func(), error) {
		results := make([]error, len(entries))
		for i, file := range entries {
			source := joinPath(local, d.dir, file.Name)
			destination := joinPath(local, dir, file.Name)
			results[i] = renameDroppedFile(m.ctx, cli, owner, d.target, source, destination)
		}
		return func() {
			if !a.finishFileMutation(m) {
				return
			}
			current := d.browser.dir == d.dir && d.target.matches(d.browser.target)
			var failures []string
			for i, file := range entries {
				if results[i] != nil {
					failures = append(failures, reviewText(file.Name)+": "+reviewText(fileMutationError(results[i])))
					continue
				}
				source := joinPath(local, d.dir, file.Name)
				destination := joinPath(local, dir, file.Name)
				a.fileMutationCompleted(d.target, d.browser, d.dir, "rename", source, destination, 0, file.Directory)
				if current {
					d.browser.chosen.Remove(file.Name)
				}
			}
			message := fmt.Sprintf(tr(nil, "已移动 %d/%d 项"), len(entries)-len(failures), len(entries))
			if len(failures) > 0 {
				message += " · " + tr(nil, "移动失败") + ": " + strings.Join(failures, " · ")
			}
			a.status = message
			if current {
				if remaining := chosenFiles(d.browser); d.browser.selected < 0 && len(remaining) > 0 {
					d.browser.selected = d.browser.filesByName[remaining[0].Name]
				}
				d.browser.moveFeedback = message
			}
		}, nil
	})
}

func renameDroppedFile(ctx context.Context, cli client.Client, owner client.OwnerProof, target fileTarget, source, destination string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if target.host == localEndpoint {
		return mutateLocal("rename", source, destination, 0)
	}
	stream, err := cli.StartWithOwner(ctx, target.bind(approval.Operation{Kind: "rename", Path: source, Destination: destination}), owner)
	if err != nil {
		return err
	}
	defer stream.Close()
	_, _, err = stream.Copy(io.Discard, io.Discard)
	return err
}
