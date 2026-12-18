package workflows

import (
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// hookCalls records the waiting commands a fixture's engine ran instead of
// running them.
type hookCalls struct {
	mu    sync.Mutex
	calls []hookCall
	logs  []string
	err   error
	got   chan struct{}
}

type hookCall struct {
	argv    []string
	payload WaitingPayload
}

// hook replaces the fixture's waiting command with a recorder and sets
// workflows.waitingCommand.
func (f *fixture) hook(argv ...string) *hookCalls {
	f.t.Helper()
	c := &hookCalls{got: make(chan struct{}, 64)}
	f.e.waiting.run = func(_ context.Context, argv []string, payload []byte) error {
		var p WaitingPayload
		if err := json.Unmarshal(payload, &p); err != nil {
			f.t.Errorf("the payload is not JSON: %v: %s", err, payload)
		}
		c.mu.Lock()
		c.calls = append(c.calls, hookCall{argv: argv, payload: p})
		err := c.err
		c.mu.Unlock()
		c.got <- struct{}{}
		return err
	}
	f.e.waiting.logf = func(text string) {
		c.mu.Lock()
		c.logs = append(c.logs, text)
		c.mu.Unlock()
	}
	f.settings(base(func(s *Settings) { s.WaitingCommand = argv }))
	return c
}

// wait waits for the n-th call and returns it.
func (c *hookCalls) wait(t *testing.T, n int) hookCall {
	t.Helper()
	for {
		c.mu.Lock()
		if len(c.calls) >= n {
			call := c.calls[n-1]
			c.mu.Unlock()
			return call
		}
		c.mu.Unlock()
		select {
		case <-c.got:
		case <-time.After(10 * time.Second):
			t.Fatalf("the waiting command ran %d times, want %d", c.count(), n)
		}
	}
}

func (c *hookCalls) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.calls)
}

// settle waits for the commands the engine started, so "it did not run"
// is read after everything that could run it.
func (f *fixture) settle() { f.e.waiting.wg.Wait() }

const gatedWorkflow = "## Do\n\nDo it.\n\n## Approve\ntype: gate\n\n## Ship\n\nShip it.\n"

func (f *fixture) atGate(name string) Run {
	f.t.Helper()
	v := f.start(name)
	f.finishFirst(v.ID, "RESULT: DONE")
	return f.waitFor(v.ID, "the gate", func(r Run) bool { return r.State == StateWaiting })
}

func TestWaitingCommandRunsOncePerWait(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(ProjectDir(f.root), "gated.md"), gatedWorkflow)
	c := f.hook("notify", "--topic", "flint")
	r := f.atGate("gated")

	call := c.wait(t, 1)
	if strings.Join(call.argv, " ") != "notify --topic flint" {
		t.Errorf("argv = %q: the command runs as written, with nothing of the run added", call.argv)
	}
	p := call.payload
	if p.Version != 1 || p.Event != "run.waiting" || p.Reason != WaitGate || p.Run != r.ID || p.Workflow != "gated" ||
		p.Title != "Add a --verbose flag" || p.Step != "Approve" || p.Origin != "user" || p.At != f.clock.Load() {
		t.Errorf("payload = %+v", p)
	}
	if !strings.Contains(p.Hint, "flint run approve "+r.ID) {
		t.Errorf("hint = %q", p.Hint)
	}

	// Changes that leave the run at its gate tell nothing again: a chat
	// remembered, a change that changes nothing, the event sent again.
	f.e.addChat(r.ID, "another-chat")
	if _, err := f.e.change(r.ID, func(r Run) (Run, error) { return r.logged(f.clock.Load(), -1, "noted"), nil }); err != nil {
		t.Fatal(err)
	}
	f.e.changedRuns(r.ID)
	f.settle()
	if n := c.count(); n != 1 {
		t.Fatalf("the command ran %d times for one wait", n)
	}

	// A restart reads the run at its gate: it was told already.
	f.restart()
	c = f.hook("notify")
	f.settle()
	if got, _ := f.e.get(r.ID); got.State != StateWaiting {
		t.Fatalf("after the restart the run is %s", got.State)
	}
	if n := c.count(); n != 0 {
		t.Fatalf("the command ran %d times after a restart", n)
	}

	// The command decides nothing: the run is still at its gate, and the
	// user's approval takes it on.
	if err := f.api.Approve(r.ID); err != nil {
		t.Fatal(err)
	}
	f.waitFor(r.ID, "the step after the gate", func(r Run) bool { return r.Current == 2 })
	f.settle()
	if n := c.count(); n != 0 {
		t.Errorf("the command ran %d times for a running step", n)
	}
}

