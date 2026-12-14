package session

import (
	"encoding/json"
	"unicode/utf16"

	as "flint/internal/agentsession"
)

// A saved agent chat (lib/sessionSnapshot.ts SavedChat and the transcript
// of lib/agentReducer.ts ChatState), in the web UI's JSON.

// ChatTab: a chat tab; Settled when it was hidden until the agent needs the
// user.
type ChatTab struct {
	Kind    string    `json:"kind"`
	Title   string    `json:"title"`
	Chat    SavedChat `json:"chat"`
	Settled bool      `json:"settled,omitempty"`
}

// The values of SavedChat.Shortened.
const (
	ShortenedMessages = "messages" // older items were left out
	ShortenedDetails  = "details"  // only long text and diffs were cut
)

// SavedChat is a chat as kept in a snapshot.
type SavedChat struct {
	ID    string `json:"id"`
	Agent string `json:"agent"`
	// Engine is absent in chats saved before agent definitions.
	Engine    string    `json:"engine,omitempty"`
	Cwd       string    `json:"cwd"`
	Model     string    `json:"model,omitempty"`
	Chat      ChatState `json:"chat"`
	Draft     string    `json:"draft"`
	Shortened string    `json:"shortened,omitempty"`
}

// ChatState is a transcript (ChatState).
type ChatState struct {
	Items  []ChatItem     `json:"items"`
	Plan   []as.PlanEntry `json:"plan"`
	Busy   bool           `json:"busy"`
	Usage  *as.Usage      `json:"usage,omitempty"`
	Totals *ChatTotals    `json:"totals,omitempty"`
}

// ChatTotals is UsageTotals.
type ChatTotals struct {
	InputTokens   int     `json:"inputTokens"`
	OutputTokens  int     `json:"outputTokens"`
	CostUSD       float64 `json:"costUsd"`
	ContextTokens int     `json:"contextTokens"`
	ContextWindow int     `json:"contextWindow"`
}

// ChatItem is one transcript item (ChatItem); Type says which fields count.
type ChatItem struct {
	// Type: user, assistant, thought, tool, permission, error or end.
	Type        string
	Text        string          // user, assistant, thought, error
	Attachments []as.Attachment // user
	From        string          // user, when another agent sent it
	Call        as.ToolCall     // tool
	Request     as.PermissionRequest
	Answer      *string // permission: the option chosen, nil for none
	Settled     bool    // permission
	StopReason  string  // end
	Usage       *as.Usage
}

type chatItemJSON struct {
	Type        string               `json:"type"`
	Text        string               `json:"text"`
	Attachments []as.Attachment      `json:"attachments"`
	From        string               `json:"from"`
	Call        as.ToolCall          `json:"call"`
	Request     as.PermissionRequest `json:"request"`
	Answer      *string              `json:"answer"`
	Settled     bool                 `json:"settled"`
	StopReason  string               `json:"stopReason"`
	Usage       *as.Usage            `json:"usage"`
}

// UnmarshalJSON reads any item; unknown types are kept with their type.
func (it *ChatItem) UnmarshalJSON(b []byte) error {
	var j chatItemJSON
	if err := json.Unmarshal(b, &j); err != nil {
		return err
	}
	*it = ChatItem{Type: j.Type, Text: j.Text, Attachments: j.Attachments, From: j.From, Call: j.Call, Request: j.Request,
		Answer: j.Answer, Settled: j.Settled, StopReason: j.StopReason, Usage: j.Usage}
	return nil
}

// MarshalJSON writes the fields of the item's type only, as the web UI does.
func (it ChatItem) MarshalJSON() ([]byte, error) {
	switch it.Type {
	case "user":
		atts := it.Attachments
		if atts == nil {
			atts = []as.Attachment{}
		}
		return json.Marshal(struct {
			Type        string          `json:"type"`
			Text        string          `json:"text"`
			Attachments []as.Attachment `json:"attachments"`
			From        string          `json:"from,omitempty"`
		}{it.Type, it.Text, atts, it.From})
	case "tool":
		return json.Marshal(struct {
			Type string      `json:"type"`
			Call as.ToolCall `json:"call"`
		}{it.Type, it.Call})
	case "permission":
		req := it.Request
		if req.Options == nil {
			req.Options = []as.PermissionOption{}
		}
		return json.Marshal(struct {
			Type    string               `json:"type"`
			Request as.PermissionRequest `json:"request"`
			Answer  *string              `json:"answer"`
			Settled bool                 `json:"settled"`
		}{it.Type, req, it.Answer, it.Settled})
	case "end":
		return json.Marshal(struct {
			Type       string    `json:"type"`
			StopReason string    `json:"stopReason"`
			Usage      *as.Usage `json:"usage,omitempty"`
		}{it.Type, it.StopReason, it.Usage})
	}
	return json.Marshal(struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}{it.Type, it.Text})
}

