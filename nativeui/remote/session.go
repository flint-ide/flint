package remote

import (
	"encoding/json"

	"flint/nativeui/session"
	"flint/nativeui/shell"
)

// The remote file tabs' part of the session (store/session.ts captureTab and
// apply, kind "remote-file"): the address only, never the contents or the
// cursor; a saved address that is not valid is left out (isRemoteFile).
// Remote workspace and remote diff tabs are not restored: the web UI saves
// the workspace tab as a contributed tab whose view id ("remote-workspace")
// its snapshot parser drops, and never saves the diff.

func (a *Area) publishSession() {
	a.s.Bus.Publish(session.Kind{Saved: "remote-file", Tab: FileKind, Save: saveFile, Restore: a.restoreFile})
}

func saveFile(t *shell.Tab, _ session.Folders) func() any {
	f, ok := t.Content.(*fileTab)
	if !ok {
		return nil
	}
	v := session.RemoteFileTab{Kind: "remote-file", Machine: f.t.Machine, Folder: f.t.Folder, Path: f.path}
	return func() any { return v }
}

func (a *Area) restoreFile(raw json.RawMessage, _ any, _ session.Folders) string {
	var t session.RemoteFileTab
	if !session.Decode(raw, &t) {
		return ""
	}
	addr := Address{Machine: t.Machine, Folder: t.Folder, Path: t.Path}
	uri := URI(addr)
	if uri == "" {
		return ""
	}
	a.openFile(addr, 0, true)
	return FileTabID(uri)
}
