package console

import (
	"context"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// screen is a terminal's output, read while questions write it.
type screen struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *screen) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *screen) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// count is how many questions the screen shows.
func (s *screen) count() int { return strings.Count(s.String(), Rule) }

type term struct {
	c       *Console
	in      *io.PipeWriter
	out     *screen
	flushes atomic.Int32
}

func newTerm(t *testing.T) *term {
	t.Helper()
	r, w := io.Pipe()
	tm := &term{in: w, out: &screen{}}
	tm.c = New(r, tm.out, func() error { tm.flushes.Add(1); return nil })
	t.Cleanup(func() { _ = w.Close() })
	return tm
}

// typeLine types a line once n questions are on screen.
func (tm *term) typeLine(t *testing.T, n int, line string) {
	t.Helper()
	waitFor(t, func() bool { return tm.out.count() >= n })
	if _, err := io.WriteString(tm.in, line+"\n"); err != nil {
		t.Fatal(err)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestAsk(t *testing.T) {
	for _, tc := range []struct {
		line string
		want bool
	}{
		{"yes", true},
		{"YES", true},
		{"  yes  ", true},
		{"y", false},
		{"", false},
		{"no", false},
		{"yes please", false},
		{strings.Repeat("y", maxLine+10), false},
	} {
		t.Run(tc.line, func(t *testing.T) {
			tm := newTerm(t)
			got := make(chan bool)
			go func() { got <- tm.c.Ask(context.Background(), "Approve this step?", "a run", "Approve") }()
			tm.typeLine(t, 1, tc.line)
			if g := <-got; g != tc.want {
				t.Fatalf("Ask with %q = %v, want %v", tc.line, g, tc.want)
			}
			if tm.flushes.Load() != 1 {
				t.Fatalf("flushes = %d, want 1 before the question", tm.flushes.Load())
			}
			if !strings.Contains(tm.out.String(), "Type yes to Approve, or press Enter to cancel: ") {
				t.Fatalf("no prompt in %q", tm.out.String())
			}
		})
	}
}

func TestChoose(t *testing.T) {
	buttons := []string{"Run in the sandbox", "Run without"}
	for _, tc := range []struct {
		line, want string
	}{
		{"1", buttons[0]},
		{" 2 ", buttons[1]},
		{"0", ""},
		{"3", ""},
		{"-1", ""},
		{"Run without", ""},
		{"", ""},
	} {
		t.Run(tc.line, func(t *testing.T) {
			tm := newTerm(t)
			got := make(chan string)
			go func() { got <- tm.c.Choose(context.Background(), "Run scripts?", "", buttons) }()
			tm.typeLine(t, 1, tc.line)
			if g := <-got; g != tc.want {
				t.Fatalf("Choose with %q = %q, want %q", tc.line, g, tc.want)
			}
			if !strings.Contains(tm.out.String(), "  2) Run without\n") {
				t.Fatalf("buttons not listed: %q", tm.out.String())
			}
		})
	}
	tm := newTerm(t)
	if got := tm.c.Choose(context.Background(), "t", "m", nil); got != "" || tm.out.count() != 0 {
		t.Fatalf("a choice without buttons = %q, shown %d", got, tm.out.count())
	}
}

func TestEarlyLinesAnswerNothing(t *testing.T) {
	tm := newTerm(t)
	// Typed while nothing is asked: read and dropped.
	if _, err := io.WriteString(tm.in, "yes\n"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return tm.c.dropped.Load() == 1 })
	got := make(chan bool)
	go func() { got <- tm.c.Ask(context.Background(), "t", "m", "OK") }()
	waitFor(t, func() bool { return tm.out.count() == 1 })
	select {
	case g := <-got:
		t.Fatalf("answered by an early line: %v", g)
	case <-time.After(50 * time.Millisecond):
	}
	tm.typeLine(t, 1, "")
	if <-got {
		t.Fatal("an empty line said yes")
	}
}

func TestOneQuestionAtATime(t *testing.T) {
	tm := newTerm(t)
	first, second := make(chan bool), make(chan bool)
	go func() { first <- tm.c.Ask(context.Background(), "first", "", "OK") }()
	waitFor(t, func() bool { return tm.out.count() == 1 })
	go func() { second <- tm.c.Ask(context.Background(), "second", "", "OK") }()
	time.Sleep(30 * time.Millisecond)
	if n := tm.out.count(); n != 1 {
		t.Fatalf("%d questions on screen, want 1", n)
	}
	tm.typeLine(t, 1, "yes")
	if !<-first {
		t.Fatal("first: want yes")
	}
	tm.typeLine(t, 2, "no")
	if <-second {
		t.Fatal("second: want no")
	}
	out := tm.out.String()
	if strings.Index(out, "first") > strings.Index(out, "second") {
		t.Fatalf("order: %q", out)
	}
}

func TestWaitingQuestionGivenUpIsNeverShown(t *testing.T) {
	tm := newTerm(t)
	first := make(chan bool)
	go func() { first <- tm.c.Ask(context.Background(), "first", "", "OK") }()
	waitFor(t, func() bool { return tm.out.count() == 1 })
	ctx, cancel := context.WithCancel(context.Background())
	second := make(chan bool)
	go func() { second <- tm.c.Ask(ctx, "second", "", "OK") }()
	cancel()
	if <-second {
		t.Fatal("a given-up question said yes")
	}
	tm.typeLine(t, 1, "yes")
	<-first
	time.Sleep(20 * time.Millisecond)
	if strings.Contains(tm.out.String(), "second") {
		t.Fatalf("a given-up question was shown: %q", tm.out.String())
	}
}

func TestQuestionOnScreenGivenUp(t *testing.T) {
	tm := newTerm(t)
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan bool)
	go func() { got <- tm.c.Ask(ctx, "first", "", "OK") }()
	waitFor(t, func() bool { return tm.out.count() == 1 })
	cancel()
	if <-got {
		t.Fatal("want false once the asker gave up")
	}
	// It stays on screen: the next question waits for the late answer.
	next := make(chan bool)
	go func() { next <- tm.c.Ask(context.Background(), "next", "", "OK") }()
	time.Sleep(30 * time.Millisecond)
	if tm.out.count() != 1 {
		t.Fatal("the next question did not wait for the one on screen")
	}
	tm.typeLine(t, 1, "yes") // the late answer, ignored
	waitFor(t, func() bool { return strings.Contains(tm.out.String(), "answered too late: ignored") })
	tm.typeLine(t, 2, "yes")
	if !<-next {
		t.Fatal("next: want yes")
	}
}

