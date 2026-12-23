package execpath

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"unicode/utf16"

	"flint/internal/osfile"
	"flint/internal/proctree"
	"flint/internal/shellenv"
)

// Launch is how to start a program so that it receives args unchanged.
type Launch struct {
	Path    string   // what CreateProcess / execve runs
	Args    []string // argv after Path
	CmdLine string   // Windows only: the exact command line (cmd.exe)
}

// Limits of a Windows command line, in UTF-16 units.
const (
	maxCmdLine    = 32767
	maxCmdExeLine = 8191
	maxShimBytes  = 8 << 10
)

// Resolve says how to run path with args:
//   - a native program (any file on Unix; .exe or .com on Windows): as it is;
//   - on Windows, an npm shim (.cmd written by npm's cmd-shim): node and the
//     shim's script, without cmd.exe;
//   - any other .cmd or .bat: <system dir>\cmd.exe with the exact command line,
//     each argument quoted like stage (b)'s cmd rules; an argument cmd.exe
//     cannot carry (", %, !, CR, LF, NUL) is an error naming the program.
//
// A command line longer than Windows allows is an error, never cut.
func Resolve(path string, args []string) (Launch, error) {
	return resolve(runtime.GOOS, shellenv.SystemDirectory(), findNode, path, args)
}

func findNode() (string, error) { return Find("node.exe", nil) }

func resolve(goos, sysDir string, node func() (string, error), path string, args []string) (Launch, error) {
	if goos != "windows" {
		return Launch{Path: path, Args: args}, nil
	}
	switch strings.ToLower(extOf(path)) {
	case ".cmd", ".bat":
	default:
		return nativeLaunch(path, args)
	}
	if l, ok := unwrapNpmShim(path, args, node); ok {
		return nativeLaunch(l.Path, l.Args)
	}
	return cmdLaunch(sysDir, path, args)
}

func nativeLaunch(path string, args []string) (Launch, error) {
	total := utf16Len(path) + 1
	for _, a := range args {
		total += utf16Len(escapeArg(a)) + 1
	}
	if total > maxCmdLine {
		return Launch{}, fmt.Errorf("the command line for %s is too long for Windows (more than %d characters)", filepath.Base(path), maxCmdLine)
	}
	return Launch{Path: path, Args: args}, nil
}

func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

