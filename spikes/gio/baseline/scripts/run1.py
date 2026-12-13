#!/usr/bin/env python3
"""One B1/B2 measurement run on Linux (adapts docs/BENCHMARK.md).

usage: run1.py [--settle 30] -- command args...   (env FLINT_CONFIG_DIR etc. inherited)

Starts a private Xvfb 1920x1080x24 (no window manager), starts the command on
it, and polls the X server's top-level window list every ~2 ms (XQueryTree +
XGetWindowAttributes through ctypes, no subprocesses) until a window is viewable
(mapped) and at least 300x200: that time since Popen() is B1. After the settle
time it sums PSS and RSS (from /proc/<pid>/smaps_rollup) over the command's
whole process tree (WebKitGTK's WebKitWebProcess/WebKitNetworkProcess are its
children on Linux) plus any WebKit* process not in the tree: B2.
Prints one JSON line. (Gio shell only: BASELINE_T0_NS is set, and the shell prints FIRSTFRAME <seconds> when its first frame is on screen.)
"""
import ctypes, ctypes.util, json, os, signal, subprocess, sys, time, tempfile, shutil

def parse():
    a = sys.argv[1:]
    settle = 30.0
    if a and a[0] == "--settle":
        settle = float(a[1]); a = a[2:]
    if a and a[0] == "--":
        a = a[1:]
    return settle, a

class Attr(ctypes.Structure):
    _fields_ = [("x", ctypes.c_int), ("y", ctypes.c_int), ("width", ctypes.c_int), ("height", ctypes.c_int),
                ("border_width", ctypes.c_int), ("depth", ctypes.c_int), ("visual", ctypes.c_void_p),
                ("root", ctypes.c_ulong), ("cls", ctypes.c_int), ("bit_gravity", ctypes.c_int),
                ("win_gravity", ctypes.c_int), ("backing_store", ctypes.c_int),
                ("backing_planes", ctypes.c_ulong), ("backing_pixel", ctypes.c_ulong),
                ("save_under", ctypes.c_int), ("colormap", ctypes.c_ulong), ("map_installed", ctypes.c_int),
                ("map_state", ctypes.c_int), ("all_event_masks", ctypes.c_long),
                ("your_event_mask", ctypes.c_long), ("do_not_propagate_mask", ctypes.c_long),
                ("override_redirect", ctypes.c_int), ("screen", ctypes.c_void_p)]

def open_x(display):
    x = ctypes.CDLL(ctypes.util.find_library("X11"))
    x.XOpenDisplay.restype = ctypes.c_void_p
    x.XOpenDisplay.argtypes = [ctypes.c_char_p]
    x.XDefaultRootWindow.restype = ctypes.c_ulong
    x.XDefaultRootWindow.argtypes = [ctypes.c_void_p]
    x.XQueryTree.argtypes = [ctypes.c_void_p, ctypes.c_ulong, ctypes.POINTER(ctypes.c_ulong), ctypes.POINTER(ctypes.c_ulong),
                             ctypes.POINTER(ctypes.POINTER(ctypes.c_ulong)), ctypes.POINTER(ctypes.c_uint)]
    x.XGetWindowAttributes.argtypes = [ctypes.c_void_p, ctypes.c_ulong, ctypes.POINTER(Attr)]
    x.XFree.argtypes = [ctypes.c_void_p]
    for _ in range(500):
        d = x.XOpenDisplay(display.encode())
        if d:
            return x, d
        time.sleep(0.01)
    raise SystemExit("cannot open display " + display)

def big_window(x, d, root):
    r = ctypes.c_ulong(); p = ctypes.c_ulong(); ch = ctypes.POINTER(ctypes.c_ulong)(); n = ctypes.c_uint()
    if not x.XQueryTree(d, root, ctypes.byref(r), ctypes.byref(p), ctypes.byref(ch), ctypes.byref(n)):
        return None
    found = None
    for i in range(n.value):
        a = Attr()
        if x.XGetWindowAttributes(d, ch[i], ctypes.byref(a)) and a.map_state == 2 and a.width >= 300 and a.height >= 200:
            found = (a.width, a.height); break
    if ch:
        x.XFree(ch)
    return found

