package agentsession

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"time"
)

// Open permission questions (docs/design/unattended-runs.md, "Questions that
// stay"). A permission request shown to the user is an event sent once; a
// page that opens later, the run tab and the command line would never see
// it. So the manager keeps every request it shows until it is answered, the
// driver settles it, its turn ends or its chat stops, and lists them.

// Bounds of the open questions: agents ask one at a time in practice.
const (
	maxQuestionsPerChat = 32
	maxQuestions        = 256
)

// Question is a permission request that waits for the user.
type Question struct {
	SessionID string            `json:"sessionId"`
	Agent     string            `json:"agent"`
	Cwd       string            `json:"cwd"`
	Reviewer  bool              `json:"reviewer"`
	Request   PermissionRequest `json:"request"` // as shown (withheld options taken out)
	Since     int64             `json:"since"`   // unix milliseconds
}

type openQuestion struct {
	q    Question
	n    uint64        // insertion order, for "oldest first" within a millisecond
	gone chan struct{} // closed when it leaves the list
}

// SetQuestionsHook installs fn, called (without the manager's lock) after
// every change of the open questions.
func (m *Manager) SetQuestionsHook(fn func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.questionsHook = fn
}

// ask records e's request as an open question of s, then shows it.
func (m *Manager) ask(s *managed, e Event) {
	if e.Kind == KindPermission && e.Permission != nil {
		m.mu.Lock()
		if s.open == nil {
			s.open = map[string]*openQuestion{}
		}
		if old := s.open[e.Permission.ID]; old != nil {
			close(old.gone)
		}
		m.questionSeq++
		s.open[e.Permission.ID] = &openQuestion{
			q: Question{
				SessionID: e.SessionID, Agent: s.agent, Cwd: s.cwd, Reviewer: s.reviewer,
				Request: clonePermission(*e.Permission), Since: time.Now().UnixMilli(),
			},
			n: m.questionSeq, gone: make(chan struct{}),
		}
		m.boundQuestions(s)
		hook := m.questionsHook
		m.mu.Unlock()
		if hook != nil {
			hook()
		}
	}
	m.emit(e)
}

func clonePermission(p PermissionRequest) PermissionRequest {
	p.Options = slices.Clone(p.Options)
	p.ToolCall.Paths = slices.Clone(p.ToolCall.Paths)
	p.FlintArgs = nil
	return p
}

// boundQuestions drops the oldest questions past the bounds. Called with
// m.mu held.
func (m *Manager) boundQuestions(s *managed) {
	for len(s.open) > maxQuestionsPerChat {
		dropOldest(s)
	}
	chats := slices.Collect(maps.Values(m.sessions))
	if !slices.Contains(chats, s) {
		chats = append(chats, s) // a request while the chat starts
	}
	for {
		total := 0
		var oldest *managed
		var oldestN uint64
		for _, c := range chats {
			total += len(c.open)
			for _, q := range c.open {
				if oldest == nil || q.n < oldestN {
					oldest, oldestN = c, q.n
				}
			}
		}
		if total <= maxQuestions || oldest == nil {
			return
		}
		dropOldest(oldest)
	}
}

func dropOldest(s *managed) {
	var id string
	var n uint64
	for rid, q := range s.open {
		if id == "" || q.n < n {
			id, n = rid, q.n
		}
	}
	if id != "" {
		close(s.open[id].gone)
		delete(s.open, id)
	}
}

// forget removes open questions of s: the one with requestID, or all of
// them for "".
func (m *Manager) forget(s *managed, requestID string) {
	m.mu.Lock()
	changed := false
	for rid, q := range s.open {
		if requestID == "" || rid == requestID {
			close(q.gone)
			delete(s.open, rid)
			changed = true
		}
	}
	hook := m.questionsHook
	m.mu.Unlock()
	if changed && hook != nil {
		hook()
	}
}

// Questions lists the open questions of every chat, oldest first.
func (m *Manager) Questions() []Question {
	m.mu.Lock()
	defer m.mu.Unlock()
	var all []*openQuestion
	for _, s := range m.sessions {
		for _, q := range s.open {
			all = append(all, q)
		}
	}
	slices.SortFunc(all, func(a, b *openQuestion) int { return cmp.Compare(a.n, b.n) })
	out := make([]Question, len(all))
	for i, q := range all {
		out[i] = q.q
		out[i].Request = clonePermission(q.q.Request)
	}
	return out
}

// Question returns the open question requestID of chat sessionID.
func (m *Manager) Question(sessionID, requestID string) (Question, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.sessions[sessionID]; s != nil {
		if q := s.open[requestID]; q != nil {
			out := q.q
			out.Request = clonePermission(q.q.Request)
			return out, true
		}
	}
	return Question{}, false
}

// WaitQuestion returns when the open question requestID of chat sessionID
// is gone (answered, settled, its turn ended, its chat stopped) or ctx
// ends; at once when there is no such question.
func (m *Manager) WaitQuestion(ctx context.Context, sessionID, requestID string) {
	m.mu.Lock()
	var gone chan struct{}
	if s := m.sessions[sessionID]; s != nil {
		if q := s.open[requestID]; q != nil {
			gone = q.gone
		}
	}
	m.mu.Unlock()
	if gone == nil {
		return
	}
	select {
	case <-gone:
	case <-ctx.Done():
	}
}

// Answer answers the open question requestID of chat sessionID, for the
// command line: allow picks its one-time allow (never "always allow"), deny
// its reject option, or cancels the turn when it has none. It goes through
// Respond, so a withheld option stays refused and an acting Flint tool's
// approval reaches the gate as from the chat.
func (m *Manager) Answer(sessionID, requestID string, allow bool) error {
	q, ok := m.Question(sessionID, requestID)
	if !ok {
		return fmt.Errorf("no open question %s in chat %s", requestID, sessionID)
	}
	if allow {
		opt, ok := optionOf(q.Request, AllowOnce)
		if !ok {
			return fmt.Errorf("this request offers no one-time allow: answer it in the chat")
		}
		return m.Respond(sessionID, requestID, opt)
	}
	if opt, ok := optionOf(q.Request, RejectOnce, RejectAlways); ok {
		return m.Respond(sessionID, requestID, opt)
	}
	s, err := m.get(sessionID)
	if err != nil {
		return err
	}
	m.forget(s, requestID)
	return m.Cancel(sessionID)
}
