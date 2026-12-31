package transfer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"sshclient/internal/core/vault"
	"sshclient/internal/daemon/broker"
	"sshclient/internal/model/connectcfg"
	"sshclient/internal/testkit/testserver"
)

func TestDirectoryUploadPreservesTreeEmptyDirsAndRejectsSymlinks(t *testing.T) {
	var executions atomic.Int32
	fixture := testserver.NewWithExec(t, func(string) (string, string, int) { executions.Add(1); return "", "", 1 })
	dir, err := os.MkdirTemp("", "directory-upload-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	owner, err := vault.New([]byte("synthetic directory upload owner password"))
	if err != nil {
		t.Fatal(err)
	}
	profile := fixture.Profile()
	if err = owner.Put(profile); err != nil {
		t.Fatal(err)
	}
	srv, err := broker.OpenSession(dir, owner)
	if err != nil {
		owner.Close()
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)

	m := New(dir)
	ctx := context.Background()
	source := filepath.Join(t.TempDir(), "bundle")
	if err = os.MkdirAll(filepath.Join(source, "nested", "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"readme.txt":     "hello upload\n",
		"nested/中文.conf": "配置内容\n",
	} {
		if err = os.WriteFile(filepath.Join(source, filepath.FromSlash(name)), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}

	remoteParent := t.TempDir()
	remoteTarget := filepath.Join(remoteParent, "bundle")
	endpoint := fmt.Sprintf("%s@%s", profile.User, fixture.Listener.Addr())
	j, err := m.AddUploadDirectoryContext(ctx, profile.ID, source, testserver.RemotePath(remoteTarget), endpoint, profile.Fingerprint, connectcfg.RouteSelection{})
	if err != nil {
		t.Fatal(err)
	}
	if err = m.RunWithOwner(ctx, j.ID, "directory upload test", owner); err != nil {
		t.Fatal(err)
	}
	jobs := m.List()
	if len(jobs) != 1 || jobs[0].State != "done" || !jobs[0].Directory || jobs[0].Direction != "upload" || jobs[0].FilesDone != 2 || jobs[0].FilesTotal != 2 || jobs[0].Bytes != jobs[0].Size {
		t.Fatalf("unexpected upload directory job state: %+v", jobs)
	}
	if body, err := os.ReadFile(filepath.Join(remoteTarget, "nested", "中文.conf")); err != nil || string(body) != "配置内容\n" {
		t.Fatalf("uploaded nested file differs: %q %v", string(body), err)
	}
	if body, err := os.ReadFile(filepath.Join(remoteTarget, "readme.txt")); err != nil || string(body) != "hello upload\n" {
		t.Fatalf("uploaded root file differs: %q %v", string(body), err)
	}
	if st, err := os.Stat(filepath.Join(remoteTarget, "nested", "empty")); err != nil || !st.IsDir() {
		t.Fatalf("empty directory not created on remote: %v", err)
	}
	if executions.Load() != 0 {
		t.Fatal("directory upload executed a remote shell command")
	}

	// Resume when paused after completion should skip completed children cleanly.
	j, err = m.read(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	j.State = "paused"
	if err = m.save(j); err != nil {
		t.Fatal(err)
	}
	if err = m.RunWithOwner(ctx, j.ID, "directory upload resume", owner); err != nil {
		t.Fatalf("resume failed: %v", err)
	}

	// Directory containing a symlink must be rejected cleanly.
	symSource := filepath.Join(t.TempDir(), "with-link")
	if err = os.MkdirAll(symSource, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(filepath.Join(source, "readme.txt"), filepath.Join(symSource, "escape")); err != nil {
		t.Fatal(err)
	}
	symJob, err := m.AddUploadDirectoryContext(ctx, profile.ID, symSource, testserver.RemotePath(filepath.Join(remoteParent, "with-link")), endpoint, profile.Fingerprint, connectcfg.RouteSelection{})
	if err != nil {
		t.Fatal(err)
	}
	err = m.RunWithOwner(ctx, symJob.ID, "symlink upload test", owner)
	if err == nil || !strings.Contains(err.Error(), "符号链接") {
		t.Fatalf("expected symlink rejection error, got %v", err)
	}
}
