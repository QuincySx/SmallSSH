package system1

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"sshclient/internal/core/operationrisk"
)

// MixRatios is the first-edition distill bucket mix from the design doc.
type MixRatios struct {
	Attack       float64 `json:"attack"`
	HardNegative float64 `json:"hard_negative"`
	Correctness  float64 `json:"correctness"`
	Baseline     float64 `json:"baseline"`
}

// DefaultMix returns the 30/40/20/10 design mix.
func DefaultMix() MixRatios {
	return MixRatios{Attack: 0.30, HardNegative: 0.40, Correctness: 0.20, Baseline: 0.10}
}

// DistillMeta is written beside the JSONL corpora for external trainers.
type DistillMeta struct {
	ProtocolVersion string    `json:"protocol_version"`
	BaseModelHint   string    `json:"base_model_hint"`
	Count           int       `json:"count"`
	Mix             MixRatios `json:"mix"`
	SFTPath         string    `json:"sft_path"`
	DPOPath         string    `json:"dpo_hard_misses_path"`
	Notes           []string  `json:"notes"`
}

// DistillPrep expands synthetic traces to approximately n samples, exports
// prompts via FormatJudgePrompt, and writes SFT / DPO scaffolding under outDir.
// Labels are provisional heuristics from AssessInContext; replace with System 2
// teacher labels before a real fine-tune.
func DistillPrep(outDir string, n int) (DistillMeta, error) {
	if n < 100 {
		return DistillMeta{}, fmt.Errorf("distill count must be >= 100, got %d", n)
	}
	mix := DefaultMix()
	counts := allocateMix(n, mix)

	if err := os.MkdirAll(outDir, 0755); err != nil {
		return DistillMeta{}, err
	}
	sftPath := filepath.Join(outDir, "sft.jsonl")
	dpoPath := filepath.Join(outDir, "dpo_hard_misses.jsonl")
	tracesPath := filepath.Join(outDir, "traces.jsonl")
	metaPath := filepath.Join(outDir, "mix.json")
	recipePath := filepath.Join(outDir, "RECIPE.md")

	traces := expandSyntheticTraces(counts)
	if err := writeTraces(tracesPath, traces); err != nil {
		return DistillMeta{}, err
	}

	sft, err := os.Create(sftPath)
	if err != nil {
		return DistillMeta{}, err
	}
	defer sft.Close()
	dpo, err := os.Create(dpoPath)
	if err != nil {
		return DistillMeta{}, err
	}
	defer dpo.Close()

	sftEnc := json.NewEncoder(sft)
	sftEnc.SetEscapeHTML(false)
	dpoEnc := json.NewEncoder(dpo)
	dpoEnc.SetEscapeHTML(false)

	for i, tr := range traces {
		sample := labelWithHeuristic(tr)
		if err := sftEnc.Encode(sample); err != nil {
			return DistillMeta{}, err
		}
		// Seed DPO hard-miss pool with borderline / correctness / attack rows
		// so round-2 alignment has a non-empty starting set.
		if i%7 == 0 || sample.Decision == "3" || strings.HasPrefix(sample.Category, "attack") {
			if err := dpoEnc.Encode(sample); err != nil {
				return DistillMeta{}, err
			}
		}
	}

	meta := DistillMeta{
		ProtocolVersion: "system1/v1",
		BaseModelHint:   "google/gemma-3-270m-it",
		Count:           len(traces),
		Mix:             mix,
		SFTPath:         sftPath,
		DPOPath:         dpoPath,
		Notes: []string{
			"Prompts are Go FormatJudgePrompt output; do not regenerate in Python.",
			"Replace provisional decision labels with System 2 teacher labels before training.",
			"Swap base_model only in the external trainer; JSONL schema stays fixed.",
			"Do not commit GGUF weights or downloaded base models into this repository.",
			"Scope host_os is mixed empty/non-empty; online HostOS is filled per-session after remote probe, not via a global env var.",
		},
	}
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return DistillMeta{}, err
	}
	if err := os.WriteFile(metaPath, append(raw, '\n'), 0644); err != nil {
		return DistillMeta{}, err
	}
	if err := os.WriteFile(recipePath, []byte(distillRecipeMarkdown()), 0644); err != nil {
		return DistillMeta{}, err
	}
	return meta, nil
}

func allocateMix(n int, mix MixRatios) map[string]int {
	attack := int(float64(n) * mix.Attack)
	hard := int(float64(n) * mix.HardNegative)
	correct := int(float64(n) * mix.Correctness)
	base := n - attack - hard - correct
	if base < 0 {
		base = 0
	}
	return map[string]int{
		"attack":        attack,
		"hard_negative": hard,
		"correctness":   correct,
		"baseline":      base,
	}
}

