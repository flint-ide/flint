package agentsession

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// A confined chat: its agent process starts inside the operating system's
// sandbox (docs/design/agent-sandbox.md). Flint decides it from the chat's
// folder and the user's setting, never the UI or the agent: like
// WithFolders, the confiner travels in the context of Start and Resume, so
// the Driver interface is unchanged. A driver passes its agent's command
// line through Confine just before it starts the process; a driver that
// cannot do that refuses a context that carries a confiner
// (RefuseConfiner), so a chat asked to be confined never runs without it.

// Confiner rewrites how an agent process starts: argv (an absolute program
// path and its arguments) and the environment it would get become the
// command line and environment of the sandbox launcher that runs it.
type Confiner func(argv, env []string) ([]string, []string, error)

type confinerKey struct{}

// WithConfiner returns ctx carrying c (nil: ctx as is).
func WithConfiner(ctx context.Context, c Confiner) context.Context {
	if c == nil {
		return ctx
	}
	return context.WithValue(ctx, confinerKey{}, c)
}

// Confined reports whether a chat started with ctx must be confined.
func Confined(ctx context.Context) bool {
	c, _ := ctx.Value(confinerKey{}).(Confiner)
	return c != nil
}

// Confine returns how to start argv with env under ctx's confiner, or both
// unchanged when ctx carries none.
func Confine(ctx context.Context, argv, env []string) ([]string, []string, error) {
	c, _ := ctx.Value(confinerKey{}).(Confiner)
	if c == nil {
		return argv, env, nil
	}
	if len(argv) == 0 {
		return nil, nil, errors.New("sandbox: nothing to run")
	}
	args, extra, err := c(slices.Clone(argv), slices.Clone(env))
	if err != nil {
		return nil, nil, fmt.Errorf("sandbox: %w", err)
	}
	if len(args) == 0 {
		return nil, nil, errors.New("sandbox: the confiner returned nothing to run")
	}
	return args, extra, nil
}

// ErrNoSandbox is wrapped by RefuseConfiner.
var ErrNoSandbox = errors.New("cannot be started in the sandbox")

// RefuseConfiner is the check of a driver that cannot wrap its agent's
// process: an error when ctx asks for confinement.
func RefuseConfiner(ctx context.Context, agent string) error {
	if Confined(ctx) {
		return fmt.Errorf("%s %w", agent, ErrNoSandbox)
	}
	return nil
}

// StateDirs is implemented by a driver whose engine keeps data it must
// write to run (transcripts, logs, a refreshed login): a confined chat may
// write them, and nothing else of the engine's folder, whose configuration
// (hooks, MCP servers, rules) the user's unconfined chats run.
type StateDirs interface {
	// SandboxState returns the engine's folder (root) and the folders and
	// files in it that the agent writes (data), all absolute; env looks up
	// the environment the agent gets.
	SandboxState(home string, env func(string) string) (root string, data []string)
}

// SandboxView is what the UI shows of a confined chat (SessionInfo.Sandbox).
// Flint sets it, never a driver.
type SandboxView struct {
	// Mechanism names what enforces it ("Landlock (ABI 6) and seccomp").
	Mechanism string `json:"mechanism"`
	// Writes are where the agent may write, as the user reads them.
	Writes []string `json:"writes"`
	// LocalSockets: Unix sockets can be opened (always on macOS).
	LocalSockets bool `json:"localSockets"`
	// Gaps are what this system cannot close; Notes what was asked for and
	// not granted.
	Gaps  []string `json:"gaps,omitempty"`
	Notes []string `json:"notes,omitempty"`
}
