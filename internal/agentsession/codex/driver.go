// Package codex drives the Codex CLI through its app-server: newline-delimited
// JSON-RPC 2.0 (without the "jsonrpc" member) over the stdio of
// `codex app-server`, the protocol used by the official IDE extension.
//
// Each Flint session owns one app-server process and one Codex thread. A
// prompt is a turn (turn/start ... turn/completed); streamed item
// notifications become agentsession events and approval requests
// (item/commandExecution/requestApproval, item/fileChange/requestApproval)
// become permission requests answered through Respond.
package codex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"

	"flint/internal/agent"
	"flint/internal/agentsession"
	"flint/internal/shellenv"
)

// Options configure the driver.
type Options struct {
	// Binary is the codex executable; empty means "codex" on the login PATH.
	Binary string
	// Model overrides the configured model (thread/start "model").
	Model string
	// Config holds extra `-c key=value` overrides (value parsed as TOML).
	Config []string
	// Env holds extra KEY=VALUE entries appended to Flint's environment.
	Env []string
	// ApprovalPolicy is "untrusted", "on-request" or "never" (default
	// DefaultApprovalPolicy).
	ApprovalPolicy string
	// Sandbox is "read-only", "workspace-write" or "danger-full-access"
	// (default DefaultSandbox).
	Sandbox string
	// ClientName and ClientVersion are sent as clientInfo.
	ClientName, ClientVersion string
	// ExtraArgs are the user's extra arguments. They go before Flint's own
	// (`app-server` and its overrides), may not name the approval, sandbox or
	// model flags (agent.CheckArgs) and are left out in untrusted folders.
	ExtraArgs []string
	// Untrusted reports a folder the user hasn't trusted (Restricted Mode).
	// Nil trusts every folder.
	Untrusted func(cwd string) bool
	// MCP offers Flint's own read-only MCP server to the session. Nil offers
	// none.
	MCP agentsession.MCPProvider
	// Settings, when set, is read on every Start and Resume and replaces
	// Binary, Model and ExtraArgs, so settings changes apply to new sessions.
	Settings func() agent.Config
	// Instructions, when set, are standing instructions for every
	// conversation (a defined agent's, internal/agentdefs): the
	// developerInstructions of thread/start and thread/resume.
	Instructions string
	// Profile narrows what every session may do (a defined agent's,
	// agentsession.Profile): see narrowed.
	Profile agentsession.Profile
}

// Profile is the profile every session of d runs with
// (agentsession.Profiled).
func (d *Driver) Profile() agentsession.Profile { return d.opts.Profile }

// RunsCommandsUnasked implements agentsession.UnaskedCommander: Codex runs
// the commands it considers read-only (git status, diff, log, show …)
// without asking, even under "untrusted", and has no verified switch that
// takes its shell away, so a reviewer chat does not start on it unless the
// user opted in (workflows.codexReview).
func (d *Driver) RunsCommandsUnasked() bool { return true }

// narrowed is the approval policy and sandbox of a thread under profile p:
// without edit tools the sandbox is read-only; without commands, or with
// approvals narrowed or a scope, the policy is "untrusted", so Codex asks
// before every edit and every command that is not one of its known reads
// (with "on-request" it edits inside its workspace without asking, and a
// scope could not be kept). It only ever tightens what it is given.
func narrowed(p agentsession.Profile, approval, sandbox string) (string, string) {
	if !p.Has(agentsession.ToolSetEdit) {
		sandbox = "read-only"
	}
	if !p.Has(agentsession.ToolSetCommands) || p.NarrowsApproval() {
		approval = "untrusted"
	}
	return approval, sandbox
}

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

// TurnError reports a turn that Codex ended with status "failed".
type TurnError struct{ Message string }

// Error implements error.
func (e *TurnError) Error() string { return "codex: turn failed: " + e.Message }

// Driver implements agentsession.Driver for Codex.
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

// New returns a Driver.
func New(opts Options) *Driver {
	return &Driver{opts: opts, sessions: map[string]*session{}}
}

// Start spawns `codex app-server` in cwd, performs the handshake and opens a
// thread. ctx bounds the handshake only. Sink must not call Stop, Close or
// Prompt synchronously (Respond and Cancel are fine).
func (d *Driver) Start(ctx context.Context, cwd string, sink agentsession.Sink) (agentsession.SessionInfo, error) {
	return d.start(ctx, cwd, "", "", sink)
}

