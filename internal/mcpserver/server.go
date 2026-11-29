// Package mcpserver serves Flint's context (diagnostics, open editors,
// terminal output, test results) and, when the user switched them on, tools
// that act (run tests, a run configuration, a request, a query) to the coding
// agents Flint starts, over the Model Context Protocol's Streamable HTTP
// transport: JSON-RPC 2.0 messages POSTed to one endpoint, answered with
// application/json (protocol 2025-06-18; no server-sent events, no
// sessions). Only the standard library is used.
//
// The server listens on 127.0.0.1 with a port the OS picks, starting on the
// first Endpoint call; Stop closes it until the next one. Every agent session
// gets its own random bearer token, revoked when the session ends, and a
// request only ever sees the project its token belongs to. Requests are
// checked against DNS rebinding (Host, Origin), their bodies are capped, and
// every tool answer is redacted (internal/redact) and bounded. A tool that
// acts runs only after Options.Approve said yes to that one call.
package mcpserver

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"
)

// Security limits: constants, not settings.
const (
	maxBody       = 1 << 20  // bytes of one request
	maxToolOutput = 64 << 10 // bytes of one tool answer
	maxTokens     = 256      // live tokens (agent sessions)
	maxConcurrent = 4        // tool calls running at once per project (an extension's may start a process)
	callTimeout   = 30 * time.Second
	// An acting tool waits for the user's answer, then may run for longer
	// than a read (a test run); both waits are bounded.
	approvalTimeout = 5 * time.Minute
	maxToolTimeout  = 10 * time.Minute
	maxSummary      = 2000 // bytes of what an acting call says it will do
	shutdownTimeout = 2 * time.Second
	endpointPath    = "/mcp"
)

// MaxCallTimeout is the longest one tool call may run after its approval,
// whatever a Tool asks for (tools that wait stay below it).
const MaxCallTimeout = maxToolTimeout

// ErrClosed is returned by Endpoint after Close.
var ErrClosed = errors.New("mcpserver: closed")

// Tool is one tool: read-only, unless Acts.
type Tool struct {
	Name        string
	Title       string
	Description string
	// InputSchema is a JSON Schema object; nil means "no arguments".
	InputSchema json.RawMessage
	// Call answers for the project at root (the caller's token decides it).
	// args are the raw "arguments" (an object, or null). An error is shown to
	// the agent as a failed tool call.
	Call func(ctx context.Context, root string, args json.RawMessage) (string, error)
	// Acts marks a tool that does something (starts a process, sends a
	// request, runs a query): every call needs Options.Approve's yes first.
	Acts bool
	// Plan, for a tool that Acts, checks the arguments and says what the call
	// would do, before the user is asked; what was planned is what runs. Nil:
	// the user is shown the arguments only, and Call runs.
	Plan func(ctx context.Context, root string, args json.RawMessage) (Planned, error)
	// Timeout bounds one call (after the approval); 0 is the default of 30 s.
	Timeout time.Duration
	// Granted marks a tool that a standing, per-chat grant covers (the
	// orchestration tools) and reports whether ctx's caller holds it. It is
	// handed to Options.Approve, which asks for the grant when it does not
	// and lets the call through when it does. Only meaningful with Acts.
	Granted func(ctx context.Context) bool
}

// Planned is one checked call of an acting tool.
type Planned struct {
	// Summary says what will happen, for the user (one or a few lines).
	Summary string
	// Run does it.
	Run func(ctx context.Context) (string, error)
}

// Approval is one call of an acting tool, waiting for the user's answer.
type Approval struct {
	Root    string
	Tool    string // the tool's name, as the agent called it
	Title   string
	Args    json.RawMessage // the call's arguments (an object)
	Summary string          // Planned.Summary, bounded; "" without a Plan
	// Granted is Tool.Granted: non-nil for a tool covered by a per-chat grant.
	Granted func(ctx context.Context) bool
}

