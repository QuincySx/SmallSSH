//go:build !windows

package identityagent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUSBRecordsArePrivateAndNeverFollowLinks(t *testing.T) {
	dir := t.TempDir()
	b := &usbBackend{file: filepath.Join(dir, "handles"), gate: make(chan struct{}, 1),
		proof: func([]byte) ([]byte, error) { return make([]byte, 32), nil }, tools: func() (usbTools, error) { return usbTools{}, missingUSBTools }}
	aead, records, err := b.records()
	if err != nil || len(records) != 0 {
		t.Fatalf("records of a missing file = %v, %v", records, err)
	}
	if err = b.save(aead, []usbRecord{{nativeKey{ID: "synthetic"}, []byte("synthetic-handle")}}); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(b.file); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("saved records mode = %v, %v; want 0600", st.Mode(), err)
	}
	if err = os.Chmod(b.file, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err = b.records(); err == nil {
		t.Fatal("read records readable by other users")
	}
	target := filepath.Join(dir, "elsewhere")
	if err = os.Rename(b.file, target); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(target, 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(target, b.file); err != nil {
		t.Fatal(err)
	}
	if _, _, err = b.records(); err == nil {
		t.Fatal("read records through a symlink")
	}
}
