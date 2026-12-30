#!/bin/sh
# Local MLX LoRA train for System1. All artifacts under build/system1/mlx/.
set -eu
ROOT="$(CDPATH= cd -- "$(dirname "$0")/../../.." && pwd)"
OUT="${SYSTEM1_MLX_OUT:-$ROOT/build/system1/mlx}"
SFT="${SYSTEM1_SFT:-$ROOT/build/system1/distill/sft.jsonl}"
MODEL="${SYSTEM1_BASE_MODEL:-mlx-community/gemma-3-270m-it-bf16}"
VENV="${SYSTEM1_VENV:-$ROOT/build/system1/.venv}"
ITERS="${SYSTEM1_ITERS:-200}"
LIMIT="${SYSTEM1_LIMIT:-0}"
BATCH="${SYSTEM1_BATCH:-4}"
LR="${SYSTEM1_LR:-1e-5}"

mkdir -p "$OUT/data" "$OUT/adapters" "$OUT/logs"
if [ ! -f "$SFT" ]; then
  echo "missing SFT: $SFT (run: go run ./tools system1 distill-prep)" >&2
  exit 2
fi

if [ ! -x "$VENV/bin/python" ]; then
  echo "creating venv $VENV"
  uv venv "$VENV" --python 3.13
fi
# Install into project build venv (not uv run --with).
uv pip install --python "$VENV/bin/python" -r "$ROOT/tools/system1/train/requirements.txt"

PREPARE_ARGS="--sft $SFT --out $OUT/data"
if [ "$LIMIT" != "0" ]; then
  PREPARE_ARGS="$PREPARE_ARGS --limit $LIMIT"
fi
"$VENV/bin/python" "$ROOT/tools/system1/train/prepare_mlx_data.py" $PREPARE_ARGS

LOG="$OUT/logs/train-$(date +%Y%m%d-%H%M%S).log"
echo "training model=$MODEL iters=$ITERS out=$OUT (log $LOG)"
set +e
"$VENV/bin/python" -m mlx_lm.lora \
  --model "$MODEL" \
  --train \
  --data "$OUT/data" \
  --adapter-path "$OUT/adapters" \
  --iters "$ITERS" \
  --batch-size "$BATCH" \
  --learning-rate "$LR" \
  --mask-prompt \
  --max-seq-length 512 \
  --save-every 100 \
  --steps-per-report 10 \
  2>&1 | tee "$LOG"
RC=${PIPESTATUS[0]}
set -e
if [ "$RC" -ne 0 ]; then
  exit "$RC"
fi

cat > "$OUT/predict.env" <<EOF
SYSTEM1_PYTHON=$VENV/bin/python
SYSTEM1_MLX_MODEL=$MODEL
SYSTEM1_MLX_ADAPTER=$OUT/adapters
SYSTEM1_MAX_TOKENS=32
EOF

cat > "$OUT/META.json" <<EOF
{
  "base_model": "$MODEL",
  "adapter_path": "$OUT/adapters",
  "iters": $ITERS,
  "limit": $LIMIT,
  "sft": "$SFT",
  "log": "$LOG",
  "predict_env": "$OUT/predict.env",
  "note": "Provisional heuristic labels unless teacher-relabeled first."
}
EOF
echo "train done → $OUT/META.json"
echo "eval with: go run ./tools system1 eval -predictor command -command tools/system1/examples/predict-mlx.sh -out build/system1/eval-mlx -limit 50"
