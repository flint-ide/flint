package agentsession

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"flint/internal/extensions/sandbox"
)

// Policy decides which permission requests are answered without asking the user.
// Flint's default: the agent edits and reads files freely (changes are reviewed
// afterwards via git), while commands, fetches and anything else still ask.
type Policy struct {
	AutoApproveEdits bool `json:"autoApproveEdits"`
	AutoApproveReads bool `json:"autoApproveReads"`
	// AutoApproveAll skips every question (the agent's own sandbox still applies).
	AutoApproveAll bool `json:"autoApproveAll"`
}

// DefaultPolicy matches Flint's "no accept/reject for edits" stance.
func DefaultPolicy() Policy { return Policy{AutoApproveEdits: true, AutoApproveReads: true} }

// autoApproves decides for one tool call in a session rooted at cwd, with
// the session's additional folders (WithFolders). Edits and reads are only
// automatic for known paths inside the project, outside .git and agent
// config: writing ~/.zshrc, a launch agent or a git hook is code execution in
// disguise, and reading ~/.ssh is exfiltration, so those always ask.
func (p Policy) autoApproves(tc ToolCall, cwd string, folders ...string) bool {
	if p.AutoApproveAll {
		return true
	}
	if len(tc.Grants) > 0 {
		// Widening the sandbox lasts for the whole session.
		return false
	}
	switch tc.Kind {
	case ToolEdit, ToolMove, ToolDelete:
		return p.AutoApproveEdits && allInside(tc.Paths, cwd, folders...)
	case ToolRead, ToolSearch:
		return p.AutoApproveReads && allInside(tc.Paths, cwd, folders...)
	}
	return false
}

// protectedDirs are never touched without asking, even inside the project.
// Each matches a path component at any depth (vendor/x/.git/config, a new
// x/.git that makes a repository) in any letter case: macOS file systems
// ignore case, so .GIT is the same directory. .flint holds what Flint itself
// runs or injects (workflows, run configurations, agents, roles, prompts).
var protectedDirs = []string{".git", ".claude", ".codex", ".vscode", ".idea", ".flint"}

// allInside reports whether paths is non-empty and every path stays inside cwd
// or one of folders (after cleaning; relative paths resolve against cwd) and
// outside protectedDirs below the root it is in.
func allInside(paths []string, cwd string, folders ...string) bool {
	if len(paths) == 0 || cwd == "" {
		return false
	}
	roots := append([]string{cwd}, folders...)
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			p = filepath.Join(cwd, p)
		}
		if !slices.ContainsFunc(roots, func(root string) bool { return Inside(p, root) && ProtectedDir(p, root) == "" }) {
			return false
		}
	}
	return true
}

// ProtectedDir returns the protected directory (".git", ".vscode", ...) that
// path (absolute, or relative to cwd) lies in or names below cwd, or "" for
// none. The path is checked as given and with its symlinks resolved: tools
// read .vscode/settings.json through a link named .vscode, and a link named
// otherwise may point into .git.
func ProtectedDir(path, cwd string) string {
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	path = filepath.Clean(path)
	for _, pair := range [][2]string{{filepath.Clean(cwd), path}, {Resolve(cwd), resolveExisting(path)}} {
		rel, err := filepath.Rel(pair[0], pair[1])
		if err != nil {
			continue
		}
		for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
			for _, dir := range protectedDirs {
				if strings.EqualFold(part, dir) {
					return dir
				}
			}
		}
	}
	return ""
}

// Inside reports whether path (absolute, or relative to cwd) stays inside cwd after
// resolving symlinks. Unlike the auto-approve check it allows dot-directories.
func Inside(path, cwd string) bool {
	if cwd == "" {
		return false
	}
	root := filepath.Clean(cwd)
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	rel, err := filepath.Rel(root, resolveExisting(filepath.Clean(path)))
	return err == nil && !escapes(rel, filepath.Separator) && !filepath.IsAbs(rel)
}

// escapes reports whether rel, a result of filepath.Rel on a system whose
// separator is sep, leaves its base folder (".." or "../x"; on Windows
// "..\\x").
func escapes(rel string, sep byte) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(sep))
}

// Resolve cleans path and resolves the symlinks in its longest existing prefix.
func Resolve(path string) string { return resolveExisting(filepath.Clean(path)) }

