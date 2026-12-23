// Package shellenv imports PATH from the user's login shell. macOS GUI apps inherit a
// minimal launchd environment, so without this git hooks (husky, pre-commit), rg and
// tools installed via brew/nvm/asdf wouldn't be found. Linux desktop sessions
// usually start from a login shell, but a launcher (a .desktop file, an AppImage)
// still misses what .bashrc / .zshrc add (nvm, asdf, ~/.local/bin), so the
// import runs there too. The other variables the login shell exports are kept
// apart (Lookup), never put into Flint's own environment.
package shellenv

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	marker = "__FLINT_PATH__="
	// envMarker is the line before the listing of the exported variables.
	envMarker = "__FLINT_ENV__"
	// timeout is generous: right after login the machine is busy and a .zshrc
	// with nvm/rvm/sdkman can take several seconds; a miss leaves the app with
	// launchd's PATH until restart.
	timeout = 10 * time.Second
	// waitDelay bounds the wait for stdout to close after the shell exits.
	waitDelay = time.Second
)

var (
	once sync.Once
	done = make(chan struct{})
	// loginEnv is what the login shell exports; written before done is closed.
	loginEnv map[string]string
)

// Load starts resolving the PATH in the background: from the login shell on
// macOS and Linux, from the registry on Windows. Safe to call repeatedly.
func Load() {
	once.Do(func() {
		switch importPath(runtime.GOOS) {
		case "registry":
			go func() {
				defer close(done)
				if reg := registryPath(); reg != "" {
					_ = os.Setenv("PATH", mergePaths(reg, os.Getenv("PATH"), ";", windowsKey))
				}
			}()
		default:
			go func() {
				defer close(done)
				current := os.Getenv("PATH")
				path, env := login()
				loginEnv = env
				if path != "" {
					current = mergePaths(path, current, ":", nil)
				}
				// Always add the usual install locations: when the login shell
				// timed out or failed, Homebrew & co. are still found.
				home, _ := os.UserHomeDir()
				fallback := strings.Join(fallbackDirs(home, dirExists), ":")
				_ = os.Setenv("PATH", mergePaths(current, fallback, ":", nil))
			}()
		}
	})
}

// importPath: where goos's PATH comes from. macOS and Linux GUI apps miss what
// the login shell adds; Windows has no login shell, and keeps the user's whole
// environment in the registry (its PATH has colons in it, "C:\...").
func importPath(goos string) string {
	if goos == "windows" {
		return "registry"
	}
	return "login"
}

// fallbackDirs lists the common tool directories that exist on this machine,
// in the order a typical login shell would put them.
func fallbackDirs(home string, exists func(string) bool) []string {
	candidates := []string{"/opt/homebrew/bin", "/opt/homebrew/sbin", "/usr/local/bin", "/usr/local/sbin"}
	if home != "" {
		for _, rel := range []string{".local/bin", "go/bin", ".cargo/bin", ".bun/bin", ".docker/bin"} {
			candidates = append(candidates, filepath.Join(home, rel))
		}
	}
	out := make([]string, 0, len(candidates))
	for _, d := range candidates {
		if exists(d) {
			out = append(out, d)
		}
	}
	return out
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// Wait blocks until the PATH import finished (or timed out). Call before spawning tools.
func Wait() {
	Load()
	<-done
}

// Lookup is a variable of the user's environment: Flint's own value when it has
// one (started from a terminal), else what the login shell exports (a GUI app
// doesn't inherit what .zshrc sets, such as KUBECONFIG). It doesn't wait: call
// Wait first.
func Lookup(name string) (string, bool) {
	if v, ok := os.LookupEnv(name); ok {
		return v, true
	}
	select {
	case <-done:
		v, ok := loginEnv[name]
		return v, ok
	default:
		return "", false
	}
}

// UserShell is the user's shell ($SHELL), else the system's default: zsh on
// macOS, bash (or sh) on Linux. On Windows $SHELL is ignored (Git Bash sets
// it in its own environment) and the default is PowerShell or cmd.exe.
func UserShell() string { return userShell(realSystem()) }

func userShell(sys system) string {
	if shell := sys.getenv("SHELL"); shell != "" && sys.goos != "windows" {
		return shell
	}
	return defaultShell(sys)
}

// defaultShell is the system's default shell. On Windows: pwsh.exe on PATH,
// else in Program Files, else Windows PowerShell, else cmd.exe, the last two
// by absolute system paths. Elsewhere $SHELL, else zsh (macOS) or bash or sh.
func defaultShell(sys system) string {
	switch sys.goos {
	case "windows":
		if p, err := sys.look("pwsh.exe"); err == nil && p != "" {
			return p
		}
		if sys.programFiles != "" {
			p := sys.programFiles + `\PowerShell\7\pwsh.exe`
			if sys.exists(p) {
				return p
			}
		}
		if ps := sys.systemDir + `\WindowsPowerShell\v1.0\powershell.exe`; sys.exists(ps) {
			return ps
		}
		return sys.systemDir + `\cmd.exe`
	case "darwin":
		return "/bin/zsh"
	}
	if sys.exists("/bin/bash") {
		return "/bin/bash"
	}
	return "/bin/sh"
}

// login asks the user's login shell for its PATH and its exported variables.
func login() (string, map[string]string) {
	shell := UserShell()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	// -i loads .zshrc/.bashrc too, where nvm & co. usually extend PATH.
	cmd := exec.CommandContext(ctx, shell, "-ilc", `printf '\n`+marker+`%s\n' "$PATH"; echo `+envMarker+`; /usr/bin/env`)
	cmd.Stdin = nil
	// A startup file may leave a background process (an agent, a daemon)
	// holding stdout; Output would wait for it to exit, and with it every
	// caller of Wait (git, agents, language servers).
	cmd.WaitDelay = waitDelay
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return "", nil
	}
	return ParseMarker(string(out)), parseEnv(string(out))
}

// parseEnv reads the NAME=value lines after envMarker. A value with line
// breaks keeps its first line; the names extensions ask for hold paths.
func parseEnv(out string) map[string]string {
	_, list, ok := strings.Cut(out, "\n"+envMarker+"\n")
	if !ok {
		return nil
	}
	env := map[string]string{}
	for line := range strings.SplitSeq(list, "\n") {
		if m := envLine.FindStringSubmatch(line); m != nil {
			if _, seen := env[m[1]]; !seen {
				env[m[1]] = m[2]
			}
		}
	}
	return env
}

var envLine = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)=(.*)$`)

// ParseMarker extracts the PATH printed after the marker, ignoring any noise that
// shell startup files print before it.
func ParseMarker(out string) string {
	i := strings.LastIndex(out, marker)
	if i < 0 {
		return ""
	}
	line := out[i+len(marker):]
	if nl := strings.IndexByte(line, '\n'); nl >= 0 {
		line = line[:nl]
	}
	return strings.TrimSpace(line)
}

// mergePaths puts the first PATH first and keeps any extra entries of the
// second. Entries are told apart by key (nil: as they are).
func mergePaths(first, current, sep string, key func(string) string) string {
	if key == nil {
		key = func(s string) string { return s }
	}
	seen := map[string]bool{}
	var out []string
	for _, p := range append(strings.Split(first, sep), strings.Split(current, sep)...) {
		if p == "" {
			continue
		}
		if k := key(p); !seen[k] {
			seen[k] = true
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}

// windowsKey compares PATH entries as Windows does: case-insensitively and
// without a trailing backslash.
func windowsKey(p string) string {
	return strings.ToLower(strings.TrimRight(p, `\/`))
}
