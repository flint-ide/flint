package main

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/git"
	"flint/internal/progress"
)

// Following what the agents do (docs/design/limits-and-progress.md): each
// chat's running turn has a progress.Watch, which states a fact when the
// agent may be stuck. Flint shows it and never acts on it.

// eventChatStuck tells the pages that the facts changed; it carries nothing:
// they ask AgentChatAPI.Stuck.
const eventChatStuck = "chat:stuck"

// lookTimeout bounds reading the code's state for a watch.
const lookTimeout = 30 * time.Second

// StuckChat is a chat whose agent may be stuck.
type StuckChat struct {
	SessionID string `json:"sessionId"`
	// Tasks are the agent tasks the chat works for.
	Tasks []string `json:"tasks"`
	// Text is the fact, after the agent's name or alone: "ran `go test ./x`
	// 6 times with the same result".
	Text string `json:"text"`
	// Since tells one episode from the next (unix milliseconds).
	Since int64 `json:"since"`
}

// turnWatch is a chat's running turn.
type turnWatch struct {
	calls progress.Calls
	off   bool // noticeStuck: the watch gets nothing
	watch progress.Watch
	shown progress.Signal
	// code is the state of the code at the last look.
	code git.WorkState
	cwd  string
}

// turnWatches are the turns that run now.
type turnWatches struct {
	mu    sync.Mutex
	turns map[string]*turnWatch
}

// observeProgress follows the chat's turn. It runs on the event goroutine:
// only a call that ended costs something.
func (a *App) observeProgress(e as.Event) {
	switch e.Kind {
	case as.KindTurnStart:
		if c, ok := a.usageChats.get(e.SessionID); ok {
			a.watches.start(e.SessionID, &turnWatch{cwd: c.cwd, off: !a.currentSettings().NoticeStuck, watch: progress.Watch{
				// A chat in several worktrees at once may change another one.
				ChangesCode: c.edits && len(a.tasksByFolder(c.cwd)) == 1,
			}})
			if l := a.away.Get(e.SessionID); l != nil {
				l.Read(a.ctx, a.chatFolders(c.cwd))
			}
		}
	case as.KindTurnEnd:
		a.endWatch(e.SessionID)
		if l := a.away.Get(e.SessionID); l != nil {
			l.TurnEnded()
		}
	case as.KindToolCall, as.KindToolCallUpdate:
		if e.ToolCall == nil {
			return
		}
		c, look, changed := a.watches.call(e.SessionID, e.ToolCall, time.Now())
		if c == nil {
			return
		}
		if l := a.away.Get(e.SessionID); l != nil {
			l.Called(*c)
		}
		if look != nil {
			go look(a)
		}
		if changed {
			a.emit(eventChatStuck)
		}
	}
}

// endWatch forgets the chat's turn.
func (a *App) endWatch(session string) {
	if a.watches.end(session) {
		a.emit(eventChatStuck)
	}
}

func (w *turnWatches) start(session string, t *turnWatch) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.turns == nil {
		w.turns = map[string]*turnWatch{}
	}
	w.turns[session] = t
}

// end reports whether something was shown.
func (w *turnWatches) end(session string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	t := w.turns[session]
	delete(w.turns, session)
	return t != nil && t.shown.Text != ""
}

// call takes a tool call of the turn and returns the whole call when it ended,
// nil until then. look reads the code for the watch, nil when it need not;
// changed: what is shown is another fact now.
func (w *turnWatches) call(session string, tc *as.ToolCall, now time.Time) (ended *progress.Call, look func(*App), changed bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	t := w.turns[session]
	if t == nil {
		return nil, nil, false
	}
	c, ok := t.calls.Observe(tc)
	if !ok {
		return nil, nil, false
	}
	if t.off {
		return &c, nil, false
	}
	if id := t.watch.Ended(c, now); id > 0 {
		look = func(a *App) { a.lookAtCode(t, id) }
	}
	return &c, look, t.show()
}

// show takes over the watch's fact and reports whether it is another one.
func (t *turnWatch) show() bool {
	s, _ := t.watch.Signal()
	changed := s != t.shown
	t.shown = s
	return changed
}

// lookAtCode answers a watch that asked for the state of the code.
func (a *App) lookAtCode(t *turnWatch, id int) {
	ctx, cancel := context.WithTimeout(a.ctx, lookTimeout)
	defer cancel()
	var code git.WorkState
	repo, err := git.Open(ctx, t.cwd)
	if err == nil {
		code, err = repo.WorkState(ctx, false)
	}
	a.watches.mu.Lock()
	if err != nil {
		t.watch.LookFailed(id, time.Now())
	} else {
		t.watch.Looked(id, t.code.Same(code), time.Now())
		t.code = code
	}
	changed := t.show()
	a.watches.mu.Unlock()
	if changed {
		a.emit(eventChatStuck)
	}
}

// stuck lists what the watches say, the oldest first.
func (w *turnWatches) stuck() []StuckChat {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := []StuckChat{}
	for id, t := range w.turns {
		if t.shown.Text != "" {
			out = append(out, StuckChat{SessionID: id, Text: t.shown.Text, Since: t.shown.Since.UnixMilli()})
		}
	}
	slices.SortFunc(out, func(a, b StuckChat) int {
		return cmp.Or(cmp.Compare(a.Since, b.Since), cmp.Compare(a.SessionID, b.SessionID))
	})
	return out
}

// Stuck lists the chats whose agent may be stuck, with what Flint saw.
// Nothing is stopped: the user decides.
func (c *AgentChatAPI) Stuck() []StuckChat {
	if !c.app.currentSettings().NoticeStuck {
		return []StuckChat{} // switched off during a turn
	}
	out := c.app.watches.stuck()
	for i, s := range out {
		out[i].Tasks = []string{}
		if chat, ok := c.app.usageChats.get(s.SessionID); ok {
			out[i].Tasks = append(out[i].Tasks, c.app.tasksByFolder(chat.cwd)...)
		}
	}
	return out
}

// stuckText is the fact about one chat, "" for none.
func (a *App) stuckText(chat string) string {
	for _, s := range (&AgentChatAPI{app: a}).Stuck() {
		if s.SessionID == chat {
			return s.Text
		}
	}
	return ""
}

// ChatStuck is what Flint saw that may mean the chat's agent is stuck.
func (h featureHost) ChatStuck(chat string) string { return h.a.stuckText(chat) }
