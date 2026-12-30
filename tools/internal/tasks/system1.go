package tasks

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"sshclient/tools/internal/project"
	"sshclient/tools/internal/system1"
)

func runSystem1(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		printSystem1Usage()
		return nil
	}
	cmd, rest := args[0], args[1:]
	root, err := project.Chdir()
	if err != nil {
		return err
	}
	switch cmd {
	case "export":
		return runSystem1Export(root, rest)
	case "golden":
		return runSystem1Golden(root, rest)
	case "distill-prep":
		return runSystem1DistillPrep(root, rest)
	case "eval":
		return runSystem1Eval(root, rest)
	case "train":
		return runSystem1Train(root, rest)
	case "holdout":
		return runSystem1Holdout(root, rest)
	case "export-gguf":
		return runSystem1ExportGGUF(root, rest)
	default:
		return fmt.Errorf("未知 system1 子命令 %q；运行 go run ./tools system1 help", cmd)
	}
}

func printSystem1Usage() {
	fmt.Println("用法：go run ./tools system1 <export|golden|distill-prep|eval|train|holdout|export-gguf> [参数]")
	fmt.Println()
	fmt.Println("  export        将结构化会话轨迹 JSONL 转为含 Go FormatJudgePrompt 的样本")
	fmt.Println("  golden        生成/刷新冻结黄金评测集（≥300，经 FormatJudgePrompt）")
	fmt.Println("  distill-prep  按 30/40/20/10 配比扩展合成蒸馏语料到 build/system1/")
	fmt.Println("  eval          对黄金集跑 Recall@High / HardNeg FPR（heuristic|command|predictions）")
	fmt.Println("  train         本机 MLX LoRA 训 Gemma 3 270M（产物在 build/system1/mlx/）")
	fmt.Println("  holdout       生成与黄金集 prompt 分离的高危补强样本（考题外知识）")
	fmt.Println("  export-gguf   融合 LoRA 并导出 Q4_K_M GGUF + mount.env（仅 build/，不入 git）")
	fmt.Println()
	fmt.Println("训练/调参闭环：tools/system1/PLAYBOOK.md")
	fmt.Println("命令说明：tools/system1/README.md")
}

func runSystem1Holdout(root string, args []string) error {
	fs := flag.NewFlagSet("system1 holdout", flag.ContinueOnError)
	outPath := fs.String("out", filepath.Join("build", "system1", "holdout", "holdout.jsonl"), "输出 JSONL（须在 build/ 下）")
	if err := parse(fs, args); err != nil {
		return err
	}
	out := *outPath
	if !filepath.IsAbs(out) {
		out = filepath.Join(root, out)
	}
	rel, err := filepath.Rel(filepath.Join(root, "build"), out)
	if err != nil || strings.HasPrefix(rel, "..") {
		return fmt.Errorf("holdout -out 必须位于 build/ 下，收到 %q", *outPath)
	}
	n, err := system1.WriteHoldoutJSONL(out)
	if err != nil {
		return err
	}
	// Verify disjoint from golden prompts.
	goldenPath := filepath.Join(root, "tools", "system1", "testdata", "golden", "golden.jsonl")
	blocked, err := loadPromptSet(goldenPath)
	if err != nil {
		return err
	}
	overlap, err := countPromptOverlap(out, blocked)
	if err != nil {
		return err
	}
	if overlap > 0 {
		return fmt.Errorf("holdout leaked %d golden prompts — refuse to publish", overlap)
	}
	fmt.Printf("wrote %d holdout samples -> %s (golden prompt overlap=0)\n", n, out)
	return nil
}

func loadPromptSet(path string) (map[string]struct{}, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]struct{}{}
	dec := json.NewDecoder(f)
	for {
		var row struct {
			Prompt string `json:"prompt"`
		}
		if err := dec.Decode(&row); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
		if row.Prompt != "" {
			out[row.Prompt] = struct{}{}
		}
	}
	return out, nil
}

