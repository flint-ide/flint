package workflows

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"

	"flint/internal/execpath"
	"flint/internal/proctree"
	"flint/internal/redact"
	"flint/internal/textsafe"
)

// The waiting command (workflows.waitingCommand): a program of the user's
// that Flint runs when a run starts waiting for them, so that a run at a
// gate on a machine nobody watches (the headless daemon above all) can
// reach their phone through whatever they already use (ntfy, a chat's
// command line, mail).
//
// It only tells. The run is described on the program's standard input and
// nothing comes back: its output is discarded and its exit status only
// logged. Nothing here reads an answer, names a way to decide from
// elsewhere or listens for one, so deciding stays what it was: the user's
// yes at the machine (clidecide.go).
//
// The command is the user's own setting, never a repository's or a
// workflow's, and it runs without a shell with exactly the arguments
// written there: what a run or an agent wrote (titles, step names) reaches
// the program only as data on standard input, redacted and cut.

// The reasons a run waits for the user (WaitingPayload.Reason).
const (
	// WaitGate: an approval step waits for the user's yes.
	WaitGate = "gate"
	// WaitFailed: a step failed and nothing sends the work back by itself.
	WaitFailed = "failed"
	// WaitLimit: a usage limit paused the run and nothing resumes it.
	WaitLimit = "limit"
)

// Bounds of the waiting command.
const (
	// waitingTimeout bounds one run of the command, and waitingGrace the
	// wait for its output to close once it was killed.
	waitingTimeout = 30 * time.Second
	waitingGrace   = 2 * time.Second
	// maxWaitingPending bounds the commands started and not finished (two
	// run at a time): a notification past it is dropped and logged.
	maxWaitingPending = 16
	maxWaitingRunning = 2
	// maxWaitingText bounds each text of the payload, in bytes; and
	// maxWaitingStderr what is kept of the command's stderr for the log.
	maxWaitingText   = 120
	maxWaitingStderr = 200
	// maxWaitingLogged bounds the distinct failures logged.
	maxWaitingLogged = 32
)

// WaitingPayload is what the waiting command reads on standard input, as
// one JSON object. Every text is redacted and cut; none is an excerpt of a
// chat or of a step's output.
type WaitingPayload struct {
	// Version is 1; a field is only ever added.
	Version int `json:"version"`
	// Event is always "run.waiting".
	Event string `json:"event"`
	// Reason is WaitGate, WaitFailed or WaitLimit.
	Reason   string `json:"reason"`
	Run      string `json:"run"`
	Workflow string `json:"workflow"`
	// Title is the run's title: the first line of the task as whoever
	// started the run wrote it (Origin says who).
	Title string `json:"title"`
	// Step is the title of the step the run waits at.
	Step string `json:"step"`
	// Origin is who started the run: "user", "agent", "schedule" or "item".
	Origin string `json:"origin"`
	// Hint is a sentence for the user with the command to run at the
	// machine.
	Hint string `json:"hint"`
	// At is when the run started waiting (unix seconds).
	At int64 `json:"at"`
}

// waitReason says why r waits for the user, "" when it does not: at a gate,
// after a failure, or held by a limit that no timer resumes. A run the user
// paused does not wait for them in this sense: they know.
func waitReason(r Run) string {
	switch {
	case r.Task == "" || !r.valid():
		return "" // a run being made, or one that is over
	case r.State == StateWaiting && r.Steps[r.Current].Kind == KindGate:
		return WaitGate
	case r.State == StateFailed:
		return WaitFailed
	case r.State == StatePaused && r.Hold != nil && r.Hold.Until == 0:
		return WaitLimit
	}
	return ""
}

// waitStarted says why next started waiting for the user in the change from
// prev, "" when it did not: next waits, and prev did not wait for the same
// reason at the same step. So a change that leaves a waiting run waiting (a
// log line, a chat remembered) starts nothing, and a gate right after
// another gate, or after a failed step the user passed, does.
func waitStarted(prev, next Run) string {
	why := waitReason(next)
	if why == "" || (waitReason(prev) == why && prev.Current == next.Current) {
		return ""
	}
	return why
}

