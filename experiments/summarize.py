#!/usr/bin/env python3
"""Turn the rows from experiments/sukima.py into the README's tables.

experiments/summarize.py results/sukima.jsonl [more.jsonl ...]

Throughput and latency are medians over the reps without the profiler. The
thread times are medians over the reps with it, divided by the length of its
window and by the requests served in that window.
"""
import json
import statistics
import sys
from collections import defaultdict


def main():
    groups = defaultdict(list)
    for path in sys.argv[1:]:
        with open(path) as f:
            for line in f:
                r = json.loads(line)
                groups[r["runtime"], r["workers"], r["threads"], r["policy"]].append(r)

    median = statistics.median
    print("| runtime | workers x threads | idle threads | req/s (runs) | p99 ms | req/s while profiled |")
    print("|---|---|---|---|---|---|")
    for (runtime, workers, threads, policy), rows in groups.items():
        cells = []
        for profiled in (False, True):
            rps = [r["rps"] for r in rows if r["profiled"] == profiled]
            cells.append(f"{median(rps):.0f} ({min(rps):.0f} to {max(rps):.0f})" if rps else "-")
        plain = [r["p99_ms"] for r in rows if not r["profiled"]] or [r["p99_ms"] for r in rows]
        print(f"| {runtime} | {workers} x {threads} | {policy} | {cells[0]} | {median(plain):.0f} | {cells[1]} |")

    print()
    print("| runtime | workers x threads | idle threads | CPUs busy | threads waiting for a CPU | "
          "CPU ms per request | voluntary switches/s | preemptions/s |")
    print("|---|---|---|---|---|---|---|---|")
    for (runtime, workers, threads, policy), rows in groups.items():
        traced = [r for r in rows if r["profiled"]]
        if not traced:
            continue

        def per_window(key):
            return median(r["profile"][key] / r["profile"]["window_s"] for r in traced)

        cost = median(1000 * r["profile"]["on_cpu_s"] / (r["rps"] * r["profile"]["window_s"]) for r in traced)
        print(f"| {runtime} | {workers} x {threads} | {policy} | {per_window('on_cpu_s'):.2f} "
              f"| {per_window('waiting_for_cpu_s'):.2f} | {cost:.1f} | {per_window('voluntary_switches'):,.0f} "
              f"| {per_window('preemptions'):,.0f} |")

    dropped = sum(r["profile"]["dropped"] for rows in groups.values() for r in rows if r["profiled"])
    print(f"\nthreads dropped by the profiler, all runs: {dropped}")


if __name__ == "__main__":
    main()
