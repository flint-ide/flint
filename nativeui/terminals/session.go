package terminals

import (
	"encoding/json"
	"regexp"
	"strings"
	"sync"

	iremote "flint/internal/remote"
	"flint/internal/terminal"
	"flint/nativeui/session"
	"flint/nativeui/shell"
)

// The terminal tabs' part of the session (store/session.ts captureTab and
// apply, kind "terminal"): a terminal in the workspace is saved with its
// folder (the shell's, asked live), its last output, its fixed title, tag,
// environment and project, and the agent CLI it ran (claude, codex). It
// comes back as a new shell in that folder (the project when the folder is
// gone) with the output dimmed above and the agent CLI started again on its
// conversation (lib/terminalResume.ts); while the background host still
// runs it, it attaches instead (lib/backgroundTerminals.ts restoreMode); a
// terminal on a machine only ever re-attaches, or opens ended when the
// machine is no longer configured (lib/machines.ts restoreRemoteTab).

// SessionBackend is implemented by a Backend that can save and restore
// terminals; without it terminals are saved with their last known folder
// and no agent, and a terminal on a machine opens ended.
type SessionBackend interface {
	// Cwd is the folder the shell is in now ("" when unknown).
	Cwd(id string) string
	// Resume is the agent CLI running in the terminal and its
	// conversation; the zero value when none.
	Resume(id string) terminal.Resume
	// MachineIDs are the machines of Settings ▸ Machines.
	MachineIDs() []string
}

// agentIn is what each live terminal ran at its last save (terminal id →
// what to resume); a shell that is gone keeps what it ran last.
type agentIn struct {
	mu sync.Mutex
	m  map[string]*session.Resume
}

func (a *Area) publishSession() {
	a.agents = &agentIn{m: map[string]*session.Resume{}}
	a.s.Bus.Publish(session.Kind{Saved: "terminal", Tab: TabKind, Save: a.saveTab, Prepare: a.prepare, Restore: a.restoreTab})
}

func (a *Area) saveTab(tab *shell.Tab, f session.Folders) func() any {
	t := a.lookup(strings.TrimPrefix(tab.ID, "term:"))
	if t == nil || !f.Has(t.project) && !f.Inside(t.cwd) {
		return nil
	}
	live := t.exitCode == nil
	v := session.TerminalTab{Kind: "terminal", ID: t.id, Title: tab.Title, Pinned: t.pinned != "", Env: t.env, Tag: t.tag,
		Cwd: t.cwd, Project: t.project}
	running := t.command != ""
	sb, _ := a.b.(SessionBackend)
	screen, agents := t.screen, a.agents
	return func() any {
		if live && sb != nil {
			if cwd := sb.Cwd(v.ID); cwd != "" {
				v.Cwd = cwd
			}
			// Only while a command runs: at the prompt there is no agent to
			// come back to.
			var r *session.Resume
			if running {
				r = CoerceResume(sb.Resume(v.ID))
			}
			agents.mu.Lock()
			agents.m[v.ID] = r
			agents.mu.Unlock()
		}
		agents.mu.Lock()
		v.Resume = agents.m[v.ID]
		agents.mu.Unlock()
		v.Output = RecentOutput(screen, session.ScrollbackLines)
		return v
	}
}

// lineReader is what RecentOutput reads (a vt.Screen).
type lineReader interface {
	Rows() int
	LineText(row int) string
}

// RecentOutput is the terminal's last lines (readBuffer): trailing blank
// lines dropped, at most max. Lines the terminal wrapped stay separate.
func RecentOutput(s lineReader, max int) string {
	n := s.Rows()
	var lines []string
	for r := n - 2*max; r < n; r++ {
		if r >= 0 {
			lines = append(lines, s.LineText(r))
		}
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > max {
		lines = lines[len(lines)-max:]
	}
	return strings.Join(lines, "\n")
}

var sessionIDRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// CoerceResume keeps a known agent and a well-formed id (coerceResume);
// nil for none.
func CoerceResume(r terminal.Resume) *session.Resume {
	if r.Agent != "claude" && r.Agent != "codex" {
		return nil
	}
	out := &session.Resume{Agent: r.Agent}
	if r.Agent == "claude" && sessionIDRe.MatchString(r.Session) {
		out.Session = r.Session
	}
	return out
}

// ResumeCommand is the line that continues the conversation; "" for none.
func ResumeCommand(r *session.Resume) string {
	if r == nil {
		return ""
	}
	c := CoerceResume(terminal.Resume{Agent: r.Agent, Session: r.Session})
	switch {
	case c == nil:
		return ""
	case c.Agent == "codex":
		return "codex resume --last"
	case c.Session != "":
		return "claude --resume " + c.Session
	}
	return "claude --continue"
}

// restorePrep is what restoring needs from the backend.
type restorePrep struct {
	dirs     map[string]bool // saved folders that exist
	live     map[string]bool // terminals the background host holds
	machines map[string]bool // configured machines
}

func (a *Area) prepare(tabs []json.RawMessage, f session.Folders) any {
	p := restorePrep{dirs: map[string]bool{}, live: map[string]bool{}, machines: map[string]bool{}}
	remote := false
	for _, raw := range tabs {
		var t session.TerminalTab
		if !session.Decode(raw, &t) {
			continue
		}
		if iremote.IsRemoteID(t.ID) {
			remote = true
		} else if f.Exists != nil && t.Cwd != "" {
			p.dirs[t.Cwd] = f.Exists(t.Cwd)
		}
	}
	for _, t := range a.b.Live().Terminals {
		p.live[t.ID] = true
	}
	if sb, ok := a.b.(SessionBackend); ok && remote {
		for _, id := range sb.MachineIDs() {
			p.machines[id] = true
		}
	}
	return p
}

func (a *Area) restoreTab(raw json.RawMessage, prep any, f session.Folders) string {
	var t session.TerminalTab
	if !session.Decode(raw, &t) {
		return ""
	}
	p, _ := prep.(restorePrep)
	project := f.Root()
	if t.Project != "" && f.Has(t.Project) {
		project = t.Project
	}
	title := ""
	if t.Pinned {
		title = t.Title
	}
	a.mu.Lock()
	claimed := t.ID != "" && a.terms[t.ID] != nil
	a.mu.Unlock()
	if iremote.IsRemoteID(t.ID) {
		if claimed {
			return ""
		}
		r := NewRequest{Title: title, Background: true, Project: project, AttachID: t.ID}
		if machine, _, err := iremote.SplitID(t.ID); err != nil || !p.machines[machine] {
			reason := `The machine "` + machine + `" is no longer in Settings ▸ Machines, so this terminal cannot be reached.`
			if t.Output != "" {
				reason = t.Output + "\n── restored ──\n" + reason
			}
			r.EndedWith = reason
		}
		return TabID(a.Create(r))
	}
	if t.ID != "" && p.live[t.ID] && !claimed {
		// Still running in the background host: shown as it is.
		return TabID(a.Create(NewRequest{Cwd: t.Cwd, Title: title, Background: true, Project: project, Env: t.Env, Tag: t.Tag,
			AttachID: t.ID}))
	}
	cwd := project
	if p.dirs[t.Cwd] {
		cwd = t.Cwd
	}
	// The agent's conversation belongs to the folder it ran in.
	input := ""
	if cwd == t.Cwd {
		input = ResumeCommand(t.Resume)
	}
	return TabID(a.Create(NewRequest{Cwd: cwd, Title: title, Restored: t.Output, Background: true, Project: project,
		Env: t.Env, Tag: t.Tag, Input: input}))
}