// resolveExisting resolves symlinks in the longest existing prefix of p, so a link
// inside the project pointing outside it is judged by its target.
func resolveExisting(p string) string {
	dir, rest := p, ""
	for {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return p
		}
		rest = filepath.Join(filepath.Base(dir), rest)
		dir = parent
	}
}

// ErrBusy is returned when a prompt is sent while the previous turn still runs.
var ErrBusy = errors.New("the agent is still working on the previous message")

// Manager routes sessions to drivers, applies the approval policy and runs turns in
// the background so the UI never blocks on an agent.
type Manager struct {
	emitRaw func(Event)

	seqMu sync.Mutex
	seq   map[string]uint64

	mu       sync.Mutex
	drivers  map[string]Driver
	retired  []Driver // replaced or removed drivers that may still run sessions
	sessions map[string]*managed
	policy   Policy
	gate     ActionGate      // Flint's acting tools (actions.go)
	actions  []pendingAction // their unanswered permission requests, oldest first
	closed   bool            // Close ran; sessions that finish starting afterwards are stopped
	// questionsHook is called after every change of the open questions
	// (questions.go); questionSeq orders them.
	questionsHook func()
	questionSeq   uint64
	// turnHook runs before a turn's prompt goes to the agent (SetTurnHook).
	turnHook func(context.Context, Turn)
}

type managed struct {
	agent string
	// engine is SessionInfo.Engine.
	engine string
	cwd    string
	// folders are the session's additional folders (WithFolders): edits and
	// reads there are auto-approved as in cwd.
	folders []string
	driver  Driver
	cancel  context.CancelFunc // non-nil while a turn runs
	// turn: a turn_start was emitted and its turn_end not yet (Prompt).
	turn bool
	// preparing: the turn hook runs; the driver has no turn to cancel yet.
	preparing bool
	// empty: the conversation has had no turn (it was not resumed or forked).
	empty bool
	// reviewer: the chat reviews another agent's code (WithReviewer);
	// Flint answers its requests with the reviewer policy (reviewer.go), or
	// the user answers every one when asks is set (WithReviewerAsks).
	reviewer, asks bool
	// profile narrows what the session may do (a defined agent's, see
	// Profiled); nil for none.
	profile *Profile
	// withheld are the "always allow" options taken out of the session's
	// open requests (Profile.KeepsAsking), by request id; guarded by
	// Manager.mu.
	withheld map[string][]string
	// open are the permission requests shown to the user and not answered
	// yet (questions.go), by request id; guarded by Manager.mu.
	open map[string]*openQuestion
}

// NewManager creates a manager that forwards events to emit.
func NewManager(emit func(Event)) *Manager {
	return &Manager{
		emitRaw: emit, seq: map[string]uint64{},
		drivers: map[string]Driver{}, sessions: map[string]*managed{}, policy: DefaultPolicy(),
	}
}

// emit stamps the per-session sequence number and forwards the event. Stamping and
// forwarding happen under one lock so sequence order equals emission order.
func (m *Manager) emit(e Event) {
	m.seqMu.Lock()
	defer m.seqMu.Unlock()
	m.seq[e.SessionID]++
	e.Seq = m.seq[e.SessionID]
	m.emitRaw(e)
}

// Announce emits e as an event of an open chat, stamped with that chat's next
// sequence number, so a message Flint itself sends on someone's behalf stays in
// order with the agent's own events. It fails for an unknown chat.
func (m *Manager) Announce(sessionID string, e Event) error {
	m.mu.Lock()
	_, ok := m.sessions[sessionID]
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("unknown session %q", sessionID)
	}
	e.SessionID = sessionID
	m.emit(e)
	return nil
}

// Register makes a driver available under name ("claude", "codex", ...). A
// driver it replaces keeps the sessions it runs until they stop.
func (m *Manager) Register(name string, d Driver) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.retire(m.drivers[name])
	m.drivers[name] = d
}

// Unregister removes name from new sessions; running ones keep their driver.
func (m *Manager) Unregister(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.retire(m.drivers[name])
	delete(m.drivers, name)
}

// retire keeps d for Close while sessions still use it, and forgets retired
// drivers that no session uses any more (they have nothing left to stop).
// Called with m.mu held.
func (m *Manager) retire(d Driver) {
	if d != nil {
		m.retired = append(m.retired, d)
	}
	m.retired = slices.DeleteFunc(m.retired, func(r Driver) bool {
		for _, s := range m.sessions {
			if s.driver == r {
				return false
			}
		}
		return true
	})
}

