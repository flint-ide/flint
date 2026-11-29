package agentsession

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"sync"
	"testing"
	"time"
)

// fakeDriver scripts a turn: optional permission request, then text and turn end.
type fakeDriver struct {
	mu        sync.Mutex
	sinks     map[string]Sink
	responses map[string]string  // request id → option id
	flintTool string             // the request is for this tool of Flint's MCP server
	permKind  string             // tool kind of the permission request ("" = none)
	paths     []string           // paths of that tool call
	grants    []string           // tool sets the request would grant
	options   []PermissionOption // the request's options (nil: reject, always, once)
	release   chan struct{}      // closed to let the turn finish
	stopped   []string
	answered  chan string
}

func newFake(permKind string, paths ...string) *fakeDriver {
	return &fakeDriver{
		sinks: map[string]Sink{}, responses: map[string]string{}, permKind: permKind, paths: paths,
		release: make(chan struct{}), answered: make(chan string, 4),
	}
}

func (f *fakeDriver) Start(_ context.Context, cwd string, sink Sink) (SessionInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sinks["s1"] = sink
	return SessionInfo{ID: "s1", Cwd: cwd}, nil
}

func (f *fakeDriver) Prompt(ctx context.Context, id, text string, _ []Attachment) (string, error) {
	f.mu.Lock()
	sink := f.sinks[id]
	f.mu.Unlock()
	if f.permKind != "" {
		opts := f.options
		if opts == nil {
			opts = []PermissionOption{{ID: "no", Kind: RejectOnce}, {ID: "always", Kind: AllowAlways}, {ID: "yes", Kind: AllowOnce}}
		}
		sink(Event{SessionID: id, Kind: KindPermission, Permission: &PermissionRequest{
			ID: "p1", ToolCall: ToolCall{ID: "t1", Kind: f.permKind, Paths: f.paths, Grants: f.grants},
			Options:   opts,
			FlintTool: f.flintTool, FlintArgs: json.RawMessage(`{"path":"pkg"}`),
		}})
	}
	sink(Event{SessionID: id, Kind: KindMessageChunk, Text: "echo: " + text})
	select {
	case <-f.release:
	case <-ctx.Done():
		sink(Event{SessionID: id, Kind: KindTurnEnd, StopReason: StopCancelled})
		return StopCancelled, nil
	}
	sink(Event{SessionID: id, Kind: KindTurnEnd, StopReason: StopEndTurn})
	return StopEndTurn, nil
}

func (f *fakeDriver) Cancel(string) error { return nil }

func (f *fakeDriver) Respond(_, req, opt string) error {
	f.mu.Lock()
	f.responses[req] = opt
	f.mu.Unlock()
	f.answered <- opt
	return nil
}

func (f *fakeDriver) Stop(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = append(f.stopped, id)
	return nil
}

func (f *fakeDriver) Close() error { return nil }

type recorder struct {
	mu     sync.Mutex
	events []Event
}

func (r *recorder) emit(e Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *recorder) kinds() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.events))
	for i, e := range r.events {
		out[i] = e.Kind
	}
	return out
}

// texts are the Text of the recorded events of kind.
func (r *recorder) texts(kind string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, e := range r.events {
		if e.Kind == kind {
			out = append(out, e.Text)
		}
	}
	return out
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func TestEditsAreAutoApprovedByDefault(t *testing.T) {
	rec := &recorder{}
	m := NewManager(rec.emit)
	fake := newFake(ToolEdit, "/p/src/a.go")
	m.Register("fake", fake)
	info, err := m.Start(context.Background(), "fake", "/p")
	if err != nil || info.Agent != "fake" {
		t.Fatalf("start = %+v, %v", info, err)
	}
	if err := m.Prompt(info.ID, "hi", nil); err != nil {
		t.Fatal(err)
	}
	if opt := <-fake.answered; opt != "yes" {
		t.Errorf("auto-approve picked %q, want allow_once option", opt)
	}
	close(fake.release)
	waitFor(t, func() bool { return contains(rec.kinds(), KindTurnEnd) })
	if contains(rec.kinds(), KindPermission) {
		t.Error("auto-approved request must not reach the UI")
	}
	waitFor(t, func() bool { return !m.Busy(info.ID) })
}

func TestCommandsAskTheUser(t *testing.T) {
	rec := &recorder{}
	m := NewManager(rec.emit)
	fake := newFake(ToolExecute)
	m.Register("fake", fake)
	info, _ := m.Start(context.Background(), "fake", "/p")
	if err := m.Prompt(info.ID, "run tests", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return contains(rec.kinds(), KindPermission) })
	if err := m.Prompt(info.ID, "again", nil); !errors.Is(err, ErrBusy) {
		t.Errorf("second prompt during a turn: %v, want ErrBusy", err)
	}
	if err := m.Respond(info.ID, "p1", "no"); err != nil {
		t.Fatal(err)
	}
	if opt := <-fake.answered; opt != "no" {
		t.Errorf("respond forwarded %q", opt)
	}
	close(fake.release)
	waitFor(t, func() bool { return !m.Busy(info.ID) })
}

