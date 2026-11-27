package privatefs

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteFileAtomicRoundTripLeavesNoTemporaryFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if err := EnsureDir(dir); err != nil {
		t.Fatalf("EnsureDir: %v", err)
	}
	path := filepath.Join(dir, "state.json")
	for _, content := range [][]byte{[]byte("first"), []byte("second, longer content")} {
		if err := WriteFileAtomic(path, content); err != nil {
			t.Fatalf("WriteFileAtomic: %v", err)
		}
		got, err := ReadFile(path, 1<<10)
		if err != nil {
			t.Fatalf("ReadFile: %v", err)
		}
		if !bytes.Equal(got, content) {
			t.Fatalf("ReadFile = %q, want %q", got, content)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "state.json" {
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		t.Fatalf("directory holds %v, want only state.json", names)
	}
}

func TestWriteFileExclusiveNeverReplaces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vault.json")
	if err := WriteFileExclusive(path, []byte("original")); err != nil {
		t.Fatalf("WriteFileExclusive: %v", err)
	}
	if err := WriteFileExclusive(path, []byte("replacement")); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("second WriteFileExclusive error = %v, want fs.ErrExist", err)
	}
	got, err := ReadFile(path, 1<<10)
	if err != nil || string(got) != "original" {
		t.Fatalf("ReadFile = %q, %v; want original content", got, err)
	}
}

func TestReadFileLimitAndMissingPath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data")
	if err := WriteFileAtomic(path, []byte(strings.Repeat("x", 65))); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFile(path, 64); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("ReadFile over limit error = %v, want ErrTooLarge", err)
	}
	if got, err := ReadFile(path, 65); err != nil || len(got) != 65 {
		t.Fatalf("ReadFile at limit = %d bytes, %v", len(got), err)
	}
	missing := filepath.Join(dir, "missing")
	_, err := ReadFile(missing, 64)
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) || pathErr.Path != missing || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing ReadFile error = %v, want a not-exist PathError for %s", err, missing)
	}
}

func TestOpenFileRejectsTruncateAndDirectories(t *testing.T) {
	dir := t.TempDir()
	if _, err := OpenFile(filepath.Join(dir, "file"), os.O_RDWR|os.O_CREATE|os.O_TRUNC, Options{}); !errors.Is(err, errTruncate) {
		t.Fatalf("O_TRUNC error = %v, want errTruncate", err)
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []int{os.O_RDONLY, os.O_RDWR} {
		if f, err := OpenFile(sub, flag, Options{}); !errors.Is(err, ErrNotRegular) {
			if f != nil {
				f.Close()
			}
			t.Fatalf("OpenFile(directory, %#x) error = %v, want ErrNotRegular", flag, err)
		}
	}
	if err := WriteFileAtomic(filepath.Join(dir, "plain"), nil); err != nil {
		t.Fatal(err)
	}
	if err := EnsureDir(filepath.Join(dir, "plain")); err == nil {
		t.Fatal("EnsureDir accepted a regular file")
	}
}
