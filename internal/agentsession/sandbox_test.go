package agentsession

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestConfine(t *testing.T) {
	argv, env := []string{"/bin/agent", "-p"}, []string{"A=1"}
	wrap := func(argv, env []string) ([]string, []string, error) {
		return append([]string{"/launcher"}, argv...), append(env, "SPEC=x"), nil
	}
	tests := []struct {
		name     string
		c        Confiner
		argv     []string
		wantArgv []string
		wantEnv  []string
		err      bool
	}{
		{name: "no confiner: unchanged", argv: argv, wantArgv: argv, wantEnv: env},
		{name: "confined", c: wrap, argv: argv, wantArgv: []string{"/launcher", "/bin/agent", "-p"}, wantEnv: []string{"A=1", "SPEC=x"}},
		{name: "the confiner fails", c: func([]string, []string) ([]string, []string, error) { return nil, nil, errors.New("no sandbox") }, argv: argv, err: true},
		{name: "the confiner returns nothing", c: func([]string, []string) ([]string, []string, error) { return nil, nil, nil }, argv: argv, err: true},
		{name: "nothing to run", c: wrap, err: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := WithConfiner(context.Background(), tt.c)
			if Confined(ctx) != (tt.c != nil) {
				t.Errorf("Confined = %v", Confined(ctx))
			}
			gotArgv, gotEnv, err := Confine(ctx, tt.argv, env)
			if tt.err {
				if err == nil {
					t.Fatalf("Confine = %q, want an error", gotArgv)
				}
				return
			}
			if err != nil || !slices.Equal(gotArgv, tt.wantArgv) || !slices.Equal(gotEnv, tt.wantEnv) {
				t.Errorf("Confine = %q, %q, %v", gotArgv, gotEnv, err)
			}
			if !slices.Equal(argv, []string{"/bin/agent", "-p"}) || !slices.Equal(env, []string{"A=1"}) {
				t.Errorf("Confine changed its input: %q %q", argv, env)
			}
		})
	}
}

func TestRefuseConfiner(t *testing.T) {
	if err := RefuseConfiner(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	ctx := WithConfiner(context.Background(), func(a, e []string) ([]string, []string, error) { return a, e, nil })
	if err := RefuseConfiner(ctx, "x"); !errors.Is(err, ErrNoSandbox) {
		t.Fatalf("err = %v", err)
	}
}

// A private folder links the user's configuration, copies the seeds once,
// gives the engine its own data and returns the login files to grant.
func TestPrivateHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no sandbox on Windows")
	}
	root := t.TempDir()
	for _, f := range []string{"settings.json", ".credentials.json", "CLAUDE.md"} {
		if err := os.WriteFile(filepath.Join(root, f), []byte(f), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{"hooks", "projects", "shell-snapshots"} {
		if err := os.Mkdir(filepath.Join(root, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	seed := filepath.Join(t.TempDir(), ".claude.json")
	if err := os.WriteFile(seed, []byte(`{"a":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	h := EngineHome{
		Name: "claude", Env: "CLAUDE_CONFIG_DIR", Root: root,
		Data: []string{"projects", "shell-snapshots"}, Login: []string{".credentials.json"},
		Seed: map[string]string{".claude.json": seed},
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "agent", "claude")
	login, err := PrivateHome(h, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(login, []string{filepath.Join(root, ".credentials.json")}) {
		t.Errorf("login %v", login)
	}
	for _, name := range []string{"settings.json", "CLAUDE.md", "hooks", ".credentials.json"} {
		if target, err := os.Readlink(filepath.Join(dir, name)); err != nil || target != filepath.Join(root, name) {
			t.Errorf("%s: %q %v", name, target, err)
		}
	}
	for _, name := range []string{"projects", "shell-snapshots"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("data %s is shared with the user's folder: %v", name, err)
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, ".claude.json")); err != nil || string(b) != `{"a":1}` || isLink(filepath.Join(dir, ".claude.json")) {
		t.Errorf("seed: %q %v", b, err)
	}
	// Again: what the chat changed stays, new configuration is linked.
	if err := os.WriteFile(filepath.Join(dir, ".claude.json"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "agents.md"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := PrivateHome(h, dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".claude.json")); string(b) != "mine" {
		t.Errorf("seed copied again: %q", b)
	}
	if !isLink(filepath.Join(dir, "agents.md")) {
		t.Error("new configuration not linked")
	}
	// A part of the path the agent turned into a link elsewhere is refused.
	elsewhere := t.TempDir()
	if err := os.RemoveAll(filepath.Join(base, "agent")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(base, "agent")); err != nil {
		t.Fatal(err)
	}
	if _, err := PrivateHome(h, dir); err == nil {
		t.Error("a linked parent was accepted")
	}
	// A missing user folder gives an empty private one.
	h.Root = filepath.Join(base, "missing")
	if login, err := PrivateHome(h, filepath.Join(base, "fresh")); err != nil || len(login) != 0 {
		t.Errorf("missing root: %v %v", login, err)
	}
	if _, err := PrivateHome(EngineHome{Root: "relative"}, dir); err == nil {
		t.Error("relative root accepted")
	}
}

func TestSetEnv(t *testing.T) {
	got := SetEnv([]string{"A=1", "CLAUDE_CONFIG_DIR=/u", "CLAUDE_CONFIG_DIRX=2"}, "CLAUDE_CONFIG_DIR", "/p")
	if !slices.Equal(got, []string{"A=1", "CLAUDE_CONFIG_DIRX=2", "CLAUDE_CONFIG_DIR=/p"}) {
		t.Errorf("%q", got)
	}
}
