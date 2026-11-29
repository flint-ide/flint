package execpath

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const currentShim = "@ECHO off\r\nGOTO start\r\n:find_dp0\r\nSET dp0=%~dp0\r\nEXIT /b\r\n:start\r\nSETLOCAL\r\nCALL :find_dp0\r\n\r\nIF EXIST \"%dp0%\\node.exe\" (\r\n  SET \"_prog=%dp0%\\node.exe\"\r\n) ELSE (\r\n  SET \"_prog=node\"\r\n  SET PATHEXT=%PATHEXT:;.JS;=;%\r\n)\r\n\r\nendLocal & goto #_undefined_# 2>NUL || title %COMSPEC% & \"%_prog%\"  \"%dp0%\\node_modules\\@anthropic-ai\\claude-code\\cli.js\" %*\r\n"

const olderShim = "@IF EXIST \"%~dp0\\node.exe\" (\r\n  \"%~dp0\\node.exe\"  \"%~dp0\\node_modules\\@openai\\codex\\bin\\codex.js\" %*\r\n) ELSE (\r\n  @SETLOCAL\r\n  @SET PATHEXT=%PATHEXT:;.JS;=;%\r\n  node  \"%~dp0\\node_modules\\@openai\\codex\\bin\\codex.js\" %*\r\n)"

func shimLine(script string) string {
	return "endLocal & goto #_undefined_# 2>NUL || title %COMSPEC% & \"%_prog%\"  \"%dp0%\\" + script + "\" %*\r\n"
}

func TestParseNpmShim(t *testing.T) {
	for _, tc := range []struct {
		name, text, want string
	}{
		{"current", currentShim, `node_modules\@anthropic-ai\claude-code\cli.js`},
		{"older", olderShim, `node_modules\@openai\codex\bin\codex.js`},
		{"dp0 form of the current line", strings.Replace(shimLine(`node_modules\x\a.js`), "%dp0%", "%~dp0", 1), `node_modules\x\a.js`},
		{"parent directory", shimLine(`node_modules\..\..\evil.js`), ""},
		{"not under node_modules", shimLine(`scripts\a.js`), ""},
		{"absolute", shimLine(`C:\evil.js`), ""},
		{"percent", shimLine(`node_modules\%X%\a.js`), ""},
		{"colon stream", shimLine(`node_modules\a.js:ads`), ""},
		{"empty part", shimLine(`node_modules\\a.js`), ""},
		{"dot part", shimLine(`node_modules\.\a.js`), ""},
		{"extra arguments", "\"%_prog%\"  \"%dp0%\\node_modules\\x\\a.js\" --flag %*\r\n", ""},
		{"pnpm", "@SETLOCAL\r\n@IF NOT DEFINED NODE_PATH (\r\n  @SET \"NODE_PATH=C:\\x\"\r\n)\r\n@IF EXIST \"%~dp0\\node.exe\" (\r\n  @SET \"_prog=%~dp0\\node.exe\"\r\n) ELSE (\r\n  @SET \"_prog=node\"\r\n)\r\n\"%_prog%\" \"%~dp0\\..\\a\\bin.js\" %*\r\n", ""},
		{"a user's own", "@echo off\r\nnode myscript.js %*\r\n", ""},
		{"empty", "", ""},
	} {
		got, ok := parseNpmShim(tc.text)
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("%s: (%q, %v), want %q", tc.name, got, ok, tc.want)
		}
	}
}

// shimFixture builds a folder with a shim, its script, and a node.exe.
func shimFixture(t *testing.T, shim string, withNode bool) (dir, shimPath string) {
	t.Helper()
	dir = t.TempDir()
	shimPath = filepath.Join(dir, "claude.cmd")
	write(t, shimPath, shim, 0o644)
	write(t, filepath.Join(dir, "node_modules", "@anthropic-ai", "claude-code", "cli.js"), "//", 0o644)
	if withNode {
		write(t, filepath.Join(dir, "node.exe"), "MZ", 0o755)
	}
	return dir, shimPath
}

