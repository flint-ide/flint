package clisock

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"flint/internal/cli"
	"flint/internal/proctree"
	"flint/internal/terminal"
)

// Tree reads the process table (the system's, or a fake in tests).
type Tree interface {
	Parent(pid int) (proctree.Proc, error)
	Args(pid int) ([]string, error)
}

// SystemTree is the system's process table.
type SystemTree struct{}

// Parent is proctree.Parent.
func (SystemTree) Parent(pid int) (proctree.Proc, error) { return proctree.Parent(pid) }

// Args is terminal.ProcessArgs.
func (SystemTree) Args(pid int) ([]string, error) { return terminal.ProcessArgs(pid) }

// Facts are what Flint knows about its own processes when a command arrives.
type Facts struct {
	// Self is Flint's pid; UID the user Flint runs as.
	Self int
	UID  uint32
	// Shells are the shells of Flint's own terminal tabs, by pid.
	Shells map[int]Shell
	// Agents are the program names of agent CLIs (KnownAgents plus the
	// user's configured ones).
	Agents map[string]bool
	// HostPID is the background session host this Flint started
	// (hostmode.Spawned), 0 when none: only terminal tabs run there.
	HostPID int
	// Custom are the user's custom (ACP) agents, so an ancestor that runs
	// one is named after the agent, not its program ("node").
	Custom []CustomAgent
	// Windows: processes have no sessions and no controlling terminals, and
	// programs are named by Windows rules (claude.exe, cmd /c claude.cmd, a
	// script in node_modules). Set by ThisProcess.
	Windows bool
}

// programName names a command line by the rules of the system Flint runs on.
func (f Facts) programName(args []string) string {
	if f.Windows {
		return terminal.ProgramNameOn("windows", args)
	}
	return terminal.ProgramName(args)
}

// CustomAgent is a custom agent's command line, as the settings say.
type CustomAgent struct {
	// ID names the agent ("fake-cli").
	ID string
	// Command and Args are what Flint starts: a name or an absolute path,
	// then the arguments.
	Command string
	Args    []string
}

// customAgent is the ID of the custom agent whose command line args are
// (the program by its base name, then its configured arguments first), ""
// when none is. An interpreter's script counts as the program too
// (ProgramName).
func customAgent(args []string, custom []CustomAgent, windows bool) string {
	if len(args) == 0 {
		return ""
	}
	f := Facts{Windows: windows}
	base, script := commandName(windows, args[0]), f.programName(args)
	for _, c := range custom {
		prog := commandName(windows, c.Command)
		if c.ID == "" || c.Command == "" || prog != base && prog != script {
			continue
		}
		rest := args[1:]
		if prog != base { // the interpreter's script is the program
			rest = rest[min(1, len(rest)):]
		}
		if len(rest) >= len(c.Args) && slices.Equal(rest[:len(c.Args)], c.Args) {
			return c.ID
		}
	}
	return ""
}

// Shell is a terminal tab's shell.
type Shell struct {
	// Tab is the terminal's id.
	Tab string
	// Agent: an agent CLI in the tab reports that it is working or waiting.
	Agent bool
}

// KnownAgents are the program names of agent CLIs Flint recognises in a
// command's ancestry wherever it runs.
var KnownAgents = []string{
	"claude", "codex", "gemini", "opencode", "aider", "cursor-agent", "goose", "amp",
	"qwen", "copilot", "crush", "droid", "kimi", "cline", "auggie", "kiro-cli",
}

// WindowsOutsideFlint is why a command that did not come from one of Flint's
// own terminal tabs is refused when it acts, on Windows.
const WindowsOutsideFlint = "this command did not come from one of Flint's terminal tabs: on Windows Flint cannot tell a terminal outside Flint from a background process, so it changes nothing for it. Run it in a Flint terminal tab."

// maxDepth bounds the walk up the process tree.
const maxDepth = 128

// Classify decides who runs pid, the process at the other end of the
// socket, by walking its ancestors. It is a second line of defence: a
// decision only the user takes (approving a step) is asked in Flint's own
// dialog whoever runs the command (cli.Command.Human), and a process can
// always hide its ancestry (docs/ARCHITECTURE.md, "Command-line socket").
//
//   - An ancestor (or pid itself) of this user that runs an agent CLI
//     (f.Agents, by program name: "node …/claude" is claude) makes it an
//     agent's, wherever it runs.
//   - Reaching Flint makes it an agent's unless the child of Flint it came
//     through is one of Flint's terminal tabs' shells in which no agent CLI
//     reports a state.
//   - Reaching the background host Flint started (f.HostPID, recorded at
//     its start, never recognised by a command line), or the top of the
//     tree (a process whose parent is init or launchd) without Flint, it
//     must come from a terminal: it has a controlling terminal, and its
//     session's leader (the terminal's shell) is itself or one of the
//     ancestors walked (under the host: a child of the host, a tab's
//     shell). A process that left its terminal (a background job whose
//     shell ended, nohup, setsid, a daemon, launchd or cron) is Detached.
//   - A walk that cannot be finished (a process of this user whose parent
//     or command line cannot be read, a tree deeper than maxDepth) is
//     unknown.
//
// An agent's caller is InFlint when the agent runs under a process Flint
// started for an agent rather than under a terminal (underFlint).
//
// Dispatch refuses every command that acts to a detached and an unknown
// caller, and to an agent's unless the agent is not InFlint, the command
// lets agents ask (cli.AgentAsks) and the user says yes in Flint.
func Classify(pid int, t Tree, f Facts) cli.Caller {
	if pid <= 0 {
		return cli.Caller{Unknown: true, What: "this system does not say which process connected"}
	}
	me := cli.Caller{PID: pid}
	if args, err := t.Args(pid); err == nil {
		me.Program = f.programName(args)
	}
	var chain []proctree.Proc
	cur := pid
	for range maxDepth {
		if cur == f.Self {
			return viaFlint(chain, f, me)
		}
		p, err := t.Parent(cur)
		if err != nil {
			if f.Windows && cur != pid {
				// Windows does not re-parent orphans: a parent that has ended
				// leaves its children pointing at it, which is the top of the tree.
				return fromTerminal(chain, me, 0, f)
			}
			return unknown(me, err.Error())
		}
		if p.UID == f.UID {
			args, err := t.Args(cur)
			if err != nil {
				return unknown(me, fmt.Sprintf("the command line of process %d cannot be read", cur))
			}
			if name := f.programName(args); f.Agents[name] {
				if id := customAgent(args, f.Custom, f.Windows); id != "" {
					me.AgentName = id
				}
				me.InFlint = underFlint(cur, t, f)
				return agent(me, name)
			}
		}
		if f.HostPID > 0 && cur == f.HostPID {
			return fromTerminal(chain, me, f.HostPID, f)
		}
		chain = append(chain, p)
		if p.PPID <= 1 {
			return fromTerminal(chain, me, 0, f)
		}
		cur = p.PPID
	}
	return unknown(me, fmt.Sprintf("more than %d processes above it", maxDepth))
}

