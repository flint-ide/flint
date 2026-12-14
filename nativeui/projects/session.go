package projects

import (
	"encoding/json"
	"strings"

	"flint/nativeui/session"
	"flint/nativeui/shell"
)

// The board tabs' part of the session: the web UI saves a board as a
// contributed tab that restores (features/projects/index.ts tabKinds
// restore: true; store/session.ts kind "contrib"), view "projects.board",
// key and data the project's folder (BoardData).

func (a *Area) publishSession() {
	a.s.Bus.Publish(session.Kind{Saved: "contrib", View: BoardKind, Tab: BoardKind, Save: saveBoard, Restore: a.restoreBoard})
}

type boardData struct {
	Folder string `json:"folder"`
}

func saveBoard(t *shell.Tab, _ session.Folders) func() any {
	b, ok := t.Content.(*board)
	if !ok {
		return nil
	}
	data, _ := json.Marshal(boardData{Folder: b.folder})
	v := session.ContribTab{Kind: "contrib", View: BoardKind, Key: b.folder, Title: t.Title, Data: data}
	return func() any { return v }
}

// restoreBoard reopens a board (coerceBoardData: an absolute folder).
func (a *Area) restoreBoard(raw json.RawMessage, _ any, _ session.Folders) string {
	var t session.ContribTab
	var d boardData
	if !session.Decode(raw, &t) || json.Unmarshal(t.Data, &d) != nil || !strings.HasPrefix(d.Folder, "/") {
		return ""
	}
	id := BoardTabID(d.Folder)
	if _, ok := a.s.Tab(id); ok {
		return id
	}
	bd := newBoard(a, d.Folder)
	a.boards[d.Folder] = bd
	tab := shell.Tab{ID: id, Kind: BoardKind, Title: t.Title, Tip: d.Folder, Content: bd}
	a.s.AddTab(tab)
	a.follow()
	return id
}