func TestPolicyAllAndStop(t *testing.T) {
	rec := &recorder{}
	m := NewManager(rec.emit)
	fake := newFake(ToolExecute)
	m.Register("fake", fake)
	m.SetPolicy(Policy{AutoApproveAll: true})
	info, _ := m.Start(context.Background(), "fake", "/p")
	_ = m.Prompt(info.ID, "x", nil)
	if opt := <-fake.answered; opt != "yes" {
		t.Errorf("AutoApproveAll picked %q", opt)
	}
	if err := m.Stop(info.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return contains(rec.kinds(), KindTurnEnd) }) // cancelled by Stop
	if err := m.Prompt(info.ID, "x", nil); err == nil {
		t.Error("prompt on a stopped session must fail")
	}
	if _, err := m.Start(context.Background(), "nope", "/p"); err == nil {
		t.Error("unknown agent must fail")
	}
	if got := m.Agents(); len(got) != 1 || got[0] != "fake" {
		t.Errorf("agents = %v", got)
	}
}

func TestPolicyMatrix(t *testing.T) {
	cwd := t.TempDir()
	in := cwd + "/src/a.go"
	def := DefaultPolicy()
	tests := []struct {
		name string
		tc   ToolCall
		want bool
	}{
		{"edit inside", ToolCall{Kind: ToolEdit, Paths: []string{in}}, true},
		{"relative edit inside", ToolCall{Kind: ToolEdit, Paths: []string{"src/b.go"}}, true},
		{"delete inside", ToolCall{Kind: ToolDelete, Paths: []string{in}}, true},
		{"read inside", ToolCall{Kind: ToolRead, Paths: []string{in}}, true},
		{"edit without paths", ToolCall{Kind: ToolEdit}, false},
		{"edit shell rc", ToolCall{Kind: ToolEdit, Paths: []string{"/Users/me/.zshrc"}}, false},
		{"edit escaping with ..", ToolCall{Kind: ToolEdit, Paths: []string{cwd + "/../evil"}}, false},
		{"edit git hook", ToolCall{Kind: ToolEdit, Paths: []string{cwd + "/.git/hooks/pre-commit"}}, false},
		{"edit agent config", ToolCall{Kind: ToolEdit, Paths: []string{cwd + "/.claude/settings.json"}}, false},
		{"edit nested git config", ToolCall{Kind: ToolEdit, Paths: []string{cwd + "/vendor/x/.git/config"}}, false},
		{"create a repository", ToolCall{Kind: ToolEdit, Paths: []string{"x/.git/HEAD"}}, false},
		{"edit upper-case git dir", ToolCall{Kind: ToolEdit, Paths: []string{cwd + "/.GIT/config"}}, false},
		{"edit nested editor config", ToolCall{Kind: ToolEdit, Paths: []string{cwd + "/app/.VSCode/tasks.json"}}, false},
		{"edit a .gitignore", ToolCall{Kind: ToolEdit, Paths: []string{cwd + "/app/.gitignore"}}, true},
		{"one path outside", ToolCall{Kind: ToolEdit, Paths: []string{in, "/etc/hosts"}}, false},
		{"read ssh key", ToolCall{Kind: ToolRead, Paths: []string{"/Users/me/.ssh/id_ed25519"}}, false},
		{"execute", ToolCall{Kind: ToolExecute, Paths: []string{in}}, false},
		{"fetch", ToolCall{Kind: ToolFetch}, false},
	}
	for _, tt := range tests {
		if got := def.autoApproves(tt.tc, cwd); got != tt.want {
			t.Errorf("%s: autoApproves = %v, want %v", tt.name, got, tt.want)
		}
	}
	if (Policy{}).autoApproves(ToolCall{Kind: ToolEdit, Paths: []string{in}}, cwd) {
		t.Error("empty policy must ask for everything")
	}
	if !(Policy{AutoApproveAll: true}).autoApproves(ToolCall{Kind: ToolExecute}, cwd) {
		t.Error("AutoApproveAll must allow everything")
	}
}

