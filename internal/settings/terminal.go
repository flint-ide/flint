package settings

import (
	"fmt"
	"regexp"
	"strings"
)

// TerminalSettings is the terminal's font plus the shell it starts.
type TerminalSettings struct {
	Font
	// Shell is the program new terminal tabs start: an absolute path or a
	// program name looked up on PATH. Empty means the system's default
	// ($SHELL -l on macOS and Linux; PowerShell 7, Windows PowerShell or
	// cmd.exe on Windows).
	Shell string `json:"shell"`
	// ShellArgs are its arguments; empty means the default ones for its kind.
	ShellArgs []string `json:"shellArgs"`
}

// Bounds of TerminalSettings.
const (
	maxShellLen     = 1024
	maxShellArgs    = 16
	maxShellArgLen  = 256
	maxShellNameLen = 64
)

var shellName = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,64}$`)

// validateTerminalShell checks the shell setting: an absolute path (Unix or
// Windows style) or a plain program name, and a few single-line arguments.
func validateTerminalShell(t TerminalSettings) error {
	if t.Shell == "" {
		if len(t.ShellArgs) > 0 {
			return fmt.Errorf("terminal.shellArgs need terminal.shell")
		}
		return nil
	}
	if len(t.Shell) > maxShellLen {
		return fmt.Errorf("terminal.shell is longer than %d bytes", maxShellLen)
	}
	if strings.ContainsAny(t.Shell, "\x00\r\n") {
		return fmt.Errorf("terminal.shell may not contain line breaks or NUL")
	}
	if !shellName.MatchString(t.Shell) && !absolutePath(t.Shell) {
		return fmt.Errorf("terminal.shell must be an absolute path or a program name such as pwsh")
	}
	if len(t.ShellArgs) > maxShellArgs {
		return fmt.Errorf("terminal.shellArgs has more than %d words", maxShellArgs)
	}
	for _, a := range t.ShellArgs {
		if len(a) > maxShellArgLen || strings.ContainsAny(a, "\x00\r\n") {
			return fmt.Errorf("terminal.shellArgs words are at most %d bytes and single-line", maxShellArgLen)
		}
	}
	return nil
}

// absolutePath accepts "/usr/bin/fish", `C:\Program Files\Git\bin\bash.exe`
// and `\\host\share\sh.exe`, whichever system the settings file is read on
// (the file may travel).
func absolutePath(p string) bool {
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\\`) {
		return true
	}
	return len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') &&
		(p[0]|0x20 >= 'a' && p[0]|0x20 <= 'z')
}

// normalizeTerminal replaces an invalid shell setting with the default.
func normalizeTerminal(t, def TerminalSettings) TerminalSettings {
	out := t
	out.Font = normalizeFont(t.Font, def.Font)
	out.ShellArgs = cloneArgs(t.ShellArgs)
	if validateTerminalShell(t) != nil {
		out.Shell, out.ShellArgs = "", []string{}
	}
	return out
}
