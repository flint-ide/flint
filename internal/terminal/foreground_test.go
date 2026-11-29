package terminal

import (
	"testing"

	"flint/internal/conpty"
)

func TestForegroundOf(t *testing.T) {
	const shell = 100
	tests := []struct {
		name  string
		procs []conpty.Proc
		want  int
	}{
		{"none", nil, 0},
		{"only the shell", []conpty.Proc{{PID: 100, PPID: 1, Exe: "pwsh.exe", Start: 1}}, 0},
		{"console host is not a command", []conpty.Proc{
			{PID: 100, PPID: 1, Exe: "pwsh.exe", Start: 1},
			{PID: 101, PPID: 100, Exe: "conhost.exe", Start: 2},
			{PID: 102, PPID: 100, Exe: "openconsole.exe", Start: 3},
		}, 0},
		{"a command", []conpty.Proc{
			{PID: 100, PPID: 1, Exe: "pwsh.exe", Start: 1},
			{PID: 150, PPID: 100, Exe: "ping.exe", Start: 5},
		}, 150},
		{"the newest child wins", []conpty.Proc{
			{PID: 100, PPID: 1, Exe: "pwsh.exe", Start: 1},
			{PID: 150, PPID: 100, Exe: "a.exe", Start: 5},
			{PID: 120, PPID: 100, Exe: "b.exe", Start: 9},
		}, 120},
		{"a grandchild is not the foreground", []conpty.Proc{
			{PID: 100, PPID: 1, Exe: "pwsh.exe", Start: 1},
			{PID: 150, PPID: 100, Exe: "npm.cmd", Start: 5},
			{PID: 160, PPID: 150, Exe: "node.exe", Start: 6},
		}, 150},
		{"equal start: the higher pid", []conpty.Proc{
			{PID: 150, PPID: 100, Exe: "a.exe", Start: 5},
			{PID: 160, PPID: 100, Exe: "b.exe", Start: 5},
		}, 160},
	}
	for _, tt := range tests {
		if got := foregroundOf(shell, tt.procs); got != tt.want {
			t.Errorf("%s: foregroundOf = %d, want %d", tt.name, got, tt.want)
		}
	}
}
