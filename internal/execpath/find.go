// Package execpath finds the agent CLIs (Claude Code, Codex, ACP adapters) and
// says how to start them so their arguments arrive unchanged. On Windows a
// program is found through PATHEXT (Go reports no execute bits there), and an
// npm .cmd shim is unwrapped to node and its script instead of running through
// cmd.exe, which reads quotes and "&" differently from the C runtime
// ("BatBadBut"). Elsewhere it behaves like the three copies it replaced
// (docs/design/windows.md, stage c).
package execpath

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

// Find returns the absolute path of program name: a name with a separator is
// checked as it is; a bare name is searched in PATH's absolute directories,
// then in fallback (absolute directories the caller adds). On Windows a name
// without a program extension tries PATHEXT's extensions in order (".COM;.EXE;
// .BAT;.CMD" when PATHEXT is empty), and a file is a program by its extension:
// .exe, .com, .cmd or .bat (never .ps1, .js or others). Elsewhere: a regular
// file with an execute bit.
func Find(name string, fallback []string) (string, error) {
	return FindPath(name, os.Getenv("PATH"), fallback)
}

// FindPath is Find with an explicit PATH value (an agent's own environment).
func FindPath(name, pathEnv string, fallback []string) (string, error) {
	return find(runtime.GOOS, name, pathEnv, os.Getenv("PATHEXT"), fallback)
}

// NotFoundError says which name was not found.
type NotFoundError struct{ Name string }

func (e *NotFoundError) Error() string { return fmt.Sprintf("%q not found on PATH", e.Name) }

// NotProgramError is a path that names no program.
type NotProgramError struct{ Path string }

func (e *NotProgramError) Error() string { return e.Path + " is not an executable file" }

func hasSeparator(goos, name string) bool {
	if goos == "windows" {
		return strings.ContainsAny(name, `/\`)
	}
	return strings.Contains(name, "/")
}

func find(goos, name, pathEnv, pathext string, fallback []string) (string, error) {
	if name == "" {
		return "", &NotFoundError{}
	}
	if hasSeparator(goos, name) {
		if p, ok := probe(goos, name, pathext); ok {
			return p, nil
		}
		return "", &NotProgramError{Path: name}
	}
	split := filepath.SplitList
	if goos == "windows" {
		split = func(s string) []string { return strings.FieldsFunc(s, func(r rune) bool { return r == ';' }) }
	}
	dirs := append(split(pathEnv), fallback...)
	for _, dir := range dirs {
		if dir == "" || !isAbs(goos, dir) {
			continue
		}
		if p, ok := probe(goos, join(goos, dir, name), pathext); ok {
			return p, nil
		}
	}
	return "", &NotFoundError{Name: name}
}

func join(goos, dir, name string) string {
	if goos == "windows" {
		return strings.TrimRight(dir, `\/`) + `\` + name
	}
	return filepath.Join(dir, name)
}

func isAbs(goos, p string) bool {
	if goos == "windows" {
		_, _, ok := winAbs(p)
		return ok
	}
	return filepath.IsAbs(p)
}

// winAbs: a drive or UNC absolute path (the rule pathcmp applies).
func winAbs(p string) (string, string, bool) {
	p = strings.ReplaceAll(p, "/", `\`)
	switch {
	case strings.HasPrefix(p, `\\`) && len(p) > 2 && p[2] != '\\':
		return p[:2], p[2:], true
	case len(p) >= 3 && (p[0] >= 'a' && p[0] <= 'z' || p[0] >= 'A' && p[0] <= 'Z') && p[1] == ':' && p[2] == '\\':
		return p[:2], p[3:], true
	}
	return "", "", false
}

// programExts are the Windows file types that are programs.
var programExts = []string{".exe", ".com", ".cmd", ".bat"}

func isProgramExt(path string) bool {
	ext := strings.ToLower(extOf(path))
	for _, e := range programExts {
		if ext == e {
			return true
		}
	}
	return false
}

func extOf(path string) string {
	i := strings.LastIndexAny(path, `./\`)
	if i < 0 || path[i] != '.' {
		return ""
	}
	return path[i:]
}

// pathExts is PATHEXT reduced to program extensions, in order; the default
// when empty or without one.
func pathExts(pathext string) []string {
	var out []string
	for _, e := range strings.Split(pathext, ";") {
		e = strings.ToLower(strings.TrimSpace(e))
		for _, p := range programExts {
			if e == p {
				out = append(out, e)
			}
		}
	}
	if len(out) == 0 {
		return []string{".com", ".exe", ".bat", ".cmd"}
	}
	return out
}

// probe reports the program at path (trying PATHEXT on Windows).
func probe(goos, path, pathext string) (string, bool) {
	if goos != "windows" {
		return path, isExecutable(path)
	}
	if isProgramExt(path) && isFile(path) {
		return path, true
	}
	for _, e := range pathExts(pathext) {
		if isFile(path + e) {
			return path + e, true
		}
	}
	return "", false
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

// SameEnvKey compares environment names: case-insensitively on Windows.
func SameEnvKey(a, b string) bool { return sameEnvKey(runtime.GOOS, a, b) }

func sameEnvKey(goos, a, b string) bool {
	if goos == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// ClaudeFallback lists where Claude Code is installed besides PATH: the
// native installer's and package managers' folders.
func ClaudeFallback(goos, home, appData string) []string {
	if goos == "windows" {
		return winFallback(home, appData)
	}
	if home == "" {
		return []string{"/opt/homebrew/bin", "/usr/local/bin"}
	}
	return []string{
		path.Join(home, ".local", "bin"), // "/" whatever the host: goos is the target
		path.Join(home, ".claude", "local"),
		"/opt/homebrew/bin",
		"/usr/local/bin",
	}
}

// CodexFallback lists where Codex is installed besides PATH (nowhere on
// macOS and Linux, as before).
func CodexFallback(goos, home, appData string) []string {
	if goos == "windows" {
		return winFallback(home, appData)
	}
	return nil
}

func winFallback(home, appData string) []string {
	var out []string
	if home != "" {
		out = append(out, strings.TrimRight(home, `\/`)+`\.local\bin`)
	}
	if appData != "" {
		out = append(out, strings.TrimRight(appData, `\/`)+`\npm`)
	}
	return out
}

// DefaultClaudeFallback and DefaultCodexFallback use this system's home and
// %APPDATA%.
func DefaultClaudeFallback() []string {
	home, _ := os.UserHomeDir()
	return ClaudeFallback(runtime.GOOS, home, os.Getenv("APPDATA"))
}

func DefaultCodexFallback() []string {
	home, _ := os.UserHomeDir()
	return CodexFallback(runtime.GOOS, home, os.Getenv("APPDATA"))
}

// EnvValue returns the last value of key in env (KEY=value entries); names
// compare case-insensitively on Windows ("Path" is "PATH").
func EnvValue(env []string, key string) string { return envValue(runtime.GOOS, env, key) }

func envValue(goos string, env []string, key string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if k, v, ok := strings.Cut(env[i], "="); ok && sameEnvKey(goos, k, key) {
			return v
		}
	}
	return ""
}
