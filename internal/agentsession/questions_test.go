package agentsession

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// startAsking starts a chat whose turn asks one question the policy does
// not answer (a command), and waits until it is listed.
func startAsking(t *testing.T, opts ...PermissionOption) (*Manager, *fakeDriver, string, *atomic.Int32) {
	t.Helper()
	m := NewManager((&recorder{}).emit)
	var changes atomic.Int32
	m.SetQuestionsHook(func() { changes.Add(1) })
	fake := newFake(ToolExecute)
	if opts != nil {
		fake.options = opts
	}
	m.Register("fake", fake)
	info, err := m.Start(context.Background(), "fake", "/p")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Prompt(info.ID, "go", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return len(m.Questions()) == 1 })
	return m, fake, info.ID, &changes
}

func TestQuestionsAreKeptUntilAnswered(t *testing.T) {
	m, fake, id, changes := startAsking(t)
	q := m.Questions()[0]
	if q.SessionID != id || q.Agent != "fake" || q.Cwd != "/p" || q.Request.ID != "p1" || q.Since == 0 {
		t.Errorf("question = %+v", q)
	}
	if got, ok := m.Question(id, "p1"); !ok || got.Request.ID != "p1" {
		t.Errorf("Question = %+v, %v", got, ok)
	}
	if changes.Load() == 0 {
		t.Error("the hook did not run when the question came")
	}
	before := changes.Load()
	if err := m.Respond(id, "p1", "yes"); err != nil {
		t.Fatal(err)
	}
	if len(m.Questions()) != 0 {
		t.Errorf("answered question still listed: %+v", m.Questions())
	}
	if changes.Load() == before {
		t.Error("the hook did not run when the question went")
	}
	if _, ok := m.Question(id, "p1"); ok {
		t.Error("Question finds an answered question")
	}
	close(fake.release)
	waitFor(t, func() bool { return !m.Busy(id) })
}

func TestQuestionsGo(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(m *Manager, f *fakeDriver, id string)
	}{
		{"settled by the driver", func(m *Manager, f *fakeDriver, id string) {
			f.mu.Lock()
			sink := f.sinks[id]
			f.mu.Unlock()
			sink(Event{SessionID: id, Kind: KindPermissionSettled, RequestID: "p1"})
		}},
		{"turn ends", func(m *Manager, f *fakeDriver, id string) { close(f.release) }},
		{"chat stops", func(m *Manager, f *fakeDriver, id string) { _ = m.Stop(id) }},
		{"manager closes", func(m *Manager, f *fakeDriver, id string) { _ = m.Close() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, fake, id, _ := startAsking(t)
			done := make(chan struct{})
			go func() {
				m.WaitQuestion(context.Background(), id, "p1")
				close(done)
			}()
			tc.end(m, fake, id)
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("WaitQuestion did not return")
			}
			if len(m.Questions()) != 0 {
				t.Errorf("questions = %+v", m.Questions())
			}
		})
	}
}

func TestWaitQuestion(t *testing.T) {
	m, fake, id, _ := startAsking(t)
	defer close(fake.release)
	// Unknown: at once.
	m.WaitQuestion(context.Background(), id, "nope")
	m.WaitQuestion(context.Background(), "nope", "p1")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	m.WaitQuestion(ctx, id, "p1") // ends with ctx
	if len(m.Questions()) != 1 {
		t.Error("the question went with the waiter's context")
	}
}

// Auto-approved and refused requests are never questions.
func TestQuestionsOnlyWhatTheUserSees(t *testing.T) {
	m := NewManager((&recorder{}).emit)
	var changes atomic.Int32
	m.SetQuestionsHook(func() { changes.Add(1) })
	fake := newFake(ToolEdit, "/p/a.go")
	m.Register("fake", fake)
	info, _ := m.Start(context.Background(), "fake", "/p")
	_ = m.Prompt(info.ID, "go", nil)
	<-fake.answered
	if len(m.Questions()) != 0 || changes.Load() != 0 {
		t.Errorf("an auto-approved request became a question: %+v", m.Questions())
	}
	close(fake.release)
	waitFor(t, func() bool { return !m.Busy(info.ID) })
}