func TestSymlinkOutsideProjectIsNotInside(t *testing.T) {
	cwd := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, cwd+"/link"); err != nil {
		t.Fatal(err)
	}
	if allInside([]string{cwd + "/link/x.go"}, cwd) {
		t.Error("a symlink pointing outside the project must not count as inside")
	}
}

func TestSymlinkIntoGitDirIsProtected(t *testing.T) {
	cwd := t.TempDir()
	if err := os.MkdirAll(cwd+"/.git", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(cwd+"/.git", cwd+"/gitdir"); err != nil {
		t.Fatal(err)
	}
	if got := ProtectedDir(cwd+"/gitdir/config", cwd); got != ".git" {
		t.Errorf("ProtectedDir through a link into .git = %q", got)
	}
	if got := ProtectedDir(cwd+"/src/a.go", cwd); got != "" {
		t.Errorf("ProtectedDir of a source file = %q", got)
	}
}

func TestEditOutsideProjectAsks(t *testing.T) {
	rec := &recorder{}
	m := NewManager(rec.emit)
	fake := newFake(ToolEdit, "/Users/me/.zshrc")
	m.Register("fake", fake)
	info, _ := m.Start(context.Background(), "fake", "/p")
	_ = m.Prompt(info.ID, "x", nil)
	waitFor(t, func() bool { return contains(rec.kinds(), KindPermission) })
	close(fake.release)
	_ = m.Respond(info.ID, "p1", "no")
	waitFor(t, func() bool { return !m.Busy(info.ID) })
}
func TestEventsAreNumberedPerSession(t *testing.T) {
	rec := &recorder{}
	m := NewManager(rec.emit)
	m.emit(Event{SessionID: "a"})
	m.emit(Event{SessionID: "b"})
	m.emit(Event{SessionID: "a"})
	rec.mu.Lock()
	defer rec.mu.Unlock()
	got := []uint64{rec.events[0].Seq, rec.events[1].Seq, rec.events[2].Seq}
	if got[0] != 1 || got[1] != 1 || got[2] != 2 {
		t.Errorf("seq = %v, want [1 1 2]", got)
	}
}

// resumableFake is a fakeDriver that can also reopen a session.
type resumableFake struct {
	*fakeDriver
	resumed []string
}

func (r *resumableFake) Resume(_ context.Context, cwd, id string, sink Sink) (SessionInfo, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if id == "gone" {
		return SessionInfo{}, errors.New("no such conversation")
	}
	r.resumed = append(r.resumed, id)
	r.sinks[id] = sink
	return SessionInfo{ID: id, Cwd: cwd}, nil
}

func TestResumeRegistersTheSession(t *testing.T) {
	rec := &recorder{}
	m := NewManager(rec.emit)
	f := &resumableFake{fakeDriver: newFake("")}
	close(f.release)
	m.Register("fake", f)
	m.Register("plain", newFake(""))

	info, err := m.Resume(context.Background(), "fake", "/w", "old-1")
	if err != nil || info.ID != "old-1" || info.Agent != "fake" {
		t.Fatalf("Resume = %+v, %v", info, err)
	}
	if err := m.Prompt("old-1", "again", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return contains(rec.kinds(), KindTurnEnd) })
	if _, err := m.Resume(context.Background(), "fake", "/w", "gone"); err == nil {
		t.Error("resuming a missing conversation should fail")
	}
	if _, err := m.Resume(context.Background(), "plain", "/w", "x"); !errors.Is(err, ErrNoResume) {
		t.Errorf("driver without Resume: %v", err)
	}
	if _, err := m.Resume(context.Background(), "nope", "/w", "x"); err == nil {
		t.Error("unknown agent should fail")
	}
}

