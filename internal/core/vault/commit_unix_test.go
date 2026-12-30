//go:build unix

package vault

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"sshclient/internal/platform/privatefs"
)

func TestVaultPublishesRenameOnDirectorySyncFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires Unix directory permission enforcement")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "vault")
	s, err := New(testPass)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p := profile()
	if err := s.SaveProfile(path, p); err != nil {
		t.Fatal(err)
	}
	// Search and write suffice for rename. Opening the directory for fsync needs read access.
	if err := os.Chmod(dir, 0300); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	p.Name = "renamed"
	err = s.SaveProfile(path, p)
	if !errors.Is(err, privatefs.ErrDurability) || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("wanted post-rename sync error, got %v", err)
	}
	actual, err := s.Profile(p.ID)
	if err != nil || actual.Name != p.Name {
		t.Fatal("stale in-memory profile", err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveAuditHead(path, "later checkpoint"); err != nil {
		t.Fatal(err)
	}
	disk, err := Read(path, testPass)
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	actual, err = disk.Profile(p.ID)
	if err != nil || actual.Name != p.Name {
		t.Fatal("later save reverted committed rename", err)
	}
}
