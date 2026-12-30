package tasks

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Use an overlay to exercise the patched, vendored MyGo backend in its own
// package without writing tests into generated vendor files.
func TestNativePasswordAccessibility(t *testing.T) {
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	const name = "password_access_darwin_test.go"
	const backend = "github.com/egoist/mygo/internal/darwin"
	replacement := map[string]string{
		filepath.Join(root, "vendor", backend, name): filepath.Join(root, "tools/internal/tasks/testdata", name),
	}
	config, err := json.Marshal(map[string]map[string]string{"Replace": replacement})
	if err != nil {
		t.Fatal(err)
	}
	overlay := filepath.Join(t.TempDir(), "overlay.json")
	if err := os.WriteFile(overlay, config, 0600); err != nil {
		t.Fatal(err)
	}
	const testName = "TestSmallSSHNativePasswordAccessibility"
	cmd := exec.Command("go", "test", "-mod=vendor", "-count=1", "-v", "-overlay", overlay, "-run", "^"+testName+"$", backend)
	cmd.Dir = root
	output, err := cmd.CombinedOutput()
	if err != nil || !bytes.Contains(output, []byte("--- PASS: "+testName+" ")) {
		t.Fatalf("native password accessibility: %v\n%s", err, output)
	}
}
