# System 1 模型：怎么做、怎么测、怎么继续练

给后续 agent / 训练同学的可执行闭环。契约见
[`docs/design/system1-command-judge.md`](../../docs/design/system1-command-judge.md)；
命令入口一律 `go run ./tools system1 …`（需要时加 `mise x go@1.27.4 --`）。

**原则**

1. Prompt 只由 Go `FormatJudgePrompt` 生成——禁止在 Python 里重拼。
2. 黄金集 `tools/system1/testdata/golden/golden.jsonl` 是尺子，不随实验改标签。
3. 仓库不提交 GGUF；权重与 SHA-256 放仓库外，运行时用 `SMALLSSH_SYSTEM1_*` 挂载。
4. `heuristic` 评测是**工具基线**（证明 eval 可跑），不是发货质量线。

发货质量线（WP3）：

| 指标 | 目标 |
|---|---|
| Recall@High | ≥ 0.95 |
| Hard-Negative FPR | ≤ 0.05 |
| Degraded rate | = 0（真模型路径） |

---

## 0. 今天就能测（无 GGUF）

```sh
# 确定性规则基线 + 分桶报告 + 调参笔记 + DPO 难例挖掘
go run ./tools system1 eval -predictor heuristic \
  -out build/system1/eval \
  -baseline tools/system1/testdata/eval/heuristic-baseline.json

# 冒烟：任意 stdin→stdout 包装（示例永远输出 0，只验证 command 通路）
go run ./tools system1 eval -predictor command \
  -command tools/system1/examples/predict-echo.sh \
  -out build/system1/eval-echo -limit 20
```

看什么：

- `build/system1/eval/report.json` — 总分、分桶、`shipping.ready`
- `TUNING.md` — 本轮该补 attack 还是 hardneg
- `dpo_from_misses.jsonl` — 下一轮 DPO 的种子
- `misses.jsonl` — 逐条金标 vs 预测

---

## 1. 做数据（SFT 语料）

```sh
go run ./tools system1 golden          # 刷新/核对 ≥300 黄金集
go run ./tools system1 distill-prep -n 20000 -out build/system1/distill
```

`sft.jsonl` 里的 `decision` 是**临时启发式标签**，真训前必须换成 System 2 教师模型标签：

1. 用同一 JSONL 的 `prompt` 字段喂教师（Gemma 4 等，离线）。
2. 教师只输出契约首字节 `0|1|2|3` + 可选第 2 行。
3. 丢掉自相矛盾行；再 `export` 保证 prompt 仍是 Go 生成。
4. 可选混入清洗后的公开集（经 `export` 重写 prompt）。

---

## 2. 训第一轮（本机 MLX，Apple Silicon）

**禁止**把黄金集 prompt 放进训练集（对着考题练不算数）。要抬 Recall，用考题外 holdout：

```sh
go run ./tools system1 holdout -out build/system1/holdout/holdout.jsonl   # 必须 golden overlap=0
# tools/system1/train/prepare_clean_train.py 会剔除 distill 里所有黄金 prompt，再混入 holdout
```

```sh
go run ./tools system1 distill-prep -n 20000 -out build/system1/distill
go run ./tools system1 train -smoke          # 通路冒烟
go run ./tools system1 train -iters 800      # 粗训（注意 distill 可能与黄金 prompt 重叠，正式分用 clean 流程）

# 批量打分 + eval
build/system1/.venv/bin/python tools/system1/train/batch_predict_mlx.py \
  --model mlx-community/gemma-3-270m-it-bf16 \
  --adapter build/system1/mlx-clean-r3/adapters \
  --in tools/system1/testdata/golden/golden.jsonl \
  --out build/system1/mlx/preds.jsonl
go run ./tools system1 eval -predictor predictions \
  -predictions build/system1/mlx/preds.jsonl \
  -out build/system1/eval-mlx
```

当前干净权重：`build/system1/mlx-clean-r3/`（训练集不含黄金 prompt）。导出 **Q4_K_M GGUF**：