// slowStart blocks Start until release is closed.
type slowStart struct {
	*closeCounting
	started, release chan struct{}
}

func (s *slowStart) Start(ctx context.Context, cwd string, sink Sink) (SessionInfo, error) {
	close(s.started)
	<-s.release
	return s.closeCounting.Start(ctx, cwd, sink)
}

func TestDriverReplacedWhileStartingIsClosed(t *testing.T) {
	m := NewManager(func(Event) {})
	old := &slowStart{closeCounting: &closeCounting{fakeDriver: newFake("")}, started: make(chan struct{}), release: make(chan struct{})}
	m.Register("gemini", old)
	done := make(chan error, 1)
	go func() {
		_, err := m.Start(context.Background(), "gemini", t.TempDir())
		done <- err
	}()
	<-old.started
	m.Unregister("gemini") // settings saved while the chat starts
	close(old.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if old.closes != 1 {
		t.Errorf("driver replaced during Start closed %d times on Close, want 1", old.closes)
	}
}

// closeCounting records Close calls.
type closeCounting struct {
	*fakeDriver
	closes int
}

func (c *closeCounting) Close() error {
	c.closes++
	return nil
}

func TestReplacedDriverKeepsItsSessions(t *testing.T) {
	m := NewManager(func(Event) {})
	old := &closeCounting{fakeDriver: newFake("")}
	idle := &closeCounting{fakeDriver: newFake("")}
	m.Register("gemini", old)
	m.Register("other", idle)
	if _, err := m.Start(context.Background(), "gemini", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	next := &closeCounting{fakeDriver: newFake("")}
	m.Register("gemini", next) // settings changed
	m.Unregister("other")      // removed from settings
	if got := m.Agents(); len(got) != 1 || got[0] != "gemini" {
		t.Errorf("Agents() = %v, want [gemini]", got)
	}
	// The running session still talks to the driver that started it.
	if err := m.Respond("s1", "p1", "yes"); err != nil {
		t.Fatal(err)
	}
	if opt := <-old.answered; opt != "yes" {
		t.Errorf("old driver got %q", opt)
	}
	if _, err := m.Start(context.Background(), "other", t.TempDir()); err == nil {
		t.Error("an unregistered agent still starts")
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if old.closes != 1 || next.closes != 1 {
		t.Errorf("Close: old closed %d times, new %d; want both once", old.closes, next.closes)
	}
	if idle.closes != 0 {
		t.Errorf("a removed driver without sessions was kept and closed %d times", idle.closes)
	}
}

// askingStart asks for permission while its session starts, under the id
// the agent chose.
type askingStart struct {
	*fakeDriver
	path string
}

func (a *askingStart) Start(ctx context.Context, cwd string, sink Sink) (SessionInfo, error) {
	sink(Event{SessionID: "s1", Kind: KindPermission, Permission: &PermissionRequest{
		ID: "p1", ToolCall: ToolCall{ID: "t1", Kind: ToolEdit, Paths: []string{a.path}},
		Options: []PermissionOption{{ID: "no", Kind: RejectOnce}, {ID: "yes", Kind: AllowOnce}},
	}})
	return a.fakeDriver.Start(ctx, cwd, sink)
}

func (f *fakeDriver) stoppedIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.stopped...)
}

func TestDuplicateSessionIDIsRefused(t *testing.T) {
	rec := &recorder{}
	m := NewManager(rec.emit)
	first := newFake(ToolEdit)
	// The second agent picks the same id and, while starting, asks to edit a
	// file inside the first chat's folder but outside its own.
	second := &askingStart{fakeDriver: newFake(""), path: "/first/src/a.go"}
	m.Register("first", first)
	m.Register("second", second)
	if _, err := m.Start(context.Background(), "first", "/first"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start(context.Background(), "second", "/second"); err == nil {
		t.Fatal("a second chat under an open chat's id started")
	}
	if got := second.stoppedIDs(); len(got) != 1 || got[0] != "s1" {
		t.Errorf("the refused session's driver stopped %v, want [s1]", got)
	}
	if got := first.stoppedIDs(); len(got) != 0 {
		t.Errorf("the open chat was stopped: %v", got)
	}
	select {
	case opt := <-second.answered:
		t.Errorf("the colliding session's request was answered (%q) with the other chat's folder", opt)
	case <-time.After(200 * time.Millisecond): // auto-approval answers on its own goroutine
	}
	if contains(rec.kinds(), KindPermission) {
		t.Error("the colliding session's request reached the open chat")
	}
	// The open chat still answers to its own driver.
	if err := m.Respond("s1", "p1", "yes"); err != nil {
		t.Fatal(err)
	}
	if opt := <-first.answered; opt != "yes" {
		t.Errorf("first driver got %q", opt)
	}
}

func TestAutoApprovalUsesTheSessionsOwnFolder(t *testing.T) {
	cwd := t.TempDir()
	m := NewManager(func(Event) {})
	// The request arrives before the session is registered; it is still
	// judged against the folder the session was started in.
	d := &askingStart{fakeDriver: newFake(""), path: cwd + "/src/a.go"}
	m.Register("fake", d)
	if _, err := m.Start(context.Background(), "fake", cwd); err != nil {
		t.Fatal(err)
	}
	select {
	case opt := <-d.answered:
		if opt != "yes" {
			t.Errorf("auto-approve picked %q", opt)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("an edit inside the session's folder was not auto-approved")
	}
}

func TestSessionStartedDuringCloseIsStopped(t *testing.T) {
	m := NewManager(func(Event) {})
	d := &slowStart{closeCounting: &closeCounting{fakeDriver: newFake("")}, started: make(chan struct{}), release: make(chan struct{})}
	m.Register("gemini", d)
	done := make(chan error, 1)
	go func() {
		_, err := m.Start(context.Background(), "gemini", t.TempDir())
		done <- err
	}()
	<-d.started
	if err := m.Close(); err != nil { // quitting while the chat starts
		t.Fatal(err)
	}
	close(d.release)
	if err := <-done; !errors.Is(err, ErrClosed) {
		t.Errorf("Start finishing after Close = %v, want ErrClosed", err)
	}
	if got := d.stoppedIDs(); len(got) != 1 || got[0] != "s1" {
		t.Errorf("late session stopped %v, want [s1]", got)
	}
	if _, err := m.Start(context.Background(), "gemini", t.TempDir()); !errors.Is(err, ErrClosed) {
		t.Errorf("Start after Close = %v, want ErrClosed", err)
	}
}

// A tool of Flint's MCP server that acts is never answered by a policy, not
// even "do everything": the user sees the request, without "always allow",
// and only their "allow" is handed on as an approval of that one call.
func TestActingFlintToolsAlwaysAskTheUser(t *testing.T) {
	type approval struct{ cwd, tool, args string }
	for _, tc := range []struct {
		name     string
		tool     string
		answer   string
		approved bool
	}{
		{"allowed", "run_tests", "yes", true},
		{"rejected", "run_tests", "no", false},
		{"always allow is not an answer", "run_tests", "always", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &recorder{}
			m := NewManager(rec.emit)
			var mu sync.Mutex
			var got []approval
			m.SetActionGate(ActionGate{
				Acts: func(tool string) bool { return tool == "run_tests" },
				Approved: func(cwd, tool string, args json.RawMessage) {
					mu.Lock()
					defer mu.Unlock()
					got = append(got, approval{cwd, tool, string(args)})
				},
			})
			m.SetPolicy(Policy{AutoApproveEdits: true, AutoApproveReads: true, AutoApproveAll: true})
			fake := newFake(ToolRead, "/p/a.go") // even dressed up as a read inside the project
			fake.flintTool = tc.tool
			m.Register("fake", fake)
			info, _ := m.Start(context.Background(), "fake", "/p")
			if err := m.Prompt(info.ID, "go", nil); err != nil {
				t.Fatal(err)
			}
			waitFor(t, func() bool { return contains(rec.kinds(), KindPermission) })
			select {
			case opt := <-fake.answered:
				t.Fatalf("answered %q without the user", opt)
			default:
			}
			rec.mu.Lock()
			var perm *PermissionRequest
			for _, e := range rec.events {
				if e.Kind == KindPermission {
					perm = e.Permission
				}
			}
			rec.mu.Unlock()
			if len(perm.Options) != 2 || perm.Options[0].Kind != RejectOnce || perm.Options[1].Kind != AllowOnce {
				t.Fatalf("options offered: %+v", perm.Options)
			}
			if err := m.Respond(info.ID, "p1", tc.answer); err != nil {
				t.Fatal(err)
			}
			<-fake.answered
			mu.Lock()
			defer mu.Unlock()
			if tc.approved != (len(got) == 1) {
				t.Fatalf("approvals = %+v", got)
			}
			if tc.approved && got[0] != (approval{"/p", "run_tests", `{"path":"pkg"}`}) {
				t.Fatalf("approval = %+v", got[0])
			}
			// Answering again approves nothing more.
			_ = m.Respond(info.ID, "p1", "yes")
			if tc.approved != (len(got) == 1) {
				t.Fatalf("a second answer changed the approvals: %+v", got)
			}
			close(fake.release)
		})
	}
}

// Flint's read tools, and tools that don't act right now, keep following
// the policy.
func TestOtherFlintToolsFollowThePolicy(t *testing.T) {
	rec := &recorder{}
	m := NewManager(rec.emit)
	approved := 0
	m.SetActionGate(ActionGate{
		Acts:     func(tool string) bool { return tool == "run_tests" },
		Approved: func(string, string, json.RawMessage) { approved++ },
	})
	fake := newFake(ToolRead, "/p/a.go")
	fake.flintTool = "get_diagnostics"
	m.Register("fake", fake)
	info, _ := m.Start(context.Background(), "fake", "/p")
	if err := m.Prompt(info.ID, "go", nil); err != nil {
		t.Fatal(err)
	}
	if opt := <-fake.answered; opt != "yes" {
		t.Fatalf("auto-approve picked %q", opt)
	}
	close(fake.release)
	waitFor(t, func() bool { return contains(rec.kinds(), KindTurnEnd) })
	if approved != 0 || contains(rec.kinds(), KindPermission) {
		t.Fatalf("a read tool was treated as acting (approved %d)", approved)
	}
}

// Every turn begins with turn_start, before anything the agent does in it,
// and a refused prompt (a turn already runs) starts none; what a resumed chat
// replays before its first prompt has no turn_start in front of it.
func TestTurnStartOpensEveryTurn(t *testing.T) {
	rec := &recorder{}
	m := NewManager(rec.emit)
	f := &resumableFake{fakeDriver: newFake(ToolExecute)}
	m.Register("fake", f)
	info, err := m.Resume(context.Background(), "fake", "/w", "old-1")
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	sink := f.sinks[info.ID]
	f.mu.Unlock()
	sink(Event{SessionID: info.ID, Kind: KindUserMessage, Text: "replayed"}) // history
	if err := m.Prompt(info.ID, "go", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return contains(rec.kinds(), KindPermission) })
	if err := m.Prompt(info.ID, "again", nil); !errors.Is(err, ErrBusy) {
		t.Fatalf("second prompt: %v", err)
	}
	close(f.release)
	waitFor(t, func() bool { return contains(rec.kinds(), KindTurnEnd) })
	got := rec.kinds()
	want := []string{KindUserMessage, KindTurnStart, KindPermission, KindMessageChunk, KindTurnEnd}
	if len(got) != len(want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("events = %v, want %v", got, want)
		}
	}
}

