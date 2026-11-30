#!/usr/bin/env python3
"""Validate growth test logs and emit aggregate-only CSV."""
import csv
import json
import sys
from pathlib import Path


def main():
    if len(sys.argv) < 3:
        raise SystemExit("usage: summarize_operational_growth.py LOG [LOG ...] OUT.csv")
    rows = []
    for run, name in enumerate(sys.argv[1:-1], 1):
        lines = Path(name).read_text().rstrip().splitlines()
        last = lines[-1] if lines else ""
        passed = last == "PASS" or last.startswith(("ok ", "ok\t"))
        if not passed or any("--- FAIL:" in line for line in lines):
            raise SystemExit(f"failed/incomplete run: {name}")
        snapshots = [json.loads(line.split("GROWTH_ROW ", 1)[1])
                     for line in lines if "GROWTH_ROW " in line]
        summaries = [json.loads(line.split("GROWTH_SUMMARY ", 1)[1])
                     for line in lines if "GROWTH_SUMMARY " in line]
        if [s["checkpoint_saves"] for s in snapshots] != [100, 1000, 5000]:
            raise SystemExit(f"missing checkpoints: {name}")
        if len(summaries) != 1 or any(summaries[0].get(k) != v for k, v in {
                "committed_saves": 5000, "actual_native_optimize_calls": 5000,
                "expired_leases": 100}.items()):
            raise SystemExit(f"operation count mismatch: {name}")
        for snapshot in snapshots:
            n = snapshot["checkpoint_saves"]
            operations = snapshot["operations"]
            if list(operations) != ["nesting_operations"]:
                raise SystemExit(f"missing ordinary operation statistics: {name}")
            data = operations["nesting_operations"]
            counts = {row["State"]: row["Count"] for row in data["states"]}
            if counts != {"completed": n, "failed": n // 50}:
                raise SystemExit(f"terminal state mismatch: {name}/{n}")
            common = {k: v for k, v in snapshot.items() if k != "operations"}
            rows.append({"run": run, "table": "nesting_operations", **common,
                         **{k: v for k, v in data.items() if k != "states"}, **counts})
        print(f"run {run}: 5000 completed operations, 100 expired leases: PASS")
    with Path(sys.argv[-1]).open("w", newline="") as out:
        writer = csv.DictWriter(out, fieldnames=list(rows[0]))
        writer.writeheader()
        writer.writerows(rows)
    print(f"wrote {len(rows)} aggregate table snapshots")


if __name__ == "__main__":
    main()
