// Package hostmode is the background session host as a process: the same
// binary as Flint, started with --agent-host, with no window and no UI toolkit. It
// owns the terminals and agent chats (package agenthost serves them) and
// outlives the windows that started them
// (docs/design/agent-runtime.md, "Phase 3").
//
// The host takes a lock so there is one per configuration directory, listens
// on a Unix socket that only the same user may connect to (file mode, peer uid
// and a token in a 0600 file), and exits by itself when it has nothing left to
// serve. Dial and Spawn are what a window uses to find or start it.
//
// The package must not import Gio or nativeui: a test checks the import graph.
package hostmode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"flint/internal/agenthost"
	as "flint/internal/agentsession"
	"flint/internal/config"
	"flint/internal/sessions"
	"flint/internal/settings"
	"flint/internal/shellenv"
	"flint/internal/terminal"
	"flint/internal/unconfined"
)

// ExitAlreadyRunning is the exit status of a host that lost the lock: another
// host serves this configuration. It is EX_TEMPFAIL of sysexits.h, and no
// other way of ending uses it.
const ExitAlreadyRunning = 75

const (
	// agentHostFlag selects host mode; it must be the first argument.
	agentHostFlag = "--agent-host"
	// readyFDFlag names the descriptor on which to say "ready" (a pipe the
	// starter passed in ExtraFiles).
	readyFDFlag = "--ready-fd="
	// versionFlag prints the version and the host protocol version and exits
	// ("flint --version": the machine Check reads it over ssh).
	versionFlag = "--version"
	// stdioFlag selects the relay: connect this machine's host to stdin and
	// stdout (what a remote Flint runs over ssh).
	stdioFlag = "--stdio"
	// DefaultIdle is how long the host stays with no sessions and no clients.
	DefaultIdle = 60 * time.Second
	// maxConns bounds simultaneous connections (windows are a handful).
	maxConns = 64
	// closeGrace bounds how long exit waits for sessions to stop.
	closeGrace = 10 * time.Second
)

// Options configure the host process.
type Options struct {
	// Version is the build version reported in hello.
	Version string
	// Drivers registers the agent drivers on the host's agent manager. It
	// is a parameter because the drivers are chosen in package main, which
	// this package must not import. Nil registers none.
	Drivers func(m *as.Manager)
	// AllowShell lets clients choose the shell over the wire. Only tests
	// set it; the Flint binary does not, so its host offers no more than
	// the web view's terminal calls do.
	AllowShell bool
	// NoAgents leaves the host without an agent manager: every agent.* call
	// fails with "agents are not available on this host". The headless build
	// (cmd/flint-host) sets it, since the drivers live in package main.
	NoAgents bool
}

// Main runs the host when the process was started with --agent-host as its
// first argument and then never returns: it exits with status 0, with
// ExitAlreadyRunning when another host holds the lock, or with 1. In any
// other process it returns immediately and startup goes on. Call it right
// after sandbox.Main, before anything that touches the window.
func Main(o Options) {
	if len(os.Args) == 2 && os.Args[1] == versionFlag {
		fmt.Println(agenthost.VersionLine(o.Version)) // what the Check of a machine reads
		os.Exit(0)
	}
	isHost, args, err := parseArgs(os.Args)
	if !isHost {
		return
	}
	if err == nil && args.stdio {
		os.Exit(runRelay()) // stdout is the stream: nothing else may print to it
	}
	var ready io.WriteCloser
	if err == nil && args.readyFD > 0 {
		ready = os.NewFile(uintptr(args.readyFD), "ready")
	}
	if err == nil {
		err = runProcess(o, ready)
	}
	switch {
	case err == nil:
		os.Exit(0)
	case errors.Is(err, ErrAlreadyRunning):
		fmt.Fprintln(os.Stderr, "flint host:", err)
		os.Exit(ExitAlreadyRunning)
	default:
		fmt.Fprintln(os.Stderr, "flint host:", err)
		os.Exit(1)
	}
}

