//go:build darwin

package systemauth

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// signedFixture is this test binary: a signed Mach-O for the running
// architecture that the tests copy and pin, but never load.
func signedFixture(t *testing.T) []byte {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fileCodeDirectoryHashes(data, runtime.GOARCH); err != nil {
		t.Skip("test binary carries no code signature on this architecture")
	}
	return data
}

func TestEmbeddedLibraryChecksPackagedHashBeforeLoading(t *testing.T) {
	dir := t.TempDir()
	macos := filepath.Join(dir, "SmallSSH.app", "Contents", "MacOS")
	resources := filepath.Join(dir, "SmallSSH.app", "Contents", "Resources")
	if err := os.MkdirAll(macos, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(resources, 0700); err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(macos, "SmallSSH")
	library := filepath.Join(resources, "libsmallssh-auth.dylib")
	fixture := signedFixture(t)
	sum := sha256.Sum256(fixture)
	manifest, _ := json.Marshal(map[string]string{"darwin/" + runtime.GOARCH + "/embedded": hex.EncodeToString(sum[:])})
	if _, err := verifiedEmbeddedLibrary(executable, manifest); err == nil {
		t.Fatal("missing native library accepted")
	}
	if err := os.WriteFile(library, fixture, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := verifiedEmbeddedLibrary(executable, manifest)
	if err != nil || filepath.Clean(got.path) != library {
		t.Fatal("verified Resources component not found", got.path, err)
	}
	want, _ := fileCodeDirectoryHashes(fixture, runtime.GOARCH)
	if !got.matches(want) || got.requirement != cdhashRequirement(want) {
		t.Fatal("accepted component not bound to the code directory of the hashed bytes", got)
	}
	for _, invalid := range [][]byte{nil, []byte(`{}`), []byte(`{"darwin/` + runtime.GOARCH + `/embedded":"abcd"}`)} {
		if _, err := verifiedEmbeddedLibrary(executable, invalid); err == nil {
			t.Fatal("invalid or missing embedded manifest entry accepted")
		}
	}
	if err := os.WriteFile(library, append(fixture, 1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := verifiedEmbeddedLibrary(executable, manifest); err == nil {
		t.Fatal("tampered component accepted")
	}
	elsewhere := filepath.Join(dir, "elsewhere.dylib")
	if err := os.WriteFile(elsewhere, fixture, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(library); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, library); err != nil {
		t.Fatal(err)
	}
	if _, err := verifiedEmbeddedLibrary(executable, manifest); err == nil {
		t.Fatal("component reached through a replaceable symlink accepted")
	}
}