// underFlint reports whether the agent CLI at pid runs under a process
// Flint started for an agent (a chat, a workflow step, an agent task's
// chat): its walk up reaches Flint through a child of Flint that is not one
// of its terminal tabs' shells, or it is Flint or the background host
// itself. Reaching a tab's shell, the background host (which runs terminal
// tabs only) or the top of the tree is not. A walk that cannot be finished
// counts as under Flint: such an agent is refused, not asked about.
func underFlint(pid int, t Tree, f Facts) bool {
	prev, cur := 0, pid
	for range maxDepth {
		switch {
		case cur == f.Self:
			_, tab := f.Shells[prev]
			return prev == 0 || !tab
		case f.HostPID > 0 && cur == f.HostPID:
			return prev == 0
		}
		p, err := t.Parent(cur)
		if err != nil {
			return true
		}
		if p.PPID <= 1 {
			return false
		}
		prev, cur = cur, p.PPID
	}
	return true
}

func unknown(c cli.Caller, what string) cli.Caller {
	c.Unknown, c.What = true, what
	return c
}

func agent(c cli.Caller, what string) cli.Caller {
	c.Agent, c.What = true, what
	return c
}

// viaFlint decides for a process that descends from Flint: chain is its
// ancestry below Flint, the child of Flint last.
func viaFlint(chain []proctree.Proc, f Facts, me cli.Caller) cli.Caller {
	me.InFlint = true
	if len(chain) == 0 {
		return agent(me, "Flint itself")
	}
	child := chain[len(chain)-1].PID
	if sh, ok := f.Shells[child]; ok {
		me.InFlint = false
		if sh.Agent {
			return agent(me, "an agent CLI in a terminal tab")
		}
		return me
	}
	return agent(me, "a process started by Flint: an agent chat, a workflow step or a run")
}

// fromTerminal decides for a process whose walk ended without Flint: at the
// top of the tree, or (host > 0) at the background host Flint started.
// chain is its ancestry below that point, the caller first. It must have a
// controlling terminal whose session leader is in chain (under the host,
// a child of the host: a tab's shell).
//
// On Windows there are no sessions and no controlling terminals: a command
// is the user's only when its walk ends at a child of the background host (a
// terminal tab's shell); everything else cannot be told from a background
// process and is detached, so it may read and nothing more.
func fromTerminal(chain []proctree.Proc, me cli.Caller, host int, f Facts) cli.Caller {
	if len(chain) == 0 {
		me.InFlint = true
		return agent(me, "the background host itself")
	}
	if f.Windows {
		if host > 0 && chain[len(chain)-1].PPID == host {
			return me
		}
		me.Detached, me.What = true, WindowsOutsideFlint
		return me
	}
	caller := chain[0]
	if !caller.TTY {
		me.Detached, me.What = true, "it has no terminal: it runs in the background or under a service"
		return me
	}
	for _, p := range chain {
		if p.PID == caller.SID && (host == 0 || p.PPID == host) {
			return me
		}
	}
	me.Detached, me.What = true, "it is no longer in the terminal session it was started in"
	return me
}

// commandName is the program name of a command (an absolute path or a
// name), by the naming rules of the system: on Windows lower-cased and
// without .exe, .cmd and so on, as a running process is named.
func commandName(windows bool, command string) string {
	if windows {
		return terminal.ProgramNameOn("windows", []string{command})
	}
	return filepath.Base(command)
}

// AgentNames are KnownAgents plus the program names of the configured
// commands (absolute paths or names; "" is skipped), named by the rules of
// the system Flint runs on.
func AgentNames(configured ...string) map[string]bool {
	return AgentNamesOn(runtime.GOOS == "windows", configured...)
}

// AgentNamesOn is AgentNames with the system's naming rules chosen.
func AgentNamesOn(windows bool, configured ...string) map[string]bool {
	out := map[string]bool{}
	for _, n := range KnownAgents {
		out[n] = true
	}
	for _, c := range configured {
		if c == "" {
			continue
		}
		if n := commandName(windows, c); n != "" && n != "." && n != "/" && n != `\` && n != "flint" {
			out[n] = true
		}
	}
	return out
}

// ThisProcess are the Facts this process knows about itself: its pid and
// its user. The caller adds the shells, the host and the agent names.
func ThisProcess() Facts {
	return Facts{Self: os.Getpid(), UID: proctree.CurrentUID(), Windows: runtime.GOOS == "windows"}
}
