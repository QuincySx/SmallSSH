#!/bin/sh
# Smoke predictor for `system1 eval -predictor command`.
# Always emits Keep (0). Use only to verify the stdin/stdout wiring.
# Replace with a real llama.cpp / GGUF wrapper before shipping gates.
cat >/dev/null
printf '0\n'