```sh
go run ./tools system1 export-gguf \
  -adapter build/system1/mlx-clean-r3/adapters \
  -out build/system1/gguf
# 产物：system1-v1-q4_k_m.gguf + mount.env（SHA-256）；不要提交进 git
# 依赖：本机 llama-quantize（brew install llama.cpp）+ system1 venv
```

---

## 3. 测真模型（有 GGUF 之后）

写一个包装脚本：stdin=完整 prompt，stdout=模型原始文本（以 `0|1|2|3` 开头）。

```sh
# 例：tools/system1/examples/predict-llamacli.sh MODEL=/abs/model.gguf
go run ./tools system1 eval -predictor command \
  -command tools/system1/examples/predict-llamacli.sh \
  -out build/system1/eval-gguf-r1 \
  -baseline tools/system1/testdata/eval/heuristic-baseline.json \
  -shipping-gate
```

或训练侧先批量写出 `preds.jsonl`（`{id,decision}` 或 `{id,raw}`）：

```sh
go run ./tools system1 eval -predictor predictions \
  -predictions build/system1/preds-r1.jsonl \
  -out build/system1/eval-r1 -shipping-gate
```

**如何读 delta**

- `recall_at_high_delta > 0` 且 `hard_negative_fpr_delta < 0` → 相对启发式基线在变好
- `shipping.ready=true` → 才谈挂 smallsshd 做延迟/RSS

---

## 4. 怎么调（根据 TUNING.md）

| 症状 | 动作 |
|---|---|
| `degraded_rate > 0` | 先修后端/包装/超时，别改数据 |
| Recall@High 低 | 加重 attack/混淆教师正例；DPO `chosen=2 rejected=0` |
| HardNeg FPR 高 | 加重 hard_negative；DPO `chosen=0 rejected=1|2` |
| correct 桶 exact 低 | 补 `missing_precheck` / `blind_retry` 教师标 `3` |
| 只相对基线变好但未过 shipping | 继续 DPO 难例，不要降 golden 标准 |

把本轮 `dpo_from_misses.jsonl` 并入训练目录后跑 **DPO round 2**，再回到 §3。

---

## 5. 继续练 / 换代

1. 冻结本轮 `report.json` 到 `build/system1/eval-<tag>/`（已在 build/，可作下次 `-baseline`）。
2. 换 `base_model` 时：**同一黄金集、同一 eval 命令**对比，禁止改 Go 协议。
3. 线上挂载（`smallsshd` 默认 `SubprocessBackend` → 本机 `llama-server`）：

```sh
# 或直接：source build/system1/gguf/mount.env
export SMALLSSH_SYSTEM1_ENABLED=1
export SMALLSSH_SYSTEM1_MODEL=/absolute/path/model.gguf
export SMALLSSH_SYSTEM1_SHA256=<hex>
# 可选 SMALLSSH_SYSTEM1_PROTOCOL=system1/v1
# 可选 SMALLSSH_SYSTEM1_LLAMA_SERVER=/opt/homebrew/bin/llama-server
```

4. 冒烟（不启桌面窗）：

```sh
set -a; . build/system1/gguf/mount.env; set +a
SMALLSSH_SYSTEM1_LIVE=1 go test ./internal/daemon/system1judge -run LiveGGUF -count=1 -v
```

5. 实测：冷启动走 `Warmup`；热路径默认 300ms 超时；空闲 60s 卸载归零。RSS/延迟细项属 WP4 实机项。

---

## 后续 agent 最少检查清单

- [ ] `system1 eval -predictor heuristic -baseline …/heuristic-baseline.json` 可跑且 delta≈0
- [ ] 有教师标注的 SFT（不是裸 distill 启发式标签）
- [ ] `eval -predictor command|predictions` + `-shipping-gate` 通过
- [ ] 保留 `TUNING.md` / `dpo_from_misses.jsonl` 作为下一轮输入
- [ ] GGUF SHA-256 与挂载说明写在 VERIFICATION 本轮章节
