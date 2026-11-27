//go:build !windows

package localipc

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareAndAcquireRejectSymlinks(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := Prepare(link); err == nil {
		t.Fatal("Prepare accepted a symlinked data directory")
	}
	target := filepath.Join(base, "elsewhere")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(real, "vault.lock")); err != nil {
		t.Fatal(err)
	}
	if release, err := Acquire(real); err == nil {
		release()
		t.Fatal("Acquire locked through a symlinked vault.lock")
	}
}
