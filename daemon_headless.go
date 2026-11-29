//go:build headless

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"flint/internal/agenthost/hostmode"
	"flint/internal/cli"
	"flint/internal/cli/clisock"
	"flint/internal/config"
	"flint/internal/console"
	"flint/internal/daemon"
	"flint/internal/diag"
	"flint/internal/shellenv"
)

// `flint daemon <folder>…` in the headless build (docs/design/headless.md):
// the supervisor the user started runs the core, a second process of the
// same binary in a session of its own, and gives it the terminal only on a
// file descriptor. Whatever the core starts for an agent inherits neither
// that descriptor nor a controlling terminal, nor the variables that name
// a tmux or screen pane. That keeps the console from agents only as far as
// the terminal does: a same-user process that reaches a tmux or screen
// server can still type into it (docs/design/headless.md).

// headlessBuild: this is the headless build.
const headlessBuild = true

// The descriptors the supervisor gives the core (exec.Cmd.ExtraFiles).
const (
	lifelineFD = 3 // EOF when the supervisor is gone
	consoleFD  = 4 // the terminal, when there is a console
)

// coreFlag starts the core (internal, like --agent-host).
const coreFlag = "--daemon-core"

// headless is what the core was started with; set before NewApp, read only
// after.
var headless struct {
	// console asks the human; nil when no one is there.
	console *console.Console
	// allowDetached: --allow-detached.
	allowDetached bool
	// allowDesktop: --allow-desktop, remote workspaces may drive this daemon.
	allowDesktop bool
	// unlock releases the command line's lock, which the core takes before
	// it reads any state and hands to the socket (cliLock); nil once handed.
	unlock func()
}

// The headless build's sentences.
const (
	hintText         = "flint: this is Flint's headless build: run flint daemon <folder>… (flint help lists the commands)"
	notRunningText   = "flint: Flint is not running: start it first (flint daemon <folder>)"
	openUsageText    = "flint daemon <folder>…   run Flint for folders (flint daemon --help)"
	alreadyRunsText  = "flint: Flint already runs for this configuration directory: use its command line, or set FLINT_CONFIG_DIR"
	allowedDetached  = "no terminal; allowed by --allow-detached"
	exitHeadlessHint = cli.ExitUsage
)

// setHeadlessTexts makes the command line name the daemon: when Flint is not
// running and in flint help, where `flint <folder>` opens nothing here.
func setHeadlessTexts() {
	clisock.NotRunning = notRunningText
	cli.OpenUsage = openUsageText
}

// daemonMain runs `flint daemon` (the supervisor) or the core, and returns
// the exit status; any other arguments get the hint.
func daemonMain(args []string) int {
	switch {
	case len(args) > 1 && args[0] == coreFlag && args[1] == "daemon":
		return runCore(args[2:])
	case len(args) > 0 && args[0] == "daemon":
		return supervise(args[1:])
	}
	fmt.Fprintln(os.Stderr, hintText)
	return exitHeadlessHint
}

// parseDaemon reads daemon's arguments; done is true with the status when
// there is nothing to run (help, a usage error).
func parseDaemon(args []string) (o daemon.Options, status int, done bool) {
	cwd, _ := os.Getwd()
	o, err := daemon.Parse(args, cwd)
	switch {
	case err != nil:
		fmt.Fprintf(os.Stderr, "flint daemon: %v\n\n%s", err, daemon.Usage)
		return o, cli.ExitUsage, true
	case o.Help:
		fmt.Print(daemon.Usage)
		return o, 0, true
	}
	return o, 0, false
}

// takeLock takes the command line's lock for this configuration directory,
// and fails with alreadyRunsText when a Flint (the desktop app or a daemon)
// holds it.
func takeLock() (release func(), err error) {
	dir, err := config.Dir()
	if err != nil {
		return nil, err
	}
	p := clisock.PathsFor(dir)
	if err := hostmode.PrepareRunDir(p.Dir); err != nil {
		return nil, err
	}
	release, err = hostmode.AcquireLock(p.Lock)
	if errors.Is(err, hostmode.ErrAlreadyRunning) {
		return nil, errors.New(alreadyRunsText)
	}
	if err != nil {
		return nil, fmt.Errorf("flint: %w", err)
	}
	return release, nil
}

// probeLock fails as takeLock does, and lets the lock go: the supervisor's
// early check, the core takes it for good.
func probeLock() error {
	release, err := takeLock()
	if err != nil {
		return err
	}
	release()
	return nil
}

// backgroundText: started with & the daemon leaves the terminal to the shell.
const backgroundText = "flint daemon: started in the background: no console, every question is refused (run it in the foreground, e.g. in tmux, to answer them)"

