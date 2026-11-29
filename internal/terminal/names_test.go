package terminal

import (
	"reflect"
	"testing"
)

func TestProgramNameFor(t *testing.T) {
	tests := []struct {
		name     string
		goos     string
		args     []string
		wantName string
		wantRest []string
	}{
		// Unix: unchanged.
		{"unix program", "linux", []string{"/usr/bin/claude", "-p"}, "claude", []string{"-p"}},
		{"unix login shell", "darwin", []string{"-zsh"}, "zsh", nil},
		{"unix interpreter and script", "darwin", []string{"node", "/opt/homebrew/bin/claude", "--resume"}, "claude", []string{"--resume"}},
		{"unix interpreter, script with extension", "linux", []string{"node", "/srv/app/server.js"}, "node", []string{"/srv/app/server.js"}},
		{"unix does not read Windows paths", "linux", []string{`C:\tools\claude.exe`}, `C:\tools\claude.exe`, nil},
		{"unix exe is part of the name", "linux", []string{"/x/CLAUDE.exe"}, "CLAUDE.exe", nil},
		// Windows.
		{"exe", "windows", []string{`C:\Users\a\.local\bin\claude.exe`, "-p"}, "claude", []string{"-p"}},
		{"upper-case cmd shim", "windows", []string{`C:\npm\CLAUDE.CMD`}, "claude", nil},
		{"slashes", "windows", []string{`C:/npm/codex.exe`}, "codex", nil},
		{"ps1", "windows", []string{`C:\s\run.ps1`}, "run", nil},
		{"cmd /c shim", "windows", []string{`C:\Windows\System32\cmd.exe`, "/d", "/s", "/c", `"C:\npm\claude.cmd"`, "--resume"}, "claude", []string{"--resume"}},
		{"cmd /c plain", "windows", []string{"cmd.exe", "/c", "npm", "run", "dev"}, "npm", []string{"run", "dev"}},
		{"cmd alone", "windows", []string{"cmd.exe"}, "cmd", nil},
		{"node with claude-code", "windows", []string{`C:\Program Files\nodejs\node.exe`, `C:\Users\a\AppData\Roaming\npm\node_modules\@anthropic-ai\claude-code\cli.js`, "--resume"}, "claude", []string{"--resume"}},
		{"node with gemini-cli", "windows", []string{`node.exe`, `C:\n\node_modules\@google\gemini-cli\dist\index.js`}, "gemini", nil},
		{"node with codex", "windows", []string{`node.exe`, `C:\n\node_modules\@openai\codex\bin\codex.js`}, "codex", nil},
		{"node with unscoped package", "windows", []string{`node.exe`, `C:\p\node_modules\vite\bin\vite.js`, "build"}, "vite", []string{"build"}},
		{"node with a project script", "windows", []string{`node.exe`, `C:\p\server.js`}, "node", []string{`C:\p\server.js`}},
		{"node with a relative script", "windows", []string{`node.exe`, `server.js`}, "node", []string{"server.js"}},
		{"empty", "windows", nil, "", nil},
	}
	for _, tt := range tests {
		name, rest := programNameFor(tt.goos, tt.args)
		if name != tt.wantName || (len(rest)+len(tt.wantRest) > 0 && !reflect.DeepEqual(rest, tt.wantRest)) {
			t.Errorf("%s: programNameFor = %q %q, want %q %q", tt.name, name, rest, tt.wantName, tt.wantRest)
		}
	}
}

func TestCommandLabelForWindows(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{[]string{`C:\Windows\System32\cmd.exe`, "/d", "/s", "/c", "npm", "run", "dev"}, "npm run dev"},
		{[]string{`C:\Program Files\Go\bin\go.exe`, "test", `C:\src\app\...`}, "go test ..."},
		{[]string{`C:\x\ping.exe`, "-t", "localhost"}, "ping -t localhost"},
		{[]string{`C:\x\tool.exe`, "--token=abc"}, "tool …"},
	}
	for _, tt := range tests {
		if got := commandLabelFor("windows", tt.args); got != tt.want {
			t.Errorf("commandLabelFor(%q) = %q, want %q", tt.args, got, tt.want)
		}
	}
}