func TestResolveWindowsRules(t *testing.T) {
	sys := `C:\Windows\System32`
	noNode := func() (string, error) { return "", errors.New("no node") }
	args := []string{"-p", `say "hi" & more`, `{"a":1}`}

	t.Run("npm shim is unwrapped to node and the script", func(t *testing.T) {
		dir, shim := shimFixture(t, currentShim, true)
		l, err := resolve("windows", sys, noNode, shim, args)
		script := filepath.Join(dir, "node_modules", "@anthropic-ai", "claude-code", "cli.js")
		if err != nil || l.Path != filepath.Join(dir, "node.exe") || l.CmdLine != "" || !slices.Equal(l.Args, append([]string{script}, args...)) {
			t.Fatalf("%+v, %v", l, err)
		}
	})
	t.Run("node from PATH when the shim folder has none", func(t *testing.T) {
		dir, shim := shimFixture(t, currentShim, false)
		node := filepath.Join(t.TempDir(), "node.exe")
		l, err := resolve("windows", sys, func() (string, error) { return node, nil }, shim, nil)
		if err != nil || l.Path != node || len(l.Args) != 1 || !strings.HasPrefix(l.Args[0], dir) {
			t.Fatalf("%+v, %v", l, err)
		}
	})
	t.Run("node that is not an exe goes through cmd.exe", func(t *testing.T) {
		_, shim := shimFixture(t, currentShim, false)
		l, err := resolve("windows", sys, func() (string, error) { return "/x/node.cmd", nil }, shim, []string{"plain"})
		if err != nil || l.Path != sys+`\cmd.exe` {
			t.Fatalf("%+v, %v", l, err)
		}
	})
	t.Run("missing script", func(t *testing.T) {
		dir, shim := shimFixture(t, currentShim, true)
		os.Remove(filepath.Join(dir, "node_modules", "@anthropic-ai", "claude-code", "cli.js"))
		if l, _ := resolve("windows", sys, noNode, shim, nil); l.Path != sys+`\cmd.exe` {
			t.Errorf("unwrapped a shim whose script is missing: %+v", l)
		}
	})
	t.Run("script is a directory", func(t *testing.T) {
		dir, shim := shimFixture(t, currentShim, true)
		p := filepath.Join(dir, "node_modules", "@anthropic-ai", "claude-code", "cli.js")
		os.Remove(p)
		os.Mkdir(p, 0o755)
		if l, _ := resolve("windows", sys, noNode, shim, nil); l.Path != sys+`\cmd.exe` {
			t.Errorf("unwrapped a directory: %+v", l)
		}
	})
	t.Run("script is a link", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symbolic links need a privilege on Windows")
		}
		dir, shim := shimFixture(t, currentShim, true)
		p := filepath.Join(dir, "node_modules", "@anthropic-ai", "claude-code", "cli.js")
		os.Remove(p)
		os.Symlink("/etc/passwd", p)
		if l, _ := resolve("windows", sys, noNode, shim, nil); l.Path != sys+`\cmd.exe` {
			t.Errorf("unwrapped a link: %+v", l)
		}
	})
	t.Run("a folder on the way is a link", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symbolic links need a privilege on Windows")
		}
		dir, shim := shimFixture(t, currentShim, true)
		real := filepath.Join(dir, "real")
		os.Rename(filepath.Join(dir, "node_modules", "@anthropic-ai"), real)
		os.Symlink(real, filepath.Join(dir, "node_modules", "@anthropic-ai"))
		if l, _ := resolve("windows", sys, noNode, shim, nil); l.Path != sys+`\cmd.exe` {
			t.Errorf("unwrapped through a linked folder: %+v", l)
		}
	})
	t.Run("native program as it is", func(t *testing.T) {
		l, err := resolve("windows", sys, noNode, `C:\Users\me\.local\bin\claude.exe`, args)
		if err != nil || l.Path != `C:\Users\me\.local\bin\claude.exe` || l.CmdLine != "" || !slices.Equal(l.Args, args) {
			t.Errorf("%+v, %v", l, err)
		}
	})
	t.Run("a command line too long for Windows", func(t *testing.T) {
		if _, err := resolve("windows", sys, noNode, `C:\a\claude.exe`, []string{strings.Repeat("x", 33000)}); err == nil || !strings.Contains(err.Error(), "too long") {
			t.Errorf("err = %v", err)
		}
	})
}