func TestWaitingCommandReasons(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(ProjectDir(f.root), "gated.md"), gatedWorkflow)
	c := f.hook("notify")

	// A failed step waits for the user too, with its own reason.
	v := f.start("gated")
	f.finishFirst(v.ID, "RESULT: BLOCKED")
	f.waitFor(v.ID, "the failure", func(r Run) bool { return r.State == StateFailed })
	if p := c.wait(t, 1).payload; p.Reason != WaitFailed || p.Step != "Do" || strings.Contains(p.Hint, "approve") {
		t.Errorf("failed: %+v", p)
	}
	// "Continue anyway" passes it and the run reaches the gate in the same
	// change: a new wait, told once.
	if err := f.api.Skip(v.ID); err != nil {
		t.Fatal(err)
	}
	f.waitFor(v.ID, "the gate", func(r Run) bool { return r.State == StateWaiting })
	if p := c.wait(t, 2).payload; p.Reason != WaitGate || p.Step != "Approve" {
		t.Errorf("gate after a failure: %+v", p)
	}
	// A pause by the user is not a wait for them.
	if err := f.api.Approve(v.ID); err != nil {
		t.Fatal(err)
	}
	f.settle()
	if n := c.count(); n != 2 {
		t.Errorf("the command ran %d times, want 2", n)
	}
}

