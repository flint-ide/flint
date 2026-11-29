//go:build unix

package hostmode

import "flint/internal/terminal"

// sayOptions starts a terminal that prints say and, with hold, then stays
// alive for a minute.
func sayOptions(say string, hold bool) terminal.Options {
	script := "echo " + say
	if hold {
		script += "; sleep 60"
	}
	return terminal.Options{Shell: "/bin/sh", Args: []string{"-c", script}}
}
