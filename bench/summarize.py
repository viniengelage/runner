"""Prints the median of each tool and scenario from a run.sh results file."""
import json, statistics, sys
from collections import defaultdict

rows = [json.loads(l) for l in open(sys.argv[1]) if l.strip()]
by = defaultdict(list)
for r in rows:
    by[(r["scenario"], r["tool"])].append(r)

def med(rs, k):
    return statistics.median(r[k] for r in rs)

for scenario, cols, keys in [
    ("enqueue", "jobs/s", ["per_sec"]),
    ("drain", "jobs/s", ["per_sec"]),
    ("latency", "p50 ms | p95 ms | p99 ms", ["p50_ms", "p95_ms", "p99_ms"]),
]:
    tools = sorted((t for s, t in by if s == scenario), key=lambda t: -med(by[(scenario, t)], keys[0]) if scenario != "latency" else med(by[(scenario, t)], keys[0]))
    if not tools:
        continue
    print(f"\n### {scenario}\n\n| tool | {cols} | runs |\n|---|{'---|' * len(keys)}---|")
    for t in tools:
        rs = by[(scenario, t)]
        vals = " | ".join(f"{med(rs, k):,.0f}" if k == "per_sec" else f"{med(rs, k):.1f}" for k in keys)
        print(f"| {t} | {vals} | {len(rs)} |")
