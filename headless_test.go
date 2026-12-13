//go:build headless

package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/cli"
	"flint/internal/cli/clisock"
	"flint/internal/console"
	"flint/internal/orchestrate"
	"flint/internal/sessions"
)

// The headless build's own behaviour (make test-headless: CGO_ENABLED=0 go
// test -tags server,headless .). Every test sets the daemon's state it
// needs and puts it back.

func withHeadless(t *testing.T, c *console.Console, allowDetached bool) {
	t.Helper()
	prev := headless
	headless.console, headless.allowDetached = c, allowDetached
	t.Cleanup(func() { headless = prev })
}

// lockedScreen is a console's output.
type lockedScreen struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *lockedScreen) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *lockedScreen) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// testConsole is a console the test types into once a question shows.
type testConsole struct {
	c   *console.Console
	in  *io.PipeWriter
	out *lockedScreen
}

func newTestConsole(t *testing.T) *testConsole {
	t.Helper()
	r, w := io.Pipe()
	tc := &testConsole{in: w, out: &lockedScreen{}}
	tc.c = console.New(r, tc.out, nil)
	t.Cleanup(func() { _ = w.Close() })
	return tc
}

// answer types line once n questions are on screen.
func (tc *testConsole) answer(t *testing.T, n int, line string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for strings.Count(tc.out.String(), console.Rule) < n {
		if time.Now().After(deadline) {
			t.Fatalf("no question on the console: %q", tc.out.String())
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := io.WriteString(tc.in, line+"\n"); err != nil {
		t.Fatal(err)
	}
}

func TestHeadlessQuestionsWithoutConsoleAreRefused(t *testing.T) {
	withHeadless(t, nil, false)
	a := &App{}
	if a.askNative("Approve this step?", "run", "Approve") {
		t.Fatal("askNative without a console said yes")
	}
	if got := a.chooseNative("Run scripts without a sandbox?", "", []string{"Run"}); got != "" {
		t.Fatalf("chooseNative without a console = %q", got)
	}
}

func TestHeadlessQuestionsOnConsole(t *testing.T) {
	for _, tc := range []struct {
		line string
		want bool
	}{{"yes", true}, {"y", false}, {"", false}} {
		t.Run(tc.line, func(t *testing.T) {
			con := newTestConsole(t)
			withHeadless(t, con.c, false)
			a := &App{}
			got := make(chan bool)
			go func() { got <- a.askNative("Approve this step?", "run", "Approve") }()
			con.answer(t, 1, tc.line)
			if g := <-got; g != tc.want {
				t.Fatalf("askNative with %q = %v, want %v", tc.line, g, tc.want)
			}
		})
	}
	con := newTestConsole(t)
	withHeadless(t, con.c, false)
	a := &App{}
	got := make(chan string)
	go func() { got <- a.chooseNative("Run?", "", []string{"In the sandbox", "Without"}) }()
	con.answer(t, 1, "2")
	if g := <-got; g != "Without" {
		t.Fatalf("chooseNative = %q", g)
	}
}

func TestHeadlessQuestionEndsOnQuit(t *testing.T) {
	con := newTestConsole(t)
	withHeadless(t, con.c, false)
	ctx, cancel := context.WithCancel(context.Background())
	a := &App{ctx: ctx}
	got := make(chan bool)
	go func() { got <- a.askNative("Approve this step?", "", "Approve") }()
	for !strings.Contains(con.out.String(), console.Rule) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	if <-got {
		t.Fatal("a question cut off by quitting said yes")
	}
}

func TestHeadlessAllowDetached(t *testing.T) {
	callers := []struct {
		name      string
		caller    cli.Caller
		lets      bool // with --allow-detached: a human at the command line
		unchanged bool
	}{
		{name: "a terminal", caller: cli.Caller{PID: 1, Program: "zsh"}, unchanged: true},
		{name: "detached", caller: cli.Caller{Detached: true, What: "it has no terminal", PID: 2, Program: "bash"}, lets: true},
		{name: "an agent in Flint", caller: cli.Caller{Agent: true, InFlint: true, What: "claude", PID: 3}, unchanged: true},
		{name: "an agent outside", caller: cli.Caller{Agent: true, What: "codex", PID: 4}, unchanged: true},
		{name: "unknown", caller: cli.Caller{Unknown: true, What: "?", PID: 5}, unchanged: true},
		{name: "a detached agent", caller: cli.Caller{Agent: true, Detached: true, What: "claude", PID: 6}, unchanged: true},
	}
	for _, c := range callers {
		t.Run(c.name, func(t *testing.T) {
			base := func(int) cli.Caller { return c.caller }
			a := &App{}

			withHeadless(t, nil, false)
			if got := a.cliClassifier(base)(7); got != c.caller {
				t.Fatalf("without the flag: %+v, want %+v", got, c.caller)
			}

			withHeadless(t, nil, true)
			got := a.cliClassifier(base)(7)
			if c.unchanged {
				if got != c.caller {
					t.Fatalf("with the flag: %+v, want it unchanged", got)
				}
				return
			}
			if got.Agent || got.Detached || got.Unknown || got.InFlint || got.PID != c.caller.PID {
				t.Fatalf("with the flag: %+v, want a human caller", got)
			}
			if !strings.Contains(got.Program, "allowed by --allow-detached") || !strings.Contains(got.What, "allowed by --allow-detached") {
				t.Fatalf("the flag is not named: %+v", got)
			}
		})
	}
}

// approveRegistry has one human decision, which counts its runs.
func approveRegistry(t *testing.T, ran *atomic.Int32) *cli.Registry {
	t.Helper()
	reg, err := cli.NewRegistry([]cli.Command{{
		Path: "run approve", Summary: "Approve", Kind: cli.Acts, Human: true, Args: []cli.Arg{{Name: "run"}},
		Ask: func(context.Context, *cli.Call) (cli.Question, error) {
			return cli.Question{Title: "Approve this step?", Message: "run r1", OK: "Approve", Key: "k"}, nil
		},
		Run: func(context.Context, *cli.Call) (cli.Result, error) {
			ran.Add(1)
			return cli.Result{Text: "approved"}, nil
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

// A detached caller let through by --allow-detached is still asked on the
// console: with no console a human decision is refused, and with one only
// yes passes it.
func TestHeadlessHumanDecisionFromDetachedCaller(t *testing.T) {
	detached := func(int) cli.Caller { return cli.Caller{Detached: true, What: "no terminal", PID: 9, Program: "sh"} }
	req := cli.Request{Args: []string{"run", "approve", "r1"}}

	t.Run("no console", func(t *testing.T) {
		withHeadless(t, nil, true)
		a := &App{}
		var ran atomic.Int32
		resp := cli.DispatchWith(t.Context(), approveRegistry(t, &ran), req, cli.Env{Who: func() cli.Caller { return a.cliClassifier(detached)(9) }, Confirm: a.confirmDecision})
		if resp.Exit == 0 || ran.Load() != 0 || !strings.Contains(resp.Stderr, cli.NotApproved) {
			t.Fatalf("approved without a console: %+v", resp)
		}
	})
	for _, tc := range []struct {
		line string
		pass bool
	}{{"yes", true}, {"", false}} {
		t.Run("console "+tc.line, func(t *testing.T) {
			con := newTestConsole(t)
			withHeadless(t, con.c, true)
			a := &App{}
			var ran atomic.Int32
			done := make(chan cli.Response)
			go func() {
				done <- cli.DispatchWith(context.Background(), approveRegistry(t, &ran), req, cli.Env{Who: func() cli.Caller { return a.cliClassifier(detached)(9) }, Confirm: a.confirmDecision})
			}()
			con.answer(t, 1, tc.line)
			resp := <-done
			if (resp.Exit == 0) != tc.pass || (ran.Load() == 1) != tc.pass {
				t.Fatalf("typed %q: %+v, ran %d", tc.line, resp, ran.Load())
			}
			if !strings.Contains(con.out.String(), "allowed by --allow-detached") {
				t.Fatalf("the question does not name the flag: %q", con.out.String())
			}
		})
	}
}

// sessionAgents is embedded under its own name: an embedded
// sessions.Agents field would hide its Agents method.
type sessionAgents = sessions.Agents

// permAgents records how permission requests were answered.
type permAgents struct {
	sessionAgents
	mu        sync.Mutex
	responded []string // "session/request/option"
	cancelled []string
}

func (p *permAgents) Respond(session, request, option string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.responded = append(p.responded, session+"/"+request+"/"+option)
	return nil
}

func (p *permAgents) Cancel(session string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cancelled = append(p.cancelled, session)
	return nil
}

func (p *permAgents) answers() ([]string, []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.responded...), append([]string(nil), p.cancelled...)
}

func permission(options ...as.PermissionOption) *as.PermissionRequest {
	return &as.PermissionRequest{ID: "p1", ToolCall: as.ToolCall{ID: "t1", Title: "Run rm -rf build", Kind: as.ToolExecute, Input: "rm -rf build"}, Options: options}
}

var (
	allowOnce    = as.PermissionOption{ID: "allow", Name: "Allow", Kind: as.AllowOnce}
	rejectOnce   = as.PermissionOption{ID: "no", Name: "Reject", Kind: as.RejectOnce}
	rejectAlways = as.PermissionOption{ID: "never", Name: "Never", Kind: as.RejectAlways}
)

func TestHeadlessPermissionRequestsWithoutConsole(t *testing.T) {
	for _, tc := range []struct {
		name          string
		event         as.Event
		wantResponded []string
		wantCancelled []string
	}{
		{name: "reject once", event: as.Event{SessionID: "s1", Kind: as.KindPermission, Permission: permission(allowOnce, rejectAlways, rejectOnce)}, wantResponded: []string{"s1/p1/no"}},
		{name: "reject always only", event: as.Event{SessionID: "s1", Kind: as.KindPermission, Permission: permission(allowOnce, rejectAlways)}, wantResponded: []string{"s1/p1/never"}},
		{name: "no reject option", event: as.Event{SessionID: "s1", Kind: as.KindPermission, Permission: permission(allowOnce)}, wantCancelled: []string{"s1"}},
		{name: "another event", event: as.Event{SessionID: "s1", Kind: as.KindToolCall}},
		{name: "no request", event: as.Event{SessionID: "s1", Kind: as.KindPermission}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withHeadless(t, nil, false)
			agents := &permAgents{}
			a := &App{agents: agents, orch: orchestrate.New()}
			a.headlessEvent(tc.event)
			want := len(tc.wantResponded) + len(tc.wantCancelled)
			deadline := time.Now().Add(5 * time.Second)
			for {
				r, c := agents.answers()
				if len(r)+len(c) >= want {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("not answered")
				}
				time.Sleep(time.Millisecond)
			}
			time.Sleep(20 * time.Millisecond) // nothing more comes
			r, c := agents.answers()
			if strings.Join(r, ",") != strings.Join(tc.wantResponded, ",") || strings.Join(c, ",") != strings.Join(tc.wantCancelled, ",") {
				t.Fatalf("responded %v, cancelled %v; want %v, %v", r, c, tc.wantResponded, tc.wantCancelled)
			}
		})
	}
}

func TestHeadlessPermissionRequestOnConsole(t *testing.T) {
	for _, tc := range []struct {
		line string
		want string
	}{{"1", "s1/p1/allow"}, {"2", "s1/p1/no"}, {"", "s1/p1/no"}, {"yes", "s1/p1/no"}} {
		t.Run(tc.line, func(t *testing.T) {
			con := newTestConsole(t)
			withHeadless(t, con.c, false)
			agents := &permAgents{}
			a := &App{agents: agents, orch: orchestrate.New()}
			done := make(chan struct{})
			go func() {
				a.answerPermission("s1", *permission(allowOnce, rejectOnce))
				close(done)
			}()
			con.answer(t, 1, tc.line)
			<-done
			if r, _ := agents.answers(); len(r) != 1 || r[0] != tc.want {
				t.Fatalf("typed %q: responded %v, want %s", tc.line, r, tc.want)
			}
			out := con.out.String()
			for _, s := range []string{"Allow an agent to Run rm -rf build?", "Kind: execute", "rm -rf build", "1) Allow", "2) Reject"} {
				if !strings.Contains(out, s) {
					t.Errorf("the question lacks %q: %q", s, out)
				}
			}
		})
	}
}

func TestHeadlessOpenURL(t *testing.T) {
	if err := (&App{}).openURL("https://example.com"); !errors.Is(err, errNoBrowser) {
		t.Fatalf("openURL = %v, want the headless error", err)
	}
}

func TestHeadlessStopOrder(t *testing.T) {
	var order []string
	stopCore(func() { order = append(order, "cancel") }, func() { order = append(order, "shutdown") })
	if strings.Join(order, ",") != "cancel,shutdown" {
		t.Fatalf("order %v: Wails cancels the context before the services shut down", order)
	}
}

// The headless build never creates a Wails application: no window, no web
// view, no HTTP server.
func TestHeadlessNeverStartsWails(t *testing.T) {
	for _, name := range []string{"main_headless.go", "daemon_headless.go", "confirm_headless.go"} {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(src), "application.") {
			t.Errorf("%s uses Wails' application package", name)
		}
	}
}

// The headless binary links no Wails at all (docs/design/ui-host.md): only
// the Wails host's files import it, and they are not in this build.
func TestHeadlessLinksNoWails(t *testing.T) {
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go tool to list dependencies")
	}
	cmd := exec.Command(goTool, "list", "-buildvcs=false", "-deps", "-tags", "server,headless", "-f", "{{.ImportPath}}", ".")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	for _, pkg := range strings.Fields(string(out)) {
		if strings.HasPrefix(pkg, "github.com/wailsapp/") {
			t.Errorf("the headless build depends on %s", pkg)
		}
	}
}

func TestHeadlessDaemonArguments(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want int
	}{
		{nil, cli.ExitUsage},
		{[]string{t.TempDir()}, cli.ExitUsage},
		{[]string{"--daemon-core"}, cli.ExitUsage},
		{[]string{"daemon"}, cli.ExitUsage},
		{[]string{"daemon", "--bogus", t.TempDir()}, cli.ExitUsage},
		{[]string{"daemon", "--help"}, 0},
	} {
		if got := daemonMain(tc.args); got != tc.want {
			t.Errorf("daemonMain(%q) = %d, want %d", tc.args, got, tc.want)
		}
	}
}

func TestHeadlessTexts(t *testing.T) {
	prevNR, prevOU := clisock.NotRunning, cli.OpenUsage
	t.Cleanup(func() { clisock.NotRunning, cli.OpenUsage = prevNR, prevOU })
	setHeadlessTexts()
	r, err := cli.NewRegistry(nil)
	if err != nil {
		t.Fatal(err)
	}
	help := r.Help()
	if strings.Contains(help, "flint [folder]") || !strings.Contains(help, "flint daemon <folder>") {
		t.Errorf("flint help in the headless build:\n%s", help)
	}
	if !strings.Contains(clisock.NotRunning, "flint daemon") {
		t.Errorf("NotRunning = %q", clisock.NotRunning)
	}
}

func TestHeadlessScrubMultiplexerEnv(t *testing.T) {
	for _, tc := range []struct{ name, value string }{
		{"TMUX", "/tmp/tmux-1000/default,1234,0"},
		{"TMUX_PANE", "%3"},
		{"STY", "1234.pts-0.host"},
		{"WINDOW", "0"},
		{"ZELLIJ_SESSION_NAME", "s"},
		{"WEZTERM_PANE", "1"},
		{"KITTY_LISTEN_ON", "unix:/tmp/kitty"},
	} {
		t.Setenv(tc.name, tc.value)
	}
	t.Setenv("FLINT_SCRUB_KEEP", "kept")
	scrubMultiplexerEnv()
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		for _, gone := range multiplexerEnv {
			if name == gone {
				t.Errorf("%s is still in the core's environment", name)
			}
		}
	}
	if os.Getenv("FLINT_SCRUB_KEEP") != "kept" {
		t.Error("an unrelated variable was dropped")
	}
	for _, name := range []string{"TMUX", "TMUX_PANE", "STY"} {
		if _, ok := os.LookupEnv(name); ok {
			t.Errorf("%s is set", name)
		}
	}
}

// The core holds the command line's lock from its start: a second daemon
// started at the same time hears that Flint already runs, and the socket
// gets the lock without taking it again.
func TestHeadlessCoreHoldsTheLock(t *testing.T) {
	dir, err := os.MkdirTemp("", "fl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("FLINT_CONFIG_DIR", dir)
	withHeadless(t, nil, false)

	if err := probeLock(); err != nil {
		t.Fatalf("probe with no Flint: %v", err)
	}
	unlock, err := takeLock()
	if err != nil {
		t.Fatal(err)
	}
	headless.unlock = unlock
	for _, check := range []struct {
		name string
		err  error
	}{
		{"probe", probeLock()},
		{"take", func() error { _, err := takeLock(); return err }()},
	} {
		if check.err == nil || check.err.Error() != alreadyRunsText {
			t.Errorf("%s while a core holds the lock: %v", check.name, check.err)
		}
	}
	a := &App{}
	handed := a.cliLock()
	if handed == nil || a.cliLock() != nil || headless.unlock != nil {
		t.Fatal("the lock is handed to the socket once")
	}
	releaseCoreLock() // nothing left to release
	if err := probeLock(); err == nil {
		t.Error("the handed lock was released")
	}
	handed()
	if err := probeLock(); err != nil {
		t.Errorf("after the socket let go: %v", err)
	}
}

func TestHeadlessConsoleOnlyInTheForeground(t *testing.T) {
	for _, tc := range []struct {
		name                            string
		noConsole, terminal, foreground bool
		give                            bool
		note                            string
	}{
		{"foreground terminal", false, true, true, true, ""},
		{"background (cmd &)", false, true, false, false, backgroundText},
		{"no terminal", false, false, false, false, ""},
		{"--no-console", true, true, true, false, ""},
		{"--no-console in the background", true, true, false, false, ""},
	} {
		give, note := consoleFor(tc.noConsole, tc.terminal, tc.foreground)
		if give != tc.give || note != tc.note {
			t.Errorf("%s: consoleFor = %v, %q", tc.name, give, note)
		}
	}
}

// The console's question for a request answered elsewhere (a page's chat,
// flint chat) ends and answers nothing more.
func TestHeadlessPermissionAnsweredElsewhere(t *testing.T) {
	con := newTestConsole(t)
	withHeadless(t, con.c, false)
	a, d, chat := askingApp(t)
	req, ok := a.agentMgr.Question(chat, "toolu_0123456789abcdef")
	if !ok {
		t.Fatal("no question")
	}
	done := make(chan struct{})
	go func() {
		a.answerPermission(chat, req.Request)
		close(done)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(con.out.String(), "Run: npm install left-pad") {
		if time.Now().After(deadline) {
			t.Fatalf("no question on the console: %q", con.out.String())
		}
		time.Sleep(time.Millisecond)
	}
	if err := a.agentMgr.Answer(chat, "toolu_0123456789abcdef", false); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the console's question did not end")
	}
	if got := <-d.answered; got != "toolu_0123456789abcdef/reject" {
		t.Errorf("answered %s", got)
	}
	select {
	case got := <-d.answered:
		t.Fatalf("the console answered too: %s", got)
	case <-time.After(50 * time.Millisecond):
	}
}
