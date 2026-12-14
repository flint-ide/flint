// Package session is the registry through which the areas of Flint's
// native window save and restore their part of a project's session (the
// web UI's store/session.ts and lib/sessionSnapshot.ts). The snapshot is
// the web UI's JSON, so either window restores what the other saved.
//
// An area publishes on the shell's bus, when it installs:
//
//   - a Kind for each tab kind it saves and restores ("file", "terminal",
//     a contributed view…),
//   - a Part for state outside the tabs (run selections, breakpoints),
//   - Changed when something it saves changed that the tabs don't show
//     (a terminal's title, a breakpoint), so the autosave runs.
//
// The platform area (nativeui/app) collects them, saves the session through
// SessionAPI and restores it when a folder opens.
package session

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf16"

	"flint/nativeui/shell"
)

// Version is SNAPSHOT_VERSION.
const Version = 1

// Limit is SESSION_LIMIT: the largest session Go stores (restore.MaxSize);
// Budget is what a session is fitted to (SESSION_BUDGET), the margin covers
// redaction.
const (
	Limit  = 4 << 20
	Budget = Limit - 256<<10
)

// MaxTabData is MAX_TAB_DATA: a contributed tab's data is saved when its
// JSON is at most this long.
const MaxTabData = 64 << 10

// ScrollbackLines is SCROLLBACK_LINES: the most terminal output saved.
const ScrollbackLines = 400

// Snapshot is lib/sessionSnapshot.ts's Snapshot. Tabs stay raw: each Kind
// reads its own.
type Snapshot struct {
	Version int `json:"version"`
	// Active is the index of the active tab in Tabs (-1: none).
	Active int               `json:"active"`
	Tabs   []json.RawMessage `json:"tabs"`
	// RunConfigs is the selected run configuration per workspace folder.
	RunConfigs map[string]string `json:"runConfigs,omitempty"`
	// Breakpoints: 1-based lines by absolute file path (always written).
	Breakpoints map[string][]int `json:"breakpoints"`
	// Roots are the folders attached to the project; absent for one.
	Roots []string `json:"roots,omitempty"`
	// RunConfig is the project's selection as saved before workspaces
	// (read only).
	RunConfig string `json:"runConfig,omitempty"`
	// Fitted says what fitting removed (Go logs it); absent when nothing.
	Fitted *Fitted `json:"fitted,omitempty"`
	// Dormant are the chats restored but not reconnected yet (not saved:
	// their transcript is shortened before the others' when the session
	// is fitted). The agents area sets it in its Part.
	Dormant map[string]bool `json:"-"`
}

// Fitted is what fitting a session under Budget shortened.
type Fitted struct {
	Chats     int `json:"chats"`
	Terminals int `json:"terminals"`
}

// Parse reads a saved snapshot (parseSnapshot): nil for anything Flint did
// not write, or another format. Roots and run selections that are not
// absolute paths are dropped; a tab that is not an object is dropped.
func Parse(raw string) *Snapshot {
	if raw == "" {
		return nil
	}
	var s struct {
		Version     int               `json:"version"`
		Active      *int              `json:"active"`
		Tabs        []json.RawMessage `json:"tabs"`
		Roots       []any             `json:"roots"`
		RunConfigs  map[string]any    `json:"runConfigs"`
		RunConfig   any               `json:"runConfig"`
		Breakpoints map[string]any    `json:"breakpoints"`
	}
	if json.Unmarshal([]byte(raw), &s) != nil || s.Version != Version || s.Tabs == nil {
		return nil
	}
	out := &Snapshot{Version: Version, Active: -1}
	if s.Active != nil {
		out.Active = *s.Active
	}
	// As in the web UI, the active index is kept as saved.
	for _, t := range s.Tabs {
		if validTab(t) {
			out.Tabs = append(out.Tabs, t)
		}
	}
	for _, r := range s.Roots {
		if p, ok := r.(string); ok && strings.HasPrefix(p, "/") {
			out.Roots = append(out.Roots, p)
		}
	}
	for r, id := range s.RunConfigs {
		if v, ok := id.(string); ok && v != "" && strings.HasPrefix(r, "/") {
			if out.RunConfigs == nil {
				out.RunConfigs = map[string]string{}
			}
			out.RunConfigs[r] = v
		}
	}
	if v, ok := s.RunConfig.(string); ok {
		out.RunConfig = v
	}
	if s.Breakpoints != nil {
		out.Breakpoints = map[string][]int{}
		for p, v := range s.Breakpoints {
			arr, ok := v.([]any)
			if !strings.HasPrefix(p, "/") || !ok {
				continue
			}
			var lines []int
			for _, l := range arr {
				if f, ok := l.(float64); ok && f == float64(int(f)) && f >= 1 {
					lines = append(lines, int(f))
				}
			}
			if len(lines) > 0 {
				out.Breakpoints[p] = lines
			}
		}
	}
	return out
}

