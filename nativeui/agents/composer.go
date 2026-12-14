package agents

import (
	"fmt"
	"image"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"

	as "flint/internal/agentsession"
	"flint/internal/prompts"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// The chat input's two pickers:
//   - "/" (components/agent/PromptPicker.tsx): typing "/" (then a filter)
//     lists the prompt library; choosing one replaces the draft with the
//     filled-in prompt for the user to review. When nothing matches, or
//     after Esc, Enter sends the text as typed, so the agent's own commands
//     (/compact…) still reach it.
//   - "@" (AgentChat.tsx with ui/src/chat/useMentionPicker.ts): lists the
//     folder's files; picking one attaches it and takes the typed "@query"
//     out of the message.
// Keys: up/down (and Ctrl+N/P) move, Enter and Tab choose, Esc closes.

// popupKey is a key the pickers take.
type popupKey int

const (
	keyNext popupKey = iota
	keyPrev
	keyPick
	keyClose
)

// mentionDebounce is the delay before a mention search runs.
const mentionDebounce = 120 * time.Millisecond

type slashState struct {
	open      bool // the draft is a "/word"
	lib       *PromptLibrary
	loading   bool
	seq       int
	dismissed string // the draft Esc was pressed on
	hasDis    bool
	cursor    int
	query     string
	clicks    []widget.Clickable
}

type mentionState struct {
	token     MentionToken
	open      bool
	key       string // the token's identity: its start and query
	dismissed string
	searched  string // the query the rows are for
	asked     string // the query a search runs or waits for
	items     []FileMention
	err       error
	seq       int
	timer     *time.Timer
	cursor    int
	clicks    []widget.Clickable
}

// promptRoot is the workspace folder a chat's prompts come from ("" for a
// folder outside the workspace).
func (v *chatView) promptRoot() string {
	return shell.RootOf(v.a.s.Workspace().Roots, v.c.info.Cwd)
}

// refreshPopups follows the draft and the caret (each frame); focused is
// whether the input has the keyboard focus.
func (v *chatView) refreshPopups(focused bool) {
	a := v.a
	draft := v.draft()
	// "/"
	sl := &v.slash
	q, open := SlashQuery(draft)
	if q != sl.query {
		sl.cursor = 0
	}
	sl.query = q
	if !open {
		sl.lib, sl.loading = nil, false
		sl.seq++
	} else if !sl.open || (sl.lib == nil && !sl.loading) {
		// Read fresh from disk each time the picker opens, so edited files
		// show up.
		sl.loading = true
		sl.seq++
		seq := sl.seq
		a.LoadPrompts(v.promptRoot(), func(lib PromptLibrary, ok bool) {
			if seq != sl.seq {
				return
			}
			sl.loading = false
			if ok {
				sl.lib = &lib
			}
			a.s.Invalidate()
		})
	}
	sl.open = open
	if sl.hasDis && sl.dismissed != draft {
		sl.hasDis = false
	}

	// "@"
	m := &v.mention
	start, end := v.editor.Selection()
	tok, ok := MentionToken{}, false
	if start == end {
		tok, ok = MentionQueryAt([]rune(draft), start)
	}
	key := ""
	if ok {
		key = fmt.Sprintf("%d\x00%s", tok.Start, tok.Query)
	}
	if m.dismissed != "" && m.dismissed != key {
		m.dismissed = ""
	}
	if key != m.key {
		m.cursor = 0
	}
	m.token, m.key = tok, key
	m.open = ok && focused && m.dismissed != key
	if !m.open {
		if m.asked != "" || m.timer != nil {
			m.stopSearch()
		}
		return
	}
	if q := tok.Query; m.asked != "\x00"+q {
		m.stopSearch()
		m.asked = "\x00" + q
		m.seq++
		seq, root, id := m.seq, v.root(), v.c.info.ID
		m.timer = time.AfterFunc(mentionDebounce, func() {
			a.s.Post(func() {
				if seq != m.seq {
					return
				}
				shell.Go(a.s, func() ([]FileMention, error) {
					found, err := a.b.FindFiles([]string{root}, q, MentionLimit)
					return FileMentionItems(found.Matches, root), err
				}, func(items []FileMention, err error) {
					if seq != m.seq || a.chats[id] == nil {
						return
					}
					if len(items) > MentionRows {
						items = items[:MentionRows]
					}
					m.items, m.err, m.searched, m.timer = items, err, "\x00"+q, nil
					if m.cursor >= len(items) {
						m.cursor = 0
					}
					a.s.Invalidate()
				})
			})
		})
	}
}

func (m *mentionState) stopSearch() {
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
	m.seq++
	m.asked = ""
}

// mentionWaiting: a search is pending (debouncing, running, or its rows
// are for an older query): keys are swallowed and rows can't be picked.
func (v *chatView) mentionWaiting() bool {
	m := &v.mention
	return m.open && m.searched != "\x00"+m.token.Query
}

// slashMatches are the prompts the "/" picker lists now.
func (v *chatView) slashMatches() []prompts.Prompt {
	sl := &v.slash
	if !sl.open || sl.lib == nil {
		return nil
	}
	return MatchPrompts(sl.lib.Prompts, sl.query, v.c.info.Agent, EngineOf(v.c.info.Agent, v.a.defined, v.c.info.Engine))
}

// slashShown: the "/" picker is drawn.
func (v *chatView) slashShown() bool {
	sl := &v.slash
	return sl.open && sl.lib != nil && !sl.hasDis
}

// popupTakesKeys: a picker would use the list keys now.
func (v *chatView) popupTakesKeys() bool {
	return v.mention.open || (v.slashShown() && len(v.slashMatches()) > 0)
}

// onPopupKey gives a key to the pickers, the "@" one first; false when
// neither used it.
func (v *chatView) onPopupKey(k popupKey) bool {
	if m := &v.mention; m.open {
		if k == keyClose {
			m.dismissed = m.key
			m.open = false
			m.stopSearch()
			return true
		}
		if v.mentionWaiting() {
			return true
		}
		if n := len(m.items); n > 0 {
			switch k {
			case keyNext:
				m.cursor = (m.cursor + 1) % n
			case keyPrev:
				m.cursor = (m.cursor - 1 + n) % n
			case keyPick:
				v.pickMention(m.items[min(m.cursor, n-1)])
			}
			return true
		}
	}
	matches := v.slashMatches()
	if !v.slashShown() || len(matches) == 0 {
		return false
	}
	sl := &v.slash
	switch k {
	case keyNext:
		sl.cursor = min(sl.cursor+1, len(matches)-1)
	case keyPrev:
		sl.cursor = max(sl.cursor-1, 0)
	case keyPick:
		v.choosePrompt(matches[min(sl.cursor, len(matches)-1)])
	case keyClose:
		sl.dismissed, sl.hasDis = v.draft(), true
	}
	return true
}

// pickMention attaches the file and takes the typed "@query" out.
func (v *chatView) pickMention(it FileMention) {
	m := &v.mention
	text, caret := RemoveMention([]rune(v.draft()), m.token)
	v.a.Attach(v.c.info.ID, as.Attachment{Path: it.ID})
	v.a.SetDraft(v.c.info.ID, string(text))
	v.editor.SetCaret(caret, caret)
	v.c.reportDraft()
	m.stopSearch()
	m.open = false
}

// choosePrompt fills the draft with a prompt, after its args if it has
// some.
func (v *chatView) choosePrompt(p prompts.Prompt) {
	a, id, root := v.a, v.c.info.ID, v.promptRoot()
	fill := func(args map[string]string) {
		a.ExpandPrompt(root, p, args, func(text string, ok bool) {
			if ok && a.chats[id] != nil {
				a.SetDraft(id, text)
				v.c.reportDraft()
			}
			v.Focus()
		})
	}
	a.choosePrompt(p, fill, v.Focus)
}

// popupKeyFilters are the list keys the input takes while a picker uses
// them.
func (v *chatView) popupKeyFilters() []key.Filter {
	t := &v.editor
	return []key.Filter{{Focus: t, Name: key.NameUpArrow}, {Focus: t, Name: key.NameDownArrow}, {Focus: t, Name: key.NameTab},
		{Focus: t, Name: "N", Required: key.ModCtrl}, {Focus: t, Name: "P", Required: key.ModCtrl}}
}

func popupKeyOf(e key.Event) popupKey {
	switch e.Name {
	case key.NameUpArrow, "P":
		return keyPrev
	case key.NameDownArrow, "N":
		return keyNext
	case key.NameEscape:
		return keyClose
	}
	return keyPick
}

// layoutPopups draws the open picker above the message box.
func (v *chatView) layoutPopups(gtx C) D {
	a := v.a
	if m := &v.mention; m.open {
		if len(m.items) == 0 {
			if v.mentionWaiting() {
				return D{}
			}
			return v.popupBox(gtx, func(gtx C) D { return a.muted(gtx, "No matching files") })
		}
		for len(m.clicks) < len(m.items) {
			m.clicks = append(m.clicks, widget.Clickable{})
		}
		var ws []layout.Widget
		for i, it := range m.items {
			c := &m.clicks[i]
			if c.Clicked(gtx) && !v.mentionWaiting() {
				v.pickMention(it)
				return D{}
			}
			ws = append(ws, v.popupRow(c, i == m.cursor, it.Label, it.Detail, ""))
		}
		return v.popupBox(gtx, func(gtx C) D { return column(gtx, 0, ws...) })
	}
	if !v.slashShown() {
		return D{}
	}
	sl := &v.slash
	matches := v.slashMatches()
	if len(matches) == 0 {
		note := `No prompts yet: run "New Prompt…" from the command palette (` + a.s.FormatKeys("Mod+Shift+P") + ")."
		if sl.query != "" {
			note = "No Flint prompt named /" + sl.query + ": Enter sends it to " + v.c.info.Agent + " as typed."
		}
		return v.popupBox(gtx, func(gtx C) D { return a.wrapped(gtx, note, "--fg-muted", 12) })
	}
	for len(sl.clicks) < len(matches) {
		sl.clicks = append(sl.clicks, widget.Clickable{})
	}
	var ws []layout.Widget
	untrusted := false
	for i, p := range matches {
		c := &sl.clicks[i]
		if c.Clicked(gtx) {
			v.choosePrompt(p)
			return D{}
		}
		untrusted = untrusted || p.Untrusted
		hint := p.Description
		if p.Agent != "" {
			hint = strings.TrimPrefix(hint+" · "+p.Agent+" only", " · ")
		}
		ws = append(ws, v.popupRow(c, i == sl.cursor, "/"+p.Name, hint, SourceLabel(p)))
	}
	note := "↵ fills the draft · Esc sends “" + v.draft() + "” as typed"
	if untrusted {
		note = "Untrusted repository: read its prompts before sending. " + note
	}
	if n := len(sl.lib.Problems); n > 0 {
		note += fmt.Sprintf(" · %d prompt file(s) skipped", n)
	}
	ws = append(ws, func(gtx C) D {
		return layout.Inset{Top: 4, Left: 6}.Layout(gtx, func(gtx C) D { return a.wrapped(gtx, note, "--fg-muted", 12) })
	})
	return v.popupBox(gtx, func(gtx C) D { return column(gtx, 0, ws...) })
}

func (v *chatView) popupBox(gtx C, w layout.Widget) D {
	a := v.a
	return layout.Inset{Left: 8, Right: 8, Top: 4}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return box(gtx, a.kit.C("--bg-raised"), a.kit.C("--border"), 4, w)
	})
}

func (v *chatView) popupRow(c *widget.Clickable, current bool, label, detail, badge string) layout.Widget {
	a := v.a
	return func(gtx C) D {
		return c.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			rec := shell.Record(gtx, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Inset{Top: 3, Bottom: 3, Left: 6, Right: 6}.Layout(gtx, func(gtx C) D {
					return spread(gtx, func(gtx C) D {
						return row(gtx, 8,
							func(gtx C) D { return a.text(gtx, label, "--fg", controls.TextStyle{Size: 13}) },
							func(gtx C) D {
								if detail == "" {
									return D{}
								}
								return a.muted(gtx, detail)
							})
					}, func(gtx C) D {
						if badge == "" {
							return D{}
						}
						col := "--fg-muted"
						if badge == "untrusted repo" {
							col = "--warn"
						}
						return a.text(gtx, badge, col, controls.TextStyle{Size: 11})
					})
				})
			})
			if current || c.Hovered() {
				shell.Fill(gtx, a.kit.C("--bg-hover"), image.Rectangle{Max: rec.Dims.Size})
			}
			rec.Call.Add(gtx.Ops)
			return rec.Dims
		})
	}
}
