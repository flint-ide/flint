package agentsession

import (
	"context"
	"errors"
	"testing"
)

// promptSpy records whether a prompt reached the agent.
type promptSpy struct {
	*fakeDriver
	prompted chan string
}

func (d promptSpy) Prompt(ctx context.Context, id, text string, a []Attachment) (string, error) {
	d.prompted <- text
	return d.fakeDriver.Prompt(ctx, id, text, a)
}

func TestTurnHookRunsBeforeThePrompt(t *testing.T) {
	rec := &recorder{}
	m := NewManager(rec.emit)
	d := promptSpy{newFake(""), make(chan string, 2)}
	close(d.release)
	m.Register("fake", d)
	turns := make(chan Turn, 2)
	ran := 0
	m.SetTurnHook(func(_ context.Context, turn Turn) {
		if len(d.prompted) != ran {
			t.Error("the agent got the message before the hook ran")
		}
		ran++
		turns <- turn
	})
	info, err := m.Start(context.Background(), "fake", "/w")
	if err != nil {
		t.Fatal(err)
	}
	ends := func() (n int) {
		for _, k := range rec.kinds() {
			if k == KindTurnEnd {
				n++
			}
		}
		return n
	}
	var seen []Turn
	for i := range 2 {
		if err := m.Prompt(info.ID, "go", nil); err != nil {
			t.Fatal(err)
		}
		seen = append(seen, <-turns)
		waitFor(t, func() bool { return ends() == i+1 && !m.Busy(info.ID) })
	}
	if !seen[0].First || seen[1].First {
		t.Errorf("First = %v, %v; want only the first turn", seen[0].First, seen[1].First)
	}
	if seen[0].ID == "" || seen[0].ID == seen[1].ID || seen[0].Session != info.ID || seen[0].Agent != "fake" || seen[0].Cwd != "/w" {
		t.Errorf("turns = %+v", seen)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if first := rec.events[0]; first.Kind != KindTurnStart || first.Turn != seen[0].ID {
		t.Errorf("turn_start = %+v, want turn %s", first, seen[0].ID)
	}
}

// Stop while the hook still runs: the agent never gets the message.
func TestCancelDuringTheTurnHook(t *testing.T) {
	rec := &recorder{}
	m := NewManager(rec.emit)
	d := promptSpy{newFake(""), make(chan string, 1)}
	m.Register("fake", d)
	running := make(chan struct{})
	m.SetTurnHook(func(ctx context.Context, _ Turn) {
		close(running)
		<-ctx.Done()
	})
	info, err := m.Start(context.Background(), "fake", "/w")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Prompt(info.ID, "go", nil); err != nil {
		t.Fatal(err)
	}
	<-running
	if err := m.Cancel(info.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return contains(rec.kinds(), KindTurnEnd) })
	if len(d.prompted) != 0 {
		t.Error("the agent got a message that was cancelled")
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if last := rec.events[len(rec.events)-1]; len(rec.events) != 2 || last.StopReason != StopCancelled {
		t.Errorf("events = %+v", rec.events)
	}
}

func TestForkNeedsAForker(t *testing.T) {
	m := NewManager(func(Event) {})
	m.Register("fake", newFake(""))
	if _, err := m.ForkWith(context.Background(), "fake", "/w", "s1", "p", nil); !errors.Is(err, ErrNoFork) {
		t.Errorf("err = %v", err)
	}
	info, err := m.Start(context.Background(), "fake", "/w")
	if err != nil {
		t.Fatal(err)
	}
	if m.CanFork(info.ID) || m.CanFork("nobody") {
		t.Error("CanFork for an agent that cannot")
	}
}
