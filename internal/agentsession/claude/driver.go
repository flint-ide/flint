// Package claude drives the native Claude Code CLI (`claude`) through its
// headless stream-json mode and translates it into agentsession events.
//
// One long-lived process runs per session:
//
//	claude -p --input-format stream-json --output-format stream-json --verbose
//	       --include-partial-messages --permission-prompt-tool stdio
//	       --permission-mode <mode> --session-id <uuid> [--model <m>] [extra...]
//
// Resume replaces --session-id with --resume <uuid> to continue a saved
// conversation. A session started or resumed with additional folders
// (agentsession.WithFolders) gets one "--add-dir <folder>" pair per folder,
// on start and on resume alike.
//
// Fork adds --fork-session, --session-id with the new id and
// --resume-session-at <uuid>, the last transcript entry the copy keeps: the
// flags behind the Agent SDK's forkSession and resumeSessionAt options. Claude
// Code exits when the entry is not in the conversation.
//
// Each Prompt writes one stream-json user message to stdin; the turn ends
// with a "result" line. Permission prompts arrive as control_request
// can_use_tool and are answered with control_response; Cancel sends an
// interrupt control_request. See wire.go for the observed message shapes.
package claude

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"flint/internal/agent"
	"flint/internal/agentsession"
	"flint/internal/execpath"
	"flint/internal/shellenv"
)

// AgentName is SessionInfo.Agent for this driver.
const AgentName = "claude"

const (
	defaultBinary         = "claude"
	defaultPermissionMode = "default"
	// startTimeout bounds the initialize handshake when Start's ctx has no
	// deadline of its own.
	startTimeout = 60 * time.Second
)

// cancelGrace is how long Prompt waits, after its ctx is cancelled and the
// interrupt was sent, for the CLI to end the turn before the session is
// stopped. A variable for tests.
var cancelGrace = 15 * time.Second

// waitShellEnv blocks until the login-shell PATH was imported. A variable
// for tests.
var waitShellEnv = shellenv.Wait

// defaultEnv is set for the CLI unless Options.Env overrides it. Headless
// Claude Code ships without a planning tool; this enables its task-list
// tools (TaskCreate/TaskUpdate), which are shown as the session plan.
var defaultEnv = []string{"CLAUDE_CODE_ENABLE_TODO_TOOLS=1"}

// inheritedEnvDrop lists variables that would make the child believe it runs
// inside another Claude Code session (when Flint itself was started from one).
var inheritedEnvDrop = []string{"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_SSE_PORT"}

// Options configure the driver.
type Options struct {
	// Binary is the claude executable; empty means "claude" resolved via the
	// login-shell PATH (then common install locations).
	Binary string
	// Model is passed as --model (an alias like "sonnet" or a full name).
	Model string
	// PermissionMode is passed as --permission-mode ("default" when empty).
	PermissionMode string
	// ExtraArgs are the user's extra arguments. They go before Flint's own
	// flags, may not name the flags Flint sets (agent.CheckArgs) and are left
	// out in untrusted folders (agent.ComposeArgs).
	ExtraArgs []string
	// Env holds extra KEY=VALUE entries; later entries win.
	Env []string
	// Untrusted reports a folder the user hasn't trusted: sessions there load
	// only the user's settings, so the project's .claude/settings.json hooks
	// and permission rules don't apply (-p mode skips Claude Code's own
	// workspace-trust prompt). Nil trusts every folder.
	Untrusted func(cwd string) bool
	// MCP offers Flint's own read-only MCP server to the session (--mcp-config,
	// next to any the user configured). Nil offers none.
	MCP agentsession.MCPProvider
	// Settings, when set, is read on every Start and Resume and replaces Binary,
	// Model and ExtraArgs, so settings changes apply to new sessions without
	// re-creating the driver.
	Settings func() agent.Config
	// Instructions, when set, are standing instructions for every
	// conversation (a defined agent's, internal/agentdefs), passed on start
	// and resume as one --append-system-prompt=… argument, so the text is
	// never parsed as flags.
	Instructions string
	// Profile narrows what every session may do (a defined agent's,
	// agentsession.Profile): the tools it leaves out are disallowed
	// (--disallowedTools, which no allow rule undoes), and a profile that
	// narrows approvals keeps the "default" permission mode, so edits reach
	// Flint as questions.
	Profile agentsession.Profile

	// reviewer: the session is a reviewer chat (agentsession.Reviewer);
	// set per session by start, never by a caller.
	reviewer bool
	// fork: the session starts as a copy; set per session by start.
	fork forkPoint
}

