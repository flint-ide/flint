package main

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"

	as "flint/internal/agentsession"
	"flint/internal/config"
	"flint/internal/redact"
)

const (
	maxEngineName     = 64 // an agent name (SessionInfo.Engine)
	eventAgentEvent   = "agent:event"
	agentStartTimeout = 90 * time.Second // first start may authenticate / warm caches
)

// AgentChatAPI runs conversational agent sessions (Claude Code, Codex, ACP agents)
// rendered in Flint's agent panel.
type AgentChatAPI struct {
	app *App
}

// newAgentManager builds the session manager with every installed driver.
func newAgentManager(a *App) *as.Manager {
	m := as.NewManager(a.agentEvent)
	m.SetActionGate(a.actionGate()) // Flint's tools that act always ask (api_mcp_actions.go)
	m.SetQuestionsHook(func() { a.emit(eventChatQuestions) })
	m.SetTurnHook(a.turnStarting)
	registerDrivers(m, a.untrusted, a.agentConfig, a.offerMCP)
	syncCustomAgents(m, nil, a.currentSettings().CustomAgents, a.untrusted, a.offerMCP)
	if p, ok := a.agentPolicy(); ok {
		m.SetPolicy(p)
	}
	return m
}

// agentEvent fans one session event out to everything in Flint that follows
// chats. The order matters.
func (a *App) agentEvent(e as.Event) {
	e = a.keepToolImages(e) // before anyone gets it: from here on it is a reference
	// First: the next prompt's gate must see this turn. The UI, the task
	// queue and a notice (observeChat starts its delivery) can all start a
	// turn once they see a turn_end; counting it later let a defined agent's
	// max-turns be passed by one.
	a.observeUsage(e)
	if e.Kind == as.KindUsageCall || e.Kind == as.KindPlanLimits {
		// Only counted: nothing else needs it, and a transcript stays as it is. The window gets
		// just its number, or the chat would wait for it as for a lost event (lib/reorder.ts).
		a.emit(eventAgentEvent, as.Event{SessionID: e.SessionID, Seq: e.Seq})
		return
	}
	a.emit(eventAgentEvent, e)
	a.observeTaskStart(e)          // before the tracker moves the queue (tasks_queue.go)
	a.tasks.Observe(e)             // agent tasks follow their chats (tasks_state.go)
	a.observeProgress(e)           // "ran it 6 times with the same result" (progress_state.go)
	a.observeChat(e)               // states and output for orchestration, notices (chat_notify.go)
	a.transcript.Load().observe(e) // flint chat show (chat_transcript.go)
	a.featureChatEvent(e)          // local history, agent blame, going back (chat_events.go)
	a.headlessEvent(e)             // the console answers what the chat would (daemon_headless.go)
}

// Agents lists the agents available for chat sessions: the native CLIs found,
// then the custom ACP agents whose command resolves, then the defined agents
// whose engine is installed.
func (c *AgentChatAPI) Agents() []string {
	return c.app.availableAgents()
}

// Start opens a conversation with agent in cwd. When the agent itself does
// not start, an agent task working in cwd is marked failed with the reason
// (the window starts a new task's first chat here, and Open retries it), and
// the error comes back redacted: an agent that exits at launch quotes its
// stderr, and this error is shown and logged.
func (c *AgentChatAPI) Start(agent, cwd string) (as.SessionInfo, error) {
	if err := c.app.prepareFolder(c.app.ctx, cwd); err != nil {
		return as.SessionInfo{}, err
	}
	ctx, cancel := context.WithTimeout(c.app.ctx, agentStartTimeout)
	defer cancel()
	// The UI adds the tab itself when this returns; the "chat:opened" event
	// openChat emits is then a no-op for it (store/agentChat.ts adopt).
	info, err := c.app.openChat(ctx, ChatRequest{Agent: agent, Cwd: cwd})
	var down *agentStartError
	if !errors.As(err, &down) {
		return info, err
	}
	c.app.markStartFailed(c.app.tasksByFolder(cwd), startFailure(err))
	return info, errors.New(redact.Secrets(err.Error()))
}