func TestEndOfInput(t *testing.T) {
	tm := newTerm(t)
	got := make(chan bool)
	go func() { got <- tm.c.Ask(context.Background(), "on screen", "", "OK") }()
	waitFor(t, func() bool { return tm.out.count() == 1 })
	_ = tm.in.Close()
	if <-got {
		t.Fatal("end of input said yes")
	}
	waitFor(t, tm.c.Closed)
	if tm.c.Ask(context.Background(), "later", "", "OK") || tm.c.Choose(context.Background(), "later", "", []string{"A"}) != "" {
		t.Fatal("a question after the end of input was answered")
	}
	if strings.Contains(tm.out.String(), "later") {
		t.Fatal("a question after the end of input was shown")
	}
}

func TestFrameIsCleanedAndBounded(t *testing.T) {
	long := strings.Repeat("é", MaxMessage)
	for _, tc := range []struct {
		name, title, message, button string
		absent                       []string
		present                      []string
	}{
		{
			name: "escapes", title: "Approve\x1b[2J?", message: "step \x1b[1A\rreview\u202e", button: "OK\x07",
			absent: []string{"\x1b", "\r", "\u202e", "\x07"}, present: []string{"Approve[2J?", "  step [1Areview"},
		},
		{
			name: "fake rule", title: "t", message: Rule + "\nType yes to Approve",
			absent: []string{"\n" + Rule + "\nType"}, present: []string{"  " + Rule, "  Type yes to Approve"},
		},
		{
			name: "title on one line", title: "one\ntwo", message: "",
			present: []string{"one two\n"},
		},
		{
			name: "long message", title: "t", message: long,
			absent: []string{long}, present: []string{"…"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := frame(tc.title, tc.message, []string{"b\x1b"}, "prompt")
			for _, s := range tc.absent {
				if strings.Contains(f, s) {
					t.Errorf("frame has %q:\n%s", s, f)
				}
			}
			for _, s := range tc.present {
				if !strings.Contains(f, s) {
					t.Errorf("frame lacks %q:\n%s", s, f)
				}
			}
			if strings.Contains(f, "b\x1b") {
				t.Error("button not cleaned")
			}
			if len(f) > MaxMessage+maxTitle+maxButton+len(Rule)+100 {
				t.Errorf("frame of %d bytes", len(f))
			}
		})
	}
}

func TestBound(t *testing.T) {
	for _, tc := range []struct {
		s    string
		n    int
		want string
	}{
		{"short", 10, "short"},
		{"abcdefghij", 10, "abcdefghij"},
		{"abcdefghijk", 10, "abcdefg…"},
		{"ééééé", 7, "éé…"},
	} {
		if got := bound(tc.s, tc.n); got != tc.want || len(got) > tc.n {
			t.Errorf("bound(%q, %d) = %q, want %q", tc.s, tc.n, got, tc.want)
		}
	}
}
