package remotesession

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"flint/internal/cli"
	"flint/internal/jsonrpc"
	"flint/internal/remoteproto"
)

// fakeClock fires timers when advanced.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Duration
	timers []fakeTimer
}

type fakeTimer struct {
	at time.Duration
	ch chan time.Time
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	c.timers = append(c.timers, fakeTimer{at: c.now + d, ch: ch})
	return ch
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now += d
	var keep []fakeTimer
	for _, t := range c.timers {
		if t.at <= c.now {
			t.ch <- time.Time{}
		} else {
			keep = append(keep, t)
		}
	}
	c.timers = keep
	c.mu.Unlock()
}

func (c *fakeClock) Timers() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.timers)
}

// rig is a session on one end of a pipe and a desktop on the other.
type rig struct {
	sess    *Session
	desktop *jsonrpc.Conn
	clock   *fakeClock
	feed    *Feed
	hung    atomic.Bool

	mu        sync.Mutex
	confirms  []remoteproto.ConfirmParams
	answer    func(remoteproto.ConfirmParams) bool
	changed   []remoteproto.Changed
	dispatch  func(context.Context, cli.Request, cli.Env) cli.Response
	owns      func(folder, kind, id string) bool
	changedCh chan struct{}
	batches   []string
}

func newRig(t *testing.T) *rig { t.Helper(); return newRigFiles(t, nil) }

func newRigFiles(t *testing.T, files Files) *rig { t.Helper(); return newRigWith(t, files, nil) }

func newRigWith(t *testing.T, files Files, code func(notify func(string, any)) CodeService) *rig {
	t.Helper()
	r := &rig{clock: &fakeClock{}, changedCh: make(chan struct{}, 100)}
	r.answer = func(remoteproto.ConfirmParams) bool { return true }
	r.owns = func(string, string, string) bool { return true }
	r.dispatch = func(_ context.Context, req cli.Request, _ cli.Env) cli.Response {
		return cli.Response{Stdout: "ran " + strings.Join(req.Args, " ") + " in " + req.Cwd}
	}
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	r.feed = NewFeed(nil)
	var rpc *jsonrpc.Conn
	var sess *Session
	started := make(chan struct{})
	rpc = jsonrpc.New(a, jsonrpc.Options{
		MaxConcurrent: remoteproto.MaxInFlight,
		OnRequest: func(ctx context.Context, m string, p json.RawMessage) (any, error) {
			<-started
			return sess.Request(ctx, m, p)
		},
	})
	sess = New(Config{
		RPC: rpc, Hangup: func() { r.hung.Store(true); a.Close() },
		Hello: func() remoteproto.HelloResult {
			return remoteproto.HelloResult{Version: "9.9.9", Folders: []remoteproto.Folder{{Path: "/srv/a", Trusted: true}, {Path: "/srv/b"}}, Console: true}
		},
		Dispatch: func(ctx context.Context, req cli.Request, env cli.Env) cli.Response { return r.dispatch(ctx, req, env) },
		Who:      func() cli.Caller { return cli.Caller{Remote: true, What: "x"} },
		Owns: func(_ context.Context, folder, kind, id string) bool {
			r.mu.Lock()
			owns := r.owns
			r.mu.Unlock()
			return owns(folder, kind, id)
		},
		Feed: r.feed, Clock: r.clock, Files: files, Code: code,
	})
	close(started)
	r.sess = sess
	go func() { _ = rpc.Serve(a) }()
	r.desktop = jsonrpc.New(b, jsonrpc.Options{
		OnRequest: func(_ context.Context, m string, p json.RawMessage) (any, error) {
			if m != remoteproto.MethodConfirm {
				return nil, jsonrpc.Errorf(jsonrpc.CodeMethodNotFound, "no")
			}
			var q remoteproto.ConfirmParams
			_ = json.Unmarshal(p, &q)
			r.mu.Lock()
			r.confirms = append(r.confirms, q)
			ans := r.answer
			r.mu.Unlock()
			return remoteproto.ConfirmResult{Yes: ans(q)}, nil
		},
		OnNotify: func(m string, p json.RawMessage) {
			if m == remoteproto.NotifySearchBatch {
				r.mu.Lock()
				r.batches = append(r.batches, string(p))
				r.mu.Unlock()
			}
			if m == remoteproto.NotifyDapEvent {
				r.mu.Lock()
				r.batches = append(r.batches, "dap:"+string(p))
				r.mu.Unlock()
			}
			if m == remoteproto.NotifyChanged {
				var c remoteproto.Changed
				_ = json.Unmarshal(p, &c)
				r.mu.Lock()
				r.changed = append(r.changed, c)
				r.mu.Unlock()
				r.changedCh <- struct{}{}
			}
		},
	})
	go func() { _ = r.desktop.Serve(b) }()
	t.Cleanup(func() { sess.Close(); rpc.Close(nil); r.desktop.Close(nil) })
	return r
}