// disallowedTools are Claude Code's tools of each tool set a profile can
// leave out.
var disallowedTools = map[string][]string{
	agentsession.ToolSetEdit:     {"Edit", "Write", "MultiEdit", "NotebookEdit"},
	agentsession.ToolSetCommands: {"Bash", "BashOutput", "KillShell"},
	agentsession.ToolSetWeb:      {"WebFetch", "WebSearch"},
}

// profileArgs are the flags of profile p: --disallowedTools with each tool
// it leaves out, as separate values (the option is variadic: Flint's next
// flag ends it).
func profileArgs(p agentsession.Profile) []string {
	var tools []string
	for _, set := range agentsession.ProfileTools {
		if !p.Has(set) {
			tools = append(tools, disallowedTools[set]...)
		}
	}
	if len(tools) == 0 {
		return nil
	}
	return append([]string{"--disallowedTools"}, tools...)
}

// Profile is the profile every session of d runs with
// (agentsession.Profiled).
func (d *Driver) Profile() agentsession.Profile { return d.opts.Profile }

// current returns the options for a new session.
func (o Options) current() Options {
	if o.Settings == nil {
		return o
	}
	c := o.Settings()
	out := o
	out.Binary, out.Model, out.ExtraArgs = c.Path, c.Model, c.Args
	return out
}

// Driver runs Claude Code sessions. It is safe for concurrent use.
type Driver struct {
	opts Options

	mu       sync.Mutex
	sessions map[string]*session
	closed   bool
}

var (
	_ agentsession.Driver = (*Driver)(nil)
	_ agentsession.Forker = (*Driver)(nil)
)

// New returns a driver; no process is started until Start.
func New(opts Options) *Driver {
	return &Driver{opts: opts, sessions: map[string]*session{}}
}

// Start spawns a claude process for a new conversation in cwd and performs
// the initialize handshake. ctx bounds the handshake only.
func (d *Driver) Start(ctx context.Context, cwd string, sink agentsession.Sink) (agentsession.SessionInfo, error) {
	id, err := newSessionID()
	if err != nil {
		return agentsession.SessionInfo{}, err
	}
	return d.start(ctx, cwd, id, false, forkPoint{}, sink)
}

// Resume reopens an earlier conversation (claude --resume) under the same id.
func (d *Driver) Resume(ctx context.Context, cwd, sessionID string, sink agentsession.Sink) (agentsession.SessionInfo, error) {
	if !isSessionID(sessionID) {
		return agentsession.SessionInfo{}, fmt.Errorf("claude: invalid session id %q", sessionID)
	}
	return d.start(ctx, cwd, sessionID, true, forkPoint{}, sink)
}

// forkPoint is where a forked conversation comes from: the session and the
// last entry of its transcript to keep.
type forkPoint struct{ session, at string }

// Fork implements agentsession.Forker.
func (d *Driver) Fork(ctx context.Context, cwd, sessionID, position string, sink agentsession.Sink) (agentsession.SessionInfo, error) {
	if !isSessionID(sessionID) || !isSessionID(position) {
		return agentsession.SessionInfo{}, fmt.Errorf("claude: invalid point %q of session %q", position, sessionID)
	}
	id, err := newSessionID()
	if err != nil {
		return agentsession.SessionInfo{}, err
	}
	return d.start(ctx, cwd, id, true, forkPoint{session: sessionID, at: position}, sink)
}