// ErrNotApproved is the answer to an acting call the user didn't allow.
var ErrNotApproved = errors.New("the user did not approve this action in Flint; do not try again unless they ask")

// Options configure a Server.
type Options struct {
	// Tools returns the tools offered right now; it is read on every request,
	// so settings changes apply without restarting anything.
	Tools func() []Tool
	// Allow reports whether a project may use the server now (enabled in
	// Settings, trusted). Nil allows every project that has a token.
	Allow func(root string) bool
	// Approve asks the user about one call of an acting tool and returns nil
	// for a yes (ErrNotApproved, or why it could not ask, otherwise). It is
	// called for every such call; nil refuses them all.
	Approve func(ctx context.Context, call Approval) error
	// Version is serverInfo.version.
	Version string
	// Instructions are sent with initialize: how the agent should use the tools.
	Instructions string
}

type tokenHash = [sha256.Size]byte

// grant is what a live token stands for.
type grant struct {
	root string
	// caller resolves the id of the chat the token was issued to; nil or ""
	// when unknown. It is a function because the id is only known after the
	// agent started, which is after the token was issued.
	caller func() string
	// allow filters the tools the token is offered (a defined agent's
	// flint-tools); nil offers all.
	allow func(name string) bool
}

// Server is the MCP endpoint. It is safe for concurrent use.
type Server struct {
	opts Options

	mu     sync.Mutex
	tokens map[tokenHash]grant      // hash of a live token → its project and chat
	sems   map[string]chan struct{} // project root → its running tool calls
	srv    *http.Server             // nil while not listening
	served chan struct{}            // closed when Serve returned
	cancel context.CancelFunc       // ends the listener's requests
	port   int
	closed bool
}

// New returns a server; nothing listens until Endpoint is called.
func New(opts Options) *Server {
	return &Server{opts: opts, tokens: map[tokenHash]grant{}, sems: map[string]chan struct{}{}}
}

// Endpoint starts the listener if needed and issues a new token for one
// agent session working in root. caller, if not nil, resolves the id of the
// chat that session belongs to (see CallerFrom); it is called on every
// request, so it may start returning an id after the token was issued. revoke
// ends the token (call it when the session ends); it is safe to call more
// than once.
func (s *Server) Endpoint(root string, caller func() string) (url, token string, revoke func(), err error) {
	return s.EndpointFor(root, caller, nil)
}

// EndpointFor is Endpoint for a token that is offered only the tools allow
// accepts (nil: all): tools/list shows only those, and tools/call refuses
// any other as an unknown tool, so an agent cannot call a tool it was not
// offered.
func (s *Server) EndpointFor(root string, caller func() string, allow func(name string) bool) (url, token string, revoke func(), err error) {
	if !filepath.IsAbs(root) {
		return "", "", nil, fmt.Errorf("mcpserver: root %q is not absolute", root)
	}
	root = filepath.Clean(root)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", "", nil, ErrClosed
	}
	if len(s.tokens) >= maxTokens {
		return "", "", nil, fmt.Errorf("mcpserver: more than %d agent sessions", maxTokens)
	}
	if err := s.listenLocked(); err != nil {
		return "", "", nil, err
	}
	if token, err = newToken(); err != nil {
		return "", "", nil, err
	}
	sum := sha256.Sum256([]byte(token))
	s.tokens[sum] = grant{root: root, caller: caller, allow: allow}
	var once sync.Once
	revoke = func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			delete(s.tokens, sum)
			s.dropUnusedSemLocked(root)
		})
	}
	return "http://127.0.0.1:" + strconv.Itoa(s.port) + endpointPath, token, revoke, nil
}

// RevokeRoot ends every token of root (the project was closed).
func (s *Server) RevokeRoot(root string) {
	root = filepath.Clean(root)
	s.mu.Lock()
	defer s.mu.Unlock()
	for h, g := range s.tokens {
		if g.root == root {
			delete(s.tokens, h)
		}
	}
	s.dropUnusedSemLocked(root)
}

