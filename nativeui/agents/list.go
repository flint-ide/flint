package agents

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// The Agents panel's list: every chat agent, worktree-task agent and agent
// CLI in a terminal of the window, the ones that need the user first. A port
// of lib/agentList.ts.

// RunState is an agent's state in the list (AgentRunState).
type RunState string

const (
	StateWaiting        RunState = "waiting"
	StateFailed         RunState = "failed"
	StateFinishedUnseen RunState = "finished-unseen"
	StateWorking        RunState = "working"
	StateQueued         RunState = "queued"
	StateIdle           RunState = "idle"
)

var stateRank = map[RunState]int{StateWaiting: 0, StateFailed: 1, StateFinishedUnseen: 2, StateWorking: 3, StateQueued: 4, StateIdle: 5}

var stateLabels = map[RunState]string{
	StateWaiting: "waiting for you", StateFailed: "failed", StateFinishedUnseen: "finished",
	StateWorking: "working", StateQueued: "queued", StateIdle: "idle",
}

var stateHints = map[RunState]string{
	StateWaiting:        "The agent asks for your approval in its chat",
	StateFailed:         "The last turn ended with an error",
	StateFinishedUnseen: "The turn ended while you were in another tab",
	StateWorking:        "The agent is working",
	StateQueued:         "Waits for a working task to settle: its chat has not started",
	StateIdle:           "No turn is running",
}

const terminalWaitingHint = "The agent in this terminal asked for your attention (an approval or a question)"

// Label is the state's badge text.
func (s RunState) Label() string { return stateLabels[s] }

// StateHint is the badge's tooltip (stateHint).
func StateHint(s RunState, kind RowKind, blocked string) string {
	switch {
	case kind == RowTerminal && s == StateWaiting:
		return terminalWaitingHint
	case s == StateQueued && blocked != "":
		return blocked
	}
	return stateHints[s]
}

// NeedsUser: the state asks something of the user.
func (s RunState) NeedsUser() bool {
	return s == StateWaiting || s == StateFailed || s == StateFinishedUnseen
}

// chatState is a chat's state from its transcript, by the rules of
// agenttask.Next: idle, working, waiting, finished or failed (chatState).
func chatState(c *Chat, dormant bool) string {
	if dormant {
		return "idle"
	}
	if c.Busy {
		if c.HasOpenQuestion() {
			return "waiting"
		}
		return "working"
	}
	last := c.lastEnd()
	switch {
	case last == nil:
		return "idle"
	case last.StopReason == "end_turn":
		return "finished"
	case last.StopReason == "cancelled":
		return "idle"
	}
	return "failed"
}

const maxChatTitle = 60

var spaces = regexp.MustCompile(`\s+`)

// ChatTitle is what a chat is about: its first message on one line
// (chatTitle).
func ChatTitle(c *Chat) string {
	text := ""
	for _, it := range c.Items {
		if it.Type == ItemUser {
			text = strings.TrimSpace(spaces.ReplaceAllString(it.Text(), " "))
			break
		}
	}
	if text == "" {
		return "New chat"
	}
	if utf8.RuneCountInString(text) > maxChatTitle {
		r := []rune(text)
		return string(r[:maxChatTitle-1]) + "…"
	}
	return text
}

// RowKind is what a row is.
type RowKind string

const (
	RowChat     RowKind = "chat"
	RowTask     RowKind = "task"
	RowTerminal RowKind = "terminal"
)

// Row is one agent of the list (AgentRow).
type Row struct {
	Key        string
	Kind       RowKind
	SessionID  string
	TaskID     string
	TerminalID string
	Agent      string
	Title      string
	Root       string
	Project    string
	State      RunState
	// Hidden: the chat's tab is settled (not drawn until the agent needs
	// the user).
	Hidden  bool
	Blocked string
}

func trimSlash(p string) string { return strings.TrimRight(p, "/") }

func folderName(p string) string {
	p = trimSlash(p)
	return p[strings.LastIndexByte(p, '/')+1:]
}

func taskStateOf(task string, unseen bool) RunState {
	switch task {
	case "waiting", "working", "failed", "queued":
		return RunState(task)
	case "finished":
		if unseen {
			return StateFinishedUnseen
		}
	}
	return StateIdle
}

// TaskChatState is a task chat's state: Go's task state, unless the chat's
// own transcript is newer (taskChatState). chat is "" for none.
func TaskChatState(task, chat string, unseen bool) RunState {
	switch chat {
	case "waiting":
		return StateWaiting
	case "working":
		if task == "waiting" {
			return StateWaiting
		}
		return StateWorking
	case "finished", "failed":
		if task == "working" || task == "waiting" {
			if chat == "failed" {
				return StateFailed
			}
			if unseen {
				return StateFinishedUnseen
			}
			return StateIdle
		}
	}
	return taskStateOf(task, unseen)
}

