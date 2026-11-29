package host

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"flint/internal/extensions/sandbox"
)

// Where the system refuses to run agents, workflows and extension programs
// (Windows today), an extension's program does not start; the extension
// itself stays installed, so its declarative contributions still load.
func TestProgramNotStartedWhereRefused(t *testing.T) {
	f := setup(t, nil)
	refusal := errors.New("no programs here")
	old := checkUnconfined
	checkUnconfined = func() error { return refusal }
	t.Cleanup(func() { checkUnconfined = old })

	if err := f.exec(t, "status", nil); err == nil || !strings.Contains(err.Error(), refusal.Error()) {
		t.Errorf("Execute error = %v, want the refusal", err)
	}
	if got := len(f.h.List()); got != 1 {
		t.Errorf("List has %d extensions, want the installed one", got)
	}
	if s := f.state(); s == StateRunning {
		t.Errorf("state = %s: the program is running", s)
	}
}

// Allowed to run without a sandbox (Windows), a program starts even where
// extensions.requireSandbox would refuse it; the card says so and names the
// setting that is not enforced. Everywhere else the switch changes nothing.
func TestProgramRunsUnconfinedWhenAllowed(t *testing.T) {
	require := func(o *Options) { o.RequireSandbox = func() bool { return true } }
	none := func() sandbox.Support { return sandbox.Support{Reason: "Flint has no sandbox for Windows"} }

	// The system's own check (Windows: the switch) is not what this tests.
	oldCheck := checkUnconfined
	checkUnconfined = func() error { return nil }
	t.Cleanup(func() { checkUnconfined = oldCheck })

	// Not allowed: refused as it is with requireSandbox.
	f := setupSandboxed(t, `{}`, func(o *Options) { require(o); o.Sandbox = none })
	if err := f.exec(t, "status", nil); err == nil || !strings.Contains(err.Error(), "only runs sandboxed extensions") {
		t.Fatalf("not allowed: %v", err)
	}

	old := unconfinedExt
	unconfinedExt = func() bool { return true }
	t.Cleanup(func() { unconfinedExt = old })

	f = setupSandboxed(t, `{}`, func(o *Options) { require(o); o.Sandbox = none })
	if err := f.exec(t, "status", nil); err != nil {
		t.Fatalf("allowed: %v", err)
	}
	in := f.h.List()[0].Sandbox
	if in.Summary != UnconfinedSummary || in.Refused || !slices.ContainsFunc(in.Details, func(s string) bool { return strings.Contains(s, "extensions.requireSandbox is on") }) {
		t.Errorf("info = %+v", in)
	}
	if !strings.Contains(f.log(t), "not sandboxed: Flint has no sandbox for Windows") {
		t.Errorf("log:\n%s", f.log(t))
	}
	// Without requireSandbox the card still says so, and names nothing.
	f = setupSandboxed(t, `{}`, func(o *Options) { o.Sandbox = none })
	if err := f.exec(t, "status", nil); err != nil {
		t.Fatal(err)
	}
	in = f.h.List()[0].Sandbox
	if in.Summary != UnconfinedSummary || slices.ContainsFunc(in.Details, func(s string) bool { return strings.Contains(s, "requireSandbox") }) {
		t.Errorf("info = %+v", in)
	}
}

func TestEnvKeepPerSystem(t *testing.T) {
	win := envKeep("windows")
	for _, want := range []string{"Path", "PATHEXT", "SystemRoot", "ComSpec", "USERPROFILE", "APPDATA", "TEMP", "ProgramFiles(x86)"} {
		if !slices.Contains(win, want) {
			t.Errorf("the Windows list lacks %s", want)
		}
	}
	for _, bad := range []string{"HOME", "SHELL", "GITHUB_TOKEN"} {
		if slices.Contains(win, bad) {
			t.Errorf("the Windows list has %s", bad)
		}
	}
	for _, goos := range []string{"linux", "darwin"} {
		got := envKeep(goos)
		if !slices.Contains(got, "PATH") || !slices.Contains(got, "HOME") || slices.Contains(got, "SystemRoot") {
			t.Errorf("%s: %v", goos, got)
		}
	}
}