func (r *rig) call(method string, params, result any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return r.desktop.Call(ctx, method, params, result)
}

func (r *rig) hello(t *testing.T) remoteproto.HelloResult {
	t.Helper()
	var h remoteproto.HelloResult
	if err := r.call(remoteproto.MethodHello, remoteproto.HelloParams{Protocol: remoteproto.Protocol, Version: "1.0.0"}, &h); err != nil {
		t.Fatal(err)
	}
	return h
}

func TestNothingBeforeHello(t *testing.T) {
	r := newRig(t)
	err := r.call(remoteproto.MethodCLI, remoteproto.CLIParams{Folder: "/srv/a", Args: []string{"run", "list"}}, nil)
	if err == nil || !strings.Contains(err.Error(), "hello first") {
		t.Errorf("remote.cli before hello = %v", err)
	}
	h := r.hello(t)
	if h.Protocol != remoteproto.Protocol || h.Version != "9.9.9" || len(h.Folders) != 2 || !h.Console || len(h.Commands) != len(remoteproto.Commands) {
		t.Errorf("hello = %+v", h)
	}
	if err := h.Check(); err != nil {
		t.Error(err)
	}
	var res remoteproto.CLIResult
	if err := r.call(remoteproto.MethodCLI, remoteproto.CLIParams{Folder: "/srv/a", Args: []string{"run", "list", "--json"}}, &res); err != nil || res.Stdout != "ran run list --json in /srv/a" {
		t.Errorf("remote.cli = %+v, %v", res, err)
	}
}

func TestHelloProtocolMismatchNamesBothVersions(t *testing.T) {
	for _, proto := range []int{0, 2, 7} {
		r := newRig(t)
		err := r.call(remoteproto.MethodHello, remoteproto.HelloParams{Protocol: proto, Version: "x"}, nil)
		if err == nil || !strings.Contains(err.Error(), fmt.Sprint(proto)) || !strings.Contains(err.Error(), "speaks remote protocol") {
			t.Errorf("protocol %d: %v", proto, err)
		}
	}
	// A hello with unknown fields is not ours.
	r := newRig(t)
	if err := r.call(remoteproto.MethodHello, map[string]any{"protocol": 1, "extra": true}, nil); err == nil {
		t.Error("an unknown field was accepted")
	}
}