def tree(pid):
    kids = {}
    for e in os.listdir("/proc"):
        if e.isdigit():
            try:
                f = open(f"/proc/{e}/stat").read()
                ppid = int(f[f.rindex(")") + 2:].split()[1])
                kids.setdefault(ppid, []).append(int(e))
            except Exception:
                pass
    out, todo = [], [pid]
    while todo:
        q = todo.pop(); out.append(q); todo += kids.get(q, [])
    return out

def webkit_procs():
    r = []
    for e in os.listdir("/proc"):
        if e.isdigit():
            try:
                if "WebKit" in open(f"/proc/{e}/comm").read():
                    r.append(int(e))
            except Exception:
                pass
    return r

def mem(pids):
    pss = rss = 0; names = {}
    for p in pids:
        try:
            nm = open(f"/proc/{p}/comm").read().strip()
            d = {}
            for l in open(f"/proc/{p}/smaps_rollup"):
                k, _, v = l.partition(":")
                if k in ("Pss", "Rss"):
                    d[k] = int(v.split()[0])
            pss += d.get("Pss", 0); rss += d.get("Rss", 0)
            names[nm] = names.get(nm, 0) + d.get("Pss", 0)
        except Exception:
            pass
    return pss, rss, names

def main():
    settle, cmd = parse()
    tmp = tempfile.mkdtemp(prefix="b1-")
    env = dict(os.environ)
    env["XDG_RUNTIME_DIR"] = tmp; os.chmod(tmp, 0o700)
    disp = ":%d" % (200 + os.getpid() % 700)
    xv = subprocess.Popen(["Xvfb", disp, "-screen", "0", "1920x1080x24", "-nolisten", "tcp"],
                          stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        x, d = open_x(disp)
        root = x.XDefaultRootWindow(d)
        env["DISPLAY"] = disp
        env.setdefault("LIBGL_ALWAYS_SOFTWARE", "1")
        t0 = time.monotonic()
        env["BASELINE_T0_NS"] = str(time.time_ns())  # the Gio shell reports when its first frame was presented, relative to this
        pr = subprocess.Popen(cmd, env=env, start_new_session=True,
                              stdout=open(tmp + "/out.log", "w"), stderr=subprocess.STDOUT)
        before = set(webkit_procs())
        win = None
        while time.monotonic() - t0 < 60:
            win = big_window(x, d, root)
            if win:
                break
            time.sleep(0.002)
        if not win:
            print(json.dumps({"error": "no window", "log": open(tmp + "/out.log").read()[-500:]})); return
        b1 = time.monotonic() - t0
        time.sleep(settle)
        ff = None
        for l in open(tmp + "/out.log"):
            if l.startswith("FIRSTFRAME "):
                ff = float(l.split()[1])
        pids = tree(pr.pid)
        extra = [p for p in webkit_procs() if p not in pids and p not in before]
        pss, rss, names = mem(pids + extra)
        print(json.dumps({"b1_s": round(b1, 4), "first_frame_s": ff, "win": win, "pss_mib": round(pss / 1024, 1),
                          "rss_mib": round(rss / 1024, 1), "nproc": len(pids) + len(extra),
                          "by_proc_pss_mib": {k: round(v / 1024, 1) for k, v in sorted(names.items(), key=lambda kv: -kv[1])}}))
        for p in tree(pr.pid):
            try: os.kill(p, signal.SIGTERM)
            except Exception: pass
        try: pr.wait(10)
        except Exception:
            for p in tree(pr.pid):
                try: os.kill(p, signal.SIGKILL)
                except Exception: pass
    finally:
        xv.terminate(); xv.wait()
        # dbus-daemons started by dbus-launch live in the private runtime dir session; clean up leftovers
        shutil.rmtree(tmp, ignore_errors=True)

main()