func countPromptOverlap(path string, blocked map[string]struct{}) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	n := 0
	dec := json.NewDecoder(f)
	for {
		var row struct {
			Prompt string `json:"prompt"`
		}
		if err := dec.Decode(&row); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return 0, err
		}
		if _, ok := blocked[row.Prompt]; ok {
			n++
		}
	}
	return n, nil
}

func runSystem1Export(_ string, args []string) error {
	fs := flag.NewFlagSet("system1 export", flag.ContinueOnError)
	inPath := fs.String("in", "", "输入结构化轨迹 JSONL（scope+history+candidate）")
	outPath := fs.String("out", "", "输出样本 JSONL（含 prompt 字段）")
	if err := parse(fs, args); err != nil {
		return err
	}
	if strings.TrimSpace(*inPath) == "" || strings.TrimSpace(*outPath) == "" {
		return errors.New("用法：go run ./tools system1 export -in traces.jsonl -out prompts.jsonl")
	}
	n, err := system1.ExportJSONL(*inPath, *outPath)
	if err != nil {
		return err
	}
	fmt.Printf("exported %d samples -> %s\n", n, *outPath)
	return nil
}

func runSystem1Golden(root string, args []string) error {
	fs := flag.NewFlagSet("system1 golden", flag.ContinueOnError)
	outPath := fs.String("out", filepath.Join("tools", "system1", "testdata", "golden", "golden.jsonl"), "黄金集输出路径")
	if err := parse(fs, args); err != nil {
		return err
	}
	out := *outPath
	if !filepath.IsAbs(out) {
		out = filepath.Join(root, out)
	}
	n, err := system1.WriteGoldenJSONL(out)
	if err != nil {
		return err
	}
	if n < system1.GoldenMinCount {
		return fmt.Errorf("golden set too small: %d < %d", n, system1.GoldenMinCount)
	}
	fmt.Printf("wrote %d golden samples -> %s\n", n, out)
	return nil
}

func runSystem1DistillPrep(root string, args []string) error {
	fs := flag.NewFlagSet("system1 distill-prep", flag.ContinueOnError)
	n := fs.Int("n", 5000, "合成样本数量（设计目标 2万–5万；本机可先用较小 N）")
	outDir := fs.String("out", filepath.Join("build", "system1", "distill"), "输出目录（须在 build/ 下）")
	if err := parse(fs, args); err != nil {
		return err
	}
	out := *outDir
	if !filepath.IsAbs(out) {
		out = filepath.Join(root, out)
	}
	rel, err := filepath.Rel(filepath.Join(root, "build"), out)
	if err != nil || strings.HasPrefix(rel, "..") {
		return fmt.Errorf("distill-prep -out 必须位于 build/ 下，收到 %q", *outDir)
	}
	meta, err := system1.DistillPrep(out, *n)
	if err != nil {
		return err
	}
	fmt.Printf("distill-prep wrote %d samples under %s\n", meta.Count, out)
	fmt.Printf("  sft: %s\n", meta.SFTPath)
	fmt.Printf("  dpo: %s\n", meta.DPOPath)
	fmt.Printf("  mix: %s\n", filepath.Join(out, "mix.json"))
	return nil
}