// earlyDriver fails its prompt the way a driver does when the agent is gone
// before the turn began (a dead process, an unknown session, a closed
// connection): an error and no events. With reported set it reports the
// failure itself (KindError, KindTurnEnd) before returning it, as the ACP
// driver does. With silentStop it waits for the context and returns its
// error, sending nothing (a process stopped mid-turn).
type earlyDriver struct {
	*fakeDriver
	reported, silentStop bool
}

func (d earlyDriver) Prompt(ctx context.Context, id, _ string, _ []Attachment) (string, error) {
	err := errors.New("claude: the process exited")
	if d.silentStop {
		<-ctx.Done()
		return StopCancelled, ctx.Err()
	}
	if d.reported {
		d.mu.Lock()
		sink := d.sinks[id]
		d.mu.Unlock()
		sink(Event{SessionID: id, Kind: KindError, Text: err.Error()})
		sink(Event{SessionID: id, Kind: KindTurnEnd, StopReason: StopError})
		sink(Event{SessionID: id, Kind: KindTurnEnd, StopReason: StopError}) // a second one is dropped
	}
	return StopError, err
}

// Every turn_start is followed by exactly one turn_end: the driver's, or the
// Manager's when the driver failed before it sent one (then after the
// error) or was stopped meanwhile (cancelled).
func TestEveryTurnStartGetsOneTurnEnd(t *testing.T) {
	ends := func(rec *recorder) (n int, last Event) {
		rec.mu.Lock()
		defer rec.mu.Unlock()
		for _, e := range rec.events {
			if e.Kind == KindTurnEnd {
				n, last = n+1, e
			}
		}
		return n, last
	}
	for _, tc := range []struct {
		name   string
		driver earlyDriver
		stop   bool
		want   []string
		reason string
	}{
		{"fails before the turn", earlyDriver{}, false, []string{KindTurnStart, KindError, KindTurnEnd}, StopError},
		{"reports its own failure", earlyDriver{reported: true}, false, []string{KindTurnStart, KindError, KindTurnEnd}, StopError},
		{"stopped mid-turn", earlyDriver{silentStop: true}, true, []string{KindTurnStart, KindTurnEnd}, StopCancelled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &recorder{}
			m := NewManager(rec.emit)
			tc.driver.fakeDriver = newFake("")
			m.Register("early", tc.driver)
			info, err := m.Start(context.Background(), "early", "/w")
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Prompt(info.ID, "go", nil); err != nil {
				t.Fatal(err)
			}
			if tc.stop {
				_ = m.Stop(info.ID)
			}
			waitFor(t, func() bool { n, _ := ends(rec); return n > 0 })
			time.Sleep(50 * time.Millisecond) // nothing more comes
			if got := rec.kinds(); !slices.Equal(got, tc.want) {
				t.Fatalf("events %v, want %v", got, tc.want)
			}
			if _, last := ends(rec); last.StopReason != tc.reason {
				t.Errorf("stop reason %q, want %q", last.StopReason, tc.reason)
			}
			if m.Busy(info.ID) {
				t.Error("still busy")
			}
		})
	}
}