// Resume spawns `codex app-server` and reopens the stored thread threadID.
func (d *Driver) Resume(ctx context.Context, cwd, threadID string, sink agentsession.Sink) (agentsession.SessionInfo, error) {
	if threadID == "" {
		return agentsession.SessionInfo{}, errors.New("codex: empty thread id")
	}
	d.mu.Lock()
	_, taken := d.sessions[threadID]
	d.mu.Unlock()
	if taken {
		return agentsession.SessionInfo{}, fmt.Errorf("codex: thread %s is already open", threadID)
	}
	return d.start(ctx, cwd, threadID, "", sink)
}

// Fork implements agentsession.Forker with thread/fork: position is the id of
// the last turn the copy keeps.
func (d *Driver) Fork(ctx context.Context, cwd, threadID, position string, sink agentsession.Sink) (agentsession.SessionInfo, error) {
	if threadID == "" || position == "" {
		return agentsession.SessionInfo{}, errors.New("codex: a fork needs a thread and a turn")
	}
	return d.start(ctx, cwd, threadID, position, sink)
}

// start opens a new thread, thread resumeID, or a copy of it through the turn
// forkAt.
func (d *Driver) start(ctx context.Context, cwd, resumeID, forkAt string, sink agentsession.Sink) (agentsession.SessionInfo, error) {
	if sink == nil {
		return agentsession.SessionInfo{}, errors.New("codex: nil sink")
	}
	// Flint gives app-server threads no additional folders: thread/start's
	// runtimeWorkspaceRoots is an experimental field (Flint does not opt in
	// to the experimental API), and sandbox_workspace_write.writable_roots
	// only applies to the legacy sandbox, not to a permission profile.
	if err := agentsession.RefuseFolders(ctx, "codex"); err != nil {
		return agentsession.SessionInfo{}, err
	}
	d.mu.Lock()
	closed := d.closed
	d.mu.Unlock()
	if closed {
		return agentsession.SessionInfo{}, ErrClosed
	}
	cwd, err := checkDir(cwd)
	if err != nil {
		return agentsession.SessionInfo{}, err
	}
	shellenv.Wait()
	opts := d.opts.current()
	if m := agentsession.Model(ctx); m != "" {
		opts.Model = m
	}
	path, err := resolveCommand(orDefault(opts.Binary, "codex"), buildEnv(opts.Env, nil))
	if err != nil {
		return agentsession.SessionInfo{}, err
	}
	var mcp *agentsession.MCPServer
	if opts.MCP != nil && supportsHTTPMCP(path, buildEnv(opts.Env, nil)) {
		if srv, ok := opts.MCP.Offer(ctx, cwd); ok {
			mcp = &srv
		}
	}
	env := buildEnv(slices.Concat(opts.Env, agentsession.Env(ctx)), mcp)
	args, err := buildArgs(opts, opts.Untrusted != nil && opts.Untrusted(cwd), mcp)
	if err == nil && agentsession.Reviewer(ctx) {
		args, err = reviewerArgs(opts, mcp)
		// Read-only sandbox, approval "untrusted" (narrowed).
		opts.Profile = agentsession.ReviewerProfile(opts.Profile)
	}
	if err != nil {
		mcp.Revoke()
		return agentsession.SessionInfo{}, fmt.Errorf("codex: %w", err)
	}
	// A confined chat (agentsession.WithConfiner) starts through the
	// sandbox launcher; the supportsHTTPMCP probe above runs no agent code.
	argv, env, err := agentsession.Confine(ctx, append([]string{path}, args...), env)
	if err != nil {
		mcp.Revoke()
		return agentsession.SessionInfo{}, fmt.Errorf("codex: %w", err)
	}
	s := newSession(cwd, sink)
	proc, err := startProcess(spawnSpec{path: argv[0], args: argv[1:], dir: cwd, env: env}, s.handleRequest, s.handleNotification, s.onExit)
	if err != nil {
		mcp.Revoke()
		s.events.close()
		return agentsession.SessionInfo{}, err
	}
	// The session's token dies with its app-server, however it ends.
	go func() {
		<-proc.done
		mcp.Revoke()
	}()
	s.mu.Lock()
	s.proc = proc
	s.mu.Unlock()

	info, err := s.handshake(ctx, opts, resumeID, forkAt, agentsession.Confined(ctx))
	if err == nil {
		err = d.register(info.ID, s)
	}
	if err != nil {
		s.close()
		return agentsession.SessionInfo{}, err
	}
	return info, nil
}

