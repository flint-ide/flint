package settings

import (
	"strings"
	"testing"
)

func TestCheckDebug(t *testing.T) {
	for _, tc := range []struct {
		name string
		d    Debug
		want string // "" = accepted
	}{
		{"defaults", Debug{}, ""},
		{"names and paths", Debug{Python: "python3.12", JSDebug: "~/js-debug/src/dapDebugServer.js", Node: "/opt/node/bin/node"}, ""},
		{"relative path", Debug{Python: ".venv/bin/python"}, "debug.python: must be"},
		{"option", Debug{Node: "--inspect"}, "debug.node: path \"--inspect\" may not start with -"},
		{"newline", Debug{JSDebug: "/a\n/b"}, "debug.jsDebug: invalid path"},
		{"too long", Debug{Python: "/" + strings.Repeat("a", maxToolPath)}, "debug.python: path longer"},
	} {
		err := CheckDebug(tc.d)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: CheckDebug = %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestDebugSettingsLoadForgivinglySaveStrictly(t *testing.T) {
	s, err := decode([]byte(`{"debug": {"python": "./python", "node": "/usr/bin/node"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if s.Debug != (Debug{Node: "/usr/bin/node"}) {
		t.Errorf("Debug = %+v, want the bad interpreter dropped", s.Debug)
	}
	if Default().Debug != (Debug{}) {
		t.Errorf("default = %+v", Default().Debug)
	}
	bad := Default()
	bad.Debug.Python = "-c"
	if Validate(bad) == nil {
		t.Error("Validate accepted an option as the interpreter")
	}
}

func TestCheckToolPathPerSystem(t *testing.T) {
	tests := []struct {
		goos, path string
		ok         bool
	}{
		{"linux", "/usr/bin/node", true},
		{"linux", "tools/node", false},
		{"linux", "C:/tools/node", false},
		{"windows", `C:\Program Files\nodejs\node.exe`, true},
		{"windows", "C:/tools/node.exe", true},
		{"windows", `\\srv\tools\node.exe`, true},
		{"windows", "node", true},
		{"windows", "~/tools/node.exe", true},
		{"windows", `tools\node.exe`, false},
		{"windows", `.\node.exe`, false},
		{"windows", `\node.exe`, false},
		{"windows", "/node.exe", false},
		{"windows", "C:node.exe", false},
	}
	for _, tt := range tests {
		if err := checkToolPath(tt.goos, tt.path); (err == nil) != tt.ok {
			t.Errorf("checkToolPath(%s, %q) = %v, want ok %v", tt.goos, tt.path, err, tt.ok)
		}
	}
}