func TestHelloTimeoutHangsUp(t *testing.T) {
	r := newRig(t)
	for r.clock.Timers() < 1 {
		time.Sleep(time.Millisecond)
	}
	r.clock.Advance(remoteproto.HelloWait)
	deadline := time.Now().Add(3 * time.Second)
	for !r.hung.Load() {
		if time.Now().After(deadline) {
			t.Fatal("no hang-up after the hello time")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestCLIChecks(t *testing.T) {
	r := newRig(t)
	r.hello(t)
	big := strings.Repeat("x", cli.MaxText+1)
	words := make([]string, cli.MaxArgs+1)
	for i := range words {
		words[i] = "a"
	}
	for name, p := range map[string]remoteproto.CLIParams{
		"a folder not offered":   {Folder: "/etc", Args: []string{"run", "list"}},
		"a relative folder":      {Folder: "a", Args: []string{"run", "list"}},
		"help":                   {Folder: "/srv/a", Args: []string{"help"}},
		"project":                {Folder: "/srv/a", Args: []string{"project", "list"}},
		"run continue":           {Folder: "/srv/a", Args: []string{"run", "continue", "abc"}},
		"too many words":         {Folder: "/srv/a", Args: append([]string{"run", "list"}, words...)},
		"too many files":         {Folder: "/srv/a", Args: []string{"run", "list"}, Files: map[string]string{"a": "", "b": "", "c": "", "d": "", "e": ""}},
		"a word that is too big": {Folder: "/srv/a", Args: []string{"run", "show", big}},
		"a file that is too big": {Folder: "/srv/a", Args: []string{"workflow", "run", "x"}, Files: map[string]string{"task": big}},
		// Options and files the desktop never sends.
		"workflow run --repos":   {Folder: "/srv/a", Args: []string{"workflow", "run", "x", "--repos", "/etc,/root"}, Files: map[string]string{"task": "t"}},
		"chat list --all":        {Folder: "/srv/a", Args: []string{"chat", "list", "--all", "--json"}},
		"task list --all":        {Folder: "/srv/a", Args: []string{"task", "list", "--all"}},
		"--folder":               {Folder: "/srv/a", Args: []string{"run", "list", "--folder=/srv/b"}},
		"task new --base":        {Folder: "/srv/a", Args: []string{"task", "new", "--base", "main"}, Files: map[string]string{"description": "d"}},
		"a file of another flag": {Folder: "/srv/a", Args: []string{"workflow", "run", "x"}, Files: map[string]string{"repos": "/etc"}},
		"an extra argument":      {Folder: "/srv/a", Args: []string{"run", "show", "abc", "def"}},
		"a text as a word":       {Folder: "/srv/a", Args: []string{"chat", "send", "abc", "--text", "hi"}},
	} {
		if err := r.call(remoteproto.MethodCLI, p, nil); err == nil {
			t.Errorf("%s was served", name)
		}
	}
	if err := r.call("remote.open", nil, nil); err == nil {
		t.Error("an unknown method was served")
	}
}

func TestRequestLimit(t *testing.T) {
	r := newRig(t)
	r.hello(t)
	block := make(chan struct{})
	r.dispatch = func(ctx context.Context, _ cli.Request, _ cli.Env) cli.Response {
		select {
		case <-block:
		case <-ctx.Done():
		}
		return cli.Response{}
	}
	var wg sync.WaitGroup
	errs := make(chan error, remoteproto.MaxInFlight+2)
	for i := 0; i < remoteproto.MaxInFlight+1; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- r.call(remoteproto.MethodCLI, remoteproto.CLIParams{Folder: "/srv/a", Args: []string{"run", "list"}}, nil)
		}()
		time.Sleep(20 * time.Millisecond)
	}
	// One of the five was refused at once; the four others wait.
	select {
	case err := <-errs:
		if err == nil || !strings.Contains(err.Error(), "too many requests in flight") {
			t.Errorf("refusal = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no refusal of the fifth request")
	}
	close(block)
	wg.Wait()
}

func TestConfirmOnlyInsideACall(t *testing.T) {
	r := newRig(t)
	r.hello(t)
	// Outside a call: no.
	if r.sess.confirm(t.Context(), cli.Question{Title: "t", Message: "m", OK: "ok"}) {
		t.Error("a question outside a call was asked")
	}
	if len(r.confirms) != 0 {
		t.Error("the desktop was asked outside a call")
	}
	// Inside a call: asked with cleaned and bounded text, and the answer is the user's.
	for _, yes := range []bool{true, false} {
		r.mu.Lock()
		r.answer = func(remoteproto.ConfirmParams) bool { return yes }
		r.confirms = nil
		r.mu.Unlock()
		var got atomic.Bool
		r.dispatch = func(ctx context.Context, _ cli.Request, env cli.Env) cli.Response {
			got.Store(env.Confirm(ctx, cli.Question{Title: "Approve this step?\x1b", Message: strings.Repeat("m", 9000), OK: "Approve"}))
			return cli.Response{}
		}
		if err := r.call(remoteproto.MethodCLI, remoteproto.CLIParams{Folder: "/srv/a", Args: []string{"run", "approve", "abc"}}, nil); err != nil {
			t.Fatal(err)
		}
		if got.Load() != yes {
			t.Errorf("answer %v came out as %v", yes, got.Load())
		}
		r.mu.Lock()
		if len(r.confirms) != 1 || r.confirms[0].Title != "Approve this step?" || len(r.confirms[0].Message) != remoteproto.MaxMessageText || r.confirms[0].OK != "Approve" {
			t.Errorf("confirm = %+v", r.confirms)
		}
		r.mu.Unlock()
	}
}

func TestConfirmTimesOutAndEndsWithTheSession(t *testing.T) {
	r := newRig(t)
	r.hello(t)
	release := make(chan struct{})
	asked := make(chan struct{}, 4)
	r.mu.Lock()
	r.answer = func(remoteproto.ConfirmParams) bool { asked <- struct{}{}; <-release; return true }
	r.mu.Unlock()
	defer close(release)
	result := make(chan bool, 2)
	r.dispatch = func(ctx context.Context, _ cli.Request, env cli.Env) cli.Response {
		result <- env.Confirm(ctx, cli.Question{Title: "t", OK: "ok"})
		return cli.Response{}
	}
	go func() {
		_ = r.call(remoteproto.MethodCLI, remoteproto.CLIParams{Folder: "/srv/a", Args: []string{"run", "approve", "abc"}}, nil)
	}()
	<-asked
	// Five minutes without an answer is a no.
	for r.clock.Timers() < 2 {
		time.Sleep(time.Millisecond)
	}
	r.clock.Advance(remoteproto.ConfirmWait)
	select {
	case yes := <-result:
		if yes {
			t.Error("a question nobody answered in time was a yes")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the question did not time out")
	}
	// The session ending answers a waiting question no.
	go func() {
		_ = r.call(remoteproto.MethodCLI, remoteproto.CLIParams{Folder: "/srv/a", Args: []string{"run", "approve", "abc"}}, nil)
	}()
	<-asked
	r.sess.Close()
	select {
	case yes := <-result:
		if yes {
			t.Error("a question of a closed session was a yes")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the question outlived the session")
	}
}

func TestChangedIsMergedAndRateLimited(t *testing.T) {
	r := newRig(t)
	r.hello(t)
	r.feed.Publish(remoteproto.Changed{Runs: true})
	<-r.changedCh // the first goes out at once
	// Within ChangedEvery everything merges into one.
	r.feed.Publish(remoteproto.Changed{Tasks: true, ChatSeqs: map[string]uint64{"c1": 3}})
	r.feed.Publish(remoteproto.Changed{Runs: true, ChatSeqs: map[string]uint64{"c1": 5, "c2": 1}})
	select {
	case <-r.changedCh:
		t.Fatal("a second message before the interval")
	case <-time.After(50 * time.Millisecond):
	}
	for r.clock.Timers() < 1 {
		time.Sleep(time.Millisecond)
	}
	r.clock.Advance(remoteproto.ChangedEvery)
	select {
	case <-r.changedCh:
	case <-time.After(3 * time.Second):
		t.Fatal("the merged message did not come")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.changed) != 2 {
		t.Fatalf("%d messages", len(r.changed))
	}
	m := r.changed[1]
	if !m.Runs || !m.Tasks || m.Chats || m.ChatSeqs["c1"] != 5 || m.ChatSeqs["c2"] != 1 {
		t.Errorf("merged = %+v", m)
	}
}

func TestMergeChatSeqsOverflow(t *testing.T) {
	a := remoteproto.Changed{ChatSeqs: map[string]uint64{}}
	for i := 0; i < remoteproto.MaxChatSeqs; i++ {
		a.ChatSeqs[fmt.Sprintf("c%d", i)] = 1
	}
	got := Merge(a, remoteproto.Changed{ChatSeqs: map[string]uint64{"extra": 2}})
	if !got.Chats || got.ChatSeqs != nil {
		t.Errorf("overflow = %+v", got)
	}
	if got := Merge(a, remoteproto.Changed{ChatSeqs: map[string]uint64{"c0": 4}}); got.Chats || len(got.ChatSeqs) != remoteproto.MaxChatSeqs || got.ChatSeqs["c0"] != 4 {
		t.Errorf("no overflow = %+v", got.Chats)
	}
	if !(remoteproto.Changed{}).Empty() || (remoteproto.Changed{Runs: true}).Empty() {
		t.Error("Empty")
	}
}

func TestFeedCountsSessions(t *testing.T) {
	var counts []int
	var mu sync.Mutex
	feed := NewFeed(func(n int) { mu.Lock(); counts = append(counts, n); mu.Unlock() })
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	rpc := jsonrpc.New(a, jsonrpc.Options{})
	s := New(Config{RPC: rpc, Feed: feed, Clock: &fakeClock{}, Hello: func() remoteproto.HelloResult { return remoteproto.HelloResult{} }})
	if feed.Count() != 0 {
		t.Errorf("a session that has not said hello counts: %d", feed.Count())
	}
	if _, err := s.Request(context.Background(), remoteproto.MethodHello, json.RawMessage(`{"protocol":`+strconv.Itoa(remoteproto.Protocol)+`,"version":"t"}`)); err != nil {
		t.Fatal(err)
	}
	if feed.Count() != 1 {
		t.Errorf("count = %d", feed.Count())
	}
	s.Close()
	s.Close() // twice is fine
	mu.Lock()
	defer mu.Unlock()
	if feed.Count() != 0 || len(counts) != 2 || counts[0] != 1 || counts[1] != 0 {
		t.Errorf("counts = %v, now %d", counts, feed.Count())
	}
	var nilFeed *Feed
	nilFeed.Publish(remoteproto.Changed{Runs: true})
	if nilFeed.Count() != 0 {
		t.Error("nil feed")
	}
}

// A command on a run, task or chat runs only when the id is one of the
// folder's.
func TestCLIRefusesAnIDOfAnotherFolder(t *testing.T) {
	r := newRig(t)
	r.hello(t)
	var asked []string
	r.mu.Lock()
	r.owns = func(folder, kind, id string) bool {
		asked = append(asked, folder+" "+kind+" "+id)
		return id == "mine"
	}
	r.mu.Unlock()
	var ran []string
	r.dispatch = func(_ context.Context, req cli.Request, _ cli.Env) cli.Response {
		ran = append(ran, strings.Join(req.Args, " "))
		return cli.Response{}
	}
	for _, args := range [][]string{{"run", "show", "theirs", "--json"}, {"task", "stop", "theirs"}, {"chat", "allow", "theirs", "req1"}} {
		if err := r.call(remoteproto.MethodCLI, remoteproto.CLIParams{Folder: "/srv/a", Args: args}, nil); err == nil || !strings.Contains(err.Error(), "not one of this folder's") {
			t.Errorf("%v = %v", args, err)
		}
	}
	if err := r.call(remoteproto.MethodCLI, remoteproto.CLIParams{Folder: "/srv/a", Args: []string{"chat", "show", "mine", "--after", "3", "--json"}}, nil); err != nil {
		t.Fatal(err)
	}
	if len(ran) != 1 || ran[0] != "chat show mine --after 3 --json" {
		t.Errorf("ran %q", ran)
	}
	if len(asked) != 4 || asked[1] != "/srv/a task theirs" || asked[2] != "/srv/a chat theirs" {
		t.Errorf("asked %q", asked)
	}
}

func TestOwnsByList(t *testing.T) {
	var reqs []cli.Request
	lists := map[string]string{
		"run list --json":  `[{"id":"r1","dir":"/srv/a"},{"id":"r2","dir":"/srv/a/sub"},{"id":"r3","dir":"/srv/ab"},{"id":"r4","dir":"/srv/b"}]`,
		"task list --json": `[{"id":"t1"}]`,
		"chat list --json": `[{"id":"c1"}]`,
	}
	owns := OwnsByList(func(_ context.Context, req cli.Request, _ cli.Env) cli.Response {
		reqs = append(reqs, req)
		return cli.Response{Stdout: lists[strings.Join(req.Args, " ")]}
	}, nil)
	ctx := context.Background()
	for _, tc := range []struct {
		kind, id string
		want     bool
	}{
		{"run", "r1", true}, {"run", "r2", true}, {"run", "r3", false}, {"run", "r4", false}, {"run", "nope", false},
		{"task", "t1", true}, {"task", "t2", false}, {"chat", "c1", true}, {"chat", "c2", false}, {"other", "c1", false},
	} {
		if got := owns(ctx, "/srv/a", tc.kind, tc.id); got != tc.want {
			t.Errorf("%s %s = %v", tc.kind, tc.id, got)
		}
	}
	for _, r := range reqs {
		if r.Cwd != "/srv/a" {
			t.Errorf("a list was read in %q", r.Cwd)
		}
	}
	failing := OwnsByList(func(context.Context, cli.Request, cli.Env) cli.Response { return cli.Response{Exit: 1} }, nil)
	if failing(ctx, "/srv/a", "chat", "c1") {
		t.Error("a list that failed owned the id")
	}
}
