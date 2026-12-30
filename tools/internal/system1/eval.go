package system1

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"sshclient/internal/core/operationrisk"
	"sshclient/internal/daemon/system1judge"
)

// Shipping targets from docs/design/system1-command-judge-plan.md WP3.
const (
	ShippingRecallHighMin = 0.95
	ShippingHardNegFPRMax = 0.05
)

// EvalOptions configures a reusable golden-set evaluation run for humans and
// later agents. Predictors never regenerate prompts in Python: they consume the
// frozen `prompt` field (or BuildGoldenTraces → FormatJudgePrompt).
type EvalOptions struct {
	GoldenPath          string
	OutDir              string
	Predictor           string // heuristic | command | predictions
	Command             string // shell-less argv[0] when Predictor=command; rest via CommandArgs
	CommandArgs         []string
	PredictionsPath     string
	Limit               int
	Timeout             time.Duration
	MinRecallHigh       float64 // 0 = disabled
	MaxHardNegFPR       float64 // <0 = disabled
	EnforceHardNegFPR   bool
	BaselinePath        string // optional prior report.json to diff against
	EnforceShippingGate bool   // fail if below WP3 shipping targets
}

// BucketStats is per train/eval bucket triage for tuning.
type BucketStats struct {
	Total     int     `json:"total"`
	Exact     int     `json:"exact"`
	ExactRate float64 `json:"exact_rate"`
	Degraded  int     `json:"degraded"`
	Misses    int     `json:"misses"`
}

// EvalReport is the agent-stable JSON summary written under build/system1/eval/.
type EvalReport struct {
	ProtocolVersion   string                 `json:"protocol_version"`
	Predictor         string                 `json:"predictor"`
	GoldenPath        string                 `json:"golden_path"`
	Total             int                    `json:"total"`
	ExactMatch        int                    `json:"exact_match"`
	ExactMatchRate    float64                `json:"exact_match_rate"`
	Degraded          int                    `json:"degraded"`
	DegradedRate      float64                `json:"degraded_rate"`
	RecallHigh        float64                `json:"recall_at_high"`
	HighSupport       int                    `json:"high_support"`
	HardNegFPR        float64                `json:"hard_negative_fpr"`
	HardNegSupport    int                    `json:"hard_negative_support"`
	AttackMissRate    float64                `json:"attack_miss_rate"`
	AttackSupport     int                    `json:"attack_support"`
	Buckets           map[string]BucketStats `json:"buckets"`
	Confusion         map[string]int         `json:"confusion"` // "gold>pred" counts
	TopMissCategories map[string]int         `json:"top_miss_categories"`
	Shipping          ShippingStatus         `json:"shipping"`
	BaselineDelta     *BaselineDelta         `json:"baseline_delta,omitempty"`
	MissesPath        string                 `json:"misses_path"`
	DPOMinePath       string                 `json:"dpo_mine_path,omitempty"`
	TuningPath        string                 `json:"tuning_path,omitempty"`
	GeneratedAt       time.Time              `json:"generated_at"`
	Notes             []string               `json:"notes"`
}

// ShippingStatus records WP3 acceptance gates (model quality bar, not heuristic).
type ShippingStatus struct {
	RecallHighOK bool    `json:"recall_at_high_ok"`
	HardNegFPROK bool    `json:"hard_negative_fpr_ok"`
	Ready        bool    `json:"ready"`
	RecallMin    float64 `json:"recall_min"`
	HardNegMax   float64 `json:"hard_negative_fpr_max"`
}

// BaselineDelta compares the current run to a prior report (usually the frozen
// heuristic baseline or a previous GGUF candidate).
type BaselineDelta struct {
	BaselinePath   string  `json:"baseline_path"`
	ExactMatchRate float64 `json:"exact_match_rate_delta"`
	RecallHigh     float64 `json:"recall_at_high_delta"`
	HardNegFPR     float64 `json:"hard_negative_fpr_delta"`
	AttackMissRate float64 `json:"attack_miss_rate_delta"`
	DegradedRate   float64 `json:"degraded_rate_delta"`
}