func TestAnswer(t *testing.T) {
	for _, tc := range []struct {
		name    string
		opts    []PermissionOption
		allow   bool
		want    string // the option the driver gets
		err     string
		cancels bool
	}{
		{name: "allow once", allow: true, want: "yes"},
		{name: "deny once", want: "no"},
		{name: "deny always when there is no once", opts: []PermissionOption{{ID: "yes", Kind: AllowOnce}, {ID: "never", Kind: RejectAlways}}, want: "never"},
		{name: "deny without reject cancels", opts: []PermissionOption{{ID: "yes", Kind: AllowOnce}}, cancels: true},
		{name: "no one-time allow", opts: []PermissionOption{{ID: "always", Kind: AllowAlways}, {ID: "no", Kind: RejectOnce}}, allow: true, err: "no one-time allow"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, fake, id, _ := startAsking(t, tc.opts...)
			defer close(fake.release)
			err := m.Answer(id, "p1", tc.allow)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("Answer = %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc.cancels {
				if len(m.Questions()) != 0 {
					t.Error("question still listed after a cancel")
				}
				return
			}
			if got := <-fake.answered; got != tc.want {
				t.Errorf("answered %q, want %q", got, tc.want)
			}
		})
	}
	m, fake, id, _ := startAsking(t)
	defer close(fake.release)
	if err := m.Answer(id, "p2", false); err == nil || !strings.Contains(err.Error(), "no open question p2") {
		t.Errorf("unknown request: %v", err)
	}
	if err := m.Answer("other", "p1", true); err == nil {
		t.Error("unknown chat answered")
	}
}

// A profile that withholds "always allow" keeps it out of the question too.
func TestQuestionWithheldOption(t *testing.T) {
	m := NewManager((&recorder{}).emit)
	fake := &profiledFake{fakeDriver: newFake(ToolExecute), p: Profile{Agent: "a", ApproveNone: true}}
	m.Register("fake", fake)
	info, _ := m.Start(context.Background(), "fake", "/p")
	_ = m.Prompt(info.ID, "go", nil)
	defer close(fake.release)
	waitFor(t, func() bool { return len(m.Questions()) == 1 })
	for _, o := range m.Questions()[0].Request.Options {
		if o.Kind == AllowAlways {
			t.Errorf("withheld option listed: %+v", o)
		}
	}
	if err := m.Respond(info.ID, "p1", "always"); err == nil {
		t.Error("withheld option accepted")
	}
}

func TestQuestionBounds(t *testing.T) {
	m := NewManager((&recorder{}).emit)
	sessions := make([]*managed, 0, 10)
	for i := range 10 {
		s := &managed{agent: "a", cwd: "/p"}
		m.sessions[fmt.Sprint("s", i)] = s
		sessions = append(sessions, s)
	}
	for i := range 40 {
		m.ask(sessions[0], Event{SessionID: "s0", Kind: KindPermission, Permission: &PermissionRequest{ID: fmt.Sprint("r", i)}})
	}
	if n := len(m.Questions()); n != maxQuestionsPerChat {
		t.Errorf("one chat keeps %d questions, want %d", n, maxQuestionsPerChat)
	}
	if _, ok := m.Question("s0", "r0"); ok {
		t.Error("the oldest question was kept")
	}
	if _, ok := m.Question("s0", "r39"); !ok {
		t.Error("the newest question was dropped")
	}
	for i, s := range sessions[1:] {
		for j := range 32 {
			m.ask(s, Event{SessionID: fmt.Sprint("s", i+1), Kind: KindPermission, Permission: &PermissionRequest{ID: fmt.Sprint("r", j)}})
		}
	}
	if n := len(m.Questions()); n != maxQuestions {
		t.Errorf("%d questions kept, want %d", n, maxQuestions)
	}
	if _, ok := m.Question("s0", "r39"); ok {
		t.Error("the oldest chat's questions were kept past the bound")
	}
}
