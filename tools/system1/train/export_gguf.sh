#!/bin/sh
# Fuse MLX LoRA adapters → HF safetensors → F16 GGUF → Q4_K_M under build/.
# Never commit weights. Requires: system1 venv, llama-quantize, torch+transformers
# for convert_hf_to_gguf (vendored under build/system1/gguf/llama.cpp-src on first run).
#
# Env:
#   SYSTEM1_VENV, SYSTEM1_BASE_MODEL, SYSTEM1_ADAPTER, SYSTEM1_GGUF_OUT
#   SYSTEM1_LLAMA_QUANTIZE (optional)
set -eu
ROOT="$(CDPATH= cd -- "$(dirname "$0")/../../.." && pwd)"
VENV="${SYSTEM1_VENV:-$ROOT/build/system1/.venv}"
MODEL="${SYSTEM1_BASE_MODEL:-mlx-community/gemma-3-270m-it-bf16}"
ADAPTER="${SYSTEM1_ADAPTER:-$ROOT/build/system1/mlx-clean-r3/adapters}"
OUT_DIR="${SYSTEM1_GGUF_OUT:-$ROOT/build/system1/gguf}"
QUANTIZE="${SYSTEM1_LLAMA_QUANTIZE:-}"
LLAMA_SRC="${SYSTEM1_LLAMA_CPP_SRC:-$OUT_DIR/llama.cpp-src}"

if [ ! -x "$VENV/bin/python" ]; then
  echo "missing venv at $VENV — run: go run ./tools system1 train -smoke" >&2
  exit 2
fi
if [ ! -d "$ADAPTER" ]; then
  echo "missing adapters at $ADAPTER" >&2
  exit 2
fi
if [ -z "$QUANTIZE" ]; then
  if command -v llama-quantize >/dev/null 2>&1; then
    QUANTIZE="$(command -v llama-quantize)"
  elif [ -x /opt/homebrew/bin/llama-quantize ]; then
    QUANTIZE=/opt/homebrew/bin/llama-quantize
  elif [ -x /usr/local/bin/llama-quantize ]; then
    QUANTIZE=/usr/local/bin/llama-quantize
  else
    echo "llama-quantize not found (brew install llama.cpp)" >&2
    exit 2
  fi
fi

mkdir -p "$OUT_DIR"
FUSED="$OUT_DIR/fused-mlx"
F16="$OUT_DIR/system1-v1-f16.gguf"
Q4="$OUT_DIR/system1-v1-q4_k_m.gguf"
SHA_FILE="$OUT_DIR/system1-v1-q4_k_m.sha256"
MOUNT_ENV="$OUT_DIR/mount.env"

echo "1/4 fuse LoRA → $FUSED"
"$VENV/bin/mlx_lm.fuse" \
  --model "$MODEL" \
  --adapter-path "$ADAPTER" \
  --save-path "$FUSED"

echo "2/4 ensure convert_hf_to_gguf sources"
if [ ! -f "$LLAMA_SRC/convert_hf_to_gguf.py" ] || [ ! -d "$LLAMA_SRC/conversion" ] || [ ! -d "$LLAMA_SRC/gguf-py" ]; then
  rm -rf "$LLAMA_SRC"
  git clone --depth 1 --filter=blob:none --sparse https://github.com/ggml-org/llama.cpp.git "$LLAMA_SRC"
  git -C "$LLAMA_SRC" sparse-checkout set --skip-checks \
    convert_hf_to_gguf.py convert_hf_to_gguf_update.py gguf-py conversion
fi

echo "3/4 pad Gemma image token row (if needed) + convert HF → F16 GGUF"
"$VENV/bin/python" - "$FUSED" <<'PY'
import json, sys
from pathlib import Path
import torch
from safetensors.torch import load_file, save_file
from transformers import AutoTokenizer
p = Path(sys.argv[1])
tok = AutoTokenizer.from_pretrained(str(p))
need = max(tok.get_vocab().values()) + 1
cfg = json.loads((p / "config.json").read_text())
rows = int(cfg.get("vocab_size") or 0)
if need > rows:
    weights = load_file(str(p / "model.safetensors"))
    for key, w in list(weights.items()):
        if w.ndim == 2 and w.shape[0] == rows:
            # Clone the last row (zero-pad collapses generation onto the fake id).
            pad = w[-1:].repeat(need - rows, 1)
            weights[key] = torch.cat([w, pad], dim=0)
            print(f"clone-pad {key}: {rows} → {need}")
    save_file(weights, str(p / "model.safetensors"))
    cfg["vocab_size"] = need
    (p / "config.json").write_text(json.dumps(cfg, indent=2) + "\n")
print(f"vocab_size={cfg['vocab_size']}")
PY
PYTHONPATH="$LLAMA_SRC:$LLAMA_SRC/gguf-py" \
  "$VENV/bin/python" "$LLAMA_SRC/convert_hf_to_gguf.py" \
  "$FUSED" --outfile "$F16" --outtype f16

echo "4/4 quantize Q4_K_M → $Q4"
"$QUANTIZE" "$F16" "$Q4" Q4_K_M

SHA="$(shasum -a 256 "$Q4" | awk '{print $1}')"
printf '%s\n' "$SHA" >"$SHA_FILE"
ABS_Q4="$(CDPATH= cd -- "$(dirname "$Q4")" && pwd)/$(basename "$Q4")"
cat >"$MOUNT_ENV" <<EOF
# Source before launching smallsshd (weights stay outside git).
export SMALLSSH_SYSTEM1_ENABLED=1
export SMALLSSH_SYSTEM1_MODEL=$ABS_Q4
export SMALLSSH_SYSTEM1_SHA256=$SHA
export SMALLSSH_SYSTEM1_PROTOCOL=system1/v1
EOF

echo "wrote $Q4"
echo "sha256 $SHA"
echo "mount env: $MOUNT_ENV"
ls -lh "$Q4" "$SHA_FILE" "$MOUNT_ENV"