// Driver returns the driver registered under name (nil for none), for
// what Flint asks a driver besides chats (its StateDirs).
func (m *Manager) Driver(name string) Driver {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.drivers[name]
}

// Agents lists registered driver names, sorted.
func (m *Manager) Agents() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	names := make([]string, 0, len(m.drivers))
	for n := range m.drivers {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Policy returns the current approval policy.
func (m *Manager) Policy() Policy {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.policy
}

// SetPolicy replaces the approval policy (applies to future requests).
func (m *Manager) SetPolicy(p Policy) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.policy = p
}

// ErrClosed is returned when a session would open after Close.
var ErrClosed = errors.New("agent sessions are shutting down")

// ErrNoResume is returned by Resume for agents that cannot reopen a conversation.
var ErrNoResume = errors.New("this agent cannot resume earlier conversations")

// Start opens a session with the named agent.
func (m *Manager) Start(ctx context.Context, agent, cwd string) (SessionInfo, error) {
	return m.StartWith(ctx, agent, cwd, nil)
}

// Resume reopens an earlier conversation of the named agent.
func (m *Manager) Resume(ctx context.Context, agent, cwd, sessionID string) (SessionInfo, error) {
	return m.ResumeWith(ctx, agent, cwd, sessionID, nil)
}

// StartWith is Start on driver d, which need not be registered: the session
// is the agent's (SessionInfo.Agent), and d runs it. Flint starts a defined
// agent this way, on the engine driver of the definitions it just read, so
// that nothing registered in between can change what starts. A nil d is the
// driver registered under agent.
func (m *Manager) StartWith(ctx context.Context, agent, cwd string, d Driver) (SessionInfo, error) {
	info, err := m.open(ctx, agent, d, cwd, func(ctx context.Context, d Driver, sink Sink) (SessionInfo, error) {
		return d.Start(ctx, cwd, sink)
	})
	m.mu.Lock()
	if s := m.sessions[info.ID]; err == nil && s != nil {
		s.empty = true
	}
	m.mu.Unlock()
	return info, err
}

// ResumeWith is Resume on driver d (nil: the one registered under agent), as
// StartWith.
func (m *Manager) ResumeWith(ctx context.Context, agent, cwd, sessionID string, d Driver) (SessionInfo, error) {
	return m.open(ctx, agent, d, cwd, func(ctx context.Context, d Driver, sink Sink) (SessionInfo, error) {
		r, ok := d.(Resumer)
		if !ok {
			return SessionInfo{}, ErrNoResume
		}
		return r.Resume(ctx, cwd, sessionID, sink)
	})
}

// ErrNoFork is returned by ForkWith for agents that cannot open a copy of a
// conversation at an earlier point.
var ErrNoFork = errors.New("this agent cannot go back in a conversation")

// ForkWith opens a copy of conversation sessionID that ends at position
// (Forker) on driver d (nil: the one registered under agent), as ResumeWith.
func (m *Manager) ForkWith(ctx context.Context, agent, cwd, sessionID, position string, d Driver) (SessionInfo, error) {
	return m.open(ctx, agent, d, cwd, func(ctx context.Context, d Driver, sink Sink) (SessionInfo, error) {
		f, ok := d.(Forker)
		if !ok {
			return SessionInfo{}, ErrNoFork
		}
		return f.Fork(ctx, cwd, sessionID, position, sink)
	})
}

// SetTurnHook sets what runs before the prompt of every turn goes to the
// agent, after its turn_start: the agent waits for it, so it must bound its
// own time. Its context ends when the turn is cancelled. Set before any chat
// opens.
func (m *Manager) SetTurnHook(hook func(context.Context, Turn)) { m.turnHook = hook }

