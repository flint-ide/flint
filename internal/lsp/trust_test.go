package lsp

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestTypeScriptServerIsPinnedToItsOwnTypeScript(t *testing.T) {
	prefix := t.TempDir()
	cli := filepath.Join(prefix, "lib", "node_modules", "typescript-language-server", "lib", "cli.mjs")
	ts := filepath.Join(prefix, "lib", "node_modules", "typescript", "lib", "tsserver.js")
	for _, f := range []string{cli, ts} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("//"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(prefix, "bin", "typescript-language-server")
	_ = os.MkdirAll(filepath.Dir(bin), 0o755)
	if err := os.Symlink(cli, bin); err != nil {
		t.Fatal(err)
	}
	opts, err := initializationOptions(bin)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := opts["tsserver"].(map[string]any)["path"].(string)
	want, _ := filepath.EvalSymlinks(ts)
	if got != want {
		t.Fatalf("tsserver path = %q, want %q", got, want)
	}
	if opts, err := initializationOptions("/usr/local/bin/gopls"); opts != nil || err != nil {
		t.Fatal("options for another server")
	}
}

// Without its own TypeScript the server would use the project's: refuse it.
func TestTypeScriptServerWithoutItsOwnTypeScriptIsRefused(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "typescript-language-server")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := initializationOptions(bin); err == nil {
		t.Fatal("unpinned typescript-language-server allowed")
	}
}

// In an untrusted folder rust-analyzer must not start (its build scripts are
// the project's code); trusting the folder starts it for the open file.
func TestRestrictedModeHoldsBackCodeRunningServers(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "started")
	ra := filepath.Join(dir, "rust-analyzer")
	if err := os.WriteFile(ra, []byte("#!/bin/sh\ntouch "+marker+"\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	trusted := false
	m := NewManager()
	m.lookPath = func(name string) (string, error) {
		if name == "rust-analyzer" {
			return ra, nil
		}
		return "", os.ErrNotExist
	}
	m.Trusted = func(string) bool { return trusted }
	defer m.Shutdown()

	m.Open(root, filepath.Join(root, "main.rs"), "fn main() {}")
	waitFor(t, func() bool { return hasState(m, "restricted") })
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("rust-analyzer started in an untrusted folder")
	}
	trusted = true
	m.Retrust(root)
	waitFor(t, func() bool { _, err := os.Stat(marker); return err == nil })
}

func hasState(m *Manager, word string) bool {
	for _, s := range m.Statuses() {
		if strings.Contains(strings.ToLower(s.Message), word) {
			return true
		}
	}
	return false
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	// Generous: `go test ./...` builds and runs many packages at once, and a
	// fake server that starts in 50 ms alone can take seconds then.
	deadline := time.Now().Add(15 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestCustomServerTrustRule(t *testing.T) {
	setCustom(t, CustomLanguage{Language: "elixir", Label: "Elixir", Extensions: []string{".ex"}, Command: []string{"gopls", "--stdio"}})
	have := map[string]bool{"gopls": true, "clangd": true, "bash-language-server": true, "jdtls": true, "ruby-lsp": true, "yaml-language-server": true}
	tests := []struct {
		name     string
		language string
		trusted  bool
		wantErr  error  // nil: starts
		wantText string // in the error
	}{
		// A custom server is gated even when its command is a known server.
		{"custom untrusted", "elixir", false, ErrRestricted, customServerReason},
		{"custom trusted", "elixir", true, nil, ""},
		{"java untrusted", "java", false, ErrRestricted, "Gradle or Maven"},
		{"ruby untrusted", "ruby", false, ErrRestricted, "Bundler"},
		{"yaml untrusted", "yaml", false, ErrRestricted, "schemas"},
		{"ruby trusted", "ruby", true, nil, ""},
		{"cpp untrusted", "cpp", false, ErrRestricted, "compile_commands.json"},
		{"cpp trusted", "cpp", true, nil, ""},
		{"bash untrusted", "bash", false, nil, ""},
		{"go untrusted", "go", false, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := NewManager()
			m.lookPath = func(name string) (string, error) {
				if have[name] {
					return "/bin/" + name, nil
				}
				return "", os.ErrNotExist
			}
			m.Trusted = func(string) bool { return tt.trusted }
			argv, err := m.commandFor(key{root: "/r", language: tt.language})
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) || !strings.Contains(err.Error(), tt.wantText) {
					t.Fatalf("err = %v, want %v containing %q", err, tt.wantErr, tt.wantText)
				}
				return
			}
			if err != nil || len(argv) == 0 {
				t.Fatalf("commandFor() = %v, %v", argv, err)
			}
			if tt.language == "elixir" && !slices.Equal(argv, []string{"/bin/gopls", "--stdio"}) {
				t.Errorf("argv = %v", argv)
			}
		})
	}
}

func TestCustomServerNotFoundNamesSettings(t *testing.T) {
	setCustom(t, CustomLanguage{Language: "elixir", Label: "Elixir", Extensions: []string{".ex"}, Command: []string{"elixir-ls"}})
	m := NewManager()
	m.lookPath = func(string) (string, error) { return "", os.ErrNotExist }
	_, err := m.commandFor(key{root: "/r", language: "elixir"})
	if !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("err = %v, want ErrNotInstalled", err)
	}
	for _, want := range []string{"Elixir", "Custom language servers", `"elixir-ls"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message %q lacks %q", err, want)
		}
	}
}

// Trusting the folder starts a custom server Restricted Mode held back.
func TestRetrustStartsCustomServer(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "started")
	srv := filepath.Join(dir, "els")
	if err := os.WriteFile(srv, []byte("#!/bin/sh\ntouch "+marker+"\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	setCustom(t, CustomLanguage{Language: "elixir", Extensions: []string{".ex"}, Command: []string{srv}})
	root := t.TempDir()
	trusted := false
	m := NewManager()
	m.Trusted = func(string) bool { return trusted }
	defer m.Shutdown()

	m.Open(root, filepath.Join(root, "a.ex"), "IO.puts 1")
	waitFor(t, func() bool { return hasState(m, "restricted") })
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a custom server started in an untrusted folder")
	}
	trusted = true
	m.Retrust(root)
	waitFor(t, func() bool { _, err := os.Stat(marker); return err == nil })
}
