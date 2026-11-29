//go:build windows

package codex

import "testing"

func TestSandboxHomeOnWindowsPaths(t *testing.T) {
	for env, want := range map[string]string{
		"":                 `C:\Users\me\.codex`,
		`D:\cfg\codex`:     `D:\cfg\codex`,
		`\Users\me\codex`:  `C:\Users\me\.codex`,
		`rel\codex`:        `C:\Users\me\.codex`,
		`\\srv\share\home`: `\\srv\share\home`,
	} {
		if got := SandboxHome(`C:\Users\me`, func(string) string { return env }).Root; got != want {
			t.Errorf("CODEX_HOME=%q: %q, want %q", env, got, want)
		}
	}
}