// TerminalAgentInput is what the list needs of a terminal tab that runs an
// agent CLI.
type TerminalAgentInput struct {
	ID, Title, Cwd string
	// Command is the running command ("claude --resume"), "" when unknown.
	Command string
	State   string // working, waiting, done, idle; "" before it reports one
	Exited  bool
}

// TerminalAgentKey is the key of a terminal agent in the unseen list.
func TerminalAgentKey(id string) string { return "term:" + id }

func isTerminalAgent(t TerminalAgentInput) bool {
	return !t.Exited && (t.State == "working" || t.State == "waiting" || t.State == "done")
}

func terminalRow(t TerminalAgentInput, unseen bool) Row {
	state := StateWorking
	switch t.State {
	case "done":
		state = StateIdle
		if unseen {
			state = StateFinishedUnseen
		}
	case "waiting":
		state = StateWaiting
	}
	agent := strings.Split(t.Command, " ")[0]
	if agent == "" {
		agent = "terminal"
	}
	return Row{Key: TerminalAgentKey(t.ID), Kind: RowTerminal, TerminalID: t.ID, Agent: agent, Title: t.Title,
		Root: t.Cwd, Project: folderName(t.Cwd), State: state}
}

// ChatInput is what the list needs of a chat.
type ChatInput struct {
	ID, Agent, Cwd string
	Chat           *Chat
	Dormant        bool
}

// ListInput are the list's inputs (AgentListInput).
type ListInput struct {
	Chats     []ChatInput // in the order they were opened
	Tasks     []TaskView
	Unseen    []string
	Settled   []string
	Terminals []TerminalAgentInput
}

// Rows is every live agent of the window, most urgent first, stable within a
// state (agentRows).
func Rows(in ListInput) []Row {
	var live []TaskView
	for _, t := range in.Tasks {
		if !t.Stale {
			live = append(live, t)
		}
	}
	var rows []Row
	for _, s := range in.Chats {
		var task *TaskView
		for i := range live {
			if trimSlash(live[i].Worktree) == trimSlash(s.Cwd) {
				task = &live[i]
				break
			}
		}
		mine := slices.Contains(in.Unseen, s.ID)
		r := Row{Key: "chat:" + s.ID, SessionID: s.ID, Agent: s.Agent, Root: s.Cwd, Project: folderName(s.Cwd), Hidden: slices.Contains(in.Settled, s.ID)}
		if task != nil {
			chat := ""
			if !s.Dormant {
				chat = chatState(s.Chat, false)
			}
			r.Kind, r.TaskID, r.Title, r.State = RowTask, task.ID, task.Title, TaskChatState(task.State, chat, mine)
		} else {
			st := chatState(s.Chat, s.Dormant)
			r.Kind, r.Title = RowChat, ChatTitle(s.Chat)
			switch {
			case st == "finished" && mine:
				r.State = StateFinishedUnseen
			case st == "finished":
				r.State = StateIdle
			default:
				r.State = RunState(st)
			}
		}
		rows = append(rows, r)
	}
	// A queued task has no chat yet but is an agent that will start.
	for _, t := range live {
		if t.State != "queued" || slices.ContainsFunc(in.Chats, func(s ChatInput) bool { return trimSlash(s.Cwd) == trimSlash(t.Worktree) }) {
			continue
		}
		rows = append(rows, Row{Key: "task:" + t.ID, Kind: RowTask, TaskID: t.ID, Agent: t.Agent, Title: t.Title, Root: t.Worktree,
			Project: folderName(t.Worktree), State: StateQueued, Blocked: t.Blocked})
	}
	for _, t := range in.Terminals {
		if isTerminalAgent(t) {
			rows = append(rows, terminalRow(t, slices.Contains(in.Unseen, TerminalAgentKey(t.ID))))
		}
	}
	slices.SortStableFunc(rows, func(a, b Row) int { return stateRank[a.State] - stateRank[b.State] })
	return rows
}

// AttentionCount is how many agents wait for the user (attentionCount).
func AttentionCount(rows []Row) int {
	n := 0
	for _, r := range rows {
		if r.State.NeedsUser() {
			n++
		}
	}
	return n
}

// FirstNeedingAttention is the first row that needs the user and has a tab
// to show (firstNeedingAttention).
func FirstNeedingAttention(rows []Row) (Row, bool) {
	for _, r := range rows {
		if (r.SessionID != "" || r.TerminalID != "") && r.State.NeedsUser() {
			return r, true
		}
	}
	return Row{}, false
}

// NextUnseen: chats whose latest turn ended while their tab was not the open
// one; an entry stays until its tab is shown or it closes (nextUnseen).
func NextUnseen(unseen, ended []string, active string, live []string) []string {
	var out []string
	for _, id := range append(slices.Clone(unseen), ended...) {
		if id != active && slices.Contains(live, id) && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}
