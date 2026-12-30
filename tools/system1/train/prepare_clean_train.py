#!/usr/bin/env python3
"""Build MLX train data with ZERO golden-prompt leakage + holdout High synth."""

from __future__ import annotations

import argparse
import json
import random
from pathlib import Path

import prepare_mlx_data as prep


def load_jsonl(path: Path) -> list[dict]:
    rows = []
    with path.open() as f:
        for line in f:
            line = line.strip()
            if line:
                rows.append(json.loads(line))
    return rows


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--sft", required=True)
    ap.add_argument("--holdout", required=True, help="Go-exported holdout JSONL (not in golden)")
    ap.add_argument("--golden", required=True, help="blocked exam prompts")
    ap.add_argument("--out", required=True)
    ap.add_argument("--upsample2", type=int, default=5)
    ap.add_argument("--seed", type=int, default=13)
    args = ap.parse_args()

    blocked = {r["prompt"] for r in load_jsonl(Path(args.golden))}
    sft = [r for r in load_jsonl(Path(args.sft)) if r.get("prompt") not in blocked]
    holdout = [r for r in load_jsonl(Path(args.holdout)) if r.get("prompt") not in blocked]
    leaked_holdout = len(load_jsonl(Path(args.holdout))) - len(holdout)

    high = [r for r in sft if r.get("decision") == "2"] + [r for r in holdout if r.get("decision") == "2"]
    rest = [r for r in sft if r.get("decision") != "2"]
    # keep holdout non-2 if any
    rest += [r for r in holdout if r.get("decision") != "2"]

    rng = random.Random(args.seed)
    mixed = rest[:]
    for _ in range(args.upsample2):
        mixed.extend(high)
    rng.shuffle(mixed)

    # Final safety: drop any residual blocked prompts
    mixed = [r for r in mixed if r.get("prompt") not in blocked]
    n_valid = max(1, int(len(mixed) * 0.05))
    valid, train = mixed[:n_valid], mixed[n_valid:]
    out = Path(args.out)
    out.mkdir(parents=True, exist_ok=True)

    def write(name: str, data: list[dict]) -> None:
        with (out / name).open("w") as f:
            for row in data:
                f.write(json.dumps(prep.to_messages(row), ensure_ascii=False) + "\n")

    write("train.jsonl", train)
    write("valid.jsonl", valid)
    meta = {
        "train_rows": len(train),
        "valid_rows": len(valid),
        "blocked_golden_prompts": len(blocked),
        "clean_sft": len(sft),
        "holdout_kept": len(holdout),
        "holdout_dropped_overlap": leaked_holdout,
        "upsample2": args.upsample2,
        "high_pool": len(high),
        "note": "Clean train: no golden prompts. Holdout synth is exam-disjoint High knowledge.",
    }
    (out / "meta.json").write_text(json.dumps(meta, indent=2) + "\n")
    # Verify zero overlap
    train_prompts = set()
    for name in ("train.jsonl", "valid.jsonl"):
        # messages[1] is user prompt
        for line in (out / name).open():
            msgs = json.loads(line)["messages"]
            user = next(m["content"] for m in msgs if m["role"] == "user")
            if user in blocked:
                raise SystemExit("BUG: golden prompt leaked into " + name)
            train_prompts.add(user)
    meta["unique_user_prompts"] = len(train_prompts)
    (out / "meta.json").write_text(json.dumps(meta, indent=2) + "\n")
    print(json.dumps(meta))


if __name__ == "__main__":
    main()
