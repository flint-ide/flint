package shellenv

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// fake builds a system for a table row: the paths in have exist, the names in
// onPath are found by look.
func fake(goos string, have []string, onPath map[string]string) system {
	return system{
		goos: goos,
		look: func(name string) (string, error) {
			if p, ok := onPath[name]; ok {
				return p, nil
			}
			return "", errors.New("not found")
		},
		exists: func(p string) bool {
			for _, h := range have {
				if h == p {
					return true
				}
			}
			return false
		},
		getenv:       func(string) string { return "" },
		systemDir:    `C:\Windows\System32`,
		programFiles: `C:\Program Files`,
	}
}

func TestDefaultShell(t *testing.T) {
	const (
		pwshPath  = `C:\Tools\pwsh.exe`
		pwshPF    = `C:\Program Files\PowerShell\7\pwsh.exe`
		winPS     = `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`
		cmdExe    = `C:\Windows\System32\cmd.exe`
		someShell = `/usr/bin/zsh`
	)
	tests := []struct {
		name string
		sys  system
		want string
	}{
		{"darwin", fake("darwin", nil, nil), "/bin/zsh"},
		{"linux bash", fake("linux", []string{"/bin/bash"}, nil), "/bin/bash"},
		{"linux sh", fake("linux", nil, nil), "/bin/sh"},
		{"windows pwsh on PATH", fake("windows", []string{pwshPF, winPS}, map[string]string{"pwsh.exe": pwshPath}), pwshPath},
		{"windows pwsh in Program Files only", fake("windows", []string{pwshPF, winPS}, nil), pwshPF},
		{"windows PowerShell only", fake("windows", []string{winPS}, nil), winPS},
		{"windows nothing else", fake("windows", nil, nil), cmdExe},
	}
	for _, tt := range tests {
		if got := defaultShell(tt.sys); got != tt.want {
			t.Errorf("%s: defaultShell = %q, want %q", tt.name, got, tt.want)
		}
	}
	// SHELL is ignored on Windows, even when set.
	sys := fake("windows", nil, nil)
	sys.getenv = func(string) string { return someShell }
	if got := defaultShell(sys); got != cmdExe {
		t.Errorf("SHELL must not pick the shell on Windows: %q", got)
	}
}

func TestShellKind(t *testing.T) {
	tests := []struct {
		goos, path string
		want       Kind
	}{
		{"linux", "/bin/bash", KindPOSIX},
		{"linux", "/usr/bin/fish", KindPOSIX},
		{"darwin", "/bin/zsh", KindPOSIX},
		{"linux", "/usr/local/bin/pwsh", KindPowerShell},
		{"linux", "/opt/thing", KindUnknown},
		{"linux", `C:\Windows\cmd.exe`, KindUnknown},
		{"windows", `C:\Program Files\PowerShell\7\pwsh.exe`, KindPowerShell},
		{"windows", `C:\Windows\System32\WindowsPowerShell\v1.0\POWERSHELL.EXE`, KindPowerShell},
		{"windows", `C:\Windows\System32\cmd.exe`, KindCmd},
		{"windows", `C:\Program Files\Git\bin\bash.exe`, KindPOSIX},
		{"windows", `C:/msys64/usr/bin/zsh.exe`, KindPOSIX},
		{"windows", `C:\tools\thing.exe`, KindUnknown},
	}
	for _, tt := range tests {
		if got := shellKind(tt.goos, tt.path); got != tt.want {
			t.Errorf("shellKind(%q, %q) = %q, want %q", tt.goos, tt.path, got, tt.want)
		}
	}
}