// Resume reopens a conversation from an earlier run (after a restart). The
// returned ID may differ from sessionID if the agent forked it. engine is the
// SessionInfo.Engine the conversation started on ("" when not known): a
// defined agent resumes on it, whatever its default engine is now.
func (c *AgentChatAPI) Resume(agent, cwd, sessionID, engine string) (as.SessionInfo, error) {
	if len(engine) > maxEngineName || strings.ContainsFunc(engine, unicode.IsControl) {
		return as.SessionInfo{}, errors.New("invalid engine")
	}
	ctx, cancel := context.WithTimeout(c.app.ctx, agentStartTimeout)
	defer cancel()
	return c.app.resumeChat(ctx, agent, cwd, sessionID, engine)
}

// Prompt sends a message; the reply streams as "agent:event" events.
func (c *AgentChatAPI) Prompt(sessionID, text string, attachments []as.Attachment) error {
	return c.app.promptChat(sessionID, text, attachments, true, nil)
}

// Cancel interrupts the running turn.
func (c *AgentChatAPI) Cancel(sessionID string) error { return c.app.agents.Cancel(sessionID) }

// Respond answers a permission request.
func (c *AgentChatAPI) Respond(sessionID, requestID, optionID string) error {
	return c.app.agents.Respond(sessionID, requestID, optionID)
}

// Stop ends a conversation and its agent process, and the agents it started:
// they ran under its grant, which ends with it.
func (c *AgentChatAPI) Stop(sessionID string) error {
	return c.app.stopChatTree(sessionID)
}

// Policy returns which permission requests are answered automatically.
func (c *AgentChatAPI) Policy() as.Policy { return c.app.agents.Policy() }

// SetPolicy changes and remembers the approval policy.
func (c *AgentChatAPI) SetPolicy(p as.Policy) error {
	c.app.agents.SetPolicy(p)
	return c.app.saveAgentPolicy(p)
}

// untrusted reports a folder in Restricted Mode, for the agent drivers'
// chats. A sandboxed agent task's worktree is one for a chat that is not
// confined (the setting was switched off since): its project settings and
// hooks were written by a confined agent. With the setting on, every chat
// there is confined (agentSandbox) and loads them inside the sandbox.
func (a *App) untrusted(cwd string) bool {
	if !a.isTrusted(cwd) {
		return true
	}
	on, _ := a.tasksConfined()
	return !on && a.markedSandboxed(cwd)
}

// untrustedRun reports a folder whose code Flint does not run outside the
// sandbox (runTrusted), for Flint's own agent runs (commit messages,
// inline edits).
func (a *App) untrustedRun(dir string) bool { return !a.runTrusted(dir) }

func (a *App) agentPolicy() (as.Policy, bool) {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	if a.state.AgentPolicy == nil {
		return as.Policy{}, false
	}
	return *a.state.AgentPolicy, true
}

func (a *App) saveAgentPolicy(p as.Policy) error {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	next := a.state
	next.AgentPolicy = &p
	if err := config.SaveJSON(a.statePath(), next); err != nil {
		return err
	}
	a.state = next
	return nil
}

// ChatContext is text on its way into a chat draft (frontend askAgent): the
// prompt and the texts of its attachments.
type ChatContext struct {
	Prompt      string               `json:"prompt"`
	Attachments []ChatContextSnippet `json:"attachments"`
}

// ChatContextSnippet is one attachment of a ChatContext.
type ChatContextSnippet struct {
	Path string `json:"path"`
	// Text is "" for a whole-file or line-range attachment (the agent reads the
	// file), and comes back "" for a file that holds credentials as a whole.
	Text string `json:"text"`
}

// RedactContext redacts what askAgent is about to put in a draft: every hand-off
// to an agent passes through here (redact.ForAgent), so one rule applies to
// all of them. Paths stay as they are: the agent needs them.
func (c *AgentChatAPI) RedactContext(in ChatContext) ChatContext {
	out := ChatContext{Prompt: redact.String(in.Prompt), Attachments: make([]ChatContextSnippet, len(in.Attachments))}
	for i, a := range in.Attachments {
		text, _ := redact.ForAgent(a.Path, a.Text)
		out.Attachments[i] = ChatContextSnippet{Path: a.Path, Text: text}
	}
	return out
}
