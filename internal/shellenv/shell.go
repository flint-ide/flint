package shellenv

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// Shell is a program to start in a terminal and its arguments.
type Shell struct {
	Path string
	Args []string
}

// Kind is a family of shells that read a command line the same way.
type Kind string

// The kinds of shell Flint knows how to quote for.
const (
	KindPOSIX      Kind = "posix"
	KindPowerShell Kind = "powershell"
	KindCmd        Kind = "cmd"
	KindUnknown    Kind = ""
)

// system is what shell detection asks of the machine, so tables can run for
// any system on any system.
type system struct {
	goos         string
	look         func(string) (string, error) // exec.LookPath
	exists       func(string) bool
	getenv       func(string) string
	systemDir    string // C:\Windows\System32 (Windows only)
	programFiles string // C:\Program Files (Windows only)
}

func realSystem() system {
	return system{
		goos: runtime.GOOS,
		look: exec.LookPath,
		exists: func(path string) bool {
			_, err := os.Stat(path)
			return err == nil
		},
		getenv:       os.Getenv,
		systemDir:    systemDirectory(),
		programFiles: os.Getenv("ProgramFiles"),
	}
}

// TerminalShell is the shell new terminal tabs start: the setting when it
// names one (its arguments, or the default ones for its kind), else the
// system's default with its default arguments.
func TerminalShell(setting Shell) (Shell, error) {
	return terminalShell(realSystem(), setting)
}

func terminalShell(sys system, setting Shell) (Shell, error) {
	path := setting.Path
	if path == "" {
		path = userShell(sys)
		if sys.goos != "windows" {
			// $SHELL is started as it always was, whatever it is.
			return Shell{Path: path, Args: []string{"-l"}}, nil
		}
		return Shell{Path: path, Args: defaultArgs(sys.goos, path)}, nil
	}
	if !isAbs(sys.goos, path) {
		found, err := sys.look(path)
		if err != nil {
			return Shell{}, fmt.Errorf("terminal shell %q not found: %w", path, err)
		}
		path = found
	}
	args := setting.Args
	if len(args) == 0 {
		args = defaultArgs(sys.goos, path)
	}
	return Shell{Path: path, Args: append([]string(nil), args...)}, nil
}

// isAbs reports whether path is absolute for goos ("C:\x", `\\host\x`, "/x").
func isAbs(goos, path string) bool {
	if goos != "windows" {
		return strings.HasPrefix(path, "/")
	}
	if len(path) >= 3 && path[1] == ':' && (path[2] == '\\' || path[2] == '/') {
		c := path[0] | 0x20
		return c >= 'a' && c <= 'z'
	}
	return strings.HasPrefix(path, `\\`)
}

// baseName is the last element of path with goos's separators, without a
// Windows executable extension and, on Windows, in lower case.
func baseName(goos, path string) string {
	cut := "/"
	if goos == "windows" {
		cut = `/\`
	}
	if i := strings.LastIndexAny(path, cut); i >= 0 {
		path = path[i+1:]
	}
	if goos == "windows" {
		path = strings.ToLower(path)
		for _, ext := range []string{".exe", ".cmd", ".bat", ".com", ".ps1"} {
			if strings.HasSuffix(path, ext) {
				return strings.TrimSuffix(path, ext)
			}
		}
	}
	return path
}

// shellKind classifies a shell by its program name.
func shellKind(goos, path string) Kind {
	switch baseName(goos, path) {
	case "sh", "bash", "zsh", "dash", "ksh", "fish":
		return KindPOSIX
	case "pwsh", "powershell":
		return KindPowerShell
	case "cmd":
		if goos == "windows" {
			return KindCmd
		}
	}
	return KindUnknown
}

// defaultArgs are the arguments a shell of path's kind is started with: a
// login shell for POSIX shells (and, as before, for an unknown program on
// Unix), -NoLogo for PowerShell, nothing for cmd.
func defaultArgs(goos, path string) []string {
	switch shellKind(goos, path) {
	case KindPOSIX:
		return []string{"-l"}
	case KindPowerShell:
		return []string{"-NoLogo"}
	case KindCmd:
		return nil
	}
	if goos == "windows" {
		return nil
	}
	return []string{"-l"}
}

// SystemDirectory is the Windows system directory (cmd.exe, taskkill.exe live
// there), from the system and never from PATH; empty on other systems.
func SystemDirectory() string { return systemDirectory() }

// LineKind is the kind of shell runs and test scripts are executed with.
func LineKind() Kind { return lineKind(runtime.GOOS) }

func lineKind(goos string) Kind {
	if goos == "windows" {
		return KindCmd
	}
	return KindPOSIX
}

// LineCmd is how to run a shell line: Program with Args, or on Windows
// Program with the exact command line CmdLine (cmd.exe does not read the
// backslash quoting Go would apply to Args).
type LineCmd struct {
	Program string
	Args    []string
	CmdLine string
}

// LineCommand says how to run a line the user wrote (a run configuration, a
// project's script): $SHELL -c line on macOS and Linux, cmd.exe /d /s /c
// "line" on Windows (exact exit codes, as npm runs scripts there).
func LineCommand(line string) LineCmd { return lineCommand(runtime.GOOS, systemDirectory(), line) }

func lineCommand(goos, systemDir, line string) LineCmd {
	if goos != "windows" {
		return LineCmd{Program: UserShell(), Args: []string{"-c", line}}
	}
	return LineCmd{
		Program: systemDir + `\cmd.exe`,
		Args:    []string{"/d", "/s", "/c", line},
		CmdLine: `cmd.exe /d /s /c "` + line + `"`,
	}
}

// Quote quotes word for a shell of the given kind when it needs it, or
// reports that the kind cannot carry it safely.
func Quote(kind Kind, word string) (string, error) {
	if strings.ContainsRune(word, 0) {
		return "", errors.New("a NUL byte cannot be passed to a shell")
	}
	switch kind {
	case KindPowerShell:
		return quotePowerShell(word), nil
	case KindCmd:
		return quoteCmd(word)
	default:
		return quotePOSIX(word), nil
	}
}

func quotePOSIX(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./=:,+@%", r))
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func quotePowerShell(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./:\\=+", r))
	}) < 0 {
		return s
	}
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range s {
		b.WriteRune(r)
		// PowerShell treats the typographic quotes as single quotes too.
		if strings.ContainsRune("'‘’‚‛", r) {
			b.WriteRune(r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

func quoteCmd(s string) (string, error) {
	if i := strings.IndexAny(s, "\"%!\r\n"); i >= 0 {
		return "", fmt.Errorf("%q cannot be passed to cmd.exe (it contains %q)", s, s[i:i+1])
	}
	// Unquoted, cmd.exe (and a batch file's %1) splits at spaces, tabs and
	// also at ",", ";" and "=", so key=value stays one argument only quoted.
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_-./:\\+@", r))
	}) < 0 {
		return s, nil
	}
	if strings.HasSuffix(s, `\`) {
		// A backslash before the closing quote would read as an escaped quote.
		trimmed := strings.TrimRight(s, `\`)
		s += strings.Repeat(`\`, len(s)-len(trimmed))
	}
	return `"` + s + `"`, nil
}
