//go:build unix

package terminal

import (
	"strings"
	"testing"
	"time"
)

func TestTerminalReportsAgentStateAndPassesTheSequenceThrough(t *testing.T) {
	requirePTY(t)
	rec := newRecorder()
	m := NewManager(rec)
	if err := m.Start("t1", Options{Cwd: t.TempDir(), Shell: "/bin/sh"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Write("t1", []byte(`printf '\033]6977;state=working\007hello\033]6977;state=waiting\033\\'`+"\n")); err != nil {
		t.Fatal(err)
	}
	nextState(t, rec, "working")
	nextState(t, rec, "waiting")
	// The screen gets exactly what the program printed, sequences included.
	deadline := time.Now().Add(5 * time.Second)
	want := "\x1b]6977;state=working\x07hello\x1b]6977;state=waiting\x1b\\"
	for !strings.Contains(rec.output(), want) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(rec.output(), want) {
		t.Errorf("output %q lost or changed the sequences", rec.output())
	}
	_ = m.Write("t1", []byte("exit\n"))
	waitExit(t, rec)
}

// A hook is a child of the agent CLI with its output captured, so it cannot
// print its sequence to stdout: it opens the controlling terminal. This runs
// such a command the way Claude Code spawns one (same session and process group,
// stdout and stderr piped) and checks the scanner sees what it wrote to /dev/tty.
func TestHookWritesToTheControllingTerminal(t *testing.T) {
	requirePTY(t)
	rec := newRecorder()
	m := NewManager(rec)
	if err := m.Start("t1", Options{Cwd: t.TempDir(), Shell: "/bin/sh"}); err != nil {
		t.Fatal(err)
	}
	defer m.Close("t1")
	hook := `sh -c 'printf "\033]6977;state=waiting\007" > /dev/tty' </dev/null 2>&1 | cat > /dev/null`
	if err := m.Write("t1", []byte(hook+"\n")); err != nil {
		t.Fatal(err)
	}
	nextState(t, rec, "waiting")
	if strings.Contains(rec.output(), "no such device") || strings.Contains(rec.output(), "Device not configured") {
		t.Errorf("the hook could not open /dev/tty: %q", rec.output())
	}
}

func TestAgentGoesIdleWhenTheProgramLeaves(t *testing.T) {
	requirePTY(t)
	rec := newRecorder()
	m := NewManager(rec)
	if err := m.Start("t1", Options{Cwd: t.TempDir(), Shell: "/bin/sh", Args: []string{"-i"}}); err != nil {
		t.Fatal(err)
	}
	defer m.Close("t1")
	nextTitle(t, rec, func(i Info) bool { return i.Command == "" })
	// The "agent" reports working, then runs on for a while and exits.
	if err := m.Write("t1", []byte(`printf '\033]6977;state=working\007'; sleep 1`+"\n")); err != nil {
		t.Fatal(err)
	}
	nextState(t, rec, "working")
	nextTitle(t, rec, func(i Info) bool { return i.Command != "" })
	nextState(t, rec, "idle")
}

func TestTerminalWithoutAnAgentReportsNothing(t *testing.T) {
	requirePTY(t)
	rec := newRecorder()
	m := NewManager(rec)
	if err := m.Start("t1", Options{Cwd: t.TempDir(), Shell: "/bin/sh", Args: []string{"-i"}}); err != nil {
		t.Fatal(err)
	}
	defer m.Close("t1")
	nextTitle(t, rec, func(i Info) bool { return i.Command == "" })
	if err := m.Write("t1", []byte("sleep 1\n")); err != nil {
		t.Fatal(err)
	}
	nextTitle(t, rec, func(i Info) bool { return i.Command != "" })
	nextTitle(t, rec, func(i Info) bool { return i.Command == "" })
	select {
	case s := <-rec.states:
		t.Errorf("a terminal that runs no agent reported %q", s)
	default:
	}
}
