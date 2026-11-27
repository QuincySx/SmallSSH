package transfer

import (
	"io/fs"
	"testing"

	"sshclient/internal/shared/sshdata"
)

func TestRegularListingAcceptsSpecialPermissionBitsOnly(t *testing.T) {
	for _, mode := range []fs.FileMode{0644, fs.ModeSetuid | 0755, fs.ModeSetgid | 0755, fs.ModeSticky | 0755, fs.ModeSetuid | fs.ModeSetgid | 0755} {
		if !regularListing(sshdata.File{Name: "f", Mode: mode.String()}) {
			t.Errorf("rejected regular file %v", mode)
		}
	}
	for _, mode := range []fs.FileMode{fs.ModeDir | 0755, fs.ModeSymlink | 0777, fs.ModeDevice | 0600, fs.ModeDevice | fs.ModeCharDevice | 0600, fs.ModeNamedPipe | 0600, fs.ModeSocket | 0700, fs.ModeIrregular | 0600, fs.ModeSymlink | fs.ModeSetuid | 0755} {
		if regularListing(sshdata.File{Name: "f", Mode: mode.String(), Directory: mode.IsDir()}) {
			t.Errorf("accepted special file %v", mode)
		}
	}
	if regularListing(sshdata.File{Name: "f", Mode: "-rw-r--r--", Irregular: true}) || regularListing(sshdata.File{Name: "f", Mode: "-rw-r--r--", Size: -1}) {
		t.Fatal("accepted an irregular listing or negative size")
	}
}
