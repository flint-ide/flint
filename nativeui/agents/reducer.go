package agents

import (
	"strings"

	as "flint/internal/agentsession"
)

// The chat transcript built from a session's events: a port of
// lib/agentReducer.ts. The web UI keeps the transcript immutable (React);
// here it is a mutable model owned by the UI goroutine, so a streamed token
// appends to one item instead of copying the transcript.

// ItemType is the kind of a transcript item (ChatItem['type']).
type ItemType uint8

const (
	ItemUser ItemType = iota + 1
	ItemAssistant
	ItemThought
	ItemTool
	ItemPermission
	ItemError
	ItemEnd
)

// Item is one entry of a chat transcript.
type Item struct {
	Type ItemType
	// text of user, assistant, thought and error items; appended to while
	// streaming.
	text strings.Builder
	// Version counts the changes of the item, so views redo only what changed.
	Version int

	// user
	Attachments []as.Attachment
	From        string // who sent it, when another agent did
	// tool
	Call as.ToolCall
	// permission
	Request as.PermissionRequest
	Answer  string // the option chosen; "" when none
	Settled bool
	// end
	StopReason string
	Usage      *as.Usage
}

// Text is the item's text.
func (it *Item) Text() string { return it.text.String() }

func newText(t ItemType, text string) *Item {
	it := &Item{Type: t}
	it.text.WriteString(text)
	return it
}

// Totals is the usage summed over a chat's turns; the context is the latest
// turn's fill (UsageTotals).
type Totals struct {
	InputTokens, OutputTokens  int
	CostUSD                    float64
	ContextTokens, ContextWind int
}

// Add folds one turn's usage into t (addUsage).
func (t Totals) Add(u as.Usage) Totals {
	t.InputTokens += u.InputTokens
	t.OutputTokens += u.OutputTokens
	t.CostUSD += u.CostUSD
	// A turn that did not report its context keeps the previous reading.
	if u.ContextTokens != 0 {
		t.ContextTokens = u.ContextTokens
	}
	if u.ContextWindow != 0 {
		t.ContextWind = u.ContextWindow
	}
	return t
}

// Chat is a chat's transcript and state (ChatState).
type Chat struct {
	Items []*Item
	Plan  []as.PlanEntry
	Busy  bool
	// usage of the turn in progress (becomes the end item's usage).
	usage  *as.Usage
	Totals Totals
	// Version counts every change, for views and the Agents panel.
	Version int
}

// StoppedToolStatus is given to tool calls a turn left unfinished.
const StoppedToolStatus = "cancelled"

// AddUserMessage appends the user's message and marks the chat busy (before
// the agent's turn_start arrives).
func (c *Chat) AddUserMessage(text string, attachments []as.Attachment) {
	it := newText(ItemUser, text)
	it.Attachments = attachments
	c.Items = append(c.Items, it)
	c.Busy = true
	c.Version++
}

// AddError appends one of Flint's lines (an error, a notice).
func (c *Chat) AddError(text string) {
	c.Items = append(c.Items, newText(ItemError, text))
	c.Version++
}

// OriginLabel names a message's sender: the agent, and its role when it has
// one.
func OriginLabel(o as.Origin) string {
	if o.Role != "" {
		return o.Agent + " (" + o.Role + ")"
	}
	return o.Agent
}

// Apply applies one event (applyEvent); it reports whether anything changed.
func (c *Chat) Apply(e as.Event) bool {
	changed := c.apply(e)
	if changed {
		c.Version++
	}
	return changed
}

