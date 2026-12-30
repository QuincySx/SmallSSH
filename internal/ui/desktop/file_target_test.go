package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"sshclient/internal/core/vault"
	"sshclient/internal/model/sshdata"
	"sshclient/internal/shared/transfer"
	"sshclient/internal/testkit/testserver"
)

func TestBackgroundFileWorkKeepsSelectedServerIdentity(t *testing.T) {
	for _, action := range []string{"delete", "save as", "upload", "move"} {
		t.Run(action, func(t *testing.T) {
			h := newConnectionFlowHarness(t)
			original := h.fixture.Profile()
			saveProfile := func(profile vault.Profile) {
				t.Helper()
				if err := h.a.client.SaveConnection(h.ctx, vault.ProfileChange{Profile: profile}, h.server.OwnerVault()); err != nil {
					t.Fatal(err)
				}
				h.a.connections = h.server.OwnerVault().Summaries()
			}
			saveProfile(original)
			dir := t.TempDir()
			const name = "original.txt"
			if err := os.WriteFile(filepath.Join(dir, name), []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			remote := testserver.RemotePath(dir)
			pane := newFilePane(original.ID, false)
			browser := pane.browser()
			refresh := func(p *filePane, dir, fingerprint string) {
				t.Helper()
				h.a.loadDirectory(p, dir, true)
				b := p.browser()
				h.wait(func() bool { return b.loading[dir] == nil })
				if b.target.fingerprint != fingerprint || b.loadError[dir] != "" {
					t.Fatal("directory did not retain its observed identity", b.target, b.loadError[dir])
				}
			}
			refresh(pane, remote, original.Fingerprint)
			originalTarget := browser.target
			changed := testserver.New(t).Profile()
			changed.ID = original.ID

			source := ""
			var resume func()
			switch action {
			case "delete":
				h.a.confirmRemoveFiles(original.ID, browser, remote, []sshdata.File{{Name: name}})
				confirm := h.a.prompt.confirm
				if confirm == nil {
					t.Fatal("missing delete confirmation")
				}
				h.a.prompt = promptState{}
				resume = func() { confirm("") }
			case "save as":
				h.a.openEntries(pane, remote, []sshdata.File{{Name: name}})
				h.wait(func() bool { return h.a.editorRead == nil })
				if got := editorBufferText(h.a.edit.Buffer); got != "original" {
					t.Fatal("document did not load", got)
				}
				h.a.edit.Insert("draft ")
				resume = func() { h.a.saveEditorFile(testserver.RemotePath(filepath.Join(dir, "copy.txt")), true) }
			case "upload":
				h.a.transfers = transfer.New(h.dir)
				source = writeUploadFixture(t, "upload.txt")
				picked := make(chan struct{})
				resume = sync.OnceFunc(func() { close(picked) })
				t.Cleanup(resume)
				h.a.selectPaneUpload(pane, func() ([]string, error) {
					<-picked
					return []string{source}, nil
				})
			case "move":
				source = writeUploadFixture(t, "move.txt")
				resume = func() {
					from := newFilePane(changed.ID, false)
					sourceDir := testserver.RemotePath(filepath.Dir(source))
					refresh(from, sourceDir, changed.Fingerprint)
					b := from.browser()
					drag := fileDrag{endpoint: changed.ID, dir: sourceDir, browser: b, target: b.target, files: []sshdata.File{{Name: "move.txt"}}}
					h.a.moveDroppedFiles(drag, pane, remote)
				}
			}

			saveProfile(changed)
			resume()
			switch action {
			case "delete":
				h.wait(func() bool { return len(h.a.removing) == 0 })
				if !strings.Contains(h.a.status, "连接目标已变化") {
					t.Fatal("delete did not report the changed connection", h.a.status)
				}
			case "save as":
				h.wait(func() bool { return h.a.saveTarget == "" })
				if !strings.Contains(h.a.editorSaveError, "连接目标已变化") || editorBufferText(h.a.edit.Buffer) != "draft original" {
					t.Fatal("save as did not preserve the draft", h.a.editorSaveError)
				}
			case "upload":
				h.wait(func() bool { return len(h.a.jobs) == 1 && h.a.jobs[0].State == "error" })
				job := h.a.jobs[0]
				if !strings.Contains(job.Error, "连接目标已变化") || job.Endpoint != browser.target.endpoint || job.HostFingerprint != original.Fingerprint {
					t.Fatal("upload did not keep its original identity", job)
				}
			case "move":
				if !strings.Contains(h.a.status, "连接目标已变化") || len(h.a.mutating) != 0 {
					t.Fatal("move did not retain both panes' identities", h.a.status)
				}
				assertMovedFile(t, source, "synthetic upload")
			}
			assertMovedFile(t, filepath.Join(dir, name), "original")
			for _, output := range []string{"copy.txt", "upload.txt", "move.txt"} {
				if _, err := os.Stat(filepath.Join(dir, output)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("unexpected file %s: %v", output, err)
				}
			}
			refresh(pane, remote, changed.Fingerprint)
			if action == "save as" {
				draft := h.a.edit
				h.a.openEntries(pane, remote, []sshdata.File{{Name: name}})
				h.wait(func() bool { return h.a.editorRead == nil })
				if editorBufferText(h.a.edit.Buffer) != "original" || h.a.backgroundEditors[draft] == nil {
					t.Fatal("refreshed pane did not open the new target and preserve the old draft")
				}
				h.a.openFileDocument(fileLocation{original.ID, h.a.editPath, pane.route}, originalTarget)
				if h.a.edit != draft || editorBufferText(h.a.edit.Buffer) != "draft original" {
					t.Fatal("the original draft could not be reopened")
				}
			}
			if action == "upload" {
				changed.Name = "Renamed connection"
				saveProfile(changed)
				h.a.selectPaneUpload(pane, func() ([]string, error) { return []string{source}, nil })
				h.wait(func() bool {
					return slices.ContainsFunc(h.a.jobs, func(j transfer.Job) bool {
						return j.State == "done" && j.HostFingerprint == changed.Fingerprint && j.Endpoint == browser.target.endpoint
					})
				})
				assertMovedFile(t, filepath.Join(dir, "upload.txt"), "synthetic upload")
			}
		})
	}
}