// hostArgs are the flags after --agent-host.
type hostArgs struct {
	readyFD int  // descriptor for the readiness message; 0 for none
	stdio   bool // run the relay instead of the host
}

// parseArgs recognises host mode and its flags. Only the first argument can
// select host mode, so a file named "--agent-host" given to the editor later
// on the command line cannot. --stdio stands alone: the relay is not a host
// and has no readiness pipe.
func parseArgs(args []string) (isHost bool, a hostArgs, err error) {
	if len(args) < 2 || args[1] != agentHostFlag {
		return false, hostArgs{}, nil
	}
	for _, arg := range args[2:] {
		if arg == stdioFlag {
			a.stdio = true
			continue
		}
		v, ok := strings.CutPrefix(arg, readyFDFlag)
		if !ok {
			return true, hostArgs{}, fmt.Errorf("unknown argument %q", arg)
		}
		fd, convErr := strconv.Atoi(v)
		if convErr != nil || fd < 3 || fd > 1<<24 { // 0-2 are stdio; on Windows a handle value
			return true, hostArgs{}, fmt.Errorf("bad %s%q", readyFDFlag, v)
		}
		a.readyFD = fd
	}
	if a.stdio && a.readyFD != 0 {
		return true, hostArgs{}, fmt.Errorf("%s and %s cannot be combined", stdioFlag, readyFDFlag)
	}
	return true, a, nil
}

func runProcess(o Options, ready io.WriteCloser) error {
	// The host survives its starter's terminal going away.
	signal.Ignore(syscall.SIGHUP)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	dir, err := config.Dir()
	if err != nil {
		closeQuietly(ready)
		return err
	}
	return run(ctx, runConfig{ConfigDir: dir, Version: o.Version, Drivers: o.Drivers, AllowShell: o.AllowShell, NoAgents: o.NoAgents, Idle: DefaultIdle, Ready: ready})
}

func closeQuietly(c io.Closer) {
	if c != nil {
		_ = c.Close()
	}
}

// runConfig is run's input: Main fills it from the process, tests from their
// own.
type runConfig struct {
	ConfigDir string
	Version   string
	Drivers   func(*as.Manager)
	// Idle is how long the host waits with no sessions and no clients before
	// it exits (DefaultIdle when zero).
	Idle time.Duration
	// HelloTimeout is how long a connection has to say hello
	// (agenthost.DefaultHelloTimeout when zero).
	HelloTimeout time.Duration
	// AllowShell is Options.AllowShell.
	AllowShell bool
	// NoAgents is Options.NoAgents.
	NoAgents bool
	// Ready, when set, receives "ready\n" once the host listens and is then
	// closed; it is closed without a message when the host fails first, so
	// the starter wakes up either way.
	Ready io.WriteCloser
}