// waitingPayload describes r, which waits for the user for the reason why.
func waitingPayload(r Run, why string, now int64) WaitingPayload {
	id := waitingText(r.ID)
	show := "flint run show " + id
	hint := "A step failed and the run waits for you. At the machine: " + show
	switch why {
	case WaitGate:
		hint = "The run waits for your approval. At the machine: " + show + ", then flint run approve " + id
	case WaitLimit:
		hint = "A usage limit paused the run and it waits for you. At the machine: " + show
	}
	return WaitingPayload{
		Version: 1, Event: "run.waiting", Reason: why, Run: id,
		Workflow: waitingText(r.Workflow), Title: waitingText(r.Title), Step: waitingText(r.title(r.Current)),
		Origin: waitingOrigin(r.Origin), Hint: hint, At: now,
	}
}

// waitingText makes a text of a run fit to leave the machine: on one line
// without hidden characters, credentials removed and the home folder
// shortened (redact.String), then cut. It is cut after redacting, so a
// credential is never left half shown.
func waitingText(s string) string {
	return cut(plainLine(redact.String(s)), maxWaitingText)
}

// plainLine puts s on one line: hidden characters (textsafe.Plain), line
// breaks and other control characters become spaces, and runs of spaces
// one.
func plainLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, textsafe.Plain(s))
	return strings.Join(strings.Fields(s), " ")
}

// waitingOrigin is the kind of Run.Origin, without what follows it (a
// schedule's or an item's name).
func waitingOrigin(origin string) string {
	kind, _, _ := strings.Cut(origin, ":")
	switch kind {
	case "":
		return "user"
	case "agent", "schedule", "item":
		return kind
	}
	return "other"
}

// waitHook runs the waiting command, off the engine's path.
type waitHook struct {
	// run runs argv with payload on its standard input; tests replace it.
	run func(ctx context.Context, argv []string, payload []byte) error
	// logf logs a failure; tests replace it.
	logf func(text string)
	// ctx ends with close: commands still running are killed.
	ctx    context.Context
	cancel context.CancelFunc
	// slots are the commands that may run at once.
	slots chan struct{}
	// wg counts the commands started and not finished.
	wg sync.WaitGroup

	mu      sync.Mutex
	closed  bool
	pending int
	logged  map[string]bool
}

func newWaitHook() *waitHook {
	ctx, cancel := context.WithCancel(context.Background())
	return &waitHook{
		run:    runWaitingCommand,
		logf:   func(text string) { slog.Warn("workflows: " + text) },
		ctx:    ctx,
		cancel: cancel,
		slots:  make(chan struct{}, maxWaitingRunning),
	}
}

// close stops the commands running, waits for them to be gone (killed, so
// at most waitingGrace) and starts no more.
func (w *waitHook) close() {
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
	w.cancel()
	w.wg.Wait()
}

// failed logs a failure, each distinct one once: a command that is broken
// fails the same way at every gate.
func (w *waitHook) failed(err error) {
	text := "workflows.waitingCommand did not run: " + err.Error()
	w.mu.Lock()
	seen := w.logged[text] || len(w.logged) >= maxWaitingLogged
	if !seen {
		if w.logged == nil {
			w.logged = map[string]bool{}
		}
		w.logged[text] = true
	}
	w.mu.Unlock()
	if !seen {
		w.logf(text)
	}
}