// open starts or resumes a session on d (nil: the driver registered under
// agent) through fn and registers it. fn gets a context carrying a
// CallerSlot that is filled with the session id as soon as the driver
// returns it, so MCP tokens issued during the start resolve to it.
func (m *Manager) open(ctx context.Context, agent string, d Driver, cwd string, fn func(context.Context, Driver, Sink) (SessionInfo, error)) (SessionInfo, error) {
	if err := checkUnconfined(); err != nil {
		return SessionInfo{}, err
	}
	m.mu.Lock()
	if d == nil {
		d = m.drivers[agent]
	}
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return SessionInfo{}, ErrClosed
	}
	if d == nil {
		return SessionInfo{}, fmt.Errorf("unknown agent %q", agent)
	}
	// A reviewer never starts (or resumes) on an engine that runs commands
	// Flint does not see, unless the user accepted it (UnaskedCommander).
	if err := checkReviewerDriver(ctx, Reviewer(ctx), agent, d); err != nil {
		return SessionInfo{}, err
	}
	s := &managed{agent: agent, cwd: cwd, folders: Folders(ctx), driver: d, reviewer: Reviewer(ctx), asks: ReviewerAsks(ctx)}
	var base Profile
	if pd, ok := d.(Profiled); ok {
		base = pd.Profile()
	}
	if s.reviewer {
		// The drivers narrow the engine the same way (Reviewer(ctx)).
		base = ReviewerProfile(base)
	}
	if !base.IsZero() {
		s.profile = &base
		ctx = WithProfile(ctx, base) // for the MCP provider (flint-tools)
	}
	var sessionID string
	var idMu sync.Mutex
	slot := &CallerSlot{}
	info, err := fn(WithCaller(ctx, slot), d, func(e Event) {
		idMu.Lock()
		if e.SessionID == "" {
			e.SessionID = sessionID
		}
		idMu.Unlock()
		m.route(s, e)
	})
	if err != nil {
		return SessionInfo{}, err
	}
	idMu.Lock()
	sessionID = info.ID
	idMu.Unlock()
	slot.Set(info.ID)
	// The driver reports its own name; the session is the agent's (a defined
	// agent runs on the claude or codex driver).
	if info.Engine == "" {
		info.Engine = cmp.Or(info.Agent, agent)
	}
	info.Agent = agent
	if s.profile != nil {
		p := *s.profile
		info.Profile = &p
	}
	m.mu.Lock()
	switch {
	case m.closed:
		// Close took its snapshot while this session started; nothing
		// else would stop its process.
		m.mu.Unlock()
		_ = d.Stop(info.ID)
		return SessionInfo{}, ErrClosed
	case m.sessions[info.ID] != nil:
		// Session ids are chosen by the agents; a second chat under the same
		// id would orphan the first one's process and answer its approvals
		// with the wrong folder.
		m.mu.Unlock()
		_ = d.Stop(info.ID)
		return SessionInfo{}, fmt.Errorf("%s reused the id of an open chat (%s)", agent, info.ID)
	}
	s.engine = info.Engine
	m.sessions[info.ID] = s
	// The driver may have been replaced while the session started, or was
	// never registered (StartWith); keep it for Close, or its process would
	// outlive Flint.
	if !slices.Contains(m.retired, d) && !slices.Contains(slices.Collect(maps.Values(m.drivers)), d) {
		m.retired = append(m.retired, d)
	}
	m.mu.Unlock()
	return info, nil
}