func TestWaitStarted(t *testing.T) {
	steps := []Step{{ID: "do", Title: "Do", Kind: KindAgent}, {ID: "ok", Title: "OK", Kind: KindGate}, {ID: "ok2", Title: "OK 2", Kind: KindGate}}
	run := func(state string, current int, change func(*Run)) Run {
		r := NewRun("r1", "w", steps, "Task", "claude", "/repo", 1)
		r.Task, r.State, r.Current = "t1", state, current
		if change != nil {
			change(&r)
		}
		return r
	}
	held := func(until int64) func(*Run) {
		return func(r *Run) { r.Hold = &Hold{Kind: LimitBudget, Until: until} }
	}
	cases := []struct {
		name       string
		prev, next Run
		want       string
	}{
		{"running to a gate", run(StateRunning, 0, nil), run(StateWaiting, 1, nil), WaitGate},
		{"still at the gate", run(StateWaiting, 1, nil), run(StateWaiting, 1, nil), ""},
		{"a gate after a gate", run(StateWaiting, 1, nil), run(StateWaiting, 2, nil), WaitGate},
		{"running to failed", run(StateRunning, 0, nil), run(StateFailed, 0, nil), WaitFailed},
		{"still failed", run(StateFailed, 0, nil), run(StateFailed, 0, func(r *Run) { r.Error = "other" }), ""},
		{"failed to a gate", run(StateFailed, 0, nil), run(StateWaiting, 1, nil), WaitGate},
		{"gate to running", run(StateWaiting, 1, nil), run(StateRunning, 2, nil), ""},
		{"paused by the user", run(StateRunning, 0, nil), run(StatePaused, 0, nil), ""},
		{"held until a time", run(StateRunning, 0, nil), run(StatePaused, 0, held(500)), ""},
		{"held for the user", run(StateRunning, 0, nil), run(StatePaused, 0, held(0)), WaitLimit},
		{"held again without a time", run(StatePaused, 0, held(500)), run(StatePaused, 0, held(0)), WaitLimit},
		{"still held", run(StatePaused, 0, held(0)), run(StatePaused, 0, held(0)), ""},
		{"stopped", run(StateWaiting, 1, nil), run(StateStopped, 1, nil), ""},
		{"done", run(StateRunning, 2, nil), run(StateDone, 3, nil), ""},
		{"no task yet", run(StateRunning, 0, nil), run(StateFailed, 0, func(r *Run) { r.Task = "" }), ""},
		{"waiting at a step that is no gate", run(StateRunning, 0, nil), run(StateWaiting, 0, nil), ""},
	}
	for _, c := range cases {
		if got := waitStarted(c.prev, c.next); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestWaitingPayloadIsRedactedAndBounded(t *testing.T) {
	secret := "ghp_" + strings.Repeat("a", 36)
	steps := []Step{{ID: "ok", Title: "Approve\nthe \u202edeploy with password=\"hunter2hunter2\"", Kind: KindGate}}
	r := NewRun("r1", "deploy", steps, "x", "claude", "/repo", 1)
	r.Task, r.State, r.Origin = "t1", StateWaiting, "schedule:nightly"
	r.Title = "Use " + secret + " " + strings.Repeat("long ", 100)
	// What a step said and why it failed never leave the machine.
	r.Error, r.Feedback = "the agent said: SECRET-IN-ERROR", "SECRET-IN-FEEDBACK"
	r.Records[0].Output = "SECRET-IN-OUTPUT"
	r.Description = "SECRET-IN-DESCRIPTION"
	r = r.logged(2, 0, "SECRET-IN-LOG")

	p := waitingPayload(r, WaitGate, 7)
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, banned := range []string{secret, "hunter2", "SECRET-IN", "\u202e", `\n`, "/repo", "nightly"} {
		if strings.Contains(text, banned) {
			t.Errorf("the payload has %q: %s", banned, text)
		}
	}
	if len(raw) > 1024 {
		t.Errorf("the payload is %d bytes", len(raw))
	}
	if len(p.Title) > maxWaitingText+len("…") || !strings.HasPrefix(p.Title, "Use ") {
		t.Errorf("title = %q", p.Title)
	}
	if p.Origin != "schedule" || p.At != 7 || p.Reason != WaitGate {
		t.Errorf("payload = %+v", p)
	}
	// Exactly these keys: nothing to answer with (no link, no token).
	var keys map[string]any
	if err := json.Unmarshal(raw, &keys); err != nil {
		t.Fatal(err)
	}
	want := []string{"version", "event", "reason", "run", "workflow", "title", "step", "origin", "hint", "at"}
	if len(keys) != len(want) {
		t.Errorf("keys = %v", keys)
	}
	for _, k := range want {
		if _, ok := keys[k]; !ok {
			t.Errorf("no key %q", k)
		}
	}
}

func TestWaitingCommandOffUntrustedAndInvalid(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(ProjectDir(f.root), "gated.md"), gatedWorkflow)

	// Empty (the default): nothing runs.
	c := f.hook()
	r := f.atGate("gated")
	f.settle()
	if n := c.count(); n != 0 {
		t.Fatalf("the command ran %d times with no command set", n)
	}

	prev := r
	prev.State = StateRunning
	// A command that breaks the rules (a setting that was not normalized)
	// is not run in part.
	for _, argv := range [][]string{{"./notify"}, {"-rf"}, {"notify", "a\nb"}, {"notify", ""}, {""}} {
		c = f.hook(argv...)
		f.e.notifyWaiting(prev, r)
		f.settle()
		if n := c.count(); n != 0 {
			t.Errorf("%q ran", argv)
		}
	}
	// A run whose folder is not trusted tells nothing.
	c = f.hook("notify")
	elsewhere := r
	elsewhere.Dir = tempDir(t)
	f.e.notifyWaiting(prev, elsewhere)
	f.settle()
	if n := c.count(); n != 0 {
		t.Errorf("the command ran for a folder that is not trusted")
	}
	// The same change in the trusted folder does.
	f.e.notifyWaiting(prev, r)
	c.wait(t, 1)
}

func TestWaitingCommandFailureIsLoggedOnceAndFailsNothing(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(ProjectDir(f.root), "gated.md"), gatedWorkflow)
	c := f.hook("notify")
	c.err = errors.New("notify: exit status 7")
	a, b := f.atGate("gated"), f.atGate("gated")
	c.wait(t, 2)
	f.settle()
	c.mu.Lock()
	logs := strings.Join(c.logs, "\n")
	n := len(c.logs)
	c.mu.Unlock()
	if n != 1 || !strings.Contains(logs, "workflows.waitingCommand did not run: notify: exit status 7") {
		t.Errorf("logs = %q", logs)
	}
	for _, id := range []string{a.ID, b.ID} {
		if r, _ := f.e.get(id); r.State != StateWaiting || r.Error != "" {
			t.Errorf("the run is %s (%s) after the command failed", r.State, r.Error)
		}
	}
}