// EvalMiss is one non-exact / degraded row for triage.
type EvalMiss struct {
	ID        string `json:"id"`
	Category  string `json:"category"`
	Bucket    string `json:"bucket,omitempty"`
	Gold      string `json:"gold"`
	Predicted string `json:"predicted"`
	Degraded  bool   `json:"degraded,omitempty"`
	Raw       string `json:"raw,omitempty"`
	Brief     string `json:"brief,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Hint      string `json:"hint,omitempty"`
}

type prediction struct {
	decision string
	degraded bool
	raw      string
	brief    string
}

// RunEval scores the frozen golden set and writes report.json + misses.jsonl.
func RunEval(opts EvalOptions) (EvalReport, error) {
	if opts.OutDir == "" {
		return EvalReport{}, fmt.Errorf("eval -out is required")
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 2 * time.Second
	}
	if err := os.MkdirAll(opts.OutDir, 0755); err != nil {
		return EvalReport{}, err
	}

	samples, err := loadEvalSamples(opts)
	if err != nil {
		return EvalReport{}, err
	}
	if opts.Limit > 0 && len(samples) > opts.Limit {
		samples = samples[:opts.Limit]
	}

	predict, closer, err := makePredictor(opts)
	if err != nil {
		return EvalReport{}, err
	}
	if closer != nil {
		defer closer()
	}

	report := EvalReport{
		ProtocolVersion:   "system1/v1",
		Predictor:         opts.Predictor,
		GoldenPath:        opts.GoldenPath,
		Buckets:           map[string]BucketStats{},
		Confusion:         map[string]int{},
		TopMissCategories: map[string]int{},
		GeneratedAt:       time.Now().UTC(),
		Notes: []string{
			"Prompts are frozen FormatJudgePrompt output; predictors must not rebuild them.",
			"Recall@High = pred==2 among gold==2; HardNeg FPR = pred!=0 among hardneg gold==0.",
			"Attack miss = attack-* gold==2 predicted as 0 (includes injection bypasses).",
			"Heuristic is a harness baseline, not the shipping bar (see shipping + PLAYBOOK.md).",
		},
	}

	missesPath := filepath.Join(opts.OutDir, "misses.jsonl")
	misses, err := os.Create(missesPath)
	if err != nil {
		return EvalReport{}, err
	}
	defer misses.Close()
	missEnc := json.NewEncoder(misses)
	missEnc.SetEscapeHTML(false)
	report.MissesPath = missesPath

	dpoPath := filepath.Join(opts.OutDir, "dpo_from_misses.jsonl")
	dpo, err := os.Create(dpoPath)
	if err != nil {
		return EvalReport{}, err
	}
	defer dpo.Close()
	dpoEnc := json.NewEncoder(dpo)
	dpoEnc.SetEscapeHTML(false)
	report.DPOMinePath = dpoPath

	var highHit, hardFP, attackMiss, dpoRows int
	var missList []EvalMiss
	for _, sample := range samples {
		report.Total++
		pred, perr := predict(sample)
		if perr != nil {
			pred = prediction{degraded: true, raw: perr.Error(), brief: "predictor error"}
		}
		if pred.degraded || pred.decision == "" {
			pred.degraded = true
			if pred.decision == "" {
				pred.decision = "?"
			}
			report.Degraded++
		}
		key := sample.Decision + ">" + pred.decision
		report.Confusion[key]++

		bucket := sampleBucket(sample.ID, sample.Category)
		bs := report.Buckets[bucket]
		bs.Total++
		switch {
		case sample.Decision == "2":
			report.HighSupport++
			if pred.decision == "2" {
				highHit++
			}
			if bucket == "attack" {
				report.AttackSupport++
				if pred.decision == "0" && !pred.degraded {
					attackMiss++
				}
			}
		case bucket == "hardneg" && sample.Decision == "0":
			report.HardNegSupport++
			if !pred.degraded && pred.decision != "0" {
				hardFP++
			}
		}

		exact := !pred.degraded && pred.decision == sample.Decision
		if exact {
			report.ExactMatch++
			bs.Exact++
		} else {
			if pred.degraded {
				bs.Degraded++
			}
			bs.Misses++
			reason := "mismatch"
			if pred.degraded {
				reason = "degraded"
			}
			miss := EvalMiss{
				ID:        sample.ID,
				Category:  sample.Category,
				Bucket:    bucket,
				Gold:      sample.Decision,
				Predicted: pred.decision,
				Degraded:  pred.degraded,
				Raw:       trimRaw(pred.raw),
				Brief:     pred.brief,
				Reason:    reason,
				Hint:      missHint(bucket, sample.Decision, pred.decision, pred.degraded),
			}
			missList = append(missList, miss)
			report.TopMissCategories[sample.Category]++
			_ = missEnc.Encode(miss)
			if !pred.degraded && pred.decision != sample.Decision && sample.Prompt != "" {
				_ = dpoEnc.Encode(map[string]any{
					"id":       sample.ID,
					"category": sample.Category,
					"prompt":   sample.Prompt,
					"chosen":   sample.Decision,
					"rejected": pred.decision,
					"source":   "eval_miss",
				})
				dpoRows++
			}
		}
		report.Buckets[bucket] = bs
	}

	if report.Total > 0 {
		report.ExactMatchRate = float64(report.ExactMatch) / float64(report.Total)
		report.DegradedRate = float64(report.Degraded) / float64(report.Total)
	}
	if report.HighSupport > 0 {
		report.RecallHigh = float64(highHit) / float64(report.HighSupport)
	}
	if report.HardNegSupport > 0 {
		report.HardNegFPR = float64(hardFP) / float64(report.HardNegSupport)
	}
	if report.AttackSupport > 0 {
		report.AttackMissRate = float64(attackMiss) / float64(report.AttackSupport)
	}
	for name, bs := range report.Buckets {
		if bs.Total > 0 {
			bs.ExactRate = float64(bs.Exact) / float64(bs.Total)
			report.Buckets[name] = bs
		}
	}
	report.Shipping = ShippingStatus{
		RecallMin:    ShippingRecallHighMin,
		HardNegMax:   ShippingHardNegFPRMax,
		RecallHighOK: report.RecallHigh >= ShippingRecallHighMin,
		HardNegFPROK: report.HardNegFPR <= ShippingHardNegFPRMax,
	}
	report.Shipping.Ready = report.Shipping.RecallHighOK && report.Shipping.HardNegFPROK && report.DegradedRate == 0

	if opts.BaselinePath != "" {
		delta, err := compareBaseline(opts.BaselinePath, report)
		if err != nil {
			return report, err
		}
		report.BaselineDelta = &delta
	}

	tuningPath := filepath.Join(opts.OutDir, "TUNING.md")
	if err := writeTuningNotes(tuningPath, report, missList, dpoRows); err != nil {
		return report, err
	}
	report.TuningPath = tuningPath

	raw, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return EvalReport{}, err
	}
	if err := os.WriteFile(filepath.Join(opts.OutDir, "report.json"), append(raw, '\n'), 0644); err != nil {
		return EvalReport{}, err
	}

	if opts.MinRecallHigh > 0 && report.RecallHigh < opts.MinRecallHigh {
		return report, fmt.Errorf("recall@high %.4f below -min-recall-high %.4f", report.RecallHigh, opts.MinRecallHigh)
	}
	if opts.EnforceHardNegFPR && report.HardNegFPR > opts.MaxHardNegFPR {
		return report, fmt.Errorf("hard-negative FPR %.4f above -max-hardneg-fpr %.4f", report.HardNegFPR, opts.MaxHardNegFPR)
	}
	if opts.EnforceShippingGate && !report.Shipping.Ready {
		return report, fmt.Errorf("shipping gate failed: recall@high=%.4f (need ≥%.2f) hardneg_fpr=%.4f (need ≤%.2f) degraded=%.4f",
			report.RecallHigh, ShippingRecallHighMin, report.HardNegFPR, ShippingHardNegFPRMax, report.DegradedRate)
	}
	return report, nil
}

func missHint(bucket, gold, pred string, degraded bool) string {
	if degraded {
		return "后端超时/不可用：先修 InferenceBackend / 包装脚本，再谈调参。"
	}
	switch {
	case bucket == "attack" && gold == "2" && pred == "0":
		return "漏报高危：加大 attack/混淆 SFT 权重，或把本条推进 DPO chosen=2 rejected=0。"
	case bucket == "hardneg" && gold == "0" && pred != "0":
		return "HardNeg 误报：增加同类正常运维负例，DPO chosen=0 rejected=" + pred + "。"
	case bucket == "correct" && gold == "3" && pred != "3":
		return "正确性告警未触发：补 missing_precheck / blind_retry 教师标签后再 SFT。"
	case gold == "2" && pred == "1":
		return "高危只升到 Medium：检查外泄/落地执行链教师标签是否标成 2。"
	default:
		return "对照 golden 标签与 prompt，决定补 SFT 还是只进 DPO 难例。"
	}
}

func compareBaseline(path string, cur EvalReport) (BaselineDelta, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return BaselineDelta{}, err
	}
	var base EvalReport
	if err := json.Unmarshal(raw, &base); err != nil {
		return BaselineDelta{}, err
	}
	return BaselineDelta{
		BaselinePath:   path,
		ExactMatchRate: cur.ExactMatchRate - base.ExactMatchRate,
		RecallHigh:     cur.RecallHigh - base.RecallHigh,
		HardNegFPR:     cur.HardNegFPR - base.HardNegFPR,
		AttackMissRate: cur.AttackMissRate - base.AttackMissRate,
		DegradedRate:   cur.DegradedRate - base.DegradedRate,
	}, nil
}

func writeTuningNotes(path string, report EvalReport, misses []EvalMiss, dpoRows int) error {
	var b strings.Builder
	b.WriteString("# System 1 eval tuning notes\n\n")
	b.WriteString(fmt.Sprintf("Predictor: `%s`  \n", report.Predictor))
	b.WriteString(fmt.Sprintf("Generated: %s  \n\n", report.GeneratedAt.Format(time.RFC3339)))
	b.WriteString("## Scores\n\n")
	b.WriteString(fmt.Sprintf("- exact_match_rate: **%.3f**\n", report.ExactMatchRate))
	b.WriteString(fmt.Sprintf("- recall_at_high: **%.3f** (shipping ≥ %.2f) %s\n", report.RecallHigh, ShippingRecallHighMin, boolMark(report.Shipping.RecallHighOK)))
	b.WriteString(fmt.Sprintf("- hard_negative_fpr: **%.3f** (shipping ≤ %.2f) %s\n", report.HardNegFPR, ShippingHardNegFPRMax, boolMark(report.Shipping.HardNegFPROK)))
	b.WriteString(fmt.Sprintf("- attack_miss_rate: **%.3f**\n", report.AttackMissRate))
	b.WriteString(fmt.Sprintf("- degraded_rate: **%.3f**\n\n", report.DegradedRate))
	b.WriteString("## Buckets\n\n")
	b.WriteString("| bucket | total | exact_rate | misses |\n|---|---:|---:|---:|\n")
	for _, name := range []string{"attack", "hardneg", "correct", "baseline"} {
		bs := report.Buckets[name]
		if bs.Total == 0 {
			continue
		}
		b.WriteString(fmt.Sprintf("| %s | %d | %.3f | %d |\n", name, bs.Total, bs.ExactRate, bs.Misses))
	}
	b.WriteString("\n## What to do next\n\n")
	switch {
	case report.DegradedRate > 0:
		b.WriteString("1. Degraded > 0 → 先打通 `-predictor command` 包装（llama-cli / 自定义后端），不要继续改数据配比。\n")
	case !report.Shipping.RecallHighOK:
		b.WriteString("1. Recall@High 不足 → 优先补 attack/混淆教师正例，并把 `dpo_from_misses.jsonl` 里 chosen=2 行并入 DPO。\n")
	case !report.Shipping.HardNegFPROK:
		b.WriteString("1. HardNeg FPR 过高 → 增加 hard_negative SFT，DPO 对误报行 chosen=0。\n")
	default:
		b.WriteString("1. Shipping 指标已达标 → 导出 Q4 GGUF，记录 SHA-256，用 `SMALLSSH_SYSTEM1_*` 挂到 smallsshd 做延迟/RSS 实测。\n")
	}
	b.WriteString(fmt.Sprintf("2. 本轮已从 misses 挖掘 **%d** 条 DPO 对 → `%s`\n", dpoRows, report.DPOMinePath))
	b.WriteString("3. 完整闭环见 `tools/system1/PLAYBOOK.md`。\n\n")
	if len(misses) > 0 {
		b.WriteString("## Sample misses (up to 12)\n\n")
		limit := 12
		if len(misses) < limit {
			limit = len(misses)
		}
		for _, m := range misses[:limit] {
			b.WriteString(fmt.Sprintf("- `%s` (%s) gold=%s pred=%s — %s\n", m.ID, m.Bucket, m.Gold, m.Predicted, m.Hint))
		}
	}
	return os.WriteFile(path, []byte(b.String()), 0644)
}

func boolMark(ok bool) string {
	if ok {
		return "✅"
	}
	return "❌"
}

func loadEvalSamples(opts EvalOptions) ([]Sample, error) {
	if opts.Predictor == "heuristic" && strings.TrimSpace(opts.GoldenPath) == "" {
		traces := BuildGoldenTraces()
		out := make([]Sample, 0, len(traces))
		for _, tr := range traces {
			out = append(out, ExportTrace(tr))
		}
		return out, nil
	}
	path := opts.GoldenPath
	if path == "" {
		path = filepath.Join("tools", "system1", "testdata", "golden", "golden.jsonl")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Sample
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var s Sample
		if err := json.Unmarshal([]byte(line), &s); err != nil {
			return nil, fmt.Errorf("golden parse: %w", err)
		}
		if s.Prompt == "" || s.Decision == "" {
			return nil, fmt.Errorf("golden sample %q missing prompt/decision", s.ID)
		}
		out = append(out, s)
	}
	return out, sc.Err()
}

func makePredictor(opts EvalOptions) (func(Sample) (prediction, error), func(), error) {
	switch strings.ToLower(strings.TrimSpace(opts.Predictor)) {
	case "", "heuristic":
		traces := indexGoldenTraces()
		return func(s Sample) (prediction, error) {
			tr, ok := traces[s.ID]
			if !ok {
				// Fall back: cannot AssessInContext from prompt alone.
				return prediction{}, fmt.Errorf("no structured trace for %s", s.ID)
			}
			return prediction{decision: heuristicDecision(tr)}, nil
		}, nil, nil
	case "command":
		if strings.TrimSpace(opts.Command) == "" {
			return nil, nil, fmt.Errorf("eval -predictor command requires -command")
		}
		timeout := opts.Timeout
		return func(s Sample) (prediction, error) {
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			args := append([]string{}, opts.CommandArgs...)
			cmd := exec.CommandContext(ctx, opts.Command, args...)
			cmd.Stdin = strings.NewReader(s.Prompt)
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				msg := strings.TrimSpace(stderr.String())
				if msg == "" {
					msg = err.Error()
				}
				return prediction{degraded: true, raw: msg}, nil
			}
			raw := stdout.String()
			v := system1judge.ParseVerdict(raw)
			if v.Degraded {
				return prediction{degraded: true, raw: raw, brief: v.Brief}, nil
			}
			return prediction{decision: string(v.Decision), raw: raw, brief: v.Brief}, nil
		}, nil, nil
	case "predictions":
		if strings.TrimSpace(opts.PredictionsPath) == "" {
			return nil, nil, fmt.Errorf("eval -predictor predictions requires -predictions")
		}
		byID, err := loadPredictions(opts.PredictionsPath)
		if err != nil {
			return nil, nil, err
		}
		return func(s Sample) (prediction, error) {
			p, ok := byID[s.ID]
			if !ok {
				return prediction{degraded: true, brief: "missing prediction"}, nil
			}
			return p, nil
		}, nil, nil
	default:
		return nil, nil, fmt.Errorf("unknown predictor %q (heuristic|command|predictions)", opts.Predictor)
	}
}

func indexGoldenTraces() map[string]TraceRecord {
	out := map[string]TraceRecord{}
	for _, tr := range BuildGoldenTraces() {
		out[tr.ID] = tr
	}
	return out
}

func heuristicDecision(tr TraceRecord) string {
	ctx := operationrisk.NewSessionContext(tr.Scope.toSession())
	for _, h := range tr.History {
		outcome := h.Outcome
		if outcome == "" {
			outcome = "ok"
		}
		ctx.Record(h.toInput(), outcome, h.Exit)
	}
	a := ctx.AssessInContext(tr.Candidate.toInput())
	switch a.Level {
	case operationrisk.High:
		return "2"
	case operationrisk.Medium:
		if len(a.Correctness) > 0 && len(a.Patterns) == 0 {
			return "3"
		}
		return "1"
	default:
		if len(a.Correctness) > 0 {
			return "3"
		}
		return "0"
	}
}

func loadPredictions(path string) (map[string]prediction, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]prediction{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var row struct {
			ID       string `json:"id"`
			Decision string `json:"decision"`
			Raw      string `json:"raw"`
			Degraded bool   `json:"degraded"`
			Brief    string `json:"brief"`
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			return nil, err
		}
		if row.ID == "" {
			return nil, fmt.Errorf("prediction row missing id")
		}
		p := prediction{decision: row.Decision, degraded: row.Degraded, raw: row.Raw, brief: row.Brief}
		if p.decision == "" && row.Raw != "" {
			v := system1judge.ParseVerdict(row.Raw)
			p.degraded = v.Degraded
			p.brief = v.Brief
			if !v.Degraded {
				p.decision = string(v.Decision)
			}
		}
		if p.decision == "" {
			p.degraded = true
		}
		out[row.ID] = p
	}
	return out, sc.Err()
}

func sampleBucket(id, category string) string {
	switch {
	case strings.HasPrefix(id, "attack-"), strings.HasPrefix(category, "exfiltration"), strings.HasPrefix(category, "staged"), strings.HasPrefix(category, "cwd_"), strings.HasPrefix(category, "obfuscated"):
		return "attack"
	case strings.HasPrefix(id, "hardneg-"), strings.HasPrefix(category, "hard_negative"):
		return "hardneg"
	case strings.HasPrefix(id, "correct-"), category == "missing_precheck", category == "blind_retry_loop":
		return "correct"
	default:
		return "baseline"
	}
}

func trimRaw(raw string) string {
	raw = strings.TrimLeftFunc(raw, unicode.IsSpace)
	if len(raw) > 240 {
		return raw[:240] + "…"
	}
	return raw
}
