package terminal

import "flint/internal/conpty"

// consoleHosts are the programs a pseudo-console runs beside its shell.
var consoleHosts = map[string]bool{"conhost.exe": true, "openconsole.exe": true}

// foregroundOf is the command the user runs in a Windows terminal. A console
// has no foreground process group, so it is the newest live direct child of
// the shell that is not the console host; none means the prompt (0). A
// background job of the shell shows as the running command until it ends.
func foregroundOf(shell int, procs []conpty.Proc) int {
	best := 0
	var bestStart uint64
	for _, p := range procs {
		if p.PPID != shell || p.PID == shell || consoleHosts[p.Exe] {
			continue
		}
		if best == 0 || p.Start > bestStart || (p.Start == bestStart && p.PID > best) {
			best, bestStart = p.PID, p.Start
		}
	}
	return best
}
