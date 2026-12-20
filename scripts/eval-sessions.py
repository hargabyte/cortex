"""Summarize paired coding sessions from local, anonymized JSON lines."""
import argparse
import json
import math
from pathlib import Path
from statistics import median

METRICS = ("seconds", "tokens", "calls", "files_read")
ARMS = ("baseline", "cortex")
SAVINGS = {"calls": 30, "files_read": 25, "tokens": 20, "seconds": 15}
MIN_PAIRS = 10


def summarize(lines):
    pairs = {}
    for i, line in enumerate(lines, 1):
        r = json.loads(line)
        key = (r["agent"], r["task"])
        arm = r["arm"]
        if (not all(isinstance(s, str) and s.strip() for s in key)
                or arm not in ARMS or arm in pairs.get(key, {})
                or any(type(r[k]) is not bool for k in ("passed", "cx_before_search"))
                or any(type(r[k]) not in (int, float) or r[k] < 0 or not math.isfinite(r[k])
                       for k in METRICS)
                or any(type(r[k]) is not int for k in METRICS[1:])):
            raise ValueError(f"invalid or duplicate session on line {i}")
        pairs.setdefault(key, {})[arm] = r
    if not pairs or any(len(p) != 2 for p in pairs.values()):
        raise ValueError("expected complete baseline and cortex pairs")
    report = {}
    for agent in sorted({key[0] for key in pairs}):
        group = [p for (name, _), p in pairs.items() if name == agent]
        passed = [p for p in group if all(r["passed"] for r in p.values())]
        result = {"pairs": len(group), "both_passed": len(passed)}
        for arm in ARMS:
            result[arm] = {k: sum(p[arm][k] for p in group)
                           for k in ("passed", "cx_before_search")}
        result["early_use_percent"] = {
            arm: round(100 * result[arm]["cx_before_search"] / len(group), 1)
            for arm in ARMS
        }
        if passed:
            # Compute paired changes before aggregation. Keep zero-cost
            # baselines for absolute differences, never divide by zero.
            pct = {}
            counts = {}
            for metric in METRICS:
                savings = [100 * (1 - p["cortex"][metric] / p["baseline"][metric])
                           for p in passed if p["baseline"][metric] > 0]
                pct[metric] = round(median(savings), 2) if savings else None
                counts[metric] = len(savings)
            result["median_savings_percent"] = pct
            result["usable_pairs"] = counts
            if min(counts.values()) >= MIN_PAIRS:
                result["targets_met"] = {
                    "adoption": result["early_use_percent"]["cortex"] >= 90,
                    "completion": result["cortex"]["passed"] >= result["baseline"]["passed"],
                    **{k: pct[k] >= target for k, target in SAVINGS.items()}
                }
            result["median_delta_cortex_minus_baseline"] = {
                k: median(p["cortex"][k] - p["baseline"][k] for p in passed)
                for k in METRICS
            }
        if "targets_met" not in result:
            result["assessment"] = "insufficient paired evidence"
        report[agent] = result
    return report


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("sessions", type=Path)
    args = parser.parse_args()
    with args.sessions.open(encoding="utf8") as stream:
        print(json.dumps(summarize(stream), indent=2))