func TestWaitingCommandStopsOnClose(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(ProjectDir(f.root), "gated.md"), gatedWorkflow)
	c := f.hook("notify")
	started := make(chan struct{}, 8)
	f.e.waiting.run = func(ctx context.Context, _ []string, _ []byte) error {
		started <- struct{}{}
		<-ctx.Done() // a command that never ends
		return ctx.Err()
	}
	// The engine is not held up by a command that hangs: three runs reach
	// their gates while it does.
	for range 3 {
		f.atGate("gated")
	}
	<-started
	done := make(chan struct{})
	go func() { f.e.close(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not stop the waiting commands")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.logs) != 0 {
		t.Errorf("quitting was logged as a failure: %q", c.logs)
	}
	// Nothing starts after Close.
	for len(started) > 0 {
		<-started
	}
	f.e.waiting.start([]string{"notify"}, WaitingPayload{})
	f.e.waiting.wg.Wait()
	if len(started) != 0 {
		t.Error("a command started after Close")
	}
}

func TestWaitingEnvKeepsOnlyItsList(t *testing.T) {
	env := map[string]string{"PATH": "/usr/bin", "HOME": "/home/me", "ANTHROPIC_API_KEY": "sk-x", "GITHUB_TOKEN": "t", "FLINT_CONFIG_DIR": "/c", "TMUX": "x"}
	got := waitingEnv(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if got == nil {
		t.Fatal("a nil environment inherits everything")
	}
	joined := strings.Join(got, "\n")
	for _, banned := range []string{"ANTHROPIC", "GITHUB_TOKEN", "FLINT_", "TMUX"} {
		if strings.Contains(joined, banned) {
			t.Errorf("the environment has %s: %q", banned, got)
		}
	}
	if empty := waitingEnv(func(string) (string, bool) { return "", false }); empty == nil || len(empty) != 0 {
		t.Errorf("empty environment = %#v", empty)
	}
}

// The waiting command only tells: its file names no decision (as
// TestNoToolReachesApproveOrSkip checks for the agent tools).
func TestWaitingCommandNamesNoDecision(t *testing.T) {
	src, err := os.ReadFile("waithook.go")
	if err != nil {
		t.Fatal(err)
	}
	node, err := parser.ParseFile(token.NewFileSet(), "waithook.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	ast.Inspect(node, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && slices.Contains([]string{"Approve", "Skip", "Recheck", "Rechecked", "Retry", "SendBack", "Resume", "ActionApprove", "ActionSkip", "ActionRecheck", "act", "change"}, id.Name) {
			t.Errorf("waithook.go names %s", id.Name)
		}
		return true
	})
}
