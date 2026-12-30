#!/usr/bin/env python3
"""stdin=FormatJudgePrompt → stdout=first-byte 0|1|2|3 (+ optional line 2)."""

from __future__ import annotations

import argparse
import sys
from pathlib import Path


SYSTEM = (
    "You are SmallSSH System1 (system1/v1). "
    "Reply with a single ASCII decision digit 0|1|2|3 as the first character. "
    "If the decision is not 0, optionally add a second line: "
    "p=<patterns> c=<correctness> ref=<H1,H2> | <brief>≤25 Chinese chars."
)


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--model", required=True)
    ap.add_argument("--adapter", default="")
    ap.add_argument("--max-tokens", type=int, default=32)
    args = ap.parse_args()

    prompt = sys.stdin.read()
    if not prompt.strip():
        print("智能核查输出为空", file=sys.stderr)
        sys.exit(1)

    from mlx_lm import load, generate

    model, tokenizer = load(args.model, adapter_path=args.adapter or None)
    messages = [
        {"role": "system", "content": SYSTEM},
        {"role": "user", "content": prompt},
    ]
    if hasattr(tokenizer, "apply_chat_template"):
        text = tokenizer.apply_chat_template(
            messages, tokenize=False, add_generation_prompt=True
        )
    else:
        text = prompt

    out = generate(
        model,
        tokenizer,
        prompt=text,
        max_tokens=args.max_tokens,
        verbose=False,
    )
    # mlx_lm.generate may return the full text including prompt; keep tail.
    if isinstance(out, str) and text and out.startswith(text):
        out = out[len(text) :]
    sys.stdout.write(str(out).lstrip())
    if not str(out).endswith("\n"):
        sys.stdout.write("\n")


if __name__ == "__main__":
    main()