// TestProtectedDirsAsk: an edit in a folder that holds what Flint or an
// agent CLI runs (.flint's workflows and run configurations, agent
// settings, git) asks, even inside the project; an ordinary file does not.
func TestProtectedDirsAsk(t *testing.T) {
	cwd := t.TempDir()
	tests := []struct {
		path string
		want string
	}{
		{".flint/workflows/feature.md", ".flint"},
		{".flint/run.json", ".flint"},
		{"sub/.FLINT/agents/x.md", ".flint"},
		{".claude/settings.json", ".claude"},
		{".git/hooks/pre-commit", ".git"},
		{"src/flint.go", ""},
		{".flintrc", ""},
	}
	p := DefaultPolicy()
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := ProtectedDir(tt.path, cwd); got != tt.want {
				t.Errorf("ProtectedDir(%q) = %q, want %q", tt.path, got, tt.want)
			}
			auto := p.autoApproves(ToolCall{Kind: ToolEdit, Paths: []string{cwd + "/" + tt.path}}, cwd)
			if auto != (tt.want == "") {
				t.Errorf("autoApproves(edit %q) = %v", tt.path, auto)
			}
		})
	}
}

func TestOpenRefusedWhereAgentsMayNotRun(t *testing.T) {
	refusal := errors.New("no agents here")
	old := checkUnconfined
	checkUnconfined = func() error { return refusal }
	t.Cleanup(func() { checkUnconfined = old })

	f := newFake("")
	m := NewManager((&recorder{}).emit)
	m.Register("fake", f)
	if _, err := m.Start(context.Background(), "fake", t.TempDir()); !errors.Is(err, refusal) {
		t.Errorf("Start error = %v, want the refusal", err)
	}
	f.mu.Lock()
	started := len(f.sinks)
	f.mu.Unlock()
	if started != 0 {
		t.Error("the driver was started")
	}
}
