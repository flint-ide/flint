"""Runs the project's own pytest with Flint's reporter, inside coverage.py when asked.

Nothing is written into the project: its configuration is read as usual, and the
coverage data, the report and pytest's cache go to the folder Flint names.
"""
import glob
import importlib.util
import json
import os
import sys

RUN = json.loads(os.environ.pop("FLINT_TEST_RUN"))
# As with `python -m pytest`: the project's folder first, not this file's.
sys.path[0] = os.getcwd()

# Flint shows at most 64 KiB of a test's output, and reads lines of up to 1 MiB.
MAX_ERROR = 64 << 10


def send(message):
    """One result as a line of JSON marked with a record separator (jsresults.go)."""
    if len(message.get("error") or "") > MAX_ERROR:
        message["error"] = message["error"][:MAX_ERROR] + "\n… (truncated)"
    sys.stdout.write("\x1e" + json.dumps({k: v for k, v in message.items() if v is not None}) + "\n")
    sys.stdout.flush()


def path_of(nodeid):
    """The names after the file in tests/test_a.py::TestA::test_b[a::b]."""
    names, bracket, params = nodeid.partition("::")[2].partition("[")
    path = names.split("::")
    path[-1] += bracket + params
    return path


class Reporter:
    def __init__(self):
        self.root = os.getcwd()
        self.file = None
        self.failed = False
        self.reports = []

    def pytest_configure(self, config):
        self.root = str(config.rootpath)

    def enter(self, nodeid):
        file = os.path.join(self.root, nodeid.partition("::")[0])
        if file != self.file:
            self.leave()
            self.file, self.failed = file, False
            send({"kind": "file", "file": file})

    def leave(self):
        if self.file:
            send({"kind": "done", "file": self.file, "status": "failed" if self.failed else "passed"})
        self.file = None

    def own_line(self, report):
        """Where in the project it failed, else where the test is."""
        for entry in reversed(getattr(getattr(report.longrepr, "reprtraceback", None), "reprentries", [])):
            at = getattr(entry, "reprfileloc", None)
            path = os.path.join(self.root, at.path) if at else ""
            if at and path.startswith(self.root + os.sep) and "site-packages" not in path:
                return {"file": path, "line": at.lineno}
        file, line = (getattr(report, "location", None) or (None, None))[:2]
        return {"file": os.path.join(self.root, file), "line": line + 1} if file and line is not None else None

    def pytest_collectreport(self, report):
        if report.failed:
            self.enter(report.nodeid)
            self.failed = True
            send({"kind": "done", "file": self.file, "status": "failed", "error": report.longreprtext, "at": self.own_line(report)})
            self.file = None

    def pytest_runtest_logstart(self, nodeid):
        self.enter(nodeid)
        self.reports = []

    def pytest_runtest_logreport(self, report):
        self.reports.append(report)

    def pytest_runtest_logfinish(self, nodeid):
        failed = [r for r in self.reports if r.failed]
        skipped = [r for r in self.reports if r.skipped]
        self.failed = self.failed or bool(failed)
        shown = (failed or skipped or self.reports)[:1]
        send({
            "kind": "case", "file": self.file, "path": path_of(nodeid),
            "status": "failed" if failed else "skipped" if skipped else "passed",
            "ms": sum(r.duration for r in self.reports) * 1000,
            "error": "\n\n".join(r.longreprtext for r in failed) or None,
            "note": skipped[0].longrepr[2] if skipped and isinstance(skipped[0].longrepr, tuple) else None,
            "at": self.own_line(shown[0]) if shown else None,
        })

    def pytest_sessionfinish(self):
        self.leave()


def run_tests():
    import pytest

    args = list(RUN["args"])
    if RUN["coverage"]:
        args += ["-o", "cache_dir=" + os.path.join(RUN["coverage"], "pytest_cache")]
        if not os.environ.get("PYTEST_DISABLE_PLUGIN_AUTOLOAD"):
            # Coverage is measured around pytest, in this one process: the project's own
            # options for it would write their reports into the project.
            args += ["--no-cov"] if importlib.util.find_spec("pytest_cov") else []
            args += ["-n0"] if importlib.util.find_spec("xdist") else []
    return int(pytest.main(args, plugins=[Reporter()]))


def elsewhere(files):
    """The files whose namesake in another checkout was imported instead (an editable install of it)."""
    root = os.getcwd() + os.sep
    loaded = {os.path.realpath(f) for f in (getattr(m, "__file__", None) for m in list(sys.modules.values())) if f}
    tails = {f: f[len(root):] for f in files if f.startswith(root)}
    return [f for f, tail in tails.items() if f not in loaded and any(m.endswith(os.sep + tail) for m in loaded)]


def covered(test):
    import coverage

    sys.dont_write_bytecode = True
    folder = RUN["coverage"]
    cov = coverage.Coverage(data_file=os.path.join(folder, ".coverage"))
    cov.set_option("run:relative_files", False)

    def option(name):
        try:
            return cov.get_option(name)
        except coverage.CoverageException:
            return None  # this version doesn't know it

    chosen = any(option("run:" + o) for o in ("source", "source_pkgs", "source_dirs", "include"))
    if not chosen:
        cov.set_option("run:source", ["."])
    cov.start()
    try:
        code = test()
    finally:
        cov.stop()
        cov.save()
    if glob.glob(os.path.join(glob.escape(folder), ".coverage.*")):  # the project measures several processes
        cov.combine()

    foreign = elsewhere(RUN["changed"])
    if foreign:
        print(f"\nThe tests imported {os.path.relpath(foreign[0])} from another checkout, so this one was not measured. "
              "Install the project from this folder (or set pytest's pythonpath) to cover it.")
    data = cov.get_data()
    omit = option("run:omit") or []
    missing = set(RUN["changed"]) - {os.path.realpath(f) for f in data.measured_files()} - set(foreign)
    if not chosen and data:
        from fnmatch import fnmatch

        # A changed file nothing imported has no test; coverage.py would leave it out.
        data.touch_files(f for f in missing if not any(fnmatch(f, os.path.abspath(p) if p[0] not in "*?" else p) for p in omit))
    try:
        cov.lcov_report(outfile=os.path.join(folder, "lcov.info"), ignore_errors=True, omit=(option("report:omit") or []) + omit + foreign)
    except coverage.CoverageException as err:
        print(f"\ncoverage.py: {err}")
    return code


def checked(test):
    """The tests' exit code, or Flint's own when they ran another checkout's code."""
    code = test()
    foreign = elsewhere(RUN["changed"])
    if foreign:
        print(f"\nThe tests imported {os.path.relpath(foreign[0])} from another checkout.")
    return RUN["elsewhere"] if foreign else code


sys.exit(covered(run_tests) if RUN["coverage"] else checked(run_tests) if RUN.get("elsewhere") else run_tests())