func (c *Chat) apply(e as.Event) bool {
	switch e.Kind {
	case as.KindMessageChunk:
		return c.appendText(ItemAssistant, e.Text)
	case as.KindThoughtChunk:
		return c.appendText(ItemThought, e.Text)
	case as.KindUserMessage:
		// Our own messages are already in the transcript; only another
		// chat's message (it has an origin) is news.
		if e.Origin == nil {
			return false
		}
		it := newText(ItemUser, e.Text)
		it.From = OriginLabel(*e.Origin)
		c.Items = append(c.Items, it)
		return true
	case as.KindTurnStart:
		if c.Busy {
			return false
		}
		c.Busy = true
		return true
	case as.KindToolCall, as.KindToolCallUpdate:
		if e.ToolCall == nil {
			return false
		}
		c.upsertTool(*e.ToolCall)
		return true
	case as.KindPlan:
		c.Plan = e.Plan
		return true
	case as.KindPermission:
		if e.Permission == nil {
			return false
		}
		c.Items = append(c.Items, &Item{Type: ItemPermission, Request: *e.Permission})
		return true
	case as.KindPermissionSettled:
		for _, it := range c.Items {
			if it.Type == ItemPermission && it.Request.ID == e.RequestID && !it.Settled {
				it.Settled = true
				it.Version++
			}
		}
		return true
	case as.KindUsage:
		if e.Usage == nil {
			return false
		}
		u := *e.Usage
		c.usage = &u
		c.Totals = c.Totals.Add(u)
		return true
	case as.KindNotice, as.KindError:
		text := e.Text
		if text == "" {
			text = "Unknown error"
		}
		c.Items = append(c.Items, newText(ItemError, text))
		return true
	case as.KindTurnEnd:
		stop := e.StopReason
		if stop == "" {
			stop = "end_turn"
		}
		c.Items = append(c.Items, &Item{Type: ItemEnd, StopReason: stop, Usage: c.usage})
		c.Busy, c.usage = false, nil
		// A cancelled or failed turn leaves no request answerable and no
		// tool running.
		if stop != "end_turn" {
			c.Settle()
		}
		return true
	}
	return false
}

// AnswerPermission records the user's answer before the agent confirms it.
func (c *Chat) AnswerPermission(requestID, optionName string) {
	for _, it := range c.Items {
		if it.Type == ItemPermission && it.Request.ID == requestID {
			it.Answer, it.Settled = optionName, true
			it.Version++
		}
	}
	c.Version++
}

func (c *Chat) appendText(t ItemType, text string) bool {
	if text == "" {
		return false
	}
	if n := len(c.Items); n > 0 && c.Items[n-1].Type == t {
		last := c.Items[n-1]
		last.text.WriteString(text)
		last.Version++
		return true
	}
	c.Items = append(c.Items, newText(t, text))
	return true
}

// upsertTool merges a tool call or update into the entry with the same id;
// updates carry only what changed, so empty fields keep earlier values.
func (c *Chat) upsertTool(call as.ToolCall) {
	for i := len(c.Items) - 1; i >= 0; i-- {
		it := c.Items[i]
		if it.Type != ItemTool || it.Call.ID != call.ID {
			continue
		}
		p := &it.Call
		if call.Title != "" {
			p.Title = call.Title
		}
		if call.Kind != "" {
			p.Kind = call.Kind
		}
		if call.Status != "" {
			p.Status = call.Status
		}
		if len(call.Paths) > 0 {
			p.Paths = call.Paths
		}
		if call.Input != "" {
			p.Input = call.Input
		}
		if call.Output != "" {
			p.Output = call.Output
		}
		if len(call.Diffs) > 0 {
			p.Diffs = call.Diffs
		}
		it.Version++
		return
	}
	c.Items = append(c.Items, &Item{Type: ItemTool, Call: call})
}

// Settle closes what an ended turn left open: unanswered questions expire and
// tool calls still pending or running are marked stopped (settleItems).
func (c *Chat) Settle() {
	for _, it := range c.Items {
		switch {
		case it.Type == ItemPermission && !it.Settled:
			it.Settled = true
			it.Version++
		case it.Type == ItemTool && toolRunning(it.Call.Status):
			it.Call.Status = StoppedToolStatus
			it.Version++
		}
	}
}

// toolRunning: a missing status renders as pending, so it counts as running.
func toolRunning(status string) bool {
	return status == "" || status == "pending" || status == "in_progress"
}

// EditedFiles are the files edited during the conversation, for the "changed
// files" summary (editedFiles).
func (c *Chat) EditedFiles() []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, it := range c.Items {
		if it.Type != ItemTool || it.Call.Status == "failed" {
			continue
		}
		for _, d := range it.Call.Diffs {
			add(d.Path)
		}
		if it.Call.Kind == "edit" {
			for _, p := range it.Call.Paths {
				add(p)
			}
		}
	}
	return out
}

// HasOpenQuestion: a permission request is waiting for an answer.
func (c *Chat) HasOpenQuestion() bool {
	for _, it := range c.Items {
		if it.Type == ItemPermission && !it.Settled {
			return true
		}
	}
	return false
}

// lastEnd is the last turn end, or nil.
func (c *Chat) lastEnd() *Item {
	for i := len(c.Items) - 1; i >= 0; i-- {
		if c.Items[i].Type == ItemEnd {
			return c.Items[i]
		}
	}
	return nil
}
