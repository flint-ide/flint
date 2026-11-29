//go:build windows

package claude

import "testing"

func TestSandboxHomeOnWindowsPaths(t *testing.T) {
	for _, tc := range []struct{ env, root, global string }{
		{"", `C:\Users\me\.claude`, `C:\Users\me\.claude.json`},
		{`D:\cfg\claude`, `D:\cfg\claude`, `D:\cfg\claude\.claude.json`},
		{`\Users\me\cfg`, `C:\Users\me\.claude`, `C:\Users\me\.claude.json`}, // rooted, no drive: not absolute
		{`rel\cfg`, `C:\Users\me\.claude`, `C:\Users\me\.claude.json`},
		{`\\srv\share\claude`, `\\srv\share\claude`, `\\srv\share\claude\.claude.json`},
	} {
		h := SandboxHome(`C:\Users\me`, func(string) string { return tc.env })
		if h.Root != tc.root || h.Seed[".claude.json"] != tc.global {
			t.Errorf("CLAUDE_CONFIG_DIR=%q: root %q, global %q", tc.env, h.Root, h.Seed[".claude.json"])
		}
	}
}
