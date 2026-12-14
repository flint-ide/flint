package lsp

// The lists: usages (components/lsp/UsagesModal.tsx), the outline of a
// file and the workspace's symbols (components/lsp/SymbolsModal.tsx), and
// the file's problems (@codemirror/lint's panel, Mod-Shift-m). The web UI
// shows the first three as quick-open modals; here they are the shell's
// pickers.

import (
	"path/filepath"
	"strconv"
	"strings"
	"time"

	ilsp "flint/internal/lsp"
	"flint/nativeui/editor"
	"flint/nativeui/editor/buffer"
	"flint/nativeui/shell"
)

// showUsages lists locations: "N usages of X", ↑/↓ and Enter to jump.
// The web list has no filter; the picker's query is ignored.
func (a *Area) showUsages(locs []ilsp.Location, symbol string) {
	if symbol == "" {
		symbol = "symbol"
	}
	roots := a.s.Workspace().Roots
	items := make([]shell.PickItem, len(locs))
	for i, l := range locs {
		path := shell.DisplayPath(roots, l.Path)
		detail := strings.TrimSpace(l.Preview)
		if detail != "" {
			detail += "  ·  "
		}
		items[i] = shell.PickItem{Label: filepath.Base(path) + ":" + strconv.Itoa(l.Range.Start.Line+1),
			Detail: detail + path, Run: func() { a.GoTo(l.Path, l.Range) }}
	}
	a.openPicker(shell.Picker{
		Placeholder: plural(len(locs), "usage", "usages") + " of " + symbol,
		Query:       func(_ string, reply func([]shell.PickItem)) { reply(items) },
	})
}

// outline is lib/lsp.ts outline (Mod-F12).
func (a *Area) outline(d *doc) {
	request(a, d, func() ([]ilsp.Symbol, error) { return a.b.DocumentSymbols(d.path) },
		func(symbols []ilsp.Symbol, err error) {
			switch {
			case err != nil:
				a.notify(err.Error())
			case len(symbols) == 0:
				a.notify("The language server found no symbols in this file")
			default:
				a.showOutline(d.path, symbols)
			}
		})
}

// showOutline is SymbolsModal.tsx for one file: rows in document order,
// indented by depth until the query filters them (a filtered list has lost
// its parents: it is flat and names the container).
func (a *Area) showOutline(path string, symbols []ilsp.Symbol) {
	a.openPicker(shell.Picker{
		Placeholder: "Go to symbol in this file…",
		Empty:       "No symbols match",
		Query: func(q string, reply func([]shell.PickItem)) {
			filtering := strings.TrimSpace(q) != ""
			var items []shell.PickItem
			for _, s := range filterSymbols(symbols, q) {
				label := s.Name
				if !filtering && s.Depth > 0 {
					label = strings.Repeat("  ", min(s.Depth, 8)) + label
				}
				hint := []string{symbolKindName(s.Kind)}
				if s.Detail != "" {
					hint = append(hint, s.Detail)
				}
				if filtering && s.Container != "" {
					hint = append(hint, s.Container)
				}
				items = append(items, shell.PickItem{Label: label, Detail: strings.Join(hint, " · "),
					Run: func() { a.GoTo(path, s.Selection) }})
			}
			reply(items)
		},
	})
}

// ShowWorkspaceSymbols is "Go to Symbol in Workspace…" (nav.goToSymbol):
// the language servers search after a typing pause.
func (a *Area) ShowWorkspaceSymbols() {
	var timer *time.Timer
	a.openPicker(shell.Picker{
		Placeholder: "Go to symbol in workspace…",
		Empty:       "Type to search. Symbols come from the language servers of the files you have open.",
		Query: func(q string, reply func([]shell.PickItem)) {
			stopTimer(timer)
			timer = timerPost(a, workspaceQueryLag, func() {
				shell.Go(a.s, func() ([]ilsp.WorkspaceSymbol, error) { return a.b.WorkspaceSymbols(q) },
					func(list []ilsp.WorkspaceSymbol, err error) {
						if err != nil {
							reply([]shell.PickItem{{Label: err.Error()}})
							return
						}
						if len(list) == 0 && q != "" {
							reply([]shell.PickItem{{Label: "No symbols match"}})
							return
						}
						roots := a.s.Workspace().Roots
						items := make([]shell.PickItem, len(list))
						for i, s := range list {
							hint := []string{symbolKindName(s.Kind)}
							if s.Container != "" {
								hint = append(hint, s.Container)
							}
							hint = append(hint, shell.DisplayPath(roots, s.Path))
							items[i] = shell.PickItem{Label: s.Name, Detail: strings.Join(hint, " · "),
								Run: func() { a.GoTo(s.Path, s.Range) }}
						}
						reply(items)
					})
			})
		},
	})
}

// problems lists the file's diagnostics; choosing one selects it (the lint
// panel's list, which @codemirror/lint draws under the editor).
func (a *Area) problems(d *doc) {
	ds := d.ed.Diagnostics()
	a.openPicker(shell.Picker{
		Placeholder: "Problems in " + filepath.Base(d.path),
		Empty:       "No problems in this file",
		Query: func(q string, reply func([]shell.PickItem)) {
			var items []shell.PickItem
			for _, x := range ds {
				label := severityName(x.Severity) + ": " + x.Message
				m := shell.Fuzzy(q, label)
				if q != "" && m == nil {
					continue
				}
				var pos []int
				if m != nil {
					pos = m.Positions
				}
				detail := "line " + strconv.Itoa(x.From.Line+1)
				if x.Source != "" {
					detail = x.Source + " · " + detail
				}
				items = append(items, shell.PickItem{Label: label, Positions: pos, Detail: detail, Run: func() {
					doc := d.ed.Doc()
					doc.Seal()
					doc.SetCursors([]buffer.Cursor{{Anchor: x.From, Head: x.To, Goal: -1}}, 0)
					doc.Seal()
					d.ed.RevealCursor()
					d.ed.Focus()
				}})
			}
			reply(items)
		},
	})
}

func severityName(s editor.Severity) string {
	switch s {
	case editor.SeverityError:
		return "error"
	case editor.SeverityWarning:
		return "warning"
	}
	return "info"
}

// timerPost runs f on the UI goroutine after delay.
func timerPost(a *Area, delay time.Duration, f func()) *time.Timer {
	return time.AfterFunc(delay, func() {
		a.s.Post(f)
		a.s.Invalidate()
	})
}
