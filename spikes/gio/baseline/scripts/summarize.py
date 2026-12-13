#!/usr/bin/env python3
"""Median / worst of the measured runs (run 0 is the warm-up) of b1b2.sh and b3.sh output.
usage: summarize.py B1B2.jsonl [B3_OUT_DIR]"""
import glob, json, os, statistics as st, sys
def mw(v, worst=max): return f"{st.median(v):.3g} / {worst(v):.3g}"
rows = [json.loads(l) for l in open(sys.argv[1])]
for app in sorted({r["app"] for r in rows}):
    rs = [r["r"] for r in rows if r["app"] == app and r["run"] > 0 and "b1_s" in r["r"]]
    if not rs: continue
    print(f"{app}: n={len(rs)}  B1 s (median/worst) {mw([r['b1_s'] for r in rs])}  PSS MiB {mw([r['pss_mib'] for r in rs])}  RSS MiB {mw([r['rss_mib'] for r in rs])}  procs {rs[0]['nproc']}")
    print("   PSS by process (last run):", rs[-1]["by_proc_pss_mib"])
if len(sys.argv) > 2:
    for f in sorted(glob.glob(sys.argv[2] + "/gio-*.jsonl")):
        rs = []
        for l in open(f):
            if l.startswith("{"):
                try: rs.append(json.loads(l))
                except Exception: pass
        rs = rs[1:]
        if not rs: continue
        g = lambda k, s="p95": [r[k][s] for r in rs if k in r]
        line = f"{os.path.basename(f)[4:-6]}: n={len(rs)} rows={rs[0]['rows']} frames {mw([r['frames'] for r in rs], min)}"
        for k, lab in (("frame_cost_ms", "frame cost"), ("e_frame_ms", "e.Frame"), ("layout_ms", "layout"), ("frame_gap_ms", "gap"), ("input_to_present_ms", "input->present")):
            if g(k): line += f" | {lab} p50 {mw(g(k,'p50'))} p95 {mw(g(k))} max {mw(g(k,'max'))} >16ms {mw(g(k,'over_16ms'))}"
        if "ms_per_step" in rs[0]: line += f" | ms/step {mw([r['ms_per_step'] for r in rs])}"
        line += f" | final first row {sorted({r['final_first_row'] for r in rs})}"
        print(line)