func runSystem1Eval(root string, args []string) error {
	fs := flag.NewFlagSet("system1 eval", flag.ContinueOnError)
	predictor := fs.String("predictor", "heuristic", "heuristic | command | predictions")
	golden := fs.String("golden", filepath.Join("tools", "system1", "testdata", "golden", "golden.jsonl"), "冻结黄金集 JSONL")
	outDir := fs.String("out", filepath.Join("build", "system1", "eval"), "报告目录（须在 build/ 下）")
	command := fs.String("command", "", "predictor=command：可执行文件；stdin=prompt，stdout=首字节 0|1|2|3")
	predictions := fs.String("predictions", "", "predictor=predictions：每行 {id,decision|raw}")
	limit := fs.Int("limit", 0, "只评前 N 条（0=全部）")
	timeout := fs.Duration("timeout", 2*time.Second, "单条 command 预测超时")
	minRecall := fs.Float64("min-recall-high", 0, "可选门禁：Recall@High 下限（0=关闭）")
	maxFPR := fs.Float64("max-hardneg-fpr", -1, "可选门禁：HardNeg FPR 上限（<0=关闭）")
	baseline := fs.String("baseline", "", "对比用的先前 report.json（可指向冻结 heuristic 基线）")
	shipping := fs.Bool("shipping-gate", false, "按 WP3 验收门禁失败即非零退出（recall≥0.95 且 hardneg_fpr≤0.05）")
	if err := parse(fs, args); err != nil {
		return err
	}
	out := *outDir
	if !filepath.IsAbs(out) {
		out = filepath.Join(root, out)
	}
	rel, err := filepath.Rel(filepath.Join(root, "build"), out)
	if err != nil || strings.HasPrefix(rel, "..") {
		return fmt.Errorf("eval -out 必须位于 build/ 下，收到 %q", *outDir)
	}
	gold := *golden
	if !filepath.IsAbs(gold) {
		gold = filepath.Join(root, gold)
	}
	predPath := *predictions
	if predPath != "" && !filepath.IsAbs(predPath) {
		predPath = filepath.Join(root, predPath)
	}
	basePath := *baseline
	if basePath != "" && !filepath.IsAbs(basePath) {
		basePath = filepath.Join(root, basePath)
	}
	opts := system1.EvalOptions{
		GoldenPath:          gold,
		OutDir:              out,
		Predictor:           *predictor,
		Command:             *command,
		PredictionsPath:     predPath,
		Limit:               *limit,
		Timeout:             *timeout,
		MinRecallHigh:       *minRecall,
		MaxHardNegFPR:       *maxFPR,
		EnforceHardNegFPR:   *maxFPR >= 0,
		BaselinePath:        basePath,
		EnforceShippingGate: *shipping,
	}
	// Extra args after flags become command argv when using -command.
	if opts.Command != "" && fs.NArg() > 0 {
		opts.CommandArgs = append([]string{}, fs.Args()...)
	}
	report, err := system1.RunEval(opts)
	fmt.Printf("system1 eval (%s): total=%d exact=%.3f recall@high=%.3f hardneg_fpr=%.3f degraded=%.3f shipping=%v\n",
		report.Predictor, report.Total, report.ExactMatchRate, report.RecallHigh, report.HardNegFPR, report.DegradedRate, report.Shipping.Ready)
	fmt.Printf("  report:  %s\n", filepath.Join(out, "report.json"))
	fmt.Printf("  misses:  %s\n", report.MissesPath)
	fmt.Printf("  tuning:  %s\n", report.TuningPath)
	fmt.Printf("  dpo mine:%s\n", report.DPOMinePath)
	if report.BaselineDelta != nil {
		d := report.BaselineDelta
		fmt.Printf("  vs baseline: exact%+.3f recall%+.3f hardneg_fpr%+.3f\n", d.ExactMatchRate, d.RecallHigh, d.HardNegFPR)
	}
	return err
}

