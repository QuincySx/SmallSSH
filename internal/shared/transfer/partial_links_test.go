package transfer

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestResumePartialRequiresOneHardLink(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	part := filepath.Join(dir, "partial")
	if err := os.WriteFile(part, []byte("saved prefix"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := openPartial(root, "partial")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := os.Link(part, filepath.Join(dir, "other")); err != nil {
		t.Fatal(err)
	}
	f, err = openPartial(root, "partial")
	if f != nil {
		f.Close()
	}
	if !errors.Is(err, errUnsafePartial) {
		t.Fatalf("multiply linked partial: %v", err)
	}
}
