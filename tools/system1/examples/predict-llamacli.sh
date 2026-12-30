#!/bin/sh
# Example GGUF wrapper for `system1 eval -predictor command`.
# Requires: llama-cli (or llama-completion) on PATH, and:
#   SYSTEM1_GGUF=/absolute/path/model.gguf
# Optional:
#   SYSTEM1_LLAMA_CLI=llama-cli
#   SYSTEM1_N_PREDICT=24
set -eu
GGUF="${SYSTEM1_GGUF:-}"
CLI="${SYSTEM1_LLAMA_CLI:-llama-cli}"
NPRED="${SYSTEM1_N_PREDICT:-24}"
if [ -z "$GGUF" ] || [ ! -f "$GGUF" ]; then
  echo "SYSTEM1_GGUF must point to an existing .gguf" >&2
  exit 2
fi
PROMPT="$(cat)"
# Match SubprocessBackend chat wrapping (same as predict_mlx.py system+user).
SYSTEM='You are SmallSSH System1 (system1/v1). Reply with a single ASCII decision digit 0|1|2|3 as the first character. If the decision is not 0, optionally add a second line: p=<patterns> c=<correctness> ref=<H1,H2> | <brief>≤25 Chinese chars.'
WRAPPED="<start_of_turn>user
${SYSTEM}

${PROMPT}
<end_of_turn>
<start_of_turn>model
"
# Keep flags aligned with serve: short completion, low temp.
exec "$CLI" -m "$GGUF" -n "$NPRED" -c 512 --temp 0 -p "$WRAPPED" 2>/dev/null