// consoleFor decides whether the supervisor gives the core the terminal: not
// with --no-console, only when standard input and output are a terminal,
// and only when the supervisor's process group owns it. Started in the
// background (flint daemon <folder> &) the core, in a session of its own,
// would read the terminal without SIGTTIN and take the shell's next line as
// a question's answer, so it runs without a console and note says so.
func consoleFor(noConsole, terminal, foreground bool) (give bool, note string) {
	switch {
	case noConsole || !terminal:
		return false, ""
	case !foreground:
		return false, backgroundText
	}
	return true, ""
}

// supervise starts the core and waits for it, forwarding Ctrl-C, SIGTERM
// and SIGHUP as SIGTERM (a second signal kills it); it exits as the core
// did.
func supervise(args []string) int {
	o, status, done := parseDaemon(args)
	if done {
		return status
	}
	if err := probeLock(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return cli.ExitFailed
	}
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "flint: %v\n", err)
		return cli.ExitFailed
	}
	lifeRead, lifeWrite, err := os.Pipe()
	if err != nil {
		fmt.Fprintf(os.Stderr, "flint: %v\n", err)
		return cli.ExitFailed
	}
	defer lifeWrite.Close()
	extra := []*os.File{lifeRead}
	give, note := consoleFor(o.NoConsole, console.IsTerminal(0) && console.IsTerminal(1), console.InForeground(0))
	if note != "" {
		fmt.Fprintln(os.Stderr, note)
	}
	if give {
		if tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0); err == nil {
			defer tty.Close()
			extra = append(extra, tty)
		}
	}
	cmd := exec.Command(exe, append([]string{coreFlag, "daemon"}, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, os.Stdout, os.Stderr
	cmd.ExtraFiles = extra
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "flint: start the daemon: %v\n", err)
		return cli.ExitFailed
	}
	lifeRead.Close()
	for _, f := range extra[1:] {
		f.Close()
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	signalled := 0
	for {
		select {
		case <-sigs:
			signalled++
			if signalled == 1 {
				_ = cmd.Process.Signal(syscall.SIGTERM)
			} else {
				_ = cmd.Process.Kill()
			}
		case err := <-exited:
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				if code := exit.ExitCode(); code >= 0 {
					return code
				}
				return cli.ExitFailed
			}
			if err != nil {
				return cli.ExitFailed
			}
			return 0
		}
	}
}

// runCore runs Flint's core until a signal or the supervisor's end.
func runCore(args []string) int {
	// The supervisor's descriptors stay in this process: nothing it starts
	// gets them.
	syscall.CloseOnExec(lifelineFD)
	syscall.CloseOnExec(consoleFD)
	o, status, done := parseDaemon(args)
	if done {
		return status
	}
	headless.allowDetached = o.AllowDetached
	headless.allowDesktop = o.AllowDesktop
	// Before NewApp: what the core starts for an agent inherits this
	// environment.
	scrubMultiplexerEnv()
	if !o.NoConsole && console.IsTerminal(consoleFD) {
		if c, err := console.Open(consoleFD); err == nil {
			headless.console = c
		}
	}
	say := func(format string, args ...any) {
		if headless.console != nil {
			headless.console.Printf(format, args...)
			return
		}
		fmt.Printf(format, args...)
	}
	// Held from here: a second daemon started at the same time is refused
	// with alreadyRunsText, not by the socket later.
	unlock, err := takeLock()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return cli.ExitFailed
	}
	headless.unlock = unlock
	defer releaseCoreLock()
	diag.SetupWith(diag.Options{Stderr: headless.console == nil})
	slog.Info("start", "version", diag.Version(version), "headless", true, "console", headless.console != nil)
	a, err := NewApp()
	if err != nil {
		fmt.Fprintf(os.Stderr, "flint: %v\n", err)
		return cli.ExitFailed
	}
	newAlertsAPI(a) // the server build's: no notifications
	ctx, cancel := context.WithCancel(context.Background())
	a.startup(ctx)
	if a.cliServer.Load() == nil {
		stopCore(cancel, a.shutdown)
		fmt.Fprintf(os.Stderr, "flint: the command line could not start: see %s\n", diag.LogPath())
		return cli.ExitFailed
	}
	shellenv.Load()
	if err := openDaemonFolders(a, o); err != nil {
		stopCore(cancel, a.shutdown)
		fmt.Fprintf(os.Stderr, "flint: %v\n", err)
		return cli.ExitFailed
	}
	say("Flint %s, headless\n", diag.Version(version))
	for _, f := range o.Folders {
		if a.isTrusted(f) {
			say("  %s: trusted\n", f)
		} else {
			say("  %s: Restricted Mode (start with --trust to run workflows and agent tasks here)\n", f)
		}
	}
	say("log: %s\n", diag.LogPath())
	if headless.console != nil {
		say("questions are asked on this terminal: type yes to approve\n")
	} else {
		say("questions: no one to ask, every question is refused\n")
	}
	if o.AllowDetached {
		say("commands from processes without a terminal are allowed (--allow-detached)\n")
	}
	if o.AllowDesktop {
		say("desktop: Flint's desktop app may drive this daemon over ssh (flint --remote-stdio)\n")
	}
	say("ready: flint help lists the commands\n")

	waitForStop()
	stopCore(cancel, a.shutdown)
	return 0
}

