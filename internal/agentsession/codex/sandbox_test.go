//go:build !windows

package codex

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"flint/internal/agentsession"
	"flint/internal/agentsession/confinetest"
)

func TestInnerSandbox(t *testing.T) {
	tests := []struct {
		goos              string
		confined          bool
		sandbox, approval string
	}{
		{"linux", false, "workspace-write", "on-request"},
		{"linux", true, "workspace-write", "on-request"},
		{"darwin", false, "workspace-write", "on-request"},
		{"darwin", true, "danger-full-access", "untrusted"},
	}
	for _, tt := range tests {
		s, a := innerSandbox(tt.goos, tt.confined, "workspace-write", "on-request")
		if s != tt.sandbox || a != tt.approval {
			t.Errorf("%s confined=%v: %s %s", tt.goos, tt.confined, s, a)
		}
	}
}

// A confined chat's app-server starts through the confiner, on Start and
// on Resume; on macOS its thread has Codex's own sandbox switched off and
// asks before commands.
func TestStartConfined(t *testing.T) {
	for _, tt := range []struct {
		fixture string
		resume  bool
		goos    string
	}{
		{"text_two_turns.jsonl", false, "linux"},
		{"resume.jsonl", true, "linux"},
		{"text_two_turns.jsonl", false, "darwin"},
	} {
		t.Run(tt.fixture+"/"+tt.goos, func(t *testing.T) {
			old := goos
			goos = tt.goos
			t.Cleanup(func() { goos = old })
			h := newHarness(t, tt.fixture, nil)
			w := confinetest.New(t)
			ctx, cancel := context.WithTimeout(agentsession.WithEnv(agentsession.WithConfiner(context.Background(), w.Confiner()), []string{"FLINT_PORT=20010"}), 20*time.Second)
			defer cancel()
			var err error
			if tt.resume {
				_, err = h.d.Resume(ctx, h.cwd, "thr-old", h.rec.sink)
			} else {
				_, err = h.d.Start(ctx, h.cwd, h.rec.sink)
			}
			if err != nil {
				t.Fatal(err)
			}
			runs := w.Runs()
			if !slices.Contains(w.Env, "FLINT_PORT=20010") {
				t.Error("the variables of the chat are not in the agent's environment")
			}
			if len(runs) != 1 || runs[0][1] != h.d.opts.Binary || !slices.Contains(runs[0], "app-server") {
				t.Fatalf("the wrapper ran %q", runs)
			}
			log := h.clientLog(t)
			darwin := strings.Contains(log, `"sandbox":"danger-full-access"`) && strings.Contains(log, `"approvalPolicy":"untrusted"`)
			if darwin != (tt.goos == "darwin") {
				t.Errorf("goos %s: client log\n%s", tt.goos, log)
			}
		})
	}
}

func TestSandboxHome(t *testing.T) {
	env := map[string]string{"CODEX_HOME": "/x/codex"}
	h := SandboxHome("/home/me", func(k string) string { return env[k] })
	if h.Root != "/x/codex" || h.Env != "CODEX_HOME" || !slices.Contains(h.Data, "sessions") || slices.Contains(h.Data, "config.toml") || !slices.Equal(h.Login, []string{"auth.json"}) {
		t.Errorf("%+v", h)
	}
	if h := SandboxHome("/home/me", func(string) string { return "" }); h.Root != "/home/me/.codex" {
		t.Errorf("default root %s", h.Root)
	}
}

func TestSandboxNetwork(t *testing.T) {
	var nh agentsession.NetworkHosts = New(Options{})
	hosts, env := nh.SandboxNetwork()
	if !slices.Equal(hosts, []string{"api.openai.com", "auth.openai.com", "chatgpt.com"}) || len(env) != 0 {
		t.Errorf("hosts %v, env %v", hosts, env)
	}
}
