#!/usr/bin/env python3
"""B3 runner for Flint. usage: b3-flint.py REPS INTERVAL_MS NAME:STEP_PX:MAXSTEPS... -- flint-probe-binary project
STEP_PX 0 means "spread MAXSTEPS steps over the whole list". The probe expands the whole tree once, then repeats each
variant REPS times (the first is the warm-up and is dropped from the summary); each variant's repetitions run under one hold of the shared
benchmark lock (env B3_LOCK, default none), the tree expansion does not. Prints a JSON summary.
The probe build is Flint's scratch copy with scripts/flint-b3.js in dist/ and a small asset-handler wrapper (REPORT.md)."""
import fcntl, json, os, shutil, signal, subprocess, sys, tempfile, time
a = sys.argv[1:]; sep = a.index("--")
reps, interval = int(a[0]), float(a[1])
variants = [dict(name=s.split(":")[0], step_px=float(s.split(":")[1]), maxsteps=int(s.split(":")[2])) for s in a[2:sep]]
cmd = a[sep + 1:]
tmp = tempfile.mkdtemp(); os.chmod(tmp, 0o700)
prof = tempfile.mkdtemp(); open(prof + "/state.json", "w").write('{"toolCheckShown": true}')
out = tempfile.mkdtemp()
disp = ":%d" % (200 + os.getpid() % 700)
xv = subprocess.Popen(["Xvfb", disp, "-screen", "0", "1920x1080x24", "-nolisten", "tcp"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
time.sleep(1)
env = dict(os.environ, DISPLAY=disp, XDG_RUNTIME_DIR=tmp, FLINT_CONFIG_DIR=prof, LIBGL_ALWAYS_SOFTWARE="1", B3_OUT=out,
           B3_CFG=json.dumps({"variants": variants, "reps": reps, "interval_ms": interval}))
pr = subprocess.Popen(cmd, env=env, start_new_session=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
lockpath = os.environ.get("B3_LOCK"); lock = None
def lines(name):
    p = out + "/" + name
    return open(p).read().splitlines() if os.path.exists(p) else []
results = []; readies = 0; want = reps * len(variants); t = time.time()
while len(results) < want and time.time() - t < float(os.environ.get("B3_TIMEOUT", "3600")):
    time.sleep(0.3)
    if sum(1 for l in lines("log") if "ready" in l) > readies and not os.path.exists(out + "/go"):
        # one lock hold per variant (all its repetitions): waiting for the lock before each one would take hours on a shared machine
        if lockpath and lock is None:
            lock = open(lockpath, "a"); fcntl.flock(lock, fcntl.LOCK_EX)
        readies += 1
        open(out + "/go", "w").close()
    r = lines("result")
    if len(r) > len(results):
        results = [json.loads(x) for x in r]
        if os.path.exists(out + "/go"): os.remove(out + "/go")
        if lock and len(results) % reps == 0: lock.close(); lock = None
log = lines("log")
try: os.killpg(pr.pid, signal.SIGTERM)
except Exception: pass
time.sleep(1); xv.terminate()
for d in (prof, out): shutil.rmtree(d, ignore_errors=True)
def summ(g):
    g = sorted(g); q = lambda p: g[int(p * (len(g) - 1))]
    return {"n": len(g), "p50": round(q(.5), 2), "p95": round(q(.95), 2), "p99": round(q(.99), 2), "max": round(g[-1], 2), "over_16_7ms": sum(1 for x in g if x > 16.7), "over_20ms": sum(1 for x in g if x > 20)}
rows = []
for r in results:
    rows.append({"variant": r["variant"], "rep": r["rep"], "rows": r["rows"], "steps": r["steps"], "step_px": round(r["step_px"], 1),
                 "elapsed_s": round(r["elapsed_s"], 2), "raf_gaps_ms": summ(r["raf_gaps_ms"]), "idle_gaps_ms": summ(r["idle_gaps_ms"])})
print(json.dumps({"runs": rows, "complete": len(results) == want}))
