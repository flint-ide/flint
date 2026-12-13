#!/usr/bin/env python3
"""B3 with REAL input: wheel events through the X server (XTEST), not programmatic scrolling.

usage: xwheel.py STEPS CLICKS_PER_STEP INTERVAL_MS -- gio-baseline [flags] project
Starts a private Xvfb 1920x1080x24 (no window manager, so the window is at 0,0), starts the shell with
-xinput, waits for READY (tree fully expanded), puts the pointer over the tree and sends
CLICKS_PER_STEP button-5 clicks (Gio's X11 backend scrolls 10 px on the press and 10 px on the release: 20 px per click) every INTERVAL_MS, STEPS times.
The shell records every frame while it scrolls and prints its JSON; this prints that line.
"""
import ctypes, ctypes.util, os, subprocess, sys, tempfile, shutil, time

steps, clicks, interval = int(sys.argv[1]), int(sys.argv[2]), float(sys.argv[3]) / 1000
cmd = sys.argv[sys.argv.index("--") + 1:]
tmp = tempfile.mkdtemp(prefix="xw-")
os.chmod(tmp, 0o700)
env = dict(os.environ, XDG_RUNTIME_DIR=tmp, LIBGL_ALWAYS_SOFTWARE="1")
disp = ":%d" % (300 + os.getpid() % 600)
xv = subprocess.Popen(["Xvfb", disp, "-screen", "0", "1920x1080x24", "-nolisten", "tcp"],
                      stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
try:
    x = ctypes.CDLL(ctypes.util.find_library("X11")); t = ctypes.CDLL(ctypes.util.find_library("Xtst"))
    x.XOpenDisplay.restype = ctypes.c_void_p; x.XOpenDisplay.argtypes = [ctypes.c_char_p]
    d = None
    for _ in range(500):
        d = x.XOpenDisplay(disp.encode())
        if d: break
        time.sleep(0.01)
    env["DISPLAY"] = disp
    pr = subprocess.Popen(cmd, env=env, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True)
    assert pr.stdout.readline().strip() == "READY"
    x.XFlush.argtypes = [ctypes.c_void_p]
    t.XTestFakeMotionEvent.argtypes = [ctypes.c_void_p, ctypes.c_int, ctypes.c_int, ctypes.c_int, ctypes.c_ulong]
    t.XTestFakeButtonEvent.argtypes = [ctypes.c_void_p, ctypes.c_uint, ctypes.c_int, ctypes.c_ulong]
    t.XTestFakeMotionEvent(d, 0, 150, 300, 0); x.XFlush(d); time.sleep(0.3)
    nxt = time.monotonic()
    for _ in range(steps):
        for _ in range(clicks):
            t.XTestFakeButtonEvent(d, 5, 1, 0); t.XTestFakeButtonEvent(d, 5, 0, 0)
        x.XFlush(d)
        nxt += interval
        s = nxt - time.monotonic()
        if s > 0: time.sleep(s)
    print(pr.stdout.readline().strip())
    pr.wait(10)
finally:
    xv.terminate(); xv.wait(); shutil.rmtree(tmp, ignore_errors=True)
