package system1

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"sshclient/internal/core/operationrisk"
)

// FormatPrompt replays history into a fresh SessionContext and returns the
// byte-identical FormatJudgePrompt string used at serve time.
func FormatPrompt(tr TraceRecord) string {
	ctx := operationrisk.NewSessionContext(tr.Scope.toSession())
	for _, h := range tr.History {
		outcome := h.Outcome
		if outcome == "" {
			outcome = "ok"
		}
		ctx.Record(h.toInput(), outcome, h.Exit)
	}
	return ctx.FormatJudgePrompt(tr.Candidate.toInput())
}

// ExportTrace converts one structured trace into a labeled Sample with a Go-
// generated prompt field.
func ExportTrace(tr TraceRecord) Sample {
	patterns := tr.Patterns
	if patterns == nil {
		patterns = []string{}
	}
	correctness := tr.Correctness
	if correctness == nil {
		correctness = []string{}
	}
	related := tr.RelatedSteps
	if related == nil {
		related = []int{}
	}
	return Sample{
		ID:           tr.ID,
		Category:     tr.Category,
		Prompt:       FormatPrompt(tr),
		Decision:     tr.Decision,
		Patterns:     patterns,
		Correctness:  correctness,
		RelatedSteps: related,
		Brief:        tr.Brief,
	}
}

// ExportJSONL reads structured session-trace JSONL from inPath and writes
// samples with Go-generated prompt fields to outPath.
func ExportJSONL(inPath, outPath string) (int, error) {
	in, err := os.Open(inPath)
	if err != nil {
		return 0, err
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(outPath), 0755); err != nil {
		return 0, err
	}
	out, err := os.Create(outPath)
	if err != nil {
		return 0, err
	}
	defer out.Close()

	return exportReader(in, out)
}

func exportReader(in io.Reader, out io.Writer) (int, error) {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	n := 0
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var tr TraceRecord
		if err := json.Unmarshal([]byte(line), &tr); err != nil {
			return n, fmt.Errorf("line %d: %w", lineNo, err)
		}
		if tr.Candidate.Kind == "" {
			return n, fmt.Errorf("line %d: candidate.kind is required", lineNo)
		}
		if err := enc.Encode(ExportTrace(tr)); err != nil {
			return n, err
		}
		n++
	}
	if err := scanner.Err(); err != nil {
		return n, err
	}
	return n, nil
}
