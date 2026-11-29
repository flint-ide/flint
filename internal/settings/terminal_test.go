package settings

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestValidateTerminalShell(t *testing.T) {
	tests := []struct {
		name string
		t    TerminalSettings
		bad  bool
	}{
		{"empty", TerminalSettings{}, false},
		{"name", TerminalSettings{Shell: "pwsh"}, false},
		{"unix path", TerminalSettings{Shell: "/usr/bin/fish", ShellArgs: []string{"-l"}}, false},
		{"windows path", TerminalSettings{Shell: `C:\Program Files\Git\bin\bash.exe`, ShellArgs: []string{"--login", "-i"}}, false},
		{"unc path", TerminalSettings{Shell: `\\host\share\sh.exe`}, false},
		{"args without shell", TerminalSettings{ShellArgs: []string{"-l"}}, true},
		{"relative path", TerminalSettings{Shell: "bin/sh"}, true},
		{"dot-relative", TerminalSettings{Shell: `.\sh.exe`}, true},
		{"name with space", TerminalSettings{Shell: "my shell"}, true},
		{"name with semicolon", TerminalSettings{Shell: "sh;rm"}, true},
		{"line break", TerminalSettings{Shell: "/bin/sh\n"}, true},
		{"too long", TerminalSettings{Shell: "/" + strings.Repeat("a", maxShellLen)}, true},
		{"too many args", TerminalSettings{Shell: "sh", ShellArgs: make([]string, maxShellArgs+1)}, true},
		{"arg with newline", TerminalSettings{Shell: "sh", ShellArgs: []string{"a\nb"}}, true},
		{"arg with NUL", TerminalSettings{Shell: "sh", ShellArgs: []string{"a\x00"}}, true},
		{"long arg", TerminalSettings{Shell: "sh", ShellArgs: []string{strings.Repeat("a", maxShellArgLen+1)}}, true},
	}
	for _, tt := range tests {
		s := Default()
		s.Terminal.Shell, s.Terminal.ShellArgs = tt.t.Shell, tt.t.ShellArgs
		err := Validate(s)
		if (err != nil) != tt.bad {
			t.Errorf("%s: Validate = %v, bad=%v", tt.name, err, tt.bad)
		}
		if err != nil && !strings.HasPrefix(err.Error(), "terminal") {
			t.Errorf("%s: error should name the key: %v", tt.name, err)
		}
		if n := Normalize(s); Validate(n) != nil {
			t.Errorf("%s: Normalize left an invalid value", tt.name)
		}
	}
}

// An old file's terminal object (just the font) reads the same, and the new
// keys default to the system's shell.
func TestOldTerminalObjectReads(t *testing.T) {
	s := Default()
	if err := json.Unmarshal([]byte(`{"terminal":{"fontFamily":"Menlo","fontSize":14,"lineHeight":1.3}}`), &s); err != nil {
		t.Fatal(err)
	}
	if s.Terminal.FontFamily != "Menlo" || s.Terminal.FontSize != 14 || s.Terminal.Shell != "" || len(s.Terminal.ShellArgs) != 0 {
		t.Errorf("terminal = %+v", s.Terminal)
	}
	out, _ := json.Marshal(Default().Terminal)
	if !strings.Contains(string(out), `"fontFamily"`) || !strings.Contains(string(out), `"shell":""`) || !strings.Contains(string(out), `"shellArgs":[]`) {
		t.Errorf("terminal JSON = %s", out)
	}
}
