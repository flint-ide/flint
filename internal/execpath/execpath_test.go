package execpath

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestPathExts(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []string
	}{
		{"", []string{".com", ".exe", ".bat", ".cmd"}},
		{".COM;.EXE;.BAT;.CMD;.VBS;.JS;.PS1", []string{".com", ".exe", ".bat", ".cmd"}},
		{".CMD;.EXE", []string{".cmd", ".exe"}},
		{".PS1;.JS", []string{".com", ".exe", ".bat", ".cmd"}}, // nothing a program: the default
		{" .exe ;;.Cmd", []string{".exe", ".cmd"}},
	} {
		if got := pathExts(tc.in); !slices.Equal(got, tc.want) {
			t.Errorf("pathExts(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestIsProgramExt(t *testing.T) {
	for p, want := range map[string]bool{
		`C:\a\claude.exe`: true, `C:\a\claude.CMD`: true, `x.bat`: true, `x.com`: true,
		`x.ps1`: false, `x.js`: false, `x`: false, `C:\a.b\x`: false, `x.exe.txt`: false,
	} {
		if isProgramExt(p) != want {
			t.Errorf("isProgramExt(%q) = %v", p, !want)
		}
	}
}

func TestSameEnvKey(t *testing.T) {
	for _, tc := range []struct {
		goos, a, b string
		want       bool
	}{
		{"windows", "FLINT_MCP_TOKEN", "flint_mcp_token", true},
		{"windows", "Path", "PATH", true},
		{"windows", "A", "B", false},
		{"linux", "FLINT_MCP_TOKEN", "flint_mcp_token", false},
		{"linux", "PATH", "PATH", true},
		{"darwin", "Path", "PATH", false},
	} {
		if got := sameEnvKey(tc.goos, tc.a, tc.b); got != tc.want {
			t.Errorf("sameEnvKey(%s, %s, %s) = %v", tc.goos, tc.a, tc.b, got)
		}
	}
}

func TestFallbacks(t *testing.T) {
	for _, tc := range []struct {
		name      string
		got, want []string
	}{
		{"claude linux", ClaudeFallback("linux", "/home/me", ""), []string{"/home/me/.local/bin", "/home/me/.claude/local", "/opt/homebrew/bin", "/usr/local/bin"}},
		{"claude windows", ClaudeFallback("windows", `C:\Users\me`, `C:\Users\me\AppData\Roaming`), []string{`C:\Users\me\.local\bin`, `C:\Users\me\AppData\Roaming\npm`}},
		{"codex windows", CodexFallback("windows", `C:\Users\me`, `C:\Users\me\AppData\Roaming`), []string{`C:\Users\me\.local\bin`, `C:\Users\me\AppData\Roaming\npm`}},
		{"codex darwin", CodexFallback("darwin", "/Users/me", ""), nil},
		{"windows without appdata", ClaudeFallback("windows", `C:\Users\me`, ""), []string{`C:\Users\me\.local\bin`}},
	} {
		if !slices.Equal(tc.got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, tc.got, tc.want)
		}
	}
}

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

func TestFindUnix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix execute bits")
	}
	dir, other, fb := t.TempDir(), t.TempDir(), t.TempDir()
	write(t, filepath.Join(dir, "agent"), "#!/bin/sh\n", 0o755)
	write(t, filepath.Join(dir, "plain"), "x", 0o644)
	write(t, filepath.Join(fb, "fb"), "#!/bin/sh\n", 0o755)
	path := other + ":relative/dir:" + dir
	if p, err := find("linux", "agent", path, "", nil); err != nil || p != filepath.Join(dir, "agent") {
		t.Errorf("PATH: %q, %v", p, err)
	}
	if _, err := find("linux", "plain", path, "", nil); err == nil {
		t.Error("a file without an execute bit was found")
	}
	if p, err := find("linux", "fb", path, "", []string{fb}); err != nil || p != filepath.Join(fb, "fb") {
		t.Errorf("fallback: %q, %v", p, err)
	}
	if p, err := find("linux", filepath.Join(dir, "agent"), "", "", nil); err != nil || p != filepath.Join(dir, "agent") {
		t.Errorf("explicit: %q, %v", p, err)
	}
	if _, err := find("linux", filepath.Join(dir, "plain"), "", "", nil); err == nil || !strings.Contains(err.Error(), "not an executable") {
		t.Errorf("explicit non-program: %v", err)
	}
	// A relative PATH entry is ignored even when the file exists there.
	t.Chdir(dir)
	if _, err := find("linux", "agent", ".", "", nil); err == nil {
		t.Error("relative PATH entry used")
	}
}

func TestResolveUnixUnchanged(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		l, err := resolve(goos, "", nil, "/x/agent.cmd", []string{`a"b`, "%PATH%", "&"})
		if err != nil || l.Path != "/x/agent.cmd" || l.CmdLine != "" || !slices.Equal(l.Args, []string{`a"b`, "%PATH%", "&"}) {
			t.Errorf("%s: %+v, %v", goos, l, err)
		}
	}
}

func TestEnvValue(t *testing.T) {
	env := []string{"Path=C:\\a", "OTHER=1", "PATH=C:\\b"}
	for _, tc := range []struct{ goos, key, want string }{
		{"windows", "PATH", `C:\b`},
		{"windows", "path", `C:\b`},
		{"windows", "missing", ""},
		{"linux", "PATH", `C:\b`},
		{"linux", "Path", `C:\a`},
		{"linux", "path", ""},
	} {
		if got := envValue(tc.goos, env, tc.key); got != tc.want {
			t.Errorf("envValue(%s, %s) = %q, want %q", tc.goos, tc.key, got, tc.want)
		}
	}
}
