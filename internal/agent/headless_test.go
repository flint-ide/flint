package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"flint/internal/extensions/sandbox"
)

// The test binary doubles as the agent CLI: started with FLINT_FAKE_AGENT=1 it
// prints what it was started with as JSON, so the same tests run on every
// system, with no shell script (docs/design/windows.md).
const fakeAgentEnv = "FLINT_FAKE_AGENT"

func TestMain(m *testing.M) {
	// On Windows agents run only when the user allowed them; these tests start
	// fake agents, so they install that choice (no-op elsewhere).
	sandbox.SetUnconfinedPolicy(func(sandbox.Kind) bool { return true })
	if os.Getenv(fakeAgentEnv) == "1" {
		in, _ := io.ReadAll(os.Stdin)
		cwd, _ := os.Getwd()
		out, _ := json.Marshal(map[string]any{"args": os.Args[1:], "stdin": string(in), "cwd": cwd})
		fmt.Println(string(out))
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type fakeRun struct {
	Args  []string `json:"args"`
	Stdin string   `json:"stdin"`
	Cwd   string   `json:"cwd"`
}

// Where agents may run (Windows: the switch is on), a headless run finds the
// CLI by its path, starts it in the folder with every argument intact, and
// returns its answer.
func TestHeadlessStartsTheAgent(t *testing.T) {
	old := checkUnconfined
	checkUnconfined = func() error { return nil }
	t.Cleanup(func() { checkUnconfined = old })
	t.Setenv(fakeAgentEnv, "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const prompt = `fix "it's" 100% & more | (done) ^ !x`
	for _, tc := range []struct {
		name      string
		kind      Kind
		wantArg   string // an argument the CLI must receive intact
		wantStdin string
	}{
		{"claude", Claude, prompt, "the diff"},
		{"codex", Codex, "exec", prompt + "\n\nthe diff"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Headless(context.Background(), tc.kind, Config{Path: exe}, dir, prompt, "the diff", "", false)
			if err != nil {
				t.Fatal(err)
			}
			var run fakeRun
			if err := json.Unmarshal([]byte(got), &run); err != nil {
				t.Fatalf("the answer is not the fake's output: %q", got)
			}
			if !slices.Contains(run.Args, tc.wantArg) {
				t.Errorf("args %q lack %q", run.Args, tc.wantArg)
			}
			if run.Stdin != tc.wantStdin {
				t.Errorf("stdin %q, want %q", run.Stdin, tc.wantStdin)
			}
			if fi, err := os.Stat(run.Cwd); err != nil || !os.SameFile(mustStat(t, dir), fi) {
				t.Errorf("ran in %q, want %q", run.Cwd, dir)
			}
		})
	}
}

func mustStat(t *testing.T, p string) os.FileInfo {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi
}