// kinds are the saved tab kinds (KINDS); other tabs are dropped.
var kinds = map[string]bool{"file": true, "remote-file": true, "scratch": true, "diff": true, "history": true,
	"terminal": true, "chat": true, "contrib": true}

// viewRe is isContrib's pattern of a view id.
var viewRe = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*\.[a-zA-Z0-9._-]+$`)

// validTab is isTab, but for a remote file's address (the remote area
// checks it when it restores the tab).
func validTab(raw json.RawMessage) bool {
	k := KindOf(raw)
	if !kinds[k] {
		return false
	}
	if k != "contrib" {
		return true
	}
	var c struct {
		View  *string `json:"view"`
		Key   *string `json:"key"`
		Title *string `json:"title"`
	}
	return json.Unmarshal(raw, &c) == nil && c.View != nil && viewRe.MatchString(*c.View) &&
		c.Key != nil && *c.Key != "" && utf16Len(*c.Key) <= 256 && c.Title != nil
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// KindOf is a saved tab's kind; "" when it is not an object with one.
func KindOf(raw json.RawMessage) string {
	var k struct {
		Kind string `json:"kind"`
	}
	if json.Unmarshal(raw, &k) != nil {
		return ""
	}
	return k.Kind
}

// ViewOf is a saved contributed tab's view.
func ViewOf(raw json.RawMessage) string {
	var v struct {
		View string `json:"view"`
	}
	_ = json.Unmarshal(raw, &v)
	return v.View
}

// Folders are the workspace folders a session is saved or restored for:
// the project's folder first.
type Folders struct {
	Roots []string
	// Exists reports whether a path exists (SessionAPI.Exists); set while
	// restoring.
	Exists func(path string) bool
}

// Root is the project's folder.
func (f Folders) Root() string {
	if len(f.Roots) == 0 {
		return ""
	}
	return f.Roots[0]
}

// Has reports whether root is one of the folders.
func (f Folders) Has(root string) bool {
	for _, r := range f.Roots {
		if r == root {
			return true
		}
	}
	return false
}

// Inside reports whether path is in one of the folders (inside).
func (f Folders) Inside(path string) bool {
	for _, r := range f.Roots {
		if Inside(path, r) {
			return true
		}
	}
	return false
}

// Inside reports whether path is root or lies under it.
func Inside(path, root string) bool {
	if root == "" {
		return false
	}
	if path == root {
		return true
	}
	if !strings.HasSuffix(root, "/") {
		root += "/"
	}
	return strings.HasPrefix(path, root)
}

// Kind is an area's part of the session for one saved tab kind. Publish it
// on the bus when the area installs.
type Kind struct {
	// Saved is the snapshot's tab kind ("file", "terminal", "contrib"…).
	Saved string
	// View, for Saved "contrib", is the contributed view it restores; ""
	// takes every view no other Kind names (extension tab views).
	View string
	// Tab is the shell tab kind whose open tabs Save is asked about; ""
	// when the area saves none (another Kind of the same tab kind does).
	Tab string
	// Save is asked, on the UI goroutine, about each open tab of kind Tab
	// in strip order. It returns nil to leave the tab out, else a function
	// that runs off the UI goroutine (it may call the backend) and returns
	// the saved tab: one of this package's tab types (or nil to leave it
	// out after all).
	Save func(t *shell.Tab, f Folders) func() any
	// Prepare, if set, runs off the UI goroutine before the tabs are
	// restored, with the saved tabs this Kind restores, in order; what it
	// returns is handed to Restore (existence checks, backend lists).
	Prepare func(tabs []json.RawMessage, f Folders) any
	// Restore reopens a saved tab on the UI goroutine, at the end of the
	// strip and in the background (AddTab): the session's active tab is
	// activated once all are open. It returns the tab's id, "" when the
	// tab is not restored.
	Restore func(raw json.RawMessage, prep any, f Folders) string
}

// Match is the index in kinds of the Kind that restores a saved tab: the
// one of its kind (for "contrib", of its view, else the one taking every
// view); -1 for none.
func Match(kinds []Kind, raw json.RawMessage) int {
	kind, view := KindOf(raw), ""
	if kind == "contrib" {
		view = ViewOf(raw)
	}
	found := -1
	for i, k := range kinds {
		if k.Saved != kind || k.Restore == nil {
			continue
		}
		if kind != "contrib" || k.View == view {
			return i
		}
		if k.View == "" && found < 0 {
			found = i
		}
	}
	return found
}

// Part is state of the session outside the tabs. Publish it on the bus when
// the area installs.
type Part struct {
	// Save writes the area's fields into s, on the UI goroutine.
	Save func(s *Snapshot, f Folders)
	// Restore applies the area's fields of s, on the UI goroutine, before
	// the tabs are restored.
	Restore func(s *Snapshot, f Folders)
}

// Changed is published by an area when something it saves changed that the
// tabs don't show: the session is saved soon (debounced).
type Changed struct{}

// AfterRestore asks to run Run once the session of Root is restored (the
// first terminal opens only when the restore left none: App.tsx). Publish
// it on the bus; when Publish returns false nothing restores sessions, so
// run it at once.
type AfterRestore struct {
	Root string
	Run  func()
}

// Decode reads a saved tab into v; false when it doesn't fit.
func Decode(raw json.RawMessage, v any) bool { return json.Unmarshal(raw, v) == nil }

// The saved tabs (lib/sessionSnapshot.ts SavedTab), one type per kind.
// Each has its Kind field set by New….
type (
	// FileTab: a file and its cursor (1-based line, UTF-16 column).
	FileTab struct {
		Kind string `json:"kind"`
		Path string `json:"path"`
		Line int    `json:"line,omitempty"`
		Col  int    `json:"col,omitempty"`
	}
	// RemoteFileTab: a remote file's address only.
	RemoteFileTab struct {
		Kind    string `json:"kind"`
		Machine string `json:"machine"`
		Folder  string `json:"folder"`
		Path    string `json:"path"`
	}
	// ScratchTab: a scratchpad.
	ScratchTab struct {
		Kind        string `json:"kind"`
		ScratchID   string `json:"scratchId"`
		ScratchKind string `json:"scratchKind"`
		Title       string `json:"title"`
	}
	// DiffTab: a working-tree or revision diff.
	DiffTab struct {
		Kind      string `json:"kind"`
		Path      string `json:"path"`
		BasePath  string `json:"basePath"`
		RepoRoot  string `json:"repoRoot"`
		Title     string `json:"title"`
		BaseRev   string `json:"baseRev,omitempty"`
		Rev       string `json:"rev,omitempty"`
		BaseLabel string `json:"baseLabel,omitempty"`
		Label     string `json:"label,omitempty"`
	}
	// HistoryTab: a file's history.
	HistoryTab struct {
		Kind string `json:"kind"`
		Path string `json:"path"`
	}
	// TerminalTab: a terminal, reopened in its folder with its output.
	TerminalTab struct {
		Kind    string            `json:"kind"`
		ID      string            `json:"id,omitempty"`
		Title   string            `json:"title"`
		Pinned  bool              `json:"pinned,omitempty"`
		Env     map[string]string `json:"env,omitempty"`
		Tag     string            `json:"tag,omitempty"`
		Cwd     string            `json:"cwd"`
		Output  string            `json:"output"`
		Project string            `json:"project,omitempty"`
		Resume  *Resume           `json:"resume,omitempty"`
	}
	// Resume is the agent CLI a terminal ran (TerminalResume).
	Resume struct {
		Agent   string `json:"agent"`
		Session string `json:"session"`
	}
	// ContribTab: a contributed tab (an extension's tab view, a project
	// board) whose kind restores.
	ContribTab struct {
		Kind  string          `json:"kind"`
		View  string          `json:"view"`
		Key   string          `json:"key"`
		Title string          `json:"title"`
		Data  json.RawMessage `json:"data,omitempty"`
	}
)