func TestTerminalShell(t *testing.T) {
	winPS := `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`
	win := fake("windows", []string{winPS}, map[string]string{"bash": `C:\Program Files\Git\bin\bash.exe`})
	unix := fake("linux", []string{"/bin/bash"}, map[string]string{"fish": "/usr/bin/fish"})
	unix.getenv = func(string) string { return "" }
	zsh := fake("linux", nil, nil)
	zsh.getenv = func(string) string { return "/opt/homebrew/bin/zsh" }
	pwshEnv := fake("linux", nil, nil)
	pwshEnv.getenv = func(string) string { return "/usr/local/bin/pwsh" }
	tests := []struct {
		name    string
		sys     system
		setting Shell
		want    Shell
		wantErr bool
	}{
		{"empty on Linux is the login shell", unix, Shell{}, Shell{"/bin/bash", []string{"-l"}}, false},
		{"empty on Unix is $SHELL -l", zsh, Shell{}, Shell{"/opt/homebrew/bin/zsh", []string{"-l"}}, false},
		{"empty on Unix with pwsh as $SHELL keeps -l", pwshEnv, Shell{}, Shell{"/usr/local/bin/pwsh", []string{"-l"}}, false},
		{"empty on Windows", win, Shell{}, Shell{winPS, []string{"-NoLogo"}}, false},
		{"absolute path, default args by kind", win, Shell{Path: `C:\Windows\System32\cmd.exe`}, Shell{`C:\Windows\System32\cmd.exe`, nil}, false},
		{"bare name is looked up", win, Shell{Path: "bash"}, Shell{`C:\Program Files\Git\bin\bash.exe`, []string{"-l"}}, false},
		{"explicit args are kept", unix, Shell{Path: "fish", Args: []string{"-i"}}, Shell{"/usr/bin/fish", []string{"-i"}}, false},
		{"unknown on Unix gets -l", unix, Shell{Path: "/opt/odd"}, Shell{"/opt/odd", []string{"-l"}}, false},
		{"unknown on Windows gets none", win, Shell{Path: `D:\odd.exe`}, Shell{`D:\odd.exe`, nil}, false},
		{"missing name", unix, Shell{Path: "nushell"}, Shell{}, true},
	}
	for _, tt := range tests {
		got, err := terminalShell(tt.sys, tt.setting)
		if (err != nil) != tt.wantErr {
			t.Errorf("%s: err = %v", tt.name, err)
			continue
		}
		if !tt.wantErr && !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: = %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

func TestQuote(t *testing.T) {
	tests := []struct {
		kind    Kind
		in, out string
		wantErr bool
	}{
		{KindPOSIX, "plain-1.go", "plain-1.go", false},
		{KindPOSIX, "a b", "'a b'", false},
		{KindPOSIX, "it's", `'it'\''s'`, false},
		{KindPOSIX, "", "''", false},
		{KindPowerShell, `C:\src\a.go`, `C:\src\a.go`, false},
		{KindPowerShell, "a b", "'a b'", false},
		{KindPowerShell, "it's", "'it''s'", false},
		{KindPowerShell, "it’s", "'it’’s'", false},
		{KindPowerShell, "a,b", "'a,b'", false},
		{KindPowerShell, "@list", "'@list'", false},
		{KindPowerShell, "$env:X", "'$env:X'", false},
		{KindPowerShell, "a\x00b", "", true},
		{KindCmd, `C:\src\a_test.go`, `C:\src\a_test.go`, false},
		{KindCmd, `C:\my src\a.go`, `"C:\my src\a.go"`, false},
		{KindCmd, "a&b", `"a&b"`, false},
		{KindCmd, "(x)^|<>", `"(x)^|<>"`, false},
		{KindCmd, "", `""`, false},
		{KindCmd, `C:\a b\`, `"C:\a b\\"`, false},
		{KindCmd, `C:\a b\\`, `"C:\a b\\\\"`, false},
		{KindCmd, "key=value", `"key=value"`, false},
		{KindCmd, "--flag=1", `"--flag=1"`, false},
		{KindCmd, "a,b", `"a,b"`, false},
		{KindCmd, "a;b", `"a;b"`, false},
		{KindCmd, "=", `"="`, false},
		{KindCmd, `C:\x\a.cmd`, `C:\x\a.cmd`, false},
		{KindCmd, "a+b@c:d", "a+b@c:d", false},
		{KindCmd, `say "hi"`, "", true},
		{KindCmd, "%PATH%", "", true},
		{KindCmd, "hey!", "", true},
		{KindCmd, "a\nb", "", true},
		{KindCmd, "a\x00b", "", true},
	}
	for _, tt := range tests {
		got, err := Quote(tt.kind, tt.in)
		if (err != nil) != tt.wantErr || got != tt.out {
			t.Errorf("Quote(%q, %q) = %q, %v; want %q (error %v)", tt.kind, tt.in, got, err, tt.out, tt.wantErr)
		}
	}
	if _, err := Quote(KindCmd, `a"b`); err == nil || !strings.Contains(err.Error(), "cmd.exe") {
		t.Errorf("the refusal names cmd.exe: %v", err)
	}
}

func TestLineCommand(t *testing.T) {
	t.Setenv("SHELL", "/bin/zsh")
	got := lineCommand("linux", "", "make && echo 'x'")
	if got.Program != UserShell() || !reflect.DeepEqual(got.Args, []string{"-c", "make && echo 'x'"}) || got.CmdLine != "" {
		t.Errorf("unix line = %+v", got)
	}
	got = lineCommand("windows", `C:\Windows\System32`, `npm test -- "a b"`)
	if got.Program != `C:\Windows\System32\cmd.exe` || got.CmdLine != `cmd.exe /d /s /c "npm test -- "a b""` {
		t.Errorf("windows line = %+v", got)
	}
}

func TestLineKind(t *testing.T) {
	if lineKind("windows") != KindCmd || lineKind("linux") != KindPOSIX || lineKind("darwin") != KindPOSIX {
		t.Error("lineKind")
	}
}