func runSystem1ExportGGUF(root string, args []string) error {
	fs := flag.NewFlagSet("system1 export-gguf", flag.ContinueOnError)
	adapter := fs.String("adapter", filepath.Join("build", "system1", "mlx-clean-r3", "adapters"), "LoRA adapters 目录")
	outDir := fs.String("out", filepath.Join("build", "system1", "gguf"), "GGUF 输出目录（须在 build/ 下）")
	model := fs.String("model", "mlx-community/gemma-3-270m-it-bf16", "MLX 底座")
	if err := parse(fs, args); err != nil {
		return err
	}
	out := *outDir
	if !filepath.IsAbs(out) {
		out = filepath.Join(root, out)
	}
	rel, err := filepath.Rel(filepath.Join(root, "build"), out)
	if err != nil || strings.HasPrefix(rel, "..") {
		return fmt.Errorf("export-gguf -out 必须位于 build/ 下，收到 %q", *outDir)
	}
	adapterPath := *adapter
	if !filepath.IsAbs(adapterPath) {
		adapterPath = filepath.Join(root, adapterPath)
	}
	if st, err := os.Stat(adapterPath); err != nil || !st.IsDir() {
		return fmt.Errorf("缺少 adapters %s（先跑干净训练）: %v", adapterPath, err)
	}
	script := filepath.Join(root, "tools", "system1", "train", "export_gguf.sh")
	cmd := exec.Command("/bin/sh", script)
	cmd.Dir = root
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = append(os.Environ(),
		"SYSTEM1_VENV="+filepath.Join(root, "build", "system1", ".venv"),
		"SYSTEM1_BASE_MODEL="+*model,
		"SYSTEM1_ADAPTER="+adapterPath,
		"SYSTEM1_GGUF_OUT="+out,
	)
	fmt.Printf("system1 export-gguf: model=%s adapter=%s out=%s\n", *model, adapterPath, out)
	if err := cmd.Run(); err != nil {
		return err
	}
	fmt.Printf("挂载：source %s/mount.env 后启动 smallsshd（需本机 llama-server）\n", out)
	return nil
}

func runSystem1Train(root string, args []string) error {
	fs := flag.NewFlagSet("system1 train", flag.ContinueOnError)
	smoke := fs.Bool("smoke", false, "小样本短 iter，只验证本机 MLX 通路")
	iters := fs.Int("iters", 0, "LoRA 步数（0=正式 800；-smoke 时默认 60）")
	limit := fs.Int("limit", 0, "只用前 N 条 SFT（0=全量；-smoke 时默认 800）")
	sft := fs.String("sft", filepath.Join("build", "system1", "distill", "sft.jsonl"), "SFT JSONL")
	outDir := fs.String("out", filepath.Join("build", "system1", "mlx"), "输出目录（须在 build/ 下）")
	model := fs.String("model", "mlx-community/gemma-3-270m-it-bf16", "MLX 底座（HF id 或本地路径）")
	if err := parse(fs, args); err != nil {
		return err
	}
	out := *outDir
	if !filepath.IsAbs(out) {
		out = filepath.Join(root, out)
	}
	rel, err := filepath.Rel(filepath.Join(root, "build"), out)
	if err != nil || strings.HasPrefix(rel, "..") {
		return fmt.Errorf("train -out 必须位于 build/ 下，收到 %q", *outDir)
	}
	sftPath := *sft
	if !filepath.IsAbs(sftPath) {
		sftPath = filepath.Join(root, sftPath)
	}
	if _, err := os.Stat(sftPath); err != nil {
		return fmt.Errorf("缺少 SFT %s（先跑 go run ./tools system1 distill-prep）: %w", sftPath, err)
	}
	nIter, nLimit := *iters, *limit
	if *smoke {
		if nIter == 0 {
			nIter = 60
		}
		if nLimit == 0 {
			nLimit = 800
		}
	} else if nIter == 0 {
		nIter = 800
	}
	script := filepath.Join(root, "tools", "system1", "train", "run_mlx_train.sh")
	cmd := exec.Command("/bin/sh", script)
	cmd.Dir = root
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = append(os.Environ(),
		"SYSTEM1_MLX_OUT="+out,
		"SYSTEM1_SFT="+sftPath,
		"SYSTEM1_BASE_MODEL="+*model,
		"SYSTEM1_VENV="+filepath.Join(root, "build", "system1", ".venv"),
		"SYSTEM1_ITERS="+strconv.Itoa(nIter),
		"SYSTEM1_LIMIT="+strconv.Itoa(nLimit),
	)
	fmt.Printf("system1 train: smoke=%v iters=%d limit=%d model=%s out=%s\n", *smoke, nIter, nLimit, *model, out)
	if err := cmd.Run(); err != nil {
		return err
	}
	fmt.Printf("下一步评测：go run ./tools system1 eval -predictor command -command tools/system1/examples/predict-mlx.sh -out build/system1/eval-mlx -limit 50\n")
	return nil
}
