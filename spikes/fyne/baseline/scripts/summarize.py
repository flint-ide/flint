#!/usr/bin/env python3
"""Summarize the outputs of b1b2.sh and b3.sh: median and worst of the measured runs (run 0 is the warm-up).
usage: summarize.py B1B2.jsonl [B3_OUT_DIR]"""
import glob, json, os, statistics as st, sys
def mw(v, worst=max): return f"{st.median(v):.3g} / {worst(v):.3g}"
rows = [json.loads(l) for l in open(sys.argv[1])]
for app in ("flint", "fyne"):
    rs = [r["r"] for r in rows if r["app"] == app and r["run"] > 0 and "b1_s" in r["r"]]
    if not rs: continue
    print(f"{app}: n={len(rs)}  B1 s (median/worst) {mw([r['b1_s'] for r in rs])}  PSS MiB {mw([r['pss_mib'] for r in rs])}  RSS MiB {mw([r['rss_mib'] for r in rs])}  procs {rs[0]['nproc']}")
    print("   PSS by process (last run):", rs[-1]["by_proc_pss_mib"])
if len(sys.argv) > 2:
    d = sys.argv[2]
    for f in sorted(glob.glob(d + "/fyne-*.jsonl")):
        rs = []
        for l in open(f):
            if l.startswith("{"):
                try: rs.append(json.loads(l))
                except Exception: pass
        rs = rs[1:]  # warm-up
        if not rs: continue
        g = lambda k, f2: [f2(r) for r in rs]
        pt = [r["frames"]["paint_ms"]["p95"] for r in rs]; tk = [r["scroll"]["tick_gaps_ms"]["p95"] for r in rs]
        el = [r["scroll"]["elapsed_s"] / r["scroll"]["steps"] * 1000 for r in rs]
        mx = [r["frames"]["paint_ms"]["max"] for r in rs]; ov = [r["frames"]["paint_ms"]["over_16ms"] / r["frames"]["paint_ms"]["n"] * 100 for r in rs]
        print(f"{os.path.basename(f)[:-6]}: n={len(rs)} paint p95 ms {mw(pt)}  paint max {mw(mx)}  paint>16ms % {mw(ov)}  loop-tick gap p95 ms {mw(tk)}  ms per scroll step {mw(el)}")
    if os.path.exists(d + "/flint.json"):
        j = json.load(open(d + "/flint.json"))
        for v in sorted({r["variant"] for r in j["runs"]}):
            rs = [r for r in j["runs"] if r["variant"] == v and r["rep"] > 0]
            p95 = [r["raf_gaps_ms"]["p95"] for r in rs]; p50 = [r["raf_gaps_ms"]["p50"] for r in rs]
            fps = [r["raf_gaps_ms"]["n"] / r["elapsed_s"] for r in rs]; ip = [r["idle_gaps_ms"]["p95"] for r in rs]; ip50 = [r["idle_gaps_ms"]["p50"] for r in rs]
            print(f"flint {v}: n={len(rs)} rAF gap p50 ms {mw(p50)}  p95 ms {mw(p95)}  frames/s {mw(fps, min)}  | idle control rAF gap p50 {mw(ip50)} p95 {mw(ip)}  rows={rs[0]['rows']} steps={rs[0]['steps']}")
