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
	got := mergePaths("/opt/homebrew/bin:/usr/bin", "/usr/bin:/bin:")
	if want := "/opt/homebrew/bin:/usr/bin:/bin"; got != want {
		t.Errorf("mergePaths = %q, want %q", got, want)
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

func TestImportLoginPath(t *testing.T) {
	tests := []struct {
		goos string
		want bool
	}{{"darwin", true}, {"linux", true}, {"windows", false}}
	for _, tt := range tests {
		if got := importLoginPath(tt.goos); got != tt.want {
			t.Errorf("importLoginPath(%q) = %v, want %v", tt.goos, got, tt.want)
		}
	}
}
