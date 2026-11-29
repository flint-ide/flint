//go:build unix

package terminal

import (
	"strings"
	"testing"
)

func TestTitleFollowsForegroundCommand(t *testing.T) {
	requirePTY(t)
	rec := newRecorder()
	m := NewManager(rec)
	dir := t.TempDir()
	if err := m.Start("t3", Options{Cwd: dir, Shell: "/bin/sh", Args: []string{"-i"}}); err != nil {
		t.Fatal(err)
	}
	defer m.Close("t3")
	idle := nextTitle(t, rec, func(i Info) bool { return i.Command == "" })
	if !strings.HasSuffix(idle.Cwd, strings.TrimPrefix(dir, "/private")) {
		t.Errorf("cwd %q, want %q", idle.Cwd, dir)
	}
	if err := m.Write("t3", []byte("sleep 1\n")); err != nil {
		t.Fatal(err)
	}
	if got := nextTitle(t, rec, func(i Info) bool { return i.Command != "" }); got.Command != "sleep 1" {
		t.Errorf("command %q, want %q", got.Command, "sleep 1")
	}
	nextTitle(t, rec, func(i Info) bool { return i.Command == "" })
}