// route applies the policy to permission requests and forwards everything
// else. s is the session the events come from: its folder decides
// auto-approval, never a lookup by the id an event carries, and events that
// name another open chat are dropped.
func (m *Manager) route(s *managed, e Event) {
	m.mu.Lock()
	owner, policy := m.sessions[e.SessionID], m.policy
	m.mu.Unlock()
	if owner != nil && owner != s {
		return
	}
	if e.Kind == KindPermissionSettled {
		m.settleAction(e.SessionID, e.RequestID, "")
		m.forgetWithheld(s, e.RequestID)
		m.forget(s, e.RequestID)
	}
	if e.Kind == KindTurnEnd {
		// One turn_end per turn_start: a driver's second one, or one that
		// comes after Prompt ended the turn for it, is dropped.
		m.mu.Lock()
		open := s.turn
		s.turn = false
		m.mu.Unlock()
		if !open {
			return
		}
		// Nothing of the turn that ended can be answered any more.
		m.forget(s, "")
	}
	decision := DecideAsk
	if e.Kind == KindPermission && e.Permission != nil && s.profile != nil {
		var why string
		decision, why = s.profile.Decide(e.Permission.ToolCall, s.cwd, s.folders, policy)
		if decision == DecideRefuse {
			// The definition says no: neither a grant nor the user can allow
			// it from the chat. A reviewer is told what it may do instead.
			if ok, rwhy := reviewerDecide(*e.Permission, s.cwd); s.reviewer && !ok {
				m.refuse(s, e, reviewerRefusal+rwhy, rwhy)
				return
			}
			m.refuse(s, e, "refused: "+why, why)
			return
		}
		if s.profile.KeepsAsking() {
			e.Permission = m.withhold(s, *e.Permission)
		}
	}
	if e.Kind == KindPermission && e.Permission != nil && s.reviewer && !s.asks {
		// A reviewer chat: Flint answers with the reviewer policy, nobody
		// is asked. Answered off the driver's goroutine: drivers may hold
		// locks while emitting.
		go m.review(s, e)
		return
	}
	if e.Kind == KindPermission && e.Permission != nil && s.reviewer {
		// A reviewer chat with WithReviewerAsks: the user answers every request.
		if req, acts := m.gateAction(e.SessionID, s.cwd, *e.Permission); acts {
			e.Permission = &req
		}
		m.ask(s, e)
		return
	}
	if e.Kind == KindPermission && e.Permission != nil {
		if opt, ok := m.grantedOption(e.SessionID, *e.Permission); ok {
			// Covered by the chat's orchestration grant (actions.go).
			m.forgetWithheld(s, e.Permission.ID) // never shown: no Respond comes
			go func() {
				if err := s.driver.Respond(e.SessionID, e.Permission.ID, opt); err != nil {
					m.emit(Event{SessionID: e.SessionID, Kind: KindError, Text: "auto-approve failed: " + err.Error()})
				}
			}()
			return
		}
		if req, acts := m.gateAction(e.SessionID, s.cwd, *e.Permission); acts {
			// A tool of Flint that acts: the user answers, whatever the policy.
			e.Permission = &req
			m.ask(s, e)
			return
		}
		auto := s.profile == nil && policy.autoApproves(e.Permission.ToolCall, s.cwd, s.folders...) || decision == DecideAuto
		if opt, ok := allowOption(*e.Permission); auto && ok {
			// Answer off the driver's goroutine: drivers may hold locks while emitting.
			m.forgetWithheld(s, e.Permission.ID) // never shown: no Respond comes
			go func() {
				if err := s.driver.Respond(e.SessionID, e.Permission.ID, opt); err != nil {
					m.emit(Event{SessionID: e.SessionID, Kind: KindError, Text: "auto-approve failed: " + err.Error()})
				}
			}()
			return
		}
	}
	m.ask(s, e)
}

// review answers a reviewer chat's request with the reviewer policy:
// allowed once, or refused with the reason.
func (m *Manager) review(s *managed, e Event) {
	allow, why := reviewerDecide(*e.Permission, s.cwd)
	if !allow {
		m.refuse(s, e, reviewerRefusal+why, why)
		return
	}
	opt, ok := optionOf(*e.Permission, AllowOnce)
	if !ok {
		m.ask(s, e) // no one-time allow: never a standing one
		return
	}
	if err := s.driver.Respond(e.SessionID, e.Permission.ID, opt); err != nil {
		m.emit(Event{SessionID: e.SessionID, Kind: KindError, Text: "auto-approve failed: " + err.Error()})
	}
}

// allowOption is the option that allows req, preferring a one-off allow so
// a policy change takes effect immediately.
func allowOption(req PermissionRequest) (string, bool) {
	return optionOf(req, AllowOnce, AllowAlways)
}

// optionOf is the first of req's options of one of kinds, in that order.
func optionOf(req PermissionRequest, kinds ...string) (string, bool) {
	for _, kind := range kinds {
		if i := slices.IndexFunc(req.Options, func(o PermissionOption) bool { return o.Kind == kind }); i >= 0 {
			return req.Options[i].ID, true
		}
	}
	return "", false
}

// withhold returns req without its "always allow" options and remembers
// them, so Respond refuses them too: a standing grant would let the engine
// run later calls without asking Flint (Claude Code's setMode acceptEdits or
// a rule, Codex's acceptForSession), past the profile's scope and approvals.
func (m *Manager) withhold(s *managed, req PermissionRequest) *PermissionRequest {
	var ids []string
	opts := make([]PermissionOption, 0, len(req.Options))
	for _, o := range req.Options {
		if o.Kind == AllowAlways {
			ids = append(ids, o.ID)
			continue
		}
		opts = append(opts, o)
	}
	req.Options = opts
	if len(ids) > 0 {
		m.mu.Lock()
		if s.withheld == nil {
			s.withheld = map[string][]string{}
		}
		s.withheld[req.ID] = ids
		m.mu.Unlock()
	}
	return &req
}

