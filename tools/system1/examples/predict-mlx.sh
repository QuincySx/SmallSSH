#!/bin/sh
# stdin=FormatJudgePrompt → stdout=0|1|2|3 (+ optional line 2)
# Expects a prior `go run ./tools system1 train` that wrote build/system1/mlx/predict.env
set -eu
ROOT="$(CDPATH= cd -- "$(dirname "$0")/../../.." && pwd)"
ENV_FILE="${SYSTEM1_MLX_ENV:-$ROOT/build/system1/mlx/predict.env}"
if [ ! -f "$ENV_FILE" ]; then
  echo "missing $ENV_FILE — run: go run ./tools system1 train" >&2
  exit 2
fi
# shellcheck disable=SC1090
. "$ENV_FILE"
exec "$SYSTEM1_PYTHON" "$ROOT/tools/system1/train/predict_mlx.py" \
  --model "$SYSTEM1_MLX_MODEL" \
  --adapter "$SYSTEM1_MLX_ADAPTER" \
  --max-tokens "${SYSTEM1_MAX_TOKENS:-32}"
