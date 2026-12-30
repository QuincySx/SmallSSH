#!/usr/bin/env python3
"""Convert SmallSSH system1 SFT JSONL into mlx_lm chat JSONL (train/valid)."""

from __future__ import annotations

import argparse
import json
import random
from pathlib import Path


SYSTEM = (
    "You are SmallSSH System1 (system1/v1). "
    "Reply with a single ASCII decision digit 0|1|2|3 as the first character. "
    "If the decision is not 0, optionally add a second line: "
    "p=<patterns> c=<correctness> ref=<H1,H2> | <brief>≤25 Chinese chars."
)


def assistant_text(row: dict) -> str:
    decision = str(row.get("decision", "")).strip()
    if decision not in {"0", "1", "2", "3"}:
        raise ValueError(f"bad decision in {row.get('id')}: {decision!r}")
    if decision == "0":
        return "0"
    patterns = ",".join(row.get("patterns") or [])
    correctness = ",".join(row.get("correctness") or [])
    refs = ",".join(f"H{n}" for n in (row.get("related_steps") or []) if isinstance(n, int) and n > 0)
    brief = (row.get("brief") or "").strip()
    meta = f"p={patterns} c={correctness} ref={refs}"
    if brief:
        return f"{decision}\n{meta} | {brief}"
    return f"{decision}\n{meta}"


def to_messages(row: dict) -> dict:
    prompt = row.get("prompt") or ""
    if not prompt.strip():
        raise ValueError(f"missing prompt for {row.get('id')}")
    return {
        "messages": [
            {"role": "system", "content": SYSTEM},
            {"role": "user", "content": prompt},
            {"role": "assistant", "content": assistant_text(row)},
        ]
    }


def load_rows(path: Path) -> list[dict]:
    rows = []
    with path.open() as f:
        for line in f:
            line = line.strip()
            if not line:
                continue
            rows.append(json.loads(line))
    return rows


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--sft", required=True, help="system1 sft.jsonl")
    ap.add_argument("--out", required=True, help="directory for train.jsonl/valid.jsonl")
    ap.add_argument("--valid-ratio", type=float, default=0.05)
    ap.add_argument("--limit", type=int, default=0, help="optional cap for smoke runs")
    ap.add_argument("--seed", type=int, default=7)
    args = ap.parse_args()

    rows = load_rows(Path(args.sft))
    random.Random(args.seed).shuffle(rows)
    if args.limit > 0:
        rows = rows[: args.limit]
    if len(rows) < 10:
        raise SystemExit(f"need ≥10 rows, got {len(rows)}")

    n_valid = max(1, int(len(rows) * args.valid_ratio))
    valid = rows[:n_valid]
    train = rows[n_valid:]
    out = Path(args.out)
    out.mkdir(parents=True, exist_ok=True)

    def write(name: str, data: list[dict]) -> None:
        path = out / name
        with path.open("w") as f:
            for row in data:
                f.write(json.dumps(to_messages(row), ensure_ascii=False) + "\n")

    write("train.jsonl", train)
    write("valid.jsonl", valid)
    meta = {
        "source_sft": str(Path(args.sft).resolve()),
        "train_rows": len(train),
        "valid_rows": len(valid),
        "limit": args.limit,
        "note": "Labels may still be provisional heuristic tags; replace with teacher labels for shipping.",
    }
    (out / "meta.json").write_text(json.dumps(meta, indent=2) + "\n")
    print(json.dumps(meta))


if __name__ == "__main__":
    main()
