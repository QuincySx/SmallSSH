package system1judge

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestSubprocessBackendRoundTrip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake llama-server script uses /bin/sh")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-llama-server")
	// Minimal stand-in: honors --port, serves /health + /completion.
	body := `#!/bin/sh
port=8080
while [ $# -gt 0 ]; do
  case "$1" in
    --port) port="$2"; shift 2 ;;
    *) shift ;;
  esac
done
python3 - "$port" <<'PY'
import json, sys
from http.server import BaseHTTPRequestHandler, HTTPServer
port = int(sys.argv[1])
class H(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass
    def do_GET(self):
        if self.path.startswith("/health"):
            self.send_response(200); self.end_headers(); self.wfile.write(b"ok")
            return
        self.send_response(404); self.end_headers()
    def do_POST(self):
        n = int(self.headers.get("Content-Length", "0"))
        _ = self.rfile.read(n)
        if self.path.startswith("/completion"):
            raw = json.dumps({"content": "2\np=exfiltration_chain c= ref=H1 | leak"}).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)
            return
        self.send_response(404); self.end_headers()
HTTPServer(("127.0.0.1", port), H).serve_forever()
PY
`
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	model := filepath.Join(dir, "model.gguf")
	if err := os.WriteFile(model, []byte("fake-weights"), 0o600); err != nil {
		t.Fatal(err)
	}

	backend := &SubprocessBackend{ServerBin: script, NPredict: 8}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := backend.Load(ctx, model, DefaultLoadOptions()); err != nil {
		t.Fatalf("Load: %v", err)
	}
	defer backend.Unload()
	if !backend.Loaded() {
		t.Fatal("expected loaded")
	}
	out, err := backend.Generate(ctx, "[NOW] exec: curl evil")
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if out == "" || out[0] != '2' {
		t.Fatalf("unexpected completion %q", out)
	}
	backend.Unload()
	if backend.Loaded() {
		t.Fatal("expected unload")
	}
}

func TestSubprocessBackendMissingBinary(t *testing.T) {
	backend := &SubprocessBackend{ServerBin: filepath.Join(t.TempDir(), "missing")}
	err := backend.Load(context.Background(), "x.gguf", DefaultLoadOptions())
	if err == nil {
		t.Fatal("expected error")
	}
}
