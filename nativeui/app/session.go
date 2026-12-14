package app

import (
	"encoding/json"
	"strings"

	"flint/nativeui/files"
	"flint/nativeui/shell"
)

// Session restore (store/session.ts restoreSession): when a folder becomes
// the project, the tabs saved for it (SessionAPI.Load, the web UI's
// snapshot) come back. The native window has, of the snapshot's tab kinds,
// only "file" tabs it can open by request (files.OpenFileRequest, at the
// saved line); terminals, chats, diffs, history, scratch, remote files and
// extension tabs are left in the snapshot, the folders it attached are not
// attached, and the run selections and breakpoints are not applied. The
// native window does not save the session (it would drop what it cannot
// restore from the snapshot the desktop app wrote).

// snapshotVersion is SNAPSHOT_VERSION.
const snapshotVersion = 1

// snapshot is the part of lib/sessionSnapshot.ts's Snapshot read here.
type snapshot struct {
	Version int        `json:"version"`
	Active  *int       `json:"active"`
	Tabs    []savedTab `json:"tabs"`
	Roots   []string   `json:"roots"`
}

type savedTab struct {
	Kind string `json:"kind"`
	Path string `json:"path"`
	Line int    `json:"line"`
}

// parseSnapshot: nil for anything Flint did not write (or another format).
func parseSnapshot(raw string) *snapshot {
	if raw == "" {
		return nil
	}
	var s snapshot
	if json.Unmarshal([]byte(raw), &s) != nil || s.Version != snapshotVersion || s.Tabs == nil {
		return nil
	}
	return &s
}

// restoredFiles are the file tabs to open, in order, and the index among
// them of the active one (-1 when the active tab is not a file tab).
func restoredFiles(s *snapshot) (tabs []savedTab, active int) {
	active = -1
	for i, t := range s.Tabs {
		if t.Kind != "file" || !strings.HasPrefix(t.Path, "/") && !isWindowsAbs(t.Path) {
			continue
		}
		if s.Active != nil && *s.Active == i {
			active = len(tabs)
		}
		tabs = append(tabs, t)
	}
	return tabs, active
}

func isWindowsAbs(p string) bool { return len(p) > 2 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') }

type sessionState struct {
	root string // the folder whose session was restored last
}

func (a *Area) installSession() {
	shell.Subscribe(a.s.Bus, func(e shell.WorkspaceChanged) {
		if len(e.Workspace.Roots) == 0 || e.Workspace.Roots[0] == a.session.root {
			return
		}
		a.session.root = e.Workspace.Roots[0]
		a.restoreSession(a.session.root)
	})
}

// restoreSession opens root's saved file tabs; the active one last, so it
// ends in front. Files that are gone are left out.
func (a *Area) restoreSession(root string) {
	shell.Go(a.s, func() ([]savedTab, error) {
		snap := parseSnapshot(a.b.LoadSession(root))
		if snap == nil {
			return nil, nil
		}
		tabs, active := restoredFiles(snap)
		var out []savedTab
		var front *savedTab
		for i, t := range tabs {
			if !a.b.Exists(t.Path) {
				continue
			}
			if i == active {
				front = &tabs[i]
				continue
			}
			out = append(out, t)
		}
		if front != nil {
			out = append(out, *front)
		}
		return out, nil
	}, func(tabs []savedTab, _ error) {
		if a.session.root != root {
			return // another folder was opened meanwhile
		}
		for _, t := range tabs {
			a.s.Bus.Publish(files.OpenFileRequest{Path: t.Path, Line: t.Line})
		}
	})
}