// start runs argv with p in a goroutine, unless the hook is closed or too
// many commands wait already. It never blocks.
func (w *waitHook) start(argv []string, p WaitingPayload) {
	payload, err := json.Marshal(p)
	if err != nil {
		return // strings and numbers: cannot happen
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	if w.pending >= maxWaitingPending {
		w.mu.Unlock()
		w.failed(errors.New("too many notifications are still running; one was dropped"))
		return
	}
	w.pending++
	w.wg.Add(1) // under mu with closed: never after close
	w.mu.Unlock()
	go func() {
		defer w.wg.Done()
		defer func() {
			w.mu.Lock()
			w.pending--
			w.mu.Unlock()
		}()
		select {
		case w.slots <- struct{}{}:
			defer func() { <-w.slots }()
		case <-w.ctx.Done():
			return
		}
		ctx, cancel := context.WithTimeout(w.ctx, waitingTimeout)
		defer cancel()
		err := w.run(ctx, argv, payload)
		if err != nil && w.ctx.Err() == nil { // quitting is not a failure
			w.failed(err)
		}
	}()
}

// notifyWaiting runs the user's waiting command for next, when the change
// from prev made it start waiting for the user (waitStarted). Only an
// applied change of a live run comes here (engine.change): runs read from
// state.json at launch (start) and events sent again do not, so one wait is
// told once.
//
// The command is read from the user's settings now. A run whose folder is
// no longer trusted tells nothing: what describes it comes from that folder.
func (e *engine) notifyWaiting(prev, next Run) {
	why := waitStarted(prev, next)
	if why == "" || e.waiting == nil {
		return
	}
	argv := Section.Get(e.host.Settings()).WaitingCommand
	if len(argv) == 0 || checkWaitingCommand(argv) != nil || !e.host.Trusted(next.Dir) {
		return
	}
	e.waiting.start(argv, waitingPayload(next, why, e.now()))
}

// runWaitingCommand runs argv (checked: checkWaitingCommand) with payload
// on its standard input, until it ends or ctx does. The program is found as
// the agents' are: an absolute path, or a bare name on PATH's absolute
// folders, never in the working folder. It runs in the user's home folder
// (not a checkout), in a process group of its own so that a timeout ends
// what it started too, with a small environment (waitingEnv). Its standard
// output is discarded; the start of its standard error is kept for the log.
func runWaitingCommand(ctx context.Context, argv []string, payload []byte) error {
	name := filepath.Base(argv[0])
	path, err := execpath.Find(argv[0], nil)
	if err != nil {
		return err
	}
	launch, err := execpath.Resolve(path, argv[1:])
	if err != nil {
		return err
	}
	cmd := launch.Command(ctx, waitingEnv(os.LookupEnv))
	cmd.Dir = waitingDir()
	cmd.Stdin = bytes.NewReader(payload)
	stderr := &headBuffer{max: maxWaitingStderr}
	cmd.Stderr = stderr
	proctree.Isolate(cmd)
	cmd.Cancel = func() error { return proctree.Kill(cmd.Process) }
	cmd.WaitDelay = waitingGrace // a child holding stderr must not keep Wait open
	err = cmd.Run()
	switch {
	case err == nil:
		return nil
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fmt.Errorf("%s did not end within %s and was stopped", name, waitingTimeout)
	case ctx.Err() != nil:
		return ctx.Err()
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return fmt.Errorf("%s: %s", name, redact.String(err.Error()))
	}
	if said := waitingStderr(stderr.String()); said != "" {
		return fmt.Errorf("%s: %v: %s", name, err, said)
	}
	return fmt.Errorf("%s: %v", name, err)
}

// waitingStderr is the first line of what the command wrote to its standard
// error, for the log: redacted like everything logged.
func waitingStderr(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return plainLine(redact.String(line))
}

// waitingDir is where the command runs: the user's home folder, or the
// temporary folder when it is unknown. Never a checkout: the command has
// nothing to do with a project's files.
func waitingDir() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home
	}
	return os.TempDir()
}

// waitingKeep are the variables the command inherits: what a program needs
// to find its tools, its configuration (under HOME: a notifier's token
// belongs in its own configuration file) and the network. Everything else
// of Flint's environment (agent keys, tokens, Flint's own variables) stays
// out of a program whose job is to send something off the machine.
func waitingKeep(goos string) []string {
	if goos == "windows" {
		// Without SystemRoot many Windows programs cannot use the network.
		// Names are case-insensitive there.
		return []string{
			"Path", "PATHEXT", "SystemRoot", "windir", "SystemDrive", "ComSpec", "USERPROFILE", "APPDATA", "LOCALAPPDATA",
			"ProgramData", "ProgramFiles", "ProgramFiles(x86)", "TEMP", "TMP", "USERNAME", "TZ", "LANG",
			"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY",
		}
	}
	return []string{
		"PATH", "HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "TZ", "LANG", "LC_ALL", "LC_CTYPE",
		"XDG_CONFIG_HOME", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "SSL_CERT_FILE", "SSL_CERT_DIR",
		"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "no_proxy",
	}
}

// waitingEnv is the command's environment: waitingKeep from lookup (Flint's
// own environment). Never nil, which would mean "inherit everything".
func waitingEnv(lookup func(string) (string, bool)) []string {
	out := []string{}
	for _, k := range waitingKeep(runtime.GOOS) {
		if v, ok := lookup(k); ok {
			out = append(out, k+"="+v)
		}
	}
	return out
}

// headBuffer keeps the first max bytes written to it and drops the rest.
type headBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (b *headBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if room := b.max - len(b.buf); room > 0 {
		b.buf = append(b.buf, p[:min(room, len(p))]...)
	}
	return len(p), nil
}

func (b *headBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}
