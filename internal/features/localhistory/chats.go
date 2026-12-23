package localhistory

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"flint/internal/agentsession"
	"flint/internal/feature"
	"flint/internal/filehistory"
	"flint/internal/pathcmp"
)

const (
	// editGrace is how long after an agent's edit ended a change of its
	// file is still that edit: the watcher and the agent's event race.
	editGrace = 5 * time.Second
	// maxEdits bounds the edits kept of one chat.
	maxEdits = 200
)

// chats follows what the agent chats do, from Flint's own events: which are
// working and which files their edit tools wrote.
type chats struct {
	byID map[string]*chat
	now  func() time.Time
}

type chat struct {
	cause filehistory.Cause // Agent, with the chat, its agent and task
	cwd   string
	busy  bool
	// ended is when the last turn ended.
	ended time.Time
	edits []*edit
}

// edit is one call of an editing tool.
type edit struct {
	id      string
	kind    string // agentsession's: edit, delete, move
	paths   []string
	diffs   []agentsession.Diff // what it wrote, whole or in part
	started time.Time
	done    time.Time // zero while it runs
	failed  bool
}

// observe takes one event of a chat.
func (c *chats) observe(e feature.ChatEvent) {
	ch := c.byID[e.Chat]
	if ch == nil {
		if e.Event.Kind == agentsession.KindTurnEnd {
			return
		}
		ch = &chat{}
		c.byID[e.Chat] = ch
	}
	ch.cwd = e.Cwd
	ch.cause = filehistory.Cause{Kind: filehistory.Agent, Chat: e.Chat, Agent: e.Agent}
	if len(e.Tasks) > 0 {
		ch.cause.Task, ch.cause.Title = e.Tasks[0].ID, e.Tasks[0].Title
	}
	now := c.now()
	switch e.Event.Kind {
	case agentsession.KindTurnStart:
		ch.busy = true
	case agentsession.KindTurnEnd:
		ch.busy, ch.ended = false, now
	case agentsession.KindToolCall, agentsession.KindToolCallUpdate:
		// Outside a turn a tool call is a resumed chat's replayed history.
		if e.Event.ToolCall != nil && ch.busy {
			ch.tool(*e.Event.ToolCall, now)
		}
	}
	// Edits and chats that ended a while ago say nothing about later changes.
	ch.edits = slices.DeleteFunc(ch.edits, func(e *edit) bool { return !e.done.IsZero() && now.Sub(e.done) > time.Minute })
	for id, other := range c.byID {
		if !other.busy && !other.ended.IsZero() && now.Sub(other.ended) > time.Minute {
			delete(c.byID, id)
		}
	}
}

// tool merges a tool call or an update of one: updates carry the id and
// what changed.
func (ch *chat) tool(t agentsession.ToolCall, now time.Time) {
	i := slices.IndexFunc(ch.edits, func(e *edit) bool { return e.id == t.ID })
	if i < 0 {
		if t.Kind != "edit" && t.Kind != "delete" && t.Kind != "move" {
			return
		}
		if len(ch.edits) >= maxEdits {
			ch.edits = slices.Delete(ch.edits, 0, 1)
		}
		ch.edits = append(ch.edits, &edit{id: t.ID, started: now})
		i = len(ch.edits) - 1
	}
	e := ch.edits[i]
	if t.Kind != "" {
		e.kind = t.Kind
	}
	paths := slices.Clone(t.Paths)
	for _, d := range t.Diffs {
		paths = append(paths, d.Path)
	}
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			p = filepath.Join(ch.cwd, p)
		}
		if p = realPath(filepath.Clean(p)); !slices.Contains(e.paths, p) {
			e.paths = append(e.paths, p)
		}
	}
	if len(t.Diffs) > 0 {
		e.diffs = t.Diffs
	}
	switch t.Status {
	case agentsession.StatusCompleted:
		e.done = now
	case agentsession.StatusFailed:
		e.done, e.failed = now, true
	}
}

// author is the chat whose edit made the change of the file real, seen at
// at, ok false when none is known to have: an edit call that names the file,
// ran then, and wrote text the file now holds (data; nil when it is gone).
func (c *chats) author(real string, data []byte, at time.Time) (filehistory.Cause, bool) {
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	var best *edit
	var cause filehistory.Cause
	for _, ch := range c.byID {
		for _, e := range ch.edits {
			switch {
			case e.failed, e.started.After(at.Add(time.Second)), !e.done.IsZero() && at.Sub(e.done) > editGrace:
				continue
			case !slices.ContainsFunc(e.paths, func(p string) bool { return pathcmp.Same(p, real) }):
				continue
			case !e.wrote(data):
				continue
			}
			if best == nil || e.started.After(best.started) {
				best, cause = e, ch.cause
			}
		}
	}
	return cause, best != nil
}

// wrote reports whether the file's text (nil: it is gone) is what the call
// leaves.
func (e *edit) wrote(data []byte) bool {
	if data == nil {
		return e.kind == "delete" || e.kind == "move"
	}
	holds := func(t string) bool { return bytes.Contains(data, []byte(strings.ReplaceAll(t, "\r\n", "\n"))) }
	return slices.ContainsFunc(e.diffs, func(d agentsession.Diff) bool {
		if strings.TrimSpace(d.NewText) != "" {
			return holds(d.NewText)
		}
		return strings.TrimSpace(d.OldText) != "" && !holds(d.OldText) // it only took text out
	})
}

// working is the one chat whose turn was running in a folder above the file
// real at at; ok is false when there was none, or more than one.
func (c *chats) working(real string, at time.Time) (filehistory.Cause, bool) {
	var found []filehistory.Cause
	for _, ch := range c.byID {
		if (ch.busy || !ch.ended.IsZero() && at.Before(ch.ended)) && ch.cwd != "" && inFolder(ch.cwd, real) {
			found = append(found, ch.cause)
		}
	}
	if len(found) != 1 {
		return filehistory.Cause{}, false
	}
	return found[0], true
}

// inFolder reports whether the resolved path real is in dir.
func inFolder(dir, real string) bool {
	resolved, err := filepath.EvalSymlinks(dir)
	return err == nil && pathcmp.Within(resolved, real)
}
