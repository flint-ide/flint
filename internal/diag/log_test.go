package diag

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLogDirPerPlatform(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home directory")
	}
	abs := t.TempDir() // absolute on every system
	cache := filepath.Join(abs, "cache")
	tests := []struct{ goos, state, cache, want string }{
		{"darwin", "/ignored", "", filepath.Join(home, "Library", "Logs", "Flint")},
		{"linux", "", "", filepath.Join(home, ".local", "state", "flint")},
		{"linux", abs, "", filepath.Join(abs, "flint")},
		{"linux", "relative", "", filepath.Join(home, ".local", "state", "flint")},
		{"windows", "", cache, filepath.Join(cache, "Flint", "Logs")},
		{"windows", abs, cache, filepath.Join(cache, "Flint", "Logs")},
	}
	for _, tt := range tests {
		if got := logDir(tt.goos, tt.state, tt.cache); got != tt.want {
			t.Errorf("logDir(%q, %q, %q) = %q, want %q", tt.goos, tt.state, tt.cache, got, tt.want)
		}
	}
}

func TestSetupWithStderr(t *testing.T) {
	for _, tc := range []struct {
		stderr, wantStderr bool
	}{{true, true}, {false, false}} {
		dir := t.TempDir()
		t.Setenv("HOME", dir)
		t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
		errFile, err := os.Create(filepath.Join(dir, "stderr"))
		if err != nil {
			t.Fatal(err)
		}
		prevErr, prevLog := os.Stderr, slog.Default()
		os.Stderr = errFile
		SetupWith(Options{Stderr: tc.stderr})
		slog.Info("hello from the test")
		os.Stderr = prevErr
		slog.SetDefault(prevLog)
		_ = errFile.Close()

		logged, err := os.ReadFile(LogPath())
		if err != nil || !strings.Contains(string(logged), "hello from the test") {
			t.Errorf("Stderr %v: the log file lacks the line (%v): %q", tc.stderr, err, logged)
		}
		onStderr, _ := os.ReadFile(filepath.Join(dir, "stderr"))
		if got := strings.Contains(string(onStderr), "hello from the test"); got != tc.wantStderr {
			t.Errorf("Stderr %v: on stderr = %v, want %v", tc.stderr, got, tc.wantStderr)
		}
	}
}
