package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/vault"
	"sshclient/internal/model/connectcfg"
	"sshclient/internal/platform/localipc"
	"sshclient/internal/shared/transfer"
	"sshclient/internal/testkit/testserver"
)

func TestBatchTransfersStartBoundedAndFinishWithoutQueueScans(t *testing.T) {
	h := newConnectionFlowHarness(t)
	profile := h.fixture.Profile()
	if err := h.a.client.SaveConnection(h.ctx, vault.ProfileChange{Profile: profile}, h.server.OwnerVault()); err != nil {
		t.Fatal(err)
	}
	a := h.a
	a.connections = h.server.OwnerVault().Summaries()
	a.transfers = transfer.New(h.dir)
	// Every complete directory scan reclaims this legacy lock-only record.
	marker := filepath.Join(h.dir, "transfers", "abcdefghijklmnopqrstuvwx")
	release, err := localipc.Acquire(marker)
	if err != nil {
		t.Fatal(err)
	}
	release()
	var paths []string
	for i := range 3 * transferBatchParallelism {
		paths = append(paths, writeUploadFixture(t, fmt.Sprintf("batch-%02d.txt", i)))
	}
	dir := t.TempDir()
	a.queueUploadPaths(a.fileTarget(profile.ID, connectcfg.RouteSelection{}, nil), testserver.RemotePath(dir), paths)
	h.wait(func() bool { return a.preparingTransfers == 0 })
	if len(a.jobs) != len(paths) || len(a.transferRunning) != transferBatchParallelism || len(a.transferQueue) != len(paths)-transferBatchParallelism {
		t.Fatal("batch did not fill exactly the available slots", len(a.jobs), len(a.transferRunning), len(a.transferQueue), a.status)
	}
	last := a.jobs[len(a.jobs)-1]
	start := time.Now()
	a.cancelTransfer(last.ID)
	if len(a.transferQueue) != len(paths)-transferBatchParallelism-1 {
		t.Fatal("cancel did not remove the queued start immediately")
	}
	h.wait(func() bool {
		if len(a.transferRunning) > transferBatchParallelism || a.transferRunning[last.ID] {
			t.Fatal("ran too many transfers or started a cancelled job")
		}
		return !a.transferCancelling[last.ID]
	})
	t.Logf("queued cancellation reflected in %v", time.Since(start))
	h.wait(func() bool { return len(a.transferRunning) == 0 })
	if len(a.transferQueue) != 0 || len(a.jobs) != len(paths)-1 {
		t.Fatal("queued starts did not drain", len(a.jobs), len(a.transferQueue))
	}
	for _, job := range a.jobs {
		if job.State != "done" || job.ID == last.ID {
			t.Fatal("missing completion or cancelled task returned", job.State, job.Error, a.status)
		}
		assertMovedFile(t, testserver.LocalPath(job.Remote), "synthetic upload")
	}
	if _, err := os.Stat(testserver.LocalPath(last.Remote)); !os.IsNotExist(err) {
		t.Fatal("cancelled upload reached the server", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("preparing, finishing or cancelling scanned unrelated records", err)
	}
	if jobs := a.transfers.List(); len(jobs) != len(a.jobs) {
		t.Fatal("disk and UI disagree", len(jobs), len(a.jobs))
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("the full-scan control did not reclaim the marker", err)
	}
	t.Logf("%d completed jobs, 1 cancellation, no full directory scans before the control", len(a.jobs))
}

func TestManualTransferCanGoFirstWhileAllAutomaticSlotsAreBusy(t *testing.T) {
	h := newConnectionFlowHarness(t)
	profile := h.fixture.Profile()
	a := h.a
	if err := a.client.SaveConnection(h.ctx, vault.ProfileChange{Profile: profile}, h.server.OwnerVault()); err != nil {
		t.Fatal(err)
	}
	a.connections = h.server.OwnerVault().Summaries()
	a.transfers = transfer.New(h.dir)
	// Hold the slots without a race against the end of a real upload.
	a.transferRunning = make(map[string]bool)
	for i := range transferBatchParallelism {
		a.transferRunning[fmt.Sprint("held-", i)] = true
	}
	dir := t.TempDir()
	target := a.fileTarget(profile.ID, connectcfg.RouteSelection{}, nil)
	a.queueUploadPaths(target, testserver.RemotePath(dir), []string{writeUploadFixture(t, "first.txt"), writeUploadFixture(t, "priority.txt")})
	h.wait(func() bool { return a.preparingTransfers == 0 })
	if len(a.transferQueue) != 2 {
		t.Fatal("batch did not wait for the automatic slots", a.transferQueue)
	}
	first, priority := a.transferQueue[0], a.transferQueue[1]
	row := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Children(func() {
			a.transferRowActions(c, a.jobs[a.transferJobIndex(priority)], false, false)
		})
	}, 300, 72)
	if err := row.Click("继续"); err != nil {
		t.Fatal(err)
	}
	if !a.transferRunning[priority] || len(a.transferQueue) != 1 || a.transferQueue[0] != first || a.prompt.open {
		t.Fatal("manual continue should take one click and leave other jobs waiting", a.transferQueue)
	}
	h.wait(func() bool { return !a.transferRunning[priority] })
	assertMovedFile(t, filepath.Join(dir, "priority.txt"), "synthetic upload")
	if _, err := os.Stat(filepath.Join(dir, "first.txt")); !os.IsNotExist(err) {
		t.Fatal("the manual start also started a queued upload", err)
	}
	clear(a.transferRunning)
	a.startQueuedTransfers()
	h.wait(func() bool { return len(a.transferRunning) == 0 })
	assertMovedFile(t, filepath.Join(dir, "first.txt"), "synthetic upload")
}

func TestSlowTransferScanKeepsNewerCompletionsAndRemovals(t *testing.T) {
	a := &app{}
	old := a.transferJobsVersion.Add(1)
	a.jobs = []transfer.Job{{ID: "first", State: "done"}, {ID: "other", State: "queued"}}
	a.transferJobChanged("first")
	a.transferJobChanged("removed")
	a.applyTransferJobs(old, []transfer.Job{{ID: "first", State: "running"}, {ID: "removed"}, {ID: "other", State: "running"}})
	if len(a.jobs) != 2 || a.transferJobIndex("removed") >= 0 || a.jobs[a.transferJobIndex("first")].State != "done" || a.jobs[a.transferJobIndex("other")].State != "running" {
		t.Fatal("slow snapshot lost or rolled back row changes", a.jobs)
	}
	a.applyTransferJobs(a.transferJobsVersion.Add(1), nil)
	if len(a.transferJobChanges)+len(a.jobs) != 0 {
		t.Fatal("newer authoritative scan did not retire local changes")
	}
}
