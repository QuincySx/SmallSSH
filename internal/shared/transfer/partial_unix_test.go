//go:build unix

package transfer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"sshclient/internal/core/vault"
	"sshclient/internal/daemon/broker"
	"sshclient/internal/testkit/testserver"
)

func TestDirectoryDownloadKeepsSetuidFilesAndRejectsLinksAndPipes(t *testing.T) {
	fixture := testserver.New(t)
	dir, err := os.MkdirTemp("", "directory-modes-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	owner, err := vault.New([]byte("synthetic directory mode owner password"))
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
	endpoint := fmt.Sprintf("%s@%s", profile.User, fixture.Listener.Addr())
	download := func(source string) error {
		j, err := m.AddDownload(profile.ID, filepath.Join(t.TempDir(), "download"), testserver.RemotePath(source), endpoint, profile.Fingerprint, true)
		if err != nil {
			t.Fatal(err)
		}
		return m.RunWithOwner(context.Background(), j.ID, "directory modes", owner)
	}

	source := t.TempDir()
	tool := filepath.Join(source, "tool")
	if err = os.WriteFile(tool, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(tool, os.ModeSetuid|0755); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(tool); err != nil || st.Mode()&os.ModeSetuid == 0 {
		t.Skip("filesystem does not keep the setuid bit", err)
	}
	if err = download(source); err != nil {
		t.Fatal("setuid regular file rejected", err)
	}

	linked := t.TempDir()
	if err = os.Symlink(tool, filepath.Join(linked, "link")); err != nil {
		t.Fatal(err)
	}
	if err = download(linked); err == nil || !strings.Contains(err.Error(), "符号链接或特殊文件") {
		t.Fatal("symlink entry accepted", err)
	}
	piped := t.TempDir()
	if err = syscall.Mkfifo(filepath.Join(piped, "pipe"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = download(piped); err == nil || !strings.Contains(err.Error(), "符号链接或特殊文件") {
		t.Fatal("fifo entry accepted", err)
	}
}

func TestDownloadRefusesUnsafeExistingPartials(t *testing.T) {
	for _, setup := range []struct {
		name string
		make func(t *testing.T, part, victim string)
	}{
		{"shared permissions", func(t *testing.T, part, _ string) { writePartial(t, part, 0644) }},
		{"symlink", func(t *testing.T, part, victim string) {
			if err := os.Symlink(victim, part); err != nil {
				t.Fatal(err)
			}
		}},
		{"hard link", func(t *testing.T, part, victim string) {
			if err := os.Link(victim, part); err != nil {
				t.Skip(err)
			}
		}},
	} {
		t.Run(setup.name, func(t *testing.T) {
			m := New(t.TempDir())
			dest := filepath.Join(t.TempDir(), "download.bin")
			j, err := m.Add("fixture", "download", dest, "/remote/download.bin")
			if err != nil {
				t.Fatal(err)
			}
			victim := filepath.Join(filepath.Dir(dest), "victim")
			writePartial(t, victim, 0600)
			setup.make(t, filepath.Join(filepath.Dir(dest), partialName(filepath.Base(dest), j.ID)), victim)
			if err = m.Run(context.Background(), j.ID, "unsafe partial"); err == nil || !strings.Contains(err.Error(), "本地部分文件") {
				t.Fatal("unsafe partial accepted", err)
			}
			if data, err := os.ReadFile(victim); err != nil || string(data) != "partial bytes" {
				t.Fatal("victim changed", err)
			}
			if _, err = os.Lstat(dest); !os.IsNotExist(err) {
				t.Fatal("target created", err)
			}
		})
	}
}

func TestOpenPartialReopensAndCreatesOnlyPrivateFiles(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	writePartial(t, filepath.Join(dir, "part"), 0600)
	f, err := openPartial(root, "part")
	if err != nil {
		t.Fatal("private partial refused", err)
	}
	f.Close()
	created, err := openPartial(root, "new")
	if err != nil {
		t.Fatal(err)
	}
	if st, err := created.Stat(); err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("new partial is not private", err)
	}
	created.Close()
}