// run is the host. It returns when ctx ends (a signal), when the host has
// been idle for cfg.Idle, or after host.shutdown; on every path it removes the
// socket and the token before it releases the lock.
func run(ctx context.Context, cfg runConfig) (err error) {
	closeReady := sync.OnceFunc(func() { closeQuietly(cfg.Ready) })
	defer closeReady() // a failure before "ready" still wakes the starter
	if !peerCredSupported {
		return errors.New(NoPeerCredMessage(runtime.GOOS, "the background host will not start"))
	}
	if cfg.Idle <= 0 {
		cfg.Idle = DefaultIdle
	}
	paths := pathsIn(RunDir(cfg.ConfigDir))
	if err := prepareDir(paths.Dir); err != nil {
		return err
	}
	lock, err := acquireLock(paths.Lock)
	if err != nil {
		return err
	}
	defer lock.release() // runs last: the files go first

	// The token exists before anything listens, so a client that can connect
	// always finds the token that matches.
	token, err := writeToken(paths.Token)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(paths.Token) }()

	ln, err := listenAddr(paths.Sock)
	if err != nil {
		return err
	}
	defer removeSocket(paths.Sock) // Close unlinks it too; this covers a failed Close

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		terms        *terminal.Manager
		agents       *as.Manager
		watch        *idleWatch
		srv          *agenthost.Server
		sessionsDone atomic.Bool // host.shutdown{stopSessions} already stopped them
	)
	// Whether agents may run without a sandbox on Windows is the user's
	// choice, confirmed in the window (internal/unconfined); the host only reads it.
	unconfined.InstallFromFile(cfg.ConfigDir)
	agentsFactory := func(emit func(as.Event)) sessions.Agents {
		agents = as.NewManager(emit)
		if cfg.Drivers != nil {
			cfg.Drivers(agents)
		}
		return agents
	}
	if cfg.NoAgents {
		agentsFactory = nil
	}
	srv, err = agenthost.New(agenthost.Config{
		Token: token, Version: cfg.Version, HelloTimeout: cfg.HelloTimeout, AllowShell: cfg.AllowShell,
		ReplayKiB: hostReplayKiB(cfg.ConfigDir),
		// srv is assigned before the accept loop starts, the first moment a
		// client can ask.
		OnSettingsChanged: func() {
			unconfined.InstallFromFile(cfg.ConfigDir) // never writes: the window confirms
			srv.SetReplayKiB(hostReplayKiB(cfg.ConfigDir))
			if terms != nil {
				terms.SetShell(hostShell(cfg.ConfigDir))
			}
		},
		Terminals: func(ev terminal.Events) sessions.Terminals {
			terms = terminal.NewManager(ev)
			terms.SetShell(hostShell(cfg.ConfigDir))
			return terms
		},
		Agents: agentsFactory,
		// watch is assigned before the accept loop starts, which is the first
		// moment this can be called.
		OnChange: func() { watch.Poke() },
		OnShutdown: func(stopSessions bool) {
			if stopSessions {
				sessionsDone.Store(true)
			}
			cancel()
		},
	})
	if err != nil {
		_ = ln.Close()
		return err
	}
	watch = newIdleWatch(cfg.Idle, func() bool { return srv.Load().Idle() }, cancel)
	defer watch.Stop()

	loopDone := make(chan struct{})
	go func() {
		defer close(loopDone)
		acceptLoop(ln, maxConns, func(c net.Conn) { _ = srv.Serve(c) })
	}()

	slog.Info("agent host listening", "dir", paths.Dir, "pid", os.Getpid())
	if cfg.Ready != nil {
		_, werr := io.WriteString(cfg.Ready, "ready\n")
		closeReady()
		if werr != nil {
			slog.Warn("agent host: could not say ready", "error", werr)
		}
	}

	<-ctx.Done()
	slog.Info("agent host stopping")
	watch.Stop()
	_ = ln.Close()
	<-loopDone
	srv.Close()
	if !sessionsDone.Load() {
		closeSessions(terms, agents)
	}
	return nil
}

// hostReplayKiB reads sessions.replayKiB from settings.json, the one setting
// the host's terminals take from it today: the shell is the login shell and
// its environment comes with each term.start, as in the window. A file that
// cannot be read gives the default, as it does in the window.
func hostReplayKiB(configDir string) int {
	s, err := settings.Load(settings.Path(configDir))
	if err != nil {
		slog.Warn("agent host: settings", "error", err)
	}
	return s.Sessions.ReplayKiB
}

// hostShell reads terminal.shell from settings.json: the host never takes a
// shell from the wire, it reads the user's own file as the window does.
func hostShell(configDir string) shellenv.Shell {
	s, err := settings.Load(settings.Path(configDir))
	if err != nil {
		slog.Warn("agent host: settings", "error", err)
	}
	return shellenv.Shell{Path: s.Terminal.Shell, Args: s.Terminal.ShellArgs}
}

// closeSessions hangs up the terminals and stops the chats, for at most
// closeGrace: an agent that will not stop must not keep the host (and its
// lock) alive.
func closeSessions(terms *terminal.Manager, agents *as.Manager) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		if terms != nil {
			terms.CloseAll()
		}
		if agents != nil {
			_ = agents.Close()
		}
	}()
	select {
	case <-done:
	case <-time.After(closeGrace):
		slog.Warn("agent host: sessions did not stop in time", "grace", closeGrace)
	}
}