// multiplexerEnv name the terminal multiplexer (and terminal) the daemon was
// started in: its server, session and pane. An agent that inherits them can
// type into that pane (tmux send-keys -t "$TMUX_PANE" yes Enter), so the core
// drops them before it starts anything. This only hides the way: any process
// of the same user that finds the multiplexer's socket can still type into
// the console (site/how-to/run-flint-headless.md).
var multiplexerEnv = []string{
	"TMUX", "TMUX_PANE", // tmux
	"STY", "WINDOW", // GNU screen
	"ZELLIJ", "ZELLIJ_SESSION_NAME", "ZELLIJ_PANE_ID", // Zellij
	"WEZTERM_PANE", "WEZTERM_UNIX_SOCKET", // WezTerm
	"KITTY_LISTEN_ON", "KITTY_WINDOW_ID", // kitty's remote control
}

// scrubMultiplexerEnv unsets multiplexerEnv in this process.
func scrubMultiplexerEnv() {
	for _, k := range multiplexerEnv {
		_ = os.Unsetenv(k)
	}
}

// cliLock hands the lock the core took to the command line's socket, once.
func (a *App) cliLock() func() {
	unlock := headless.unlock
	headless.unlock = nil
	return unlock
}

// releaseCoreLock lets the lock go when the socket never got it.
func releaseCoreLock() {
	if headless.unlock != nil {
		headless.unlock()
		headless.unlock = nil
	}
}

// openDaemonFolders trusts the folders when asked, then opens the first and
// adds the others, as the window's Trust, Open Folder and Add Folder to
// Workspace do.
func openDaemonFolders(a *App, o daemon.Options) error {
	w := &WorkspaceAPI{app: a}
	if o.Trust {
		for _, f := range o.Folders {
			if err := w.TrustFolder(f); err != nil {
				return fmt.Errorf("trust %s: %w", f, err)
			}
		}
	}
	if _, err := w.OpenFolder(o.Folders[0]); err != nil {
		return fmt.Errorf("open %s: %w", o.Folders[0], err)
	}
	for _, f := range o.Folders[1:] {
		if _, err := w.AddRoot(f); err != nil {
			return fmt.Errorf("add %s: %w", f, err)
		}
	}
	return nil
}

// waitForStop returns on SIGTERM, SIGINT or SIGHUP, or when the lifeline
// ends (the supervisor is gone).
func waitForStop() {
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	lifeline := make(chan struct{})
	if f := os.NewFile(lifelineFD, "lifeline"); f != nil {
		go func() {
			_, _ = io.Copy(io.Discard, f)
			close(lifeline)
		}()
	}
	select {
	case <-sigs:
	case <-lifeline:
	}
}

// stopCore quits like the window: Wails cancels the application's context
// first, then shuts the services down (the lifecycle service runs
// App.shutdown).
func stopCore(cancel context.CancelFunc, shutdown func()) {
	cancel()
	shutdown()
}

// cliClassifier is the command line's caller check, with --allow-detached
// letting through callers that have no terminal (allowDetachedCallers).
func (a *App) cliClassifier(classify func(pid int) cli.Caller) func(pid int) cli.Caller {
	if !headless.allowDetached {
		return classify
	}
	return allowDetachedCallers(classify)
}

// allowDetachedCallers treats a Detached caller, and only that kind, as a
// human at the command line, named as allowed by the flag in Flint's
// question. An agent's or an unknown caller's classification is kept, and a
// human decision still needs yes on the console.
func allowDetachedCallers(classify func(pid int) cli.Caller) func(pid int) cli.Caller {
	return func(pid int) cli.Caller {
		c := classify(pid)
		if !c.Detached || c.Agent || c.Unknown {
			return c
		}
		program := c.Program
		if program == "" {
			program = "an unknown program"
		}
		return cli.Caller{
			PID:     c.PID,
			Program: program + ", " + allowedDetached,
			What:    c.What + "; " + allowedDetached,
		}
	}
}