func TestResolveCmdExe(t *testing.T) {
	sys := `C:\Windows\System32`
	noNode := func() (string, error) { return "", errors.New("no node") }
	l, err := resolve("windows", sys, noNode, `C:\x\a.cmd`, []string{"plain", "with space"})
	want := `cmd.exe /d /s /c ""C:\x\a.cmd" plain "with space""`
	if err != nil || l.Path != sys+`\cmd.exe` || l.CmdLine != want || !slices.Equal(l.Args[:3], []string{"/d", "/s", "/c"}) {
		t.Fatalf("%+v, %v", l, err)
	}
	if l, err := resolve("windows", sys, noNode, `C:\x\b.BAT`, nil); err != nil || l.CmdLine != `cmd.exe /d /s /c ""C:\x\b.BAT""` {
		t.Errorf("bat: %+v, %v", l, err)
	}
	for _, bad := range []string{`a"b`, "100%", "hi!", "a\rb", "a\nb", "a\x00b"} {
		_, err := resolve("windows", sys, noNode, `C:\x\a.cmd`, []string{"ok", bad})
		if err == nil || !strings.Contains(err.Error(), "a.cmd") || !strings.Contains(err.Error(), "cmd.exe") || !strings.Contains(err.Error(), ".exe") {
			t.Errorf("argument %q: err = %v", bad, err)
		}
	}
	if _, err := resolve("windows", sys, noNode, `C:\x y\a%b.cmd`, nil); err == nil {
		t.Error("a program path cmd.exe cannot carry was accepted")
	}
	if _, err := resolve("windows", sys, noNode, `C:\x\a.cmd`, []string{strings.Repeat("x", 8200)}); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Errorf("long line: %v", err)
	}
}

// Every launch through cmd.exe carries NoDefaultCurrentDirectoryInExePath=1,
// whatever env the caller passes; a native launch keeps env as it is.
func TestCmdLaunchEnvBlocksCurrentDirectory(t *testing.T) {
	sys := `C:\Windows\System32`
	noNode := func() (string, error) { return "", errors.New("no node") }
	brokenDir, brokenShim := shimFixture(t, currentShim, true)
	os.Remove(filepath.Join(brokenDir, "node_modules", "@anthropic-ai", "claude-code", "cli.js"))
	pnpmShim := filepath.Join(t.TempDir(), "claude.cmd")
	write(t, pnpmShim, "@SETLOCAL\r\n\"%_prog%\" \"%~dp0\\..\\a\\bin.js\" %*\r\n", 0o644)
	want := NoCwdVar + "=1"
	for name, path := range map[string]string{
		"plain .cmd": `C:\x\agent.cmd`, "bat": `C:\x\agent.BAT`,
		"pnpm shim": pnpmShim, "npm shim whose unwrap fails": brokenShim,
	} {
		l, err := resolve("windows", sys, noNode, path, []string{"a=b"})
		if err != nil || !l.ViaCmd() {
			t.Fatalf("%s: %+v, %v", name, l, err)
		}
		for envName, env := range map[string][]string{
			"nil (Flint's own)": nil,
			"caller's":          {`PATH=C:\bin`, "nodefaultcurrentdirectoryinexepath=0"},
			"empty":             {},
		} {
			got := l.Command(context.Background(), env).Env
			n := 0
			for _, kv := range got {
				if k, _, _ := strings.Cut(kv, "="); strings.EqualFold(k, NoCwdVar) {
					n++
					if kv != want {
						t.Errorf("%s, %s env: %q", name, envName, kv)
					}
				}
			}
			if n != 1 {
				t.Errorf("%s, %s env: %d entries for %s in %q", name, envName, n, NoCwdVar, got)
			}
			if envName == "caller's" && !slices.Contains(got, `PATH=C:\bin`) {
				t.Errorf("%s: the caller's environment was lost: %q", name, got)
			}
		}
	}
	native, _ := resolve("windows", sys, noNode, `C:\x\claude.exe`, nil)
	if env := native.Command(context.Background(), nil).Env; env != nil {
		t.Errorf("a native launch got its own environment: %q", env)
	}
	if env := native.Command(context.Background(), []string{"A=1"}).Env; !slices.Equal(env, []string{"A=1"}) {
		t.Errorf("a native launch's environment changed: %q", env)
	}
}
