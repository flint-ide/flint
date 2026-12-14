package files

import (
	"encoding/json"
	"strings"

	"flint/internal/workspace"
	"flint/nativeui/session"
	"flint/nativeui/shell"
)

// The file tabs' part of the session (store/session.ts captureTab and apply,
// kind "file"): a file in the workspace with its cursor (1-based line,
// UTF-16 column), reopened at it. Files that are gone are left out.

func (a *Area) publishSession() {
	a.s.Bus.Publish(session.Kind{Saved: "file", Tab: TabKind, Save: a.saveTab, Prepare: a.prepare, Restore: a.restoreTab})
}

func (a *Area) saveTab(t *shell.Tab, f session.Folders) func() any {
	if !f.Inside(t.Path) {
		return nil
	}
	v := session.FileTab{Kind: "file", Path: t.Path}
	if ft, ok := t.Content.(*fileTab); ok {
		head := ft.ed.Doc().PrimaryCursor().Head
		line, col := ft.ed.UTF16Pos(head)
		v.Line, v.Col = line+1, col
	}
	return func() any { return v }
}

// read is a saved file's text, read before the tabs are restored so they
// open in order.
type read struct {
	fc  workspace.FileContent
	err error
}

// prepare reads the saved files that exist.
func (a *Area) prepare(tabs []json.RawMessage, f session.Folders) any {
	out := map[string]read{}
	for _, raw := range tabs {
		var t session.FileTab
		if session.Decode(raw, &t) && absolute(t.Path) && (f.Exists == nil || f.Exists(t.Path)) {
			fc, err := a.b.ReadFile(t.Path)
			out[t.Path] = read{fc, err}
		}
	}
	return out
}

func absolute(p string) bool {
	return strings.HasPrefix(p, "/") || len(p) > 2 && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}

func (a *Area) restoreTab(raw json.RawMessage, prep any, _ session.Folders) string {
	var t session.FileTab
	reads, _ := prep.(map[string]read)
	if !session.Decode(raw, &t) {
		return ""
	}
	rd, ok := reads[t.Path]
	if !ok {
		return ""
	}
	r := OpenFileRequest{Path: t.Path, Line: t.Line, From: t.Col, cursor: t.Line > 0}
	if _, open := a.s.Tab(TabID(t.Path)); open {
		a.open(r, true)
	} else {
		a.show(r, rd.fc, rd.err, true)
	}
	if _, open := a.s.Tab(TabID(t.Path)); !open {
		return ""
	}
	return TabID(t.Path)
}