// forgetWithheld drops what withhold remembered for a request that is
// settled or will never be shown. A late Respond with a withheld option for
// it then reaches the driver, which refuses an id no longer pending.
func (m *Manager) forgetWithheld(s *managed, requestID string) {
	m.mu.Lock()
	delete(s.withheld, requestID)
	m.mu.Unlock()
}

// refuse answers a request the session's profile or the reviewer policy
// refuses with its reject option and shows text in the chat; a driver that
// is a Refuser tells the agent why. A request without a reject option is
// shown to the user with the reason, which is better than leaving the agent
// waiting.
func (m *Manager) refuse(s *managed, e Event, text, why string) {
	m.emit(Event{SessionID: e.SessionID, Kind: KindError, Text: text})
	opt, ok := optionOf(*e.Permission, RejectOnce, RejectAlways)
	if !ok {
		m.ask(s, e)
		return
	}
	go func() {
		var err error
		if r, ok := s.driver.(Refuser); ok {
			err = r.Refuse(e.SessionID, e.Permission.ID, "Flint refused this tool call: "+why)
		} else {
			err = s.driver.Respond(e.SessionID, e.Permission.ID, opt)
		}
		if err != nil {
			m.emit(Event{SessionID: e.SessionID, Kind: KindError, Text: "refuse failed: " + err.Error()})
		}
	}()
}

// Prompt starts a turn in the background; progress arrives as events, from
// KindTurnStart to KindTurnEnd: every turn_start is followed by exactly one
// turn_end, from the driver or, when the driver failed or was stopped before
// it sent one, from here. It fails fast when a turn is already running.
func (m *Manager) Prompt(sessionID, text string, attachments []Attachment) error {
	m.mu.Lock()
	s := m.sessions[sessionID]
	if s == nil {
		m.mu.Unlock()
		return fmt.Errorf("unknown session %q", sessionID)
	}
	if s.cancel != nil {
		m.mu.Unlock()
		return ErrBusy
	}
	ctx, cancel := context.WithCancel(context.Background())
	turn := Turn{ID: newTurnID(), Session: sessionID, Agent: s.agent, Engine: s.engine, Cwd: s.cwd, Folders: s.folders, First: s.empty}
	s.cancel, s.turn, s.empty, s.preparing = cancel, true, false, m.turnHook != nil
	m.mu.Unlock()
	// Every turn starts here, whoever sent the prompt (the web view, the task
	// queue, another agent, Flint's notice), so this event is what tells the
	// UI that a turn runs. A resumed chat's replayed history comes before any
	// turn_start: it is history, not work waiting for the user.
	m.emit(Event{SessionID: sessionID, Kind: KindTurnStart, Turn: turn.ID})

	go func() {
		defer cancel()
		if m.turnHook != nil {
			m.turnHook(ctx, turn)
			m.mu.Lock()
			s.preparing = false
			m.mu.Unlock()
		}
		err := ctx.Err() // cancelled before the agent got the message
		if err == nil {
			_, err = s.driver.Prompt(ctx, sessionID, text, attachments)
		}
		m.mu.Lock()
		s.cancel = nil
		// Drivers end their turns themselves (KindError, then KindTurnEnd,
		// before Prompt returns). One that failed before it got that far (a
		// process that died, an empty prompt, an unknown session, a closed
		// connection) or was stopped meanwhile did not: the error is
		// reported and the turn ends here, or the chat would look busy
		// forever.
		open := s.turn && (err != nil || ctx.Err() != nil)
		if open {
			s.turn = false
		}
		m.mu.Unlock()
		if open {
			if err != nil && ctx.Err() == nil {
				m.emit(Event{SessionID: sessionID, Kind: KindError, Text: err.Error()})
			}
			stop := StopError
			if ctx.Err() != nil {
				stop = StopCancelled // stopped (Stop, Close): not the agent's failure
			}
			m.emit(Event{SessionID: sessionID, Kind: KindTurnEnd, StopReason: stop})
		}
	}()
	return nil
}