// buildArgs is the app-server command line. The user's extra arguments come
// first (top-level options such as -c or --enable); the approval policy and
// sandbox travel in thread/start, which overrides any configuration. mcp,
// when set, adds Flint's MCP server (Streamable HTTP; the bearer token is
// read from the environment).
func buildArgs(opts Options, untrusted bool, mcp *agentsession.MCPServer) ([]string, error) {
	args := []string{"app-server"}
	for _, kv := range opts.Config {
		args = append(args, "-c", kv)
	}
	if mcp != nil {
		prefix := "mcp_servers." + agentsession.MCPServerName + "."
		args = append(args,
			"-c", prefix+"url="+strconv.Quote(mcp.URL),
			"-c", prefix+"bearer_token_env_var="+strconv.Quote(agentsession.MCPTokenEnv))
	}
	return agent.ComposeArgs(agent.Codex, opts.ExtraArgs, args, untrusted)
}

// reviewerArgs is buildArgs for a reviewer chat (agentsession.WithReviewer):
// the user's extra arguments are left out as in Restricted Mode (a relative
// path in them resolves in the worktree under review) and the folder's
// AGENTS.md files are not read (project_doc_max_bytes=0). Codex has no
// switch for a project's .codex/config.toml: it reads it only in a project
// the user trusted in Codex itself, and Flint keeps a script step from
// changing it (sandbox.WorktreeProtected) and asks before an agent edits it.
func reviewerArgs(opts Options, mcp *agentsession.MCPServer) ([]string, error) {
	args, err := buildArgs(opts, true, mcp)
	if err != nil {
		return nil, err
	}
	return append(args, "-c", "project_doc_max_bytes=0"), nil
}

func (d *Driver) register(id string, s *session) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return ErrClosed
	}
	d.sessions[id] = s
	return nil
}

func checkDir(cwd string) (string, error) {
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return "", fmt.Errorf("codex: cwd %q: %w", cwd, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("codex: cwd: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("codex: cwd %q is not a directory", abs)
	}
	return abs, nil
}

func (d *Driver) session(id string) (*session, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.sessions[id]
	if s == nil {
		return nil, fmt.Errorf("codex: unknown session %q", id)
	}
	return s, nil
}

// Prompt runs one turn and blocks until it ends. Cancelling ctx interrupts
// the turn. A failed turn returns StopError with a *TurnError; a dead
// app-server returns StopError with an *ExitError carrying its stderr tail.
func (d *Driver) Prompt(ctx context.Context, sessionID, text string, attachments []agentsession.Attachment) (string, error) {
	s, err := d.session(sessionID)
	if err != nil {
		return "", err
	}
	return s.prompt(ctx, text, attachments)
}

// RefusesImages implements agentsession.ImageTaker by the thread's model.
func (d *Driver) RefusesImages(ctx context.Context, sessionID string) string {
	s, err := d.session(sessionID)
	if err != nil {
		return err.Error()
	}
	return s.refusesImages(ctx)
}

// Cancel interrupts the running turn (turn/interrupt) and withdraws its
// pending approvals. It is a no-op when no turn is running.
func (d *Driver) Cancel(sessionID string) error {
	s, err := d.session(sessionID)
	if err != nil {
		return err
	}
	s.cancel()
	return nil
}

// Respond answers a pending approval with one of its option ids.
func (d *Driver) Respond(sessionID, requestID, optionID string) error {
	s, err := d.session(sessionID)
	if err != nil {
		return err
	}
	return s.respond(requestID, optionID)
}

// Stop ends the session and its app-server, after delivering every event.
func (d *Driver) Stop(sessionID string) error {
	d.mu.Lock()
	s := d.sessions[sessionID]
	delete(d.sessions, sessionID)
	d.mu.Unlock()
	if s == nil {
		return fmt.Errorf("codex: unknown session %q", sessionID)
	}
	s.close()
	return nil
}

// Close stops every session. Later Start calls fail with ErrClosed.
func (d *Driver) Close() error {
	d.mu.Lock()
	d.closed = true
	sessions := d.sessions
	d.sessions = map[string]*session{}
	d.mu.Unlock()
	var wg sync.WaitGroup
	for _, s := range sessions {
		wg.Go(s.close)
	}
	wg.Wait()
	return nil
}