// escapeArg is Go's (syscall.EscapeArg) quoting, to measure a native line.
func escapeArg(s string) string {
	if s == "" {
		return `""`
	}
	if !strings.ContainsAny(s, " \t\"") {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	bs := 0
	for _, c := range s {
		switch {
		case c == '\\':
			bs++
			b.WriteRune(c)
		case c == '"':
			b.WriteString(strings.Repeat(`\`, bs+1))
			b.WriteRune(c)
			bs = 0
		default:
			bs = 0
			b.WriteRune(c)
		}
	}
	b.WriteString(strings.Repeat(`\`, bs))
	b.WriteByte('"')
	return b.String()
}

func cmdLaunch(sysDir, path string, args []string) (Launch, error) {
	name := filepath.Base(strings.ReplaceAll(path, `\`, "/"))
	if _, err := shellenv.Quote(shellenv.KindCmd, path); err != nil {
		return Launch{}, fmt.Errorf("%s cannot be run through cmd.exe: %v: set the agent's path to its .exe (Settings ▸ Agents)", name, err)
	}
	// Quote refused a path with a double quote; removing them again changes
	// nothing and makes the quoting below visibly safe (CodeQL).
	line := `"` + strings.ReplaceAll(path, `"`, "") + `"`
	for _, a := range args {
		if _, err := shellenv.Quote(shellenv.KindCmd, a); err != nil {
			return Launch{}, fmt.Errorf("an argument cannot be passed to %s through cmd.exe (%v): set the agent's path to its .exe (Settings ▸ Agents)", name, err)
		}
		// As for the path: Quote refused a double quote, so stripping them
		// changes nothing and keeps the outer quotes below visibly safe.
		q, _ := shellenv.Quote(shellenv.KindCmd, strings.ReplaceAll(a, `"`, ""))
		line += " " + q
	}
	if utf16Len(line) > maxCmdExeLine {
		return Launch{}, fmt.Errorf("the command line for %s is too long for cmd.exe (%d characters): set the agent's path to its .exe (Settings ▸ Agents)", name, maxCmdExeLine)
	}
	return Launch{
		Path:    sysDir + `\cmd.exe`,
		Args:    []string{"/d", "/s", "/c", line},
		CmdLine: `cmd.exe /d /s /c "` + line + `"`,
	}, nil
}

// npm's cmd-shim writes a last line that runs node on the script, in two
// forms (current and older). Anything else is not unwrapped.
var shimLines = []*regexp.Regexp{
	regexp.MustCompile(`"%_prog%"  ?"%(?:~dp0|dp0%)\\(node_modules\\[^"%:]+)" %\*\s*$`),
	regexp.MustCompile(`"%~dp0\\node\.exe"  ?"%~dp0\\(node_modules\\[^"%:]+)" %\*\s*$`),
}

// parseNpmShim returns the script path (relative, with backslashes) the
// shim runs, or false. A pure function over the file's text.
func parseNpmShim(text string) (string, bool) {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		for _, re := range shimLines {
			if m := re.FindStringSubmatch(line); m != nil {
				if script := m[1]; cleanScript(script) {
					return script, true
				}
			}
		}
	}
	return "", false
}

// cleanScript: relative, clean, under node_modules, without "..", "." or empty parts.
func cleanScript(s string) bool {
	parts := strings.Split(s, `\`)
	if len(parts) < 2 || parts[0] != "node_modules" {
		return false
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." || strings.ContainsAny(p, `%:/"`) {
			return false
		}
	}
	return true
}

// unwrapNpmShim runs the shim's script with node when path is an npm shim.
func unwrapNpmShim(path string, args []string, node func() (string, error)) (Launch, bool) {
	f, err := osfile.OpenRegular(path)
	if err != nil {
		return Launch{}, false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxShimBytes+1))
	f.Close()
	if err != nil || len(data) > maxShimBytes {
		return Launch{}, false
	}
	script, ok := parseNpmShim(string(data))
	if !ok {
		return Launch{}, false
	}
	dir := filepath.Dir(path)
	abs := dir
	parts := strings.Split(script, `\`)
	for i, p := range parts {
		abs = filepath.Join(abs, p)
		if i < len(parts)-1 {
			fi, err := os.Lstat(abs)
			if err != nil || !fi.IsDir() || fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
				return Launch{}, false
			}
		}
	}
	sf, err := osfile.OpenRegular(abs)
	if err != nil {
		return Launch{}, false
	}
	sf.Close()
	interp := filepath.Join(dir, "node.exe")
	if nf, err := osfile.OpenRegular(interp); err == nil {
		nf.Close()
	} else {
		interp, err = node()
		if err != nil || strings.ToLower(extOf(interp)) != ".exe" {
			return Launch{}, false
		}
	}
	return Launch{Path: interp, Args: append([]string{abs}, args...)}, true
}

// NoCwdVar, set to "1" in a cmd.exe's environment, keeps cmd.exe from
// searching the working directory before PATH for a bare program name: a .cmd
// shim that runs `node` must not find a node.exe or node.bat planted in the
// project it is started in (docs/design/windows.md, stage c).
const NoCwdVar = "NoDefaultCurrentDirectoryInExePath"

// ViaCmd says whether l runs through cmd.exe (a .cmd or .bat on Windows).
func (l Launch) ViaCmd() bool { return l.CmdLine != "" }

// Env is the environment l's process gets for env (nil: Flint's own): env
// itself, except that a launch through cmd.exe always has NoCwdVar=1 (any
// other value of it, in any case, is replaced). Nil for nil when l does not
// use cmd.exe, so exec keeps inheriting.
func (l Launch) Env(env []string) []string {
	if !l.ViaCmd() {
		return env
	}
	if env == nil {
		env = os.Environ()
	}
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); strings.EqualFold(k, NoCwdVar) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, NoCwdVar+"=1")
}

// Command is exec.CommandContext for l with the environment l.Env(env) (nil:
// Flint's own), and the exact command line set on Windows when cmd.exe is
// involved. Callers must not replace cmd.Env afterwards: pass it here.
func (l Launch) Command(ctx context.Context, env []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, l.Path, l.Args...)
	cmd.Env = l.Env(env)
	setCmdLine(cmd, l.CmdLine)
	proctree.NoWindow(cmd)
	return cmd
}