func (d *Driver) start(ctx context.Context, cwd, id string, resume bool, fork forkPoint, sink agentsession.Sink) (agentsession.SessionInfo, error) {
	if sink == nil {
		return agentsession.SessionInfo{}, errors.New("claude: nil sink")
	}
	if !filepath.IsAbs(cwd) {
		return agentsession.SessionInfo{}, fmt.Errorf("claude: cwd %q is not absolute", cwd)
	}
	if info, err := os.Stat(cwd); err != nil || !info.IsDir() {
		return agentsession.SessionInfo{}, fmt.Errorf("claude: cwd %q is not a directory", cwd)
	}
	if d.isClosed() {
		return agentsession.SessionInfo{}, ErrClosed
	}
	opts := d.opts.current()
	opts.fork = fork
	if m := agentsession.Model(ctx); m != "" {
		opts.Model = m
	}
	// Flint's own additional folders (a joint agent task's other worktrees),
	// checked here too: trusted like cwd, existing, absolute.
	folders := agentsession.Folders(ctx)
	if err := agentsession.CheckFolders(cwd, folders, opts.Untrusted); err != nil {
		return agentsession.SessionInfo{}, fmt.Errorf("claude: %w", err)
	}
	path, err := resolveBinary(opts.Binary)
	if err != nil {
		return agentsession.SessionInfo{}, err
	}
	d.mu.Lock()
	_, taken := d.sessions[id]
	d.mu.Unlock()
	if taken {
		return agentsession.SessionInfo{}, fmt.Errorf("claude: session %s is already open", id)
	}
	var mcp *agentsession.MCPServer
	if srv, ok := opts.MCP.Offer(ctx, cwd); ok {
		mcp = &srv
	}
	// A reviewer chat (agentsession.WithReviewer) loads no more of its
	// folder than an untrusted one: the code under review wrote it.
	isolated := opts.Untrusted != nil && opts.Untrusted(cwd) || agentsession.Reviewer(ctx)
	if agentsession.Reviewer(ctx) {
		// Read only (no shell), the default permission mode, and the
		// deny rules: what Flint decides and what the engine does agree.
		opts.Profile = agentsession.ReviewerProfile(opts.Profile)
		opts.reviewer = true
	}
	args, err := buildArgs(id, resume, opts, isolated, mcp, folders)
	if err != nil {
		mcp.Revoke()
		return agentsession.SessionInfo{}, fmt.Errorf("claude: %w", err)
	}
	// A confined chat (agentsession.WithConfiner) starts through the
	// sandbox launcher; argv and env as they are otherwise.
	argv, env, err := agentsession.Confine(ctx, append([]string{path}, args...), buildEnv(slices.Concat(opts.Env, agentsession.Env(ctx)), cwd, mcp))
	if err != nil {
		mcp.Revoke()
		return agentsession.SessionInfo{}, fmt.Errorf("claude: %w", err)
	}
	s, err := spawn(argv, resume, cwd, env, id, mcp != nil, sink)
	if err != nil {
		mcp.Revoke()
		return agentsession.SessionInfo{}, err
	}
	// The session's token dies with its process, however it ends.
	go func() {
		<-s.done
		mcp.Revoke()
	}()
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, startTimeout)
		defer cancel()
	}
	raw, err := s.control(ctx, subtypeInitialize)
	if err != nil {
		var exitErr *ExitError
		if !errors.As(err, &exitErr) {
			if tail := strings.TrimSpace(s.stderr.Tail(stderrInError)); tail != "" {
				err = fmt.Errorf("%w; stderr: %s", err, tail)
			}
		}
		s.shutdown()
		return agentsession.SessionInfo{}, fmt.Errorf("claude: start session: %w", err)
	}
	model := resolveModel(raw, opts.Model)
	s.mu.Lock()
	s.model = model
	s.mu.Unlock()

	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		s.shutdown()
		return agentsession.SessionInfo{}, ErrClosed
	}
	d.sessions[id] = s
	d.mu.Unlock()
	return agentsession.SessionInfo{ID: id, Agent: AgentName, Model: model, Cwd: cwd}, nil
}

// Prompt sends a user message and blocks until the turn ends. Cancelling ctx
// interrupts the turn; Prompt then still waits (up to cancelGrace) for the
// CLI to wind down and returns StopCancelled.
func (d *Driver) Prompt(ctx context.Context, sessionID, text string, attachments []agentsession.Attachment) (string, error) {
	s, err := d.session(sessionID)
	if err != nil {
		return "", err
	}
	msg, err := buildUserMessage(text, attachments)
	if err != nil {
		return "", err
	}
	t, err := s.beginTurn()
	if err != nil {
		return "", err
	}
	if err := s.write(msg); err != nil {
		// The pipe broke: the process is going away and supervise will end
		// the turn with its exit error.
		go s.shutdownAsFailure()
	}
	select {
	case <-t.done:
		return t.stop, t.err
	case <-ctx.Done():
	}
	_ = s.cancelTurn(t)
	timer := time.NewTimer(cancelGrace)
	defer timer.Stop()
	select {
	case <-t.done:
	case <-timer.C:
		s.shutdown()
		<-t.done
	}
	return t.stop, t.err
}

