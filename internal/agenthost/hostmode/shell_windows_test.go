//go:build windows

package hostmode

import (
	"path/filepath"

	"golang.org/x/sys/windows"

	"flint/internal/terminal"
)

// sayOptions starts a terminal that prints say and, with hold, then stays
// alive for a minute (ping is the portable sleep of cmd.exe).
func sayOptions(say string, hold bool) terminal.Options {
	dir, _ := windows.GetSystemDirectory()
	script := "echo " + say
	if hold {
		script += " & ping -n 60 127.0.0.1 >nul"
	}
	return terminal.Options{Shell: filepath.Join(dir, "cmd.exe"), Args: []string{"/d", "/c", script}}
}
