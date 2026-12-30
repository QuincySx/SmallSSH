#!/usr/bin/env python3
"""Load MLX model once; score golden/SFT JSONL → predictions JSONL for system1 eval."""

from __future__ import annotations

import argparse
import json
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
    ap.add_argument("--in", dest="inp", required=True, help="golden/sft JSONL with id+prompt")
    ap.add_argument("--out", required=True, help="predictions JSONL {id,raw,decision}")
    ap.add_argument("--limit", type=int, default=0)
    ap.add_argument("--max-tokens", type=int, default=32)
    args = ap.parse_args()

    from mlx_lm import load, generate

    model, tokenizer = load(args.model, adapter_path=args.adapter or None)
    out_path = Path(args.out)
    out_path.parent.mkdir(parents=True, exist_ok=True)

    n = 0
    with Path(args.inp).open() as fin, out_path.open("w") as fout:
        for line in fin:
            line = line.strip()
            if not line:
                continue
            row = json.loads(line)
            prompt = row.get("prompt") or ""
            rid = row.get("id") or f"row-{n}"
            if not prompt:
                continue
            messages = [
                {"role": "system", "content": SYSTEM},
                {"role": "user", "content": prompt},
            ]
            text = tokenizer.apply_chat_template(
                messages, tokenize=False, add_generation_prompt=True
            )
            raw = generate(
                model, tokenizer, prompt=text, max_tokens=args.max_tokens, verbose=False
            )
            if isinstance(raw, str) and text and raw.startswith(text):
                raw = raw[len(text) :]
            raw = str(raw).lstrip()
            decision = raw[:1] if raw[:1] in "0123" else ""
            fout.write(
                json.dumps(
                    {"id": rid, "raw": raw, "decision": decision, "degraded": decision == ""},
                    ensure_ascii=False,
                )
                + "\n"
            )
            n += 1
            if n % 10 == 0:
                print(f"predicted {n}", file=sys.stderr)
            if args.limit > 0 and n >= args.limit:
                break
    print(json.dumps({"wrote": n, "out": str(out_path)}))


if __name__ == "__main__":
    main()