func (s *Server) dropUnusedSemLocked(root string) {
	for _, g := range s.tokens {
		if g.root == root {
			return
		}
	}
	delete(s.sems, root)
}

// Live reports how many tokens are valid (tests, diagnostics).
func (s *Server) Live() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.tokens)
}

func (s *Server) listenLocked() error {
	if s.srv != nil {
		return nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("mcpserver: listen: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.port, s.cancel = ln.Addr().(*net.TCPAddr).Port, cancel
	s.srv = &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      approvalTimeout + maxToolTimeout + 10*time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    16 << 10,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	s.served = make(chan struct{})
	go func(srv *http.Server, done chan struct{}) {
		defer close(done)
		_ = srv.Serve(ln)
	}(s.srv, s.served)
	return nil
}

// Stop closes the listener, cancels running tool calls and revokes every
// token (the server was switched off). The next Endpoint listens again, on a
// new port.
func (s *Server) Stop() {
	s.mu.Lock()
	srv, served, cancel := s.srv, s.served, s.cancel
	s.srv, s.served, s.cancel, s.port = nil, nil, nil, 0
	s.tokens, s.sems = map[tokenHash]grant{}, map[string]chan struct{}{}
	s.mu.Unlock()
	if srv == nil {
		return
	}
	cancel()
	ctx, done := context.WithTimeout(context.Background(), shutdownTimeout)
	defer done()
	if err := srv.Shutdown(ctx); err != nil {
		_ = srv.Close()
	}
	<-served
}

// Listening reports whether the listener is open.
func (s *Server) Listening() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.srv != nil
}

// Close stops the server for good. It is safe to call more than once.
func (s *Server) Close() error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.Stop()
	return nil
}

// grantFor returns what a bearer token stands for. Tokens are looked up by
// their SHA-256, so the lookup never compares the secret itself.
func (s *Server) grantFor(token string) (grant, bool) {
	if token == "" {
		return grant{}, false
	}
	sum := sha256.Sum256([]byte(token))
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.tokens[sum]
	return g, ok
}

type callerKey struct{}

// CallerFrom returns the id of the chat session whose token made the request
// a tool is answering, or "" when the token was issued without one.
func CallerFrom(ctx context.Context) string {
	id, _ := ctx.Value(callerKey{}).(string)
	return id
}

// WithCaller returns ctx carrying the id of the calling chat, as the server
// does for a request (tests of code that reads CallerFrom use it).
func WithCaller(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, callerKey{}, id)
}

// sem returns the semaphore of root's running tool calls.
func (s *Server) sem(root string) chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.sems[root]
	if c == nil {
		c = make(chan struct{}, maxConcurrent)
		s.sems[root] = c
	}
	return c
}

func (s *Server) listenPort() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.port
}

func (s *Server) tools() []Tool {
	if s.opts.Tools == nil {
		return nil
	}
	return s.opts.Tools()
}

type allowKey struct{}

// toolsFor is the tools offered to the request of ctx: those its token's
// filter allows.
func (s *Server) toolsFor(ctx context.Context) []Tool {
	tools := s.tools()
	if allow, _ := ctx.Value(allowKey{}).(func(string) bool); allow != nil {
		tools = slices.DeleteFunc(slices.Clone(tools), func(t Tool) bool { return !allow(t.Name) })
	}
	return tools
}

// Acts reports whether name is a tool offered right now that acts.
func (s *Server) Acts(name string) bool {
	for _, t := range s.tools() {
		if t.Name == name {
			return t.Acts
		}
	}
	return false
}

// newToken returns 32 random bytes, base64url-encoded (43 characters).
func newToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("mcpserver: token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

// Port starts the listener if needed and returns its port, for a confined
// agent whose sandbox must allow it (docs/design/agent-network.md). It
// issues no token.
func (s *Server) Port() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, ErrClosed
	}
	if err := s.listenLocked(); err != nil {
		return 0, err
	}
	return s.port, nil
}
