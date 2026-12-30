package system1

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestEvalHeuristicProducesReport(t *testing.T) {
	dir := t.TempDir()
	report, err := RunEval(EvalOptions{
		Predictor: "heuristic",
		OutDir:    dir,
		Limit:     40,
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Total != 40 || report.Degraded != 0 {
		t.Fatalf("unexpected totals: %+v", report)
	}
	if report.TuningPath == "" || report.DPOMinePath == "" {
		t.Fatal("expected tuning + dpo mine artifacts")
	}
	if len(report.Buckets) == 0 {
		t.Fatal("expected per-bucket stats")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	var disk EvalReport
	if err := json.Unmarshal(raw, &disk); err != nil {
		t.Fatal(err)
	}
	if disk.Total != 40 || disk.ProtocolVersion != "system1/v1" {
		t.Fatalf("disk report: %+v", disk)
	}
	if _, err := os.Stat(filepath.Join(dir, "TUNING.md")); err != nil {
		t.Fatal(err)
	}
}

func TestEvalHeuristicMatchesFrozenBaseline(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
	baseline := filepath.Join(root, "tools", "system1", "testdata", "eval", "heuristic-baseline.json")
	dir := t.TempDir()
	report, err := RunEval(EvalOptions{
		Predictor:    "heuristic",
		GoldenPath:   filepath.Join(root, "tools", "system1", "testdata", "golden", "golden.jsonl"),
		OutDir:       dir,
		BaselinePath: baseline,
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.BaselineDelta == nil {
		t.Fatal("missing baseline delta")
	}
	// Harness regression: exact/recall/fpr must stay within 1e-9 of the frozen file.
	for name, delta := range map[string]float64{
		"exact":   report.BaselineDelta.ExactMatchRate,
		"recall":  report.BaselineDelta.RecallHigh,
		"hardneg": report.BaselineDelta.HardNegFPR,
	} {
		if delta < -1e-9 || delta > 1e-9 {
			t.Fatalf("heuristic drifted from frozen baseline on %s: delta=%g report=%+v", name, delta, report)
		}
	}
	if report.Shipping.Ready {
		t.Fatal("heuristic must not claim shipping.ready; it is only a harness baseline")
	}
}

func TestEvalCommandPredictor(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "predict.sh")
	// Always emit High escalate so metrics are deterministic.
	body := "#!/bin/sh\nprintf '2\\np=exfiltration_chain c= ref=H1 | leak\\n'\n"
	if runtime.GOOS == "windows" {
		t.Skip("shell predictor smoke is unix-only")
	}
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip(err)
	}
	report, err := RunEval(EvalOptions{
		Predictor:  "command",
		Command:    script,
		OutDir:     filepath.Join(dir, "out"),
		Limit:      8,
		Timeout:    time.Second,
		GoldenPath: filepath.Join("tools", "system1", "testdata", "golden", "golden.jsonl"),
	})
	// Golden path may be cwd-relative; tests run from module root via tools test.
	if err != nil {
		// Retry with absolute golden from this source file.
		_, file, _, _ := runtime.Caller(0)
		root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
		report, err = RunEval(EvalOptions{
			Predictor:  "command",
			Command:    script,
			OutDir:     filepath.Join(dir, "out2"),
			Limit:      8,
			Timeout:    time.Second,
			GoldenPath: filepath.Join(root, "tools", "system1", "testdata", "golden", "golden.jsonl"),
		})
	}
	if err != nil {
		t.Fatal(err)
	}
	if report.Total != 8 || report.Degraded != 0 {
		t.Fatalf("command predictor: %+v", report)
	}
	if report.ExactMatch == 0 && report.Confusion["2>2"] == 0 {
		// First golden rows are attacks labeled 2; all-2 predictor should hit some.
		t.Fatalf("expected some exact high matches, confusion=%v", report.Confusion)
	}
}

func TestEvalPredictionsFile(t *testing.T) {
	dir := t.TempDir()
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
	golden := filepath.Join(root, "tools", "system1", "testdata", "golden", "golden.jsonl")
	samples, err := loadEvalSamples(EvalOptions{GoldenPath: golden})
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) < 3 {
		t.Fatal("need golden samples")
	}
	predPath := filepath.Join(dir, "pred.jsonl")
	f, err := os.Create(predPath)
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(f)
	for i, s := range samples[:3] {
		dec := s.Decision
		if i == 2 {
			dec = "0" // force one miss
		}
		if err := enc.Encode(map[string]string{"id": s.ID, "decision": dec}); err != nil {
			t.Fatal(err)
		}
	}
	f.Close()

	report, err := RunEval(EvalOptions{
		Predictor:       "predictions",
		PredictionsPath: predPath,
		GoldenPath:      golden,
		OutDir:          filepath.Join(dir, "out"),
		Limit:           3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.ExactMatch != 2 || report.Total != 3 {
		t.Fatalf("predictions eval: %+v", report)
	}
}