// MarshalJSON writes items and plan as arrays, never null.
func (c ChatState) MarshalJSON() ([]byte, error) {
	type plain ChatState
	p := plain(c)
	if p.Items == nil {
		p.Items = []ChatItem{}
	}
	if p.Plan == nil {
		p.Plan = []as.PlanEntry{}
	}
	return json.Marshal(p)
}

// The limits of trimChat and fitSnapshot.
const (
	chatItems = 200
	textLimit = 8_000
	diffLimit = 40_000
)

// TrimChat keeps a transcript small for saving (trimChat): recent items
// only, long tool input and output cut, big diffs dropped, not busy.
func TrimChat(c ChatState) ChatState {
	c.Busy = false
	if len(c.Items) > chatItems {
		c.Items = c.Items[len(c.Items)-chatItems:]
	}
	items := make([]ChatItem, len(c.Items))
	trim := func(call as.ToolCall) as.ToolCall {
		call.Input, _ = cutText(call.Input, textLimit)
		call.Output, _ = cutText(call.Output, textLimit)
		if call.Diffs != nil {
			var keep []as.Diff
			for _, d := range call.Diffs {
				if utf16Len(d.OldText)+utf16Len(d.NewText) <= diffLimit {
					keep = append(keep, d)
				}
			}
			call.Diffs = keep
		}
		return call
	}
	for i, it := range c.Items {
		switch it.Type {
		case "tool":
			it.Call = trim(it.Call)
		case "permission":
			it.Request.ToolCall = trim(it.Request.ToolCall)
		}
		items[i] = it
	}
	c.Items = items
	return c
}

// levels are fitSnapshot's LEVELS: items kept and the text length.
var levels = [3]struct{ items, text int }{{50, 2_000}, {10, 500}, {0, 0}}

// ChatLevels is the number of levels ChatAtLevel knows.
const ChatLevels = len(levels)

// ChatAtLevel is c with its transcript shortened to level (0–2: older items
// left out, long text cut, diffs dropped) (chatAtLevel); changed is false
// when nothing was.
func ChatAtLevel(c ChatState, level int) (out ChatState, changed bool) {
	keep, text := levels[level].items, levels[level].text
	cut := func(s string) string { s, _ = cutText(s, text); return s }
	call := func(c as.ToolCall) as.ToolCall {
		c.Input, c.Output, c.Diffs = cut(c.Input), cut(c.Output), nil
		return c
	}
	short := func(s string) bool { return utf16Len(s) <= text }
	callShort := func(c as.ToolCall) bool { return short(c.Input) && short(c.Output) && len(c.Diffs) == 0 }
	var items []ChatItem
	if keep > 0 {
		from := max(0, len(c.Items)-keep)
		items = make([]ChatItem, 0, len(c.Items)-from)
		for _, it := range c.Items[from:] {
			switch it.Type {
			case "user":
				same := short(it.Text)
				for _, a := range it.Attachments {
					same = same && short(a.Text)
				}
				if !same {
					changed = true
					it.Text = cut(it.Text)
					atts := make([]as.Attachment, len(it.Attachments))
					for i, a := range it.Attachments {
						a.Text = cut(a.Text)
						atts[i] = a
					}
					it.Attachments = atts
				}
			case "assistant", "thought", "error":
				if !short(it.Text) {
					changed = true
					it.Text = cut(it.Text)
				}
			case "tool":
				if !callShort(it.Call) {
					changed = true
					it.Call = call(it.Call)
				}
			case "permission":
				if !callShort(it.Request.ToolCall) {
					changed = true
					it.Request.ToolCall = call(it.Request.ToolCall)
				}
			}
			items = append(items, it)
		}
	}
	if len(items) != len(c.Items) {
		changed = true
	}
	if !changed {
		return c, false
	}
	c.Items = items
	return c, true
}

// cutText is s cut to n UTF-16 units with "\n…" after (the web UI counts
// string length in UTF-16 units); a surrogate pair is never split.
func cutText(s string, n int) (string, bool) {
	if utf16Len(s) <= n {
		return s, false
	}
	units := 0
	for i, r := range s {
		w := utf16.RuneLen(r)
		if w < 0 {
			w = 1
		}
		if units+w > n {
			return s[:i] + "\n…", true
		}
		units += w
	}
	return s, false
}
