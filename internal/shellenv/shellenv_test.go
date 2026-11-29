package shellenv

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseMarker(t *testing.T) {
	tests := map[string]string{
		"motd noise\n" + marker + "/opt/homebrew/bin:/usr/bin\n": "/opt/homebrew/bin:/usr/bin",
		marker + "/a:/b":                     "/a:/b",
		"no marker here":                     "",
		marker + "/x\n" + marker + "/y\nend": "/y",
	}
	for in, want := range tests {
		if got := ParseMarker(in); got != want {
			t.Errorf("ParseMarker(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMergePaths(t *testing.T) {
	tests := []struct {
		name, first, current, sep string
		key                       func(string) string
		want                      string
	}{
		{"unix", "/opt/homebrew/bin:/usr/bin", "/usr/bin:/bin:", ":", nil, "/opt/homebrew/bin:/usr/bin:/bin"},
		{"windows case and trailing slash", `C:\Tools;C:\Windows`, `c:\tools\;C:\Go\bin;;c:\WINDOWS`, ";", windowsKey, `C:\Tools;C:\Windows;C:\Go\bin`},
		{"windows colons stay inside entries", `C:\a;D:\b`, "", ";", windowsKey, `C:\a;D:\b`},
	}
	for _, tt := range tests {
		if got := mergePaths(tt.first, tt.current, tt.sep, tt.key); got != tt.want {
			t.Errorf("%s: mergePaths = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestWaitResolves(t *testing.T) {
	Wait() // must return (bounded by the timeout) even in CI shells
}

// When the login shell can't be read (slow startup files, a timeout), the
// usual install locations still end up on PATH, so Homebrew tools are found.
func TestFallbackDirs(t *testing.T) {
	home := t.TempDir()
	existing := filepath.Join(home, "go", "bin")
	if err := os.MkdirAll(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	got := fallbackDirs(home, exists)
	if !strings.Contains(strings.Join(got, ":"), existing) {
		t.Errorf("fallbackDirs = %v, want it to contain %s", got, existing)
	}
	for _, d := range got {
		if !exists(d) {
			t.Errorf("fallbackDirs returned missing dir %s", d)
		}
	}
	all := fallbackDirs("/h", func(string) bool { return true })
	if all[0] != "/opt/homebrew/bin" {
		t.Errorf("fallbackDirs[0] = %q, want /opt/homebrew/bin", all[0])
	}
}

func TestImportPath(t *testing.T) {
	tests := []struct{ goos, want string }{{"darwin", "login"}, {"linux", "login"}, {"windows", "registry"}}
	for _, tt := range tests {
		if got := importPath(tt.goos); got != tt.want {
			t.Errorf("importPath(%q) = %q, want %q", tt.goos, got, tt.want)
		}
	}
}
