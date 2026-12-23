package instructions

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"flint/internal/cli"
	"flint/internal/feature/featuretest"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fixture opens the folder "app" of a repository that has more in it.
func fixture(t *testing.T) (*API, string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	write(t, filepath.Join(repo, "docs", "guide.md"), "")
	write(t, filepath.Join(repo, "AGENTS.md"), "`docs/not-open.md`\n")
	write(t, filepath.Join(repo, "app", "CLAUDE.md"), "`docs/guide.md`\n`docs/old.md`\n")
	write(t, filepath.Join(repo, "app", "web", "main.ts"), "")
	h := featuretest.New(context.Background())
	h.SetRoots(filepath.Join(repo, "app"), filepath.Join(repo, "app", "web"))
	h.SetUntrusted(repo) // reading is all it does
	return &API{host: h}, repo
}

func TestCheck(t *testing.T) {
	a, repo := fixture(t)
	claude := filepath.Join(repo, "app", "CLAUDE.md")
	// The text is the editor's, not the disk's.
	got, err := a.Check(claude, "`docs/unsaved.md`")
	if err != nil || len(got) != 1 || got[0].Text != "docs/unsaved.md" {
		t.Errorf("Check = %+v, %v", got, err)
	}
	for _, p := range []string{filepath.Join(repo, "AGENTS.md"), filepath.Join(repo, "docs", "guide.md")} {
		if got, err := a.Check(p, "`docs/old.md`"); err != nil || len(got) != 0 {
			t.Errorf("Check(%s) = %+v, %v", p, got, err)
		}
	}
}

func TestCommand(t *testing.T) {
	a, repo := fixture(t)
	run := func(args ...string) (cli.Result, error) {
		return a.commands()[0].Run(context.Background(), cli.NewCall(filepath.Join(repo, "app"), args, nil))
	}
	for _, args := range [][]string{nil, {"CLAUDE.md"}} {
		res, err := run(args...)
		if err != nil {
			t.Fatal(err)
		}
		r := res.JSON.(Report)
		if len(r.Files) != 1 || len(r.Files[0].Findings) != 1 || !strings.Contains(res.Text, "CLAUDE.md:2") || strings.Contains(res.Text, "not-open") {
			t.Errorf("%q:\n%s", args, res.Text)
		}
	}
	for arg, want := range map[string]string{"../AGENTS.md": "not inside an open folder", "../docs/guide.md": "agent instructions Flint knows"} {
		if _, err := run(arg); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", arg, err)
		}
	}
	write(t, filepath.Join(repo, "app", "CLAUDE.md"), "`docs/guide.md`\n")
	if res, err := run(); err != nil || !strings.Contains(res.Text, "Nothing missing in 1 instruction file.") {
		t.Errorf("%q, %v", res.Text, err)
	}
}