// RefusesImages implements agentsession.ImageTaker: every Claude Code that
// speaks stream-json takes image blocks in a user message, and every Claude
// model reads them.
func (d *Driver) RefusesImages(context.Context, string) string { return "" }

// Cancel interrupts the running turn, if any.
func (d *Driver) Cancel(sessionID string) error {
	s, err := d.session(sessionID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	t := s.turn
	s.mu.Unlock()
	if t == nil {
		return nil
	}
	return s.cancelTurn(t)
}

// Respond answers a pending permission request with an option ID
// (agentsession.AllowOnce, AllowAlways or RejectOnce).
func (d *Driver) Respond(sessionID, requestID, optionID string) error {
	s, err := d.session(sessionID)
	if err != nil {
		return err
	}
	return s.respond(requestID, optionID)
}

// Refuse rejects a pending permission request and tells the model why
// (agentsession.Refuser): a reviewer reads what it may do instead.
func (d *Driver) Refuse(sessionID, requestID, reason string) error {
	s, err := d.session(sessionID)
	if err != nil {
		return err
	}
	return s.answer(requestID, agentsession.RejectOnce, reason)
}

// Stop ends a session and its process tree. A running turn ends with
// StopCancelled. It must not be called from the sink.
func (d *Driver) Stop(sessionID string) error {
	d.mu.Lock()
	s := d.sessions[sessionID]
	delete(d.sessions, sessionID)
	d.mu.Unlock()
	if s == nil {
		return fmt.Errorf("%w: %s", ErrUnknownSession, sessionID)
	}
	s.shutdown()
	return nil
}

// Close stops every session and rejects further Starts. It is safe to call
// more than once and must not be called from a sink.
func (d *Driver) Close() error {
	d.mu.Lock()
	d.closed = true
	sessions := d.sessions
	d.sessions = map[string]*session{}
	d.mu.Unlock()
	var wg sync.WaitGroup
	for _, s := range sessions {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.shutdown()
		}()
	}
	wg.Wait()
	return nil
}

// Model reports the model the session last reported (system/init), or the
// one resolved at Start.
func (d *Driver) Model(sessionID string) (string, error) {
	s, err := d.session(sessionID)
	if err != nil {
		return "", err
	}
	return s.currentModel(), nil
}

func (d *Driver) session(id string) (*session, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil, ErrClosed
	}
	s := d.sessions[id]
	if s == nil {
		return nil, fmt.Errorf("%w: %s", ErrUnknownSession, id)
	}
	return s, nil
}

func (d *Driver) isClosed() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.closed
}

// shutdownAsFailure kills the process without marking the stop as intended,
// so the running turn ends with the exit error.
func (s *session) shutdownAsFailure() {
	_ = terminateTree(s.cmd.Process)
	select {
	case <-s.done:
	case <-time.After(killGrace):
		_ = killTree(s.cmd.Process)
	}
}

// buildArgs assembles the CLI command line. resume continues the saved
// conversation sessionID instead of starting a new one under that id. The
// user's extra arguments come first, so Flint's flags (the stream protocol,
// the permission prompt and, in untrusted folders and for a reviewer chat
// (untrusted is then true), --setting-sources user, which leaves out the
// folder's .claude settings, their hooks and its CLAUDE.md) are parsed last
// and win. mcp, when set, is Flint's MCP server: Claude Code
// merges every --mcp-config, so the user's own servers stay. folders are
// Flint's additional folders (agentsession.CheckFolders validated them): each
// is its own "--add-dir <folder>" pair among Flint's flags, after the user's
// arguments, and is followed by another flag, so Claude Code's variadic
// --add-dir never takes a value that is not one of them, and a --add-dir the
// user put last in the extra arguments ends at Flint's first flag.
func buildArgs(sessionID string, resume bool, opts Options, untrusted bool, mcp *agentsession.MCPServer, folders []string) ([]string, error) {
	mode := opts.PermissionMode
	if mode == "" || opts.Profile.NarrowsApproval() {
		mode = defaultPermissionMode
	}
	args := append([]string{"-p"}, profileArgs(opts.Profile)...)
	if opts.reviewer {
		// Its own reads inside its folder never ask Flint: keep them out
		// of secret files and .git. One --disallowedTools list (the
		// reviewer's profile always leaves edit, shell and web tools out); the
		// option is variadic and Flint's next flag ends it.
		if len(args) == 1 {
			args = append(args, "--disallowedTools")
		}
		args = append(args, agent.HeadlessDenyRules()...)
		args = append(args, agentsession.ReviewerDenyRules...)
	}
	args = append(args,
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose", // required by stream-json output
		"--include-partial-messages",
		"--permission-prompt-tool", "stdio",
		"--permission-mode", mode,
	)
	for _, f := range folders {
		args = append(args, "--add-dir", f)
	}
	if mcp != nil {
		// --mcp-config is variadic: the next argument must be a flag.
		args = append(args, "--mcp-config", mcpConfig(mcp.URL))
	}
	switch {
	case opts.fork.session != "":
		args = append(args, "--resume", opts.fork.session, "--fork-session", "--session-id", sessionID, "--resume-session-at", opts.fork.at)
	case resume:
		args = append(args, "--resume", sessionID)
	default:
		args = append(args, "--session-id", sessionID)
	}
	if opts.Model != "" {
		args = append(args, "--model", opts.Model)
	}
	if opts.Instructions != "" {
		args = append(args, "--append-system-prompt="+opts.Instructions)
	}
	if untrusted {
		args = append(args, "--setting-sources", "user")
	}
	return agent.ComposeArgs(agent.Claude, opts.ExtraArgs, args, untrusted)
}

