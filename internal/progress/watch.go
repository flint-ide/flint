package progress

import (
	"fmt"
	"slices"
	"time"

	as "flint/internal/agentsession"
)

const (
	// Repeats is how often the same call must give the same result before it
	// is worth a word.
	Repeats = 5
	// forget is after how many other calls a repeated call that did not come
	// again is history.
	forget = 15
	// maxStreaks bounds the calls remembered in a turn.
	maxStreaks = 200

	// Looking whether anything changed: the code is read after so many calls
	// and so long without an edit, and compared after as many and as long
	// again. Reading a project before the first edit takes less.
	QuietCalls = 40
	QuietTime  = 10 * time.Minute
)

// Signal is a fact about a turn that may mean that the agent is stuck.
type Signal struct {
	// Text goes on after the agent's name or stands alone: "ran `go test ./x`
	// 6 times with the same result".
	Text string
	// Since is when it was first so (one episode has one Since).
	Since time.Time
}

// streak is a call that gave the same result Count times in a row.
type streak struct {
	key, label string
	kind       string
	last       outcome
	count      int
	at         int       // the number of the call it came last with
	since      time.Time // when it reached Repeats
}

// Watch follows one turn of one chat. The zero value is ready; a new turn
// starts with a new Watch.
type Watch struct {
	// ChangesCode: the agent is meant to change code (an agent task, a
	// workflow's agent step), so nothing changed for long is worth a word.
	ChangesCode bool

	calls   int
	streaks []streak // the most recent last

	quiet      Signal
	from       time.Time // since when nothing is known to have changed
	quietCalls int       // calls since from
	mark       time.Time // the last look at the code (or from)
	markCalls  int       // calls since mark
	compared   bool      // there is an earlier look to compare with
	looking    int       // the number of the look that runs, 0 for none
	looks      int
}

// Ended takes a call that ended. look > 0 asks the caller to read the state of
// the code and to answer with Looked(look, …).
func (w *Watch) Ended(c Call, now time.Time) (look int) {
	w.calls++
	if w.mark.IsZero() {
		w.from, w.mark = now, now
	}
	if c.edits() {
		w.streaks = slices.DeleteFunc(w.streaks, func(s streak) bool { return !s.last.lasting })
		w.changed(now)
		w.compared = false
		return 0
	}
	key, label, ok := same(c)
	if !ok {
		return 0
	}
	w.repeat(c, key, label, now)
	w.quietCalls++
	w.markCalls++
	if !w.ChangesCode || w.looking != 0 || w.markCalls < QuietCalls || now.Sub(w.mark) < QuietTime {
		return 0
	}
	w.looks++
	w.looking = w.looks
	return w.looking
}

// repeat counts the call.
func (w *Watch) repeat(c Call, key, label string, now time.Time) {
	s := streak{key: key, label: label, kind: c.Kind, last: result(c), count: 1, at: w.calls}
	if i := slices.IndexFunc(w.streaks, func(x streak) bool { return x.key == key }); i >= 0 {
		if old := w.streaks[i]; old.last.sum == s.last.sum {
			s.count, s.since = old.count+1, old.since
		}
		w.streaks = slices.Delete(w.streaks, i, i+1)
	}
	if s.since.IsZero() && s.count >= Repeats {
		s.since = now
	}
	if c.Kind == as.ToolExecute {
		// Another command may have changed what this one sees.
		w.streaks = slices.DeleteFunc(w.streaks, func(x streak) bool { return !x.last.lasting })
	}
	if w.streaks = append(w.streaks, s); len(w.streaks) > maxStreaks {
		w.streaks = w.streaks[1:]
	}
}

// changed: something changed now, so the wait for a change starts again.
func (w *Watch) changed(now time.Time) {
	w.quiet, w.from, w.mark = Signal{}, now, now
	w.quietCalls, w.markCalls, w.looking = 0, 0, 0
}

// Looked answers a look: same when the code is as it was at the look before.
func (w *Watch) Looked(look int, same bool, now time.Time) {
	if look != w.looking {
		return // something was edited meanwhile
	}
	w.looking = 0
	if !w.compared || !same {
		// The first look says only what is there now: count from here.
		w.changed(now)
		w.compared = true
		return
	}
	w.mark, w.markCalls = now, 0
	if w.quiet.Since.IsZero() {
		w.quiet.Since = now
	}
	w.quiet.Text = fmt.Sprintf("changed no file in %d minutes and %d tool calls", int(now.Sub(w.from).Minutes()), w.quietCalls)
}

// LookFailed answers a look when the code could not be read: nothing is said.
func (w *Watch) LookFailed(look int, now time.Time) {
	if look == w.looking {
		w.changed(now)
		w.compared = false
	}
}

// Signal is the fact worth a word now; ok is false for none.
func (w *Watch) Signal() (Signal, bool) {
	for _, s := range slices.Backward(w.streaks) {
		if s.count >= Repeats && w.calls-s.at <= forget {
			return Signal{Text: s.text(), Since: s.since}, true
		}
	}
	return w.quiet, w.quiet.Text != ""
}

func (s streak) text() string {
	verb := "did"
	if s.kind == as.ToolExecute {
		verb = "ran"
	}
	n := fmt.Sprintf("%s %s %d times", verb, s.label, s.count)
	switch failed := s.last.failed; {
	case len(failed) == 1:
		return fmt.Sprintf("%s: %s failed the same way each time", n, short(failed[0]))
	case len(failed) > 1:
		return fmt.Sprintf("%s: %s and %d more failed the same way each time", n, short(failed[0]), len(failed)-1)
	case s.last.lasting:
		return n + ": it failed the same way each time"
	}
	return n + " with the same result"
}
