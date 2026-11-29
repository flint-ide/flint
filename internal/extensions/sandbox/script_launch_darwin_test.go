package sandbox

import (
	"os"
	"path/filepath"
	"testing"
)

// A script step with sandboxNetwork "loopback" on macOS: the computer's
// localhost only, and the step's own TMPDIR.
func TestScriptStepLoopbackOnDarwin(t *testing.T) {
	s := Probe()
	if !s.Available {
		t.Skipf("no sandbox on this system: %s", s.Reason)
	}
	s.Loopback, s.LoopbackReason = ProbeLoopback()
	pl := newScriptPlace(t)
	private, err := os.MkdirTemp("/private/tmp", "flint-step-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(private)
	p, err := BuildScript(ScriptRequest{
		GOOS: "darwin", Home: pl.home, ConfigDir: pl.config,
		Worktree: pl.worktree, PrivateTemp: private, Loopback: true,
		Resolve: filepath.EvalSymlinks, ReadDir: DirNames,
	})
	if err != nil {
		t.Fatal(err)
	}
	ops := []op{{"echo", "127.0.0.1:0"}, {"tcp", "192.0.2.1:80"}, {"tmpdir", ""}, {"read", pl.key}}
	results := tryAllEnv(t, place{program: pl.program}, p, s, []string{"TMPDIR=" + private}, ops...)
	expect(t, ops, results, "ok", "operation not permitted", "ok", "operation not permitted")
}
