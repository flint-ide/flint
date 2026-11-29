package clisock

import (
	"strings"
	"testing"
)

// Windows-shaped process trees (no sessions, no terminals, Windows program
// names), classified on any system.
func TestClassifyWindowsTrees(t *testing.T) {
	const flintExe = `C:\Users\a\flint\flint.exe`
	const console = `C:\Users\a\flint\flint.com`
	facts := Facts{
		Self: 100, UID: 0, HostPID: 700, Windows: true,
		Shells: map[int]Shell{400: {Tab: "t1"}},
		Agents: AgentNamesOn(true, `C:\tools\My-Agent.EXE`, "flint.exe"),
		Custom: []CustomAgent{{ID: "mine", Command: `C:\tools\My-Agent.EXE`}},
	}
	win := func(ppid int, args ...string) fakeProc { return fakeProc{ppid: ppid, uid: 0, args: args} }
	base := func(extra fakeTree) fakeTree {
		tree := fakeTree{
			100: win(0, flintExe),
			400: win(100, `C:\Program Files\PowerShell\7\pwsh.exe`, "-NoLogo"),
			700: win(100, flintExe, "--agent-host", "--ready-fd=312"),
		}
		for pid, p := range extra {
			tree[pid] = p
		}
		return tree
	}
	cases := []struct {
		name     string
		tree     fakeTree
		peer     int
		agent    bool
		detached bool
		unknown  bool
		what     string
	}{
		{"typed in a Flint tab", base(fakeTree{500: win(400, console, "run", "approve")}), 500, false, false, false, ""},
		{"typed in a tab of the background host", base(fakeTree{450: win(700, `C:\Windows\System32\cmd.exe`), 500: win(450, console)}), 500, false, false, false, ""},
		{"Windows Terminal outside Flint", base(fakeTree{
			500: win(499, console, "run"), 499: win(498, `C:\Program Files\PowerShell\7\pwsh.exe`),
			498: win(497, `C:\Program Files\WindowsApps\wt.exe`), 497: win(0, `C:\Windows\explorer.exe`),
		}), 500, false, true, false, "terminal tabs"},
		{"its parent has ended", base(fakeTree{500: win(499, console)}), 500, false, true, false, "terminal tabs"},
		{"a direct child of the host is a tab's shell", base(fakeTree{500: win(700, console)}), 500, false, false, false, ""}, // a child of the host is a tab's shell by definition
		{"the caller itself cannot be read", base(nil), 500, false, false, true, ""},
		{"an npm shim: cmd /c claude.cmd", base(fakeTree{
			450: win(400, `C:\Windows\System32\cmd.exe`, "/d", "/s", "/c", `"C:\npm\claude.cmd"`, "--resume"), 500: win(450, console),
		}), 500, true, false, false, "claude"},
		{"node on claude-code", base(fakeTree{
			450: win(400, `C:\Program Files\nodejs\node.exe`, `C:\Users\a\AppData\Roaming\npm\node_modules\@anthropic-ai\claude-code\cli.js`),
			500: win(450, console),
		}), 500, true, false, false, "claude"},
		{"claude.exe", base(fakeTree{450: win(400, `C:\Users\a\.local\bin\CLAUDE.EXE`), 500: win(450, console)}), 500, true, false, false, "claude"},
		{"a configured agent: C:\\tools\\My-Agent.EXE", base(fakeTree{450: win(400, `C:\tools\my-agent.exe`), 500: win(450, console)}), 500, true, false, false, "my-agent"},
		{"a configured agent run as a .cmd shim", base(fakeTree{450: win(400, `C:\Windows\System32\cmd.exe`, "/c", `"C:\tools\My-Agent.cmd"`), 500: win(450, console)}), 500, true, false, false, "my-agent"},
		{"a process started by Flint", base(fakeTree{450: win(100, `C:\tools\runner.exe`), 500: win(450, console)}), 500, true, false, false, "started by Flint"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got := Classify(tt.peer, tt.tree, facts)
			if got.Agent != tt.agent || got.Detached != tt.detached || got.Unknown != tt.unknown {
				t.Errorf("Classify = %+v; want agent=%v detached=%v unknown=%v", got, tt.agent, tt.detached, tt.unknown)
			}
			if tt.what != "" && !strings.Contains(got.What, tt.what) {
				t.Errorf("What = %q, want it to contain %q", got.What, tt.what)
			}
			if tt.detached && got.What != WindowsOutsideFlint {
				t.Errorf("a detached caller gets the Windows reason, got %q", got.What)
			}
		})
	}
}

// A window reopened after the host started attaches to a host whose parent
// (the window that started it) has ended. It learns the host's pid on
// connecting (HostPID), so a command from a background-terminal tab is
// attached; with no host connection it is detached.
func TestClassifyReopenedWindowHostPID(t *testing.T) {
	const console = `C:\Users\a\flint\flint.com`
	win := func(ppid int, args ...string) fakeProc { return fakeProc{ppid: ppid, uid: 0, args: args} }
	tree := fakeTree{
		100: win(0, `C:\Users\a\flint\flint.exe`),
		// The host's parent (pid 99) is gone: Windows does not re-parent.
		700: win(99, `C:\Users\a\flint\flint.exe`, "--agent-host"),
		450: win(700, `C:\Windows\System32\cmd.exe`),
		500: win(450, console, "run", "approve"),
	}
	facts := Facts{Self: 100, Windows: true}
	if got := Classify(500, tree, facts); !got.Detached {
		t.Errorf("without a host connection: %+v, want detached", got)
	}
	facts.HostPID = 700
	if got := Classify(500, tree, facts); got.Detached || got.Agent || got.Unknown {
		t.Errorf("with the host's pid learned on connect: %+v, want attached", got)
	}
}

func TestAgentNamesOnWindows(t *testing.T) {
	n := AgentNamesOn(true, `C:\x\Goose-CLI.EXE`, `D:\flint.exe`, "")
	if !n["goose-cli"] || n["Goose-CLI.EXE"] || n["flint"] {
		t.Errorf("names = %v", n)
	}
	if got := customAgent([]string{`C:\x\GOOSE-cli.exe`, "acp"}, []CustomAgent{{ID: "g", Command: `C:\x\Goose-CLI.EXE`, Args: []string{"acp"}}}, true); got != "g" {
		t.Errorf("customAgent = %q", got)
	}
}
