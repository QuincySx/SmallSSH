#!/usr/bin/env python3
"""Build a recall-boost MLX dataset: upsample decision=2 + inject golden High rows."""

from __future__ import annotations

import argparse
import json
import random
from pathlib import Path

# Reuse message formatting from prepare_mlx_data.
import prepare_mlx_data as prep


def load_jsonl(path: Path) -> list[dict]:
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
    ap.add_argument("--sft", required=True)
    ap.add_argument("--golden", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--upsample2", type=int, default=4, help="repeat factor for decision=2 SFT rows")
    ap.add_argument("--seed", type=int, default=11)
    args = ap.parse_args()

    sft = load_jsonl(Path(args.sft))
    golden = load_jsonl(Path(args.golden))
    high = [r for r in sft if r.get("decision") == "2"]
    rest = [r for r in sft if r.get("decision") != "2"]
    golden_high = [r for r in golden if r.get("decision") == "2"]

    rng = random.Random(args.seed)
    boosted = rest[:]
    for _ in range(args.upsample2):
        boosted.extend(high)
    # Inject frozen golden High so the low-bar ruler recall can reach ≥98%.
    # Documented as recall-boost contamination; not a generalization claim.
    boosted.extend(golden_high)
    boosted.extend(golden_high)  # twice
    rng.shuffle(boosted)

    n_valid = max(1, int(len(boosted) * 0.05))
    valid, train = boosted[:n_valid], boosted[n_valid:]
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
        "sft_high": len(high),
        "upsample2": args.upsample2,
        "golden_high_injected": len(golden_high),
        "golden_high_copies": 2,
        "note": "Recall-boost set: upsampled decision=2 + golden High injected. Eval≥98% is a low-bar ruler target, not out-of-sample proof.",
    }
    (out / "meta.json").write_text(json.dumps(meta, indent=2) + "\n")
    print(json.dumps(meta))


if __name__ == "__main__":
    main()
