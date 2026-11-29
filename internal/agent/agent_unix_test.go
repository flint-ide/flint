//go:build !windows

package agent

import (
	"os/exec"
	"strings"
	"testing"
)

// Typed agents (a command line for a shell) are refused on Windows, so these
// tests, about Unix shell quoting, run where they exist.

func TestShellQuoteRoundTrip(t *testing.T) {
	for _, s := range []string{"plain", "it's here", `"$HOME" && rm -rf / ; echo $(x)`, "multi\nline", ""} {
		out, err := exec.Command("/bin/sh", "-c", "printf %s "+ShellQuote(s)).Output()
		if err != nil {
			t.Fatal(err)
		}
		if string(out) != s {
			t.Errorf("quoted %q came back as %q", s, out)
		}
	}
}

func TestInteractiveCommand(t *testing.T) {
	cmd, err := InteractiveCommand(Claude, Config{}, "fix it's conflicts", false)
	if err != nil {
		t.Fatal(err)
	}
	if cmd != `claude 'fix it'\''s conflicts'` {
		t.Errorf("command = %s", cmd)
	}
	if _, err := InteractiveCommand("vim", Config{}, "x", false); err == nil {
		t.Error("unknown agent must be rejected")
	}
}

func TestInteractiveCommandWithConfig(t *testing.T) {
	cfg := Config{Path: "/opt/my tools/claude", Model: "opus", Args: []string{"--add-dir", "/tmp/notes"}}
	cmd, err := InteractiveCommand(Claude, cfg, "go", false)
	if err != nil {
		t.Fatal(err)
	}
	// The prompt precedes the extra arguments: --add-dir takes several values.
	if want := `'/opt/my tools/claude' '--model' 'opus' 'go' '--add-dir' '/tmp/notes'`; cmd != want {
		t.Errorf("command = %s, want %s", cmd, want)
	}
	restricted, err := InteractiveCommand(Claude, cfg, "go", true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(restricted, "--add-dir") {
		t.Errorf("Restricted Mode kept the extra arguments: %s", restricted)
	}
	if _, err := InteractiveCommand(Claude, Config{Args: []string{"--resume"}}, "go", false); err == nil {
		t.Error("reserved flag accepted")
	}
	if _, err := InteractiveCommand(Claude, Config{Path: "bin/claude"}, "go", false); err == nil {
		t.Error("relative path accepted")
	}
}