// mcpConfig is an inline --mcp-config for Flint's server. The token is not
// in it: Claude Code expands ${FLINT_MCP_TOKEN} from the environment, so the
// token never shows on the command line.
func mcpConfig(url string) string {
	type server struct {
		Type    string            `json:"type"`
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
	}
	out, _ := json.Marshal(map[string]map[string]server{"mcpServers": {
		agentsession.MCPServerName: {Type: "http", URL: url, Headers: map[string]string{"Authorization": "Bearer ${" + agentsession.MCPTokenEnv + "}"}},
	}})
	return string(out)
}

// buildEnv returns the CLI environment: Flint's (minus variables of an
// enclosing Claude Code session and any inherited MCP token), the defaults,
// the caller's extras, the MCP token when mcp is set, and PWD.
func buildEnv(extra []string, cwd string, mcp *agentsession.MCPServer) []string {
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		key, _, _ := strings.Cut(kv, "=")
		return slices.ContainsFunc(inheritedEnvDrop, func(d string) bool { return execpath.SameEnvKey(d, key) }) || execpath.SameEnvKey(key, agentsession.MCPTokenEnv)
	})
	var token []string
	if mcp != nil {
		token = []string{agentsession.MCPTokenEnv + "=" + mcp.Token}
	}
	return slices.Concat(env, defaultEnv, extra, token, []string{"PWD=" + cwd})
}

// resolveBinary finds the claude executable. Bare names are looked up on the
// login-shell PATH (a GUI app starts with a minimal one), then in the
// locations the native installer and package managers use (on Windows
// through PATHEXT: claude.exe, or npm's claude.cmd).
func resolveBinary(name string) (string, error) {
	if name == "" {
		name = defaultBinary
	}
	if strings.ContainsAny(name, `/\`) {
		p, err := execpath.Find(name, nil)
		if err != nil {
			return "", fmt.Errorf("claude: %s is not an executable file", name)
		}
		return p, nil
	}
	waitShellEnv()
	p, err := execpath.Find(name, execpath.DefaultClaudeFallback())
	if err != nil {
		return "", fmt.Errorf("claude: %q not found on PATH; install Claude Code (https://claude.com/claude-code) or set its path in settings", name)
	}
	return p, nil
}

// resolveModel maps the requested model (or "default") to the full model
// name using the initialize response's model list.
func resolveModel(initResp json.RawMessage, want string) string {
	var r struct {
		Models []struct {
			Value         string `json:"value"`
			ResolvedModel string `json:"resolvedModel"`
		} `json:"models"`
	}
	_ = json.Unmarshal(initResp, &r)
	key := want
	if key == "" {
		key = "default"
	}
	for _, m := range r.Models {
		if m.Value == key && m.ResolvedModel != "" {
			return m.ResolvedModel
		}
	}
	return want
}

var sessionIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// isSessionID reports whether id is a lowercase UUID, the only form Flint
// hands to --resume (it comes back from the saved session file).
func isSessionID(id string) bool { return sessionIDPattern.MatchString(id) }

// newSessionID returns a random RFC 4122 version 4 UUID (--session-id
// requires one).
func newSessionID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("claude: session id: %w", err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
