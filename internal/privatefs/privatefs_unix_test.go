//go:build !windows

package privatefs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestCreatedFilesAndDirectoriesArePrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "b")
	if err := EnsureDir(dir); err != nil {
		t.Fatalf("EnsureDir: %v", err)
	}
	if st, err := os.Stat(dir); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("directory mode = %v, %v; want 0700", st.Mode(), err)
	}
	path := filepath.Join(dir, "file")
	if err := WriteFileAtomic(path, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("atomic file mode = %v, %v; want 0600", st.Mode(), err)
	}
	exclusive := filepath.Join(dir, "exclusive")
	if err := WriteFileExclusive(exclusive, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(exclusive); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("exclusive file mode = %v, %v; want 0600", st.Mode(), err)
	}
}

func TestOpenFileRejectsSymlinksWithoutTouchingTheTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("target"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFile(link, 1<<10); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("ReadFile(symlink) error = %v, want ErrNotRegular", err)
	}
	if _, err := OpenFile(link, os.O_RDWR|os.O_CREATE|os.O_APPEND, Options{}); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("OpenFile(symlink) error = %v, want ErrNotRegular", err)
	}
	if err := WriteFileAtomic(link, []byte("replacement")); err != nil {
		t.Fatalf("WriteFileAtomic over symlink: %v", err)
	}
	if st, err := os.Lstat(link); err != nil || !st.Mode().IsRegular() {
		t.Fatalf("WriteFileAtomic left %v, %v at the link path; want a regular file", st.Mode(), err)
	}
	if data, _ := os.ReadFile(target); string(data) != "target" {
		t.Fatalf("symlink target changed to %q", data)
	}
}

func TestOpenFileRejectsWidePermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []os.FileMode{0o640, 0o604, 0o660} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadFile(path, 1<<10); !errors.Is(err, ErrNotPrivate) {
			t.Fatalf("ReadFile with mode %v error = %v, want ErrNotPrivate", mode, err)
		}
	}
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFile(path, 1<<10); err != nil {
		t.Fatalf("ReadFile owner-only read-only file: %v", err)
	}
}

func TestOpenFileHardLinkCheckIsOptIn(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(path, filepath.Join(dir, "second")); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenFile(path, os.O_RDWR, Options{RejectHardLinks: true}); !errors.Is(err, ErrHardLink) {
		t.Fatalf("OpenFile with RejectHardLinks error = %v, want ErrHardLink", err)
	}
	f, err := OpenFile(path, os.O_RDWR, Options{})
	if err != nil {
		t.Fatalf("OpenFile without RejectHardLinks: %v", err)
	}
	f.Close()
}

func TestOpenFileRejectsFIFOWithoutBlocking(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fifo")
	if err := unix.Mkfifo(path, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	if _, err := OpenFile(path, os.O_RDONLY, Options{}); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("OpenFile(FIFO) error = %v, want ErrNotRegular", err)
	}
}

func TestEnsureDirRejectsWideSymlinkedAndForeignDirectories(t *testing.T) {
	base := t.TempDir()
	wide := filepath.Join(base, "wide")
	if err := os.Mkdir(wide, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(wide, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := EnsureDir(wide); !errors.Is(err, ErrNotPrivate) {
		t.Fatalf("EnsureDir(0755) error = %v, want ErrNotPrivate", err)
	}
	real := filepath.Join(base, "real")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := EnsureDir(link); !errors.Is(err, ErrNotDir) {
		t.Fatalf("EnsureDir(symlink) error = %v, want ErrNotDir", err)
	}
	if os.Getuid() != 0 {
		return
	}
	foreign := filepath.Join(base, "foreign")
	if err := os.Mkdir(foreign, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(foreign, 1, 1); err != nil {
		t.Skipf("chown: %v", err)
	}
	if err := EnsureDir(foreign); !errors.Is(err, ErrWrongOwner) {
		t.Fatalf("EnsureDir(foreign) error = %v, want ErrWrongOwner", err)
	}
}
