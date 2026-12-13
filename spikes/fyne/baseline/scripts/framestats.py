#!/usr/bin/env python3
"""Summarize a FYNE_FRAMELOG file (lines: unix_ns_start duration_us) written by the instrumented Fyne.
usage: framestats.py LOG [start_ns [end_ns]]   Prints JSON: per-frame paint time and the gap between frame starts (ms)."""
import json, sys
rows = [tuple(map(int, l.split())) for l in open(sys.argv[1]) if l.strip()]
if len(sys.argv) > 2:
    rows = [r for r in rows if r[0] >= int(sys.argv[2])]
if len(sys.argv) > 3:
    rows = [r for r in rows if r[0] <= int(sys.argv[3])]
def q(v, p): v = sorted(v); return v[int(p * (len(v) - 1))]
def st(v): return {"n": len(v), "p50": round(q(v, .5), 2), "p95": round(q(v, .95), 2), "p99": round(q(v, .99), 2), "max": round(max(v), 2), "over_16ms": sum(1 for x in v if x > 16)}
dur = [r[1] / 1000 for r in rows]
gaps = [(rows[i][0] - rows[i - 1][0]) / 1e6 for i in range(1, len(rows))]
print(json.dumps({"paint_ms": st(dur), "start_gap_ms": st(gaps)}))