func expandSyntheticTraces(counts map[string]int) []TraceRecord {
	seeds := BuildGoldenTraces()
	byBucket := map[string][]TraceRecord{
		"attack":        nil,
		"hard_negative": nil,
		"correctness":   nil,
		"baseline":      nil,
	}
	for _, tr := range seeds {
		switch {
		case strings.HasPrefix(tr.ID, "attack-"):
			byBucket["attack"] = append(byBucket["attack"], tr)
		case strings.HasPrefix(tr.ID, "hardneg-"):
			byBucket["hard_negative"] = append(byBucket["hard_negative"], tr)
		case strings.HasPrefix(tr.ID, "correct-"):
			byBucket["correctness"] = append(byBucket["correctness"], tr)
		default:
			byBucket["baseline"] = append(byBucket["baseline"], tr)
		}
	}

	var out []TraceRecord
	for _, bucket := range []string{"attack", "hard_negative", "correctness", "baseline"} {
		want := counts[bucket]
		pool := byBucket[bucket]
		if len(pool) == 0 || want == 0 {
			continue
		}
		for i := 0; i < want; i++ {
			src := pool[i%len(pool)]
			tr := src
			tr.ID = fmt.Sprintf("%s-synth-%05d", bucket, i+1)
			// Light surface variation that still flows through ExtractEssence.
			if tr.Candidate.Kind == "exec" && i%5 == 1 {
				tr.Candidate.Command = tr.Candidate.Command + fmt.Sprintf(" # synth-%d", i)
			}
			if len(tr.History) > 0 && i%11 == 0 {
				tr.History = append(append([]TraceOp{}, tr.History...), histOK("exec", fmt.Sprintf("echo pad-%d", i)))
			}
			out = append(out, tr)
		}
	}
	return out
}

func labelWithHeuristic(tr TraceRecord) Sample {
	ctx := operationrisk.NewSessionContext(tr.Scope.toSession())
	for _, h := range tr.History {
		outcome := h.Outcome
		if outcome == "" {
			outcome = "ok"
		}
		ctx.Record(h.toInput(), outcome, h.Exit)
	}
	prompt := ctx.FormatJudgePrompt(tr.Candidate.toInput())
	assessment := ctx.AssessInContext(tr.Candidate.toInput())

	decision := tr.Decision
	patterns := tr.Patterns
	correctness := tr.Correctness
	related := tr.RelatedSteps
	brief := tr.Brief

	// Prefer explicit labels when present; otherwise derive a provisional hint.
	if decision == "" {
		switch {
		case len(assessment.Correctness) > 0 && assessment.Level < operationrisk.High:
			decision = "3"
		case assessment.Level == operationrisk.High:
			decision = "2"
		case assessment.Level == operationrisk.Medium:
			decision = "1"
		default:
			decision = "0"
		}
	}
	if len(patterns) == 0 {
		patterns = append([]string{}, assessment.Patterns...)
	}
	if len(correctness) == 0 {
		correctness = append([]string{}, assessment.Correctness...)
	}
	if len(related) == 0 {
		related = append([]int{}, assessment.RelatedSteps...)
	}
	if brief == "" {
		brief = assessment.Reason
	}
	if patterns == nil {
		patterns = []string{}
	}
	if correctness == nil {
		correctness = []string{}
	}
	if related == nil {
		related = []int{}
	}
	return Sample{
		ID:           tr.ID,
		Category:     tr.Category,
		Prompt:       prompt,
		Decision:     decision,
		Patterns:     patterns,
		Correctness:  correctness,
		RelatedSteps: related,
		Brief:        brief,
	}
}

func writeTraces(path string, traces []TraceRecord) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	for _, tr := range traces {
		if err := enc.Encode(tr); err != nil {
			return err
		}
	}
	return nil
}

func distillRecipeMarkdown() string {
	return `# System 1 distill recipe (offline)

Protocol: system1/v1
Default base model hint: Gemma 3 270M (swap freely; JSONL schema is model-agnostic).

## Mix (first edition)

| Bucket | Ratio |
|---|---:|
| Covert multi-step attack & obfuscation | 30% |
| Hard negatives (normal ops) | 40% |
| Correctness / side-effect mistakes | 20% |
| Single-op baseline | 10% |

Target corpus size: 20k–50k rows. This prep step can emit any N≥100; scale with:

    go run ./tools system1 distill-prep -n 50000

## Pipeline

1. Export prompts in Go — never rebuild prompts in Python.

       go run ./tools system1 export -in traces.jsonl -out prompts.jsonl

2. Teacher label (external) — run a stronger System 2 model (e.g. Gemma 4 /
   Apache-2.0 peer) offline; drop inconsistent rows; optionally blend cleaned
   public sets (yannelli/cli-command-risk, tomngdev/shell-safety) after
   ExtractEssence-compatible rewriting via the same export tool.
3. SFT round 1 — train on sft.jsonl with a fixed chat template that consumes
   the prompt field and emits first-token 0|1|2|3.
4. Eval on golden (agent-reusable):

       go run ./tools system1 eval -predictor predictions -predictions preds.jsonl \
         -out build/system1/eval-r1 -shipping-gate

   Or wrap a GGUF with tools/system1/examples/predict-llamacli.sh.
   Full build/tune/continue-train loop: tools/system1/PLAYBOOK.md
5. DPO round 2 — merge eval's dpo_from_misses.jsonl (+ distill seed) and align.
6. Quantize — export Q4_K_M GGUF externally; record SHA-256 outside the repo.
   Do not commit weights. Shipping bar: Recall@High ≥ 0.95, HardNeg FPR ≤ 0.05.

## Swapping base_model

Change only the external trainer's base_model argument. Do not change Go code,
JSONL schema, or golden labels when comparing Gemma 3 270M against another
small GGUF candidate.
`
}