// RefusesImages says why the chat's engine takes no pictures, "" when it
// does (ImageTaker). It may ask the engine, which ctx bounds.
func (m *Manager) RefusesImages(ctx context.Context, sessionID string) string {
	s, err := m.get(sessionID)
	if err != nil {
		return err.Error()
	}
	t, ok := s.driver.(ImageTaker)
	if !ok {
		return s.agent + " takes no images"
	}
	return t.RefusesImages(ctx, sessionID)
}

// Live lists the open chats, by id, with whether a turn runs in each.
func (m *Manager) Live() map[string]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]bool, len(m.sessions))
	for id, s := range m.sessions {
		out[id] = s.cancel != nil
	}
	return out
}

// Busy reports whether a turn is running.
func (m *Manager) Busy(sessionID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[sessionID]
	return s != nil && s.cancel != nil
}

// Cancel interrupts the running turn.
func (m *Manager) Cancel(sessionID string) error {
	s, err := m.get(sessionID)
	if err != nil {
		return err
	}
	m.mu.Lock()
	if s.preparing {
		s.cancel()
		m.mu.Unlock()
		return nil
	}
	m.mu.Unlock()
	return s.driver.Cancel(sessionID)
}

// newTurnID is a random id, unique also among the turns of earlier runs.
func newTurnID() string {
	var b [8]byte
	_, _ = rand.Read(b[:]) // never fails (crypto/rand)
	return hex.EncodeToString(b[:])
}

// Respond answers a permission request the user saw.
func (m *Manager) Respond(sessionID, requestID, optionID string) error {
	s, err := m.get(sessionID)
	if err != nil {
		return err
	}
	m.mu.Lock()
	withheld := slices.Contains(s.withheld[requestID], optionID)
	if !withheld {
		delete(s.withheld, requestID)
	}
	m.mu.Unlock()
	if withheld {
		return fmt.Errorf("option %q is not offered to %s", optionID, cmp.Or(s.profile.Agent, "this agent"))
	}
	// Before the agent hears the answer: its call must find the approval.
	m.settleAction(sessionID, requestID, optionID)
	m.forget(s, requestID)
	return s.driver.Respond(sessionID, requestID, optionID)
}

// Stop ends a session.
func (m *Manager) Stop(sessionID string) error {
	m.mu.Lock()
	s := m.sessions[sessionID]
	delete(m.sessions, sessionID)
	var cancel context.CancelFunc
	if s != nil {
		cancel = s.cancel // read under the lock: the Prompt goroutine writes it
	}
	m.mu.Unlock()
	m.dropActions(sessionID)
	if s == nil {
		return nil
	}
	m.forget(s, "")
	if cancel != nil {
		cancel()
	}
	return s.driver.Stop(sessionID)
}

// Close stops every session and driver.
func (m *Manager) Close() error {
	m.mu.Lock()
	m.closed = true
	drivers := slices.Concat(slices.Collect(maps.Values(m.drivers)), m.retired)
	m.retired = nil
	changed := false
	for _, s := range m.sessions {
		if s.cancel != nil {
			s.cancel()
		}
		for _, q := range s.open {
			close(q.gone)
			changed = true
		}
		s.open = nil
	}
	m.sessions = map[string]*managed{}
	hook := m.questionsHook
	m.mu.Unlock()
	if changed && hook != nil {
		hook()
	}
	// Drivers drain and kill their processes with grace periods; do it in parallel
	// so quitting Flint doesn't wait for each agent in turn.
	var wg sync.WaitGroup
	errs := make([]error, 0, len(drivers))
	var errMu sync.Mutex
	for _, d := range drivers {
		wg.Add(1)
		go func(d Driver) {
			defer wg.Done()
			if err := d.Close(); err != nil {
				errMu.Lock()
				errs = append(errs, err)
				errMu.Unlock()
			}
		}(d)
	}
	wg.Wait()
	return errors.Join(errs...)
}

func (m *Manager) get(id string) (*managed, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if s == nil {
		return nil, fmt.Errorf("unknown session %q", id)
	}
	return s, nil
}

// checkUnconfined is a variable so a test can make the system refuse.
var checkUnconfined = func() error { return sandbox.CheckUnconfined(sandbox.KindAgents) }
