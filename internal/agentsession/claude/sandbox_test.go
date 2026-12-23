//go:build !windows

package claude

import (
	"context"
	"slices"
	"testing"
	"time"

	"flint/internal/agentsession"
	"flint/internal/agentsession/confinetest"
)

// A confined chat's CLI starts through the confiner, on Start and on
// Resume, with the arguments it would have had; an unconfined one doesn't.
func TestStartConfined(t *testing.T) {
	for _, resume := range []bool{false, true} {
		opts, _ := fakeOptions(t, "text")
		d := New(opts)
		w := confinetest.New(t)
		ctx, cancel := context.WithTimeout(agentsession.WithEnv(agentsession.WithConfiner(context.Background(), w.Confiner()), []string{"FLINT_PORT=20010"}), 10*time.Second)
		var info agentsession.SessionInfo
		var err error
		if resume {
			info, err = d.Resume(ctx, newWorkspace(t), "11111111-2222-3333-4444-555555555555", (&recorder{}).sink)
		} else {
			info, err = d.Start(ctx, newWorkspace(t), (&recorder{}).sink)
		}
		cancel()
		// The fake CLI knows no --resume and exits: what matters is that
		// it was started through the wrapper.
		if err != nil && !resume {
			t.Fatalf("start: %v", err)
		}
		_ = d.Stop(info.ID)
		_ = d.Close()
		runs := w.Runs()
		if !slices.Contains(w.Env, "FLINT_PORT=20010") {
			t.Error("the variables of the chat are not in the agent's environment")
		}
		if len(runs) != 1 || runs[0][1] != opts.Binary || !slices.Contains(runs[0], "--input-format") || slices.Contains(runs[0], "--resume") != resume {
			t.Errorf("resume %v: the wrapper ran %q", resume, runs)
		}
	}
	opts, _ := fakeOptions(t, "text")
	d := New(opts)
	t.Cleanup(func() { _ = d.Close() })
	w := confinetest.New(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := d.Start(ctx, newWorkspace(t), (&recorder{}).sink); err != nil {
		t.Fatal(err)
	}
	if runs := w.Runs(); len(runs) != 0 {
		t.Errorf("an unconfined chat went through the wrapper: %q", runs)
	}
}

func TestSandboxHome(t *testing.T) {
	env := map[string]string{}
	get := func(k string) string { return env[k] }
	h := SandboxHome("/home/me", get)
	if h.Root != "/home/me/.claude" || h.Env != "CLAUDE_CONFIG_DIR" || h.Seed[".claude.json"] != "/home/me/.claude.json" {
		t.Errorf("%+v", h)
	}
	// What unconfined chats source or resume from is the chat's own.
	for _, data := range []string{"projects", "shell-snapshots", "session-env", "file-history", "todos"} {
		if !slices.Contains(h.Data, data) {
			t.Errorf("%s is not private", data)
		}
	}
	for _, conf := range []string{"settings.json", "hooks", "agents", "commands", "plugins", "skills", "CLAUDE.md", ".credentials.json"} {
		if slices.Contains(h.Data, conf) {
			t.Errorf("configuration %s is data", conf)
		}
	}
	if !slices.Equal(h.Login, []string{".credentials.json"}) {
		t.Errorf("login %v", h.Login)
	}
	env["CLAUDE_CONFIG_DIR"] = "/cfg/claude"
	if h := SandboxHome("/home/me", get); h.Root != "/cfg/claude" || h.Seed[".claude.json"] != "/cfg/claude/.claude.json" {
		t.Errorf("%+v", h)
	}
	env["CLAUDE_CONFIG_DIR"] = "relative"
	if h := SandboxHome("/home/me", get); h.Root != "/home/me/.claude" {
		t.Errorf("relative CLAUDE_CONFIG_DIR: %s", h.Root)
	}
}

func TestSandboxNetwork(t *testing.T) {
	var nh agentsession.NetworkHosts = New(Options{})
	hosts, env := nh.SandboxNetwork()
	for _, want := range []string{"api.anthropic.com", "console.anthropic.com", "platform.claude.com", "claude.ai"} {
		if !slices.Contains(hosts, want) {
			t.Errorf("hosts %v lack %s", hosts, want)
		}
	}
	if !slices.Equal(env, []string{"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1"}) {
		t.Errorf("env = %v", env)
	}
}
