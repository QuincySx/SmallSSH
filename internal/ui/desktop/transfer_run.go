package desktop

import (
	"errors"
	"slices"

	"sshclient/internal/model/sshdata"
	"sshclient/internal/shared/transfer"
)

// Limit automatic starts across all batches. Manual continue/retry and an
// already-confirmed overwrite retain their direct path.
const transferBatchParallelism = 4

func (a *app) addTransfer(direction, local, remote string) {
	host := a.selected
	manager, ctx := a.transfers, a.operationContext()
	if manager == nil {
		return
	}
	a.work(nil, func() (func(), error) {
		j, err := manager.AddContext(ctx, host, direction, local, remote)
		return func() { a.startPreparedTransfers([]transfer.Job{j}) }, err
	})
}

func (a *app) startPreparedTransfers(jobs []transfer.Job) {
	if len(jobs) == 0 {
		return
	}
	// A poll may have already seen some jobs while the batch was being
	// prepared. Never replace a newer state or enqueue it a second time.
	seen := make(map[string]string, len(a.jobs))
	for _, job := range a.jobs {
		seen[job.ID] = job.State
	}
	for _, job := range jobs {
		if a.transferCancelling[job.ID] || a.transferRunning[job.ID] {
			continue
		}
		if state, ok := seen[job.ID]; ok {
			if state != "queued" {
				continue
			}
		} else {
			if a.transferJobChanges[job.ID] != 0 {
				continue // removed while the batch was being prepared
			}
			a.jobs = append(a.jobs, job)
			a.transferJobChanged(job.ID)
		}
		a.transferQueue = append(a.transferQueue, job.ID)
	}
	sortTransfers(a.jobs)
	a.startQueuedTransfers()
}

func (a *app) startQueuedTransfers() {
	for len(a.transferQueue) > 0 && len(a.transferRunning) < transferBatchParallelism {
		id := a.transferQueue[0]
		a.transferQueue[0] = ""
		a.transferQueue = a.transferQueue[1:]
		a.runFileTransfer(id, nil)
	}
}

func (a *app) dequeueTransfer(id string) {
	if i := slices.Index(a.transferQueue, id); i >= 0 {
		a.transferQueue = slices.Delete(a.transferQueue, i, i+1)
	}
}

func (a *app) runTransfer(id string) {
	a.dequeueTransfer(id)
	a.runFileTransfer(id, nil)
}

func (a *app) runFileTransfer(id string, confirmed *uploadConflict) {
	if a.transfers == nil || a.transferRunning[id] || a.transferCancelling[id] {
		return
	}
	owner, err := a.unlockedOwner()
	if err != nil {
		a.status = err.Error()
		return
	}
	if a.transferRunning == nil {
		a.transferRunning = make(map[string]bool)
	}
	a.transferRunning[id] = true
	a.status = ""
	gen, manager, ctx := a.epoch.Load(), a.transfers, a.operationContext()
	cli, dialog := a.client, a.currentDialogHost()
	go func() {
		var runErr error
		if confirmed != nil {
			runErr = manager.ReplaceUploadWithOwner(ctx, confirmed.job, confirmed.originalHash, tr(nil, "桌面文件传输"), owner)
		} else {
			runErr = manager.RunWithOwner(ctx, id, tr(nil, "桌面文件传输"), owner)
		}
		job, lookupErr := manager.Lookup(ctx, id)
		var conflict uploadConflict
		if !job.Directory && errors.Is(runErr, sshdata.ErrUploadTargetExists) && lookupErr == nil && job.State == "error" {
			conflict, runErr = inspectUploadConflict(ctx, cli, owner, job, dialog)
		}
		a.postUI(func() {
			if gen != a.epoch.Load() || a.transfers != manager {
				return
			}
			delete(a.transferRunning, id)
			defer a.startQueuedTransfers()
			i := a.transferJobIndex(id)
			if i < 0 || a.transferCancelling[id] {
				return
			}
			if lookupErr == nil {
				a.jobs[i] = job
				a.transferJobChanged(id)
			}
			if a.jobs[i].State == "paused" {
				return
			}
			switch {
			case conflict.originalHash != "":
				a.uploadConflicts = append(a.uploadConflicts, conflict)
				a.showNextUploadConflict()
			case runErr != nil:
				a.status = reviewText(tr(nil, runErr.Error()))
			case lookupErr != nil:
				a.status = reviewText(lookupErr.Error())
			case job.State == "done":
				a.status = tr(nil, "传输完成")
				a.transferArrived(job)
			}
		})
	}()
}
