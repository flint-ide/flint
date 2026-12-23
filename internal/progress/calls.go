// Package progress follows what an agent does in a turn, one finished tool
// call at a time, to state facts about it: the same command gives the same
// result again and again, nothing changed for long, how its test runs went
// (docs/design/limits-and-progress.md). It is pure: it reads no file, runs
// nothing and has no clock; time comes with every call.
package progress

import (
	"slices"

	as "flint/internal/agentsession"
)

// maxOpen bounds the calls that started and did not end.
const maxOpen = 256

// Call is a tool call that ended.
type Call struct {
	Kind, Title, Input, Output string
	Failed                     bool
}

// edits reports whether c changed files.
func (c Call) edits() bool {
	return !c.Failed && (c.Kind == as.ToolEdit || c.Kind == as.ToolDelete || c.Kind == as.ToolMove)
}

// Calls joins a call's start with its updates: a result often comes with the
// call's id only.
type Calls struct {
	open  map[string]Call
	order []string // ids of open, oldest first
}

// Observe takes a tool_call or tool_call_update event's call and returns the
// whole call when this ends it. An update of a running command's output (one
// per piece of output) costs nothing.
func (c *Calls) Observe(t *as.ToolCall) (Call, bool) {
	ended := t.Status == as.StatusCompleted || t.Status == as.StatusFailed
	call, known := c.open[t.ID]
	if known && !ended && t.Title == "" && t.Input == "" {
		return Call{}, false
	}
	for _, f := range []struct {
		to   *string
		from string
	}{{&call.Kind, t.Kind}, {&call.Title, t.Title}, {&call.Input, t.Input}} {
		if f.from != "" {
			*f.to = f.from
		}
	}
	if ended {
		delete(c.open, t.ID)
		c.order = slices.DeleteFunc(c.order, func(id string) bool { return id == t.ID })
		call.Output, call.Failed = t.Output, t.Status == as.StatusFailed
		return call, call.Title != ""
	}
	if !known {
		if len(c.order) == maxOpen {
			delete(c.open, c.order[0])
			c.order = c.order[1:]
		}
		c.order = append(c.order, t.ID)
	}
	if c.open == nil {
		c.open = map[string]Call{}
	}
	c.open[t.ID] = call
	return Call{}, false
}
