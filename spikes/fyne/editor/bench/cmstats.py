#!/usr/bin/env python3
"""Median and worst across runs of the CodeMirror baseline (bench/cm.sh)."""
import glob, json, os, sys
d = os.path.join(os.path.dirname(os.path.abspath(__file__)), 'results')
def pct(v, p):
    v = sorted(v); i = max(0, min(len(v) - 1, int(len(v) * p / 100 + 0.5) - 1)); return v[i]
for mode in ['open', 'type-end', 'type-mid', 'cursors', 'scroll-wheel', 'scroll-page']:
    runs = []
    for f in sorted(glob.glob(os.path.join(d, f'cm-{mode}-*.log'))):
        for l in open(f):
            if l.startswith('CMRESULT '):
                runs.append(json.loads(l[9:]))
    if not runs: continue
    if mode == 'open':
        v = [r['open'] for r in runs]
        print(f'cm {mode:12s} runs={len(runs)} median {pct(v,50):6.1f} worst {max(v):6.1f} ms  all {[round(x,1) for x in v]}')
        continue
    p50 = [pct(r['samples'], 50) for r in runs if r.get('samples')]
    p95 = [pct(r['samples'], 95) for r in runs if r.get('samples')]
    print(f'cm {mode:12s} runs={len(p50)} p50 median {pct(p50,50):6.2f} worst {max(p50):6.2f} | p95 median {pct(p95,50):6.2f} worst {max(p95):6.2f} ms  (n/run={len(runs[0]["samples"])})')
