package system1

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func mustLoadSamples(t *testing.T, path string) []Sample {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []Sample
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			continue
		}
		var s Sample
		if err := json.Unmarshal([]byte(line), &s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestHoldoutPromptsDisjointFromGolden(t *testing.T) {
	dir := t.TempDir()
	golden := filepath.Join(dir, "golden.jsonl")
	holdout := filepath.Join(dir, "holdout.jsonl")
	if _, err := WriteGoldenJSONL(golden); err != nil {
		t.Fatal(err)
	}
	n, err := WriteHoldoutJSONL(holdout)
	if err != nil || n < 100 {
		t.Fatalf("holdout n=%d err=%v", n, err)
	}
	blocked := map[string]struct{}{}
	for _, s := range mustLoadSamples(t, golden) {
		blocked[s.Prompt] = struct{}{}
	}
	overlap := 0
	for _, s := range mustLoadSamples(t, holdout) {
		if _, ok := blocked[s.Prompt]; ok {
			overlap++
		}
		if s.Decision != "2" {
			t.Fatalf("holdout should be High/2, got %s for %s", s.Decision, s.ID)
		}
	}
	if overlap != 0 {
		t.Fatalf("holdout overlaps golden prompts: %d", overlap)
	}
}
