// Package search is the search area of Flint's native window
// (docs/design/native-ui.md): the Search side panel (find in files with its
// options and filters, replace in files with ticks and undo, the results
// grouped by file) and Go to File (⌘P, a shell picker over
// WorkspaceAPI.FindFiles). It ports the web UI's store/search.ts,
// lib/replaceTargets.ts, components/sidebar/SearchPanel.tsx,
// components/QuickOpen.tsx, the Navigate commands of
// commands/appCommands.ts that drive them (nav.goToFile, nav.findInFiles,
// nav.replaceInFiles, nav.undoReplace) and store/fileOps.ts' findInFolder.
package search

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"flint/internal/fuzzy"
	"flint/internal/search"
	"flint/nativeui/files"
	"flint/nativeui/shell"
)

// Backend is what the area calls: SearchAPI's methods and two of
// WorkspaceAPI's. Every call is made off the UI goroutine (shell.Go).
type Backend interface {
	// Start cancels a running search and starts one over roots; its results
	// come back as Batch and Done events carrying id.
	Start(id string, roots []string, opts search.Options)
	Cancel()
	Replace(opts search.Options, targets []search.ReplaceTarget) (search.ReplaceResult, error)
	UndoReplace() (UndoResult, error)
	// IndexFiles lists a folder's files for Go to File and returns how many.
	IndexFiles(root string) (int, error)
	// FindFiles ranks the folders' files against a fuzzy query, best limit first.
	FindFiles(roots []string, query string, limit int) (fuzzy.Result, error)
}

// UndoResult mirrors main's UndoResult (SearchAPI.UndoReplace).
type UndoResult struct {
	Restored int
	Skipped  []string
}

// The events this area takes from the bus (the host decodes them; they
// mirror main's SearchBatch and SearchDone).
type (
	// Batch: matches of the search id (search:batch).
	Batch struct {
		ID      string
		Matches []search.Match
	}
	// Done: the search id ended (search:done).
	Done struct {
		ID      string
		Summary search.Summary
		Error   string
	}
	// FindInFolderRequest opens the panel limited to Folder (the file
	// tree's "Find in Folder…", store/fileOps.ts' findInFolder).
	FindInFolderRequest struct{ Folder string }
)

// Query is what is searched for (the web UI's SearchQuery).
type Query struct {
	Query                           string
	Regex, CaseSensitive, WholeWord bool
	// Include and Exclude are comma-separated globs.
	Include, Exclude string
	// Scope is the workspace folder the search is limited to ("": all),
	// set by Find in Folder.
	Scope string
	// ReplaceOn: replace mode; matches come back with what they become.
	ReplaceOn bool
	Replace   string
}

func (q Query) options(maxResults int) search.Options {
	return search.Options{Query: q.Query, Regex: q.Regex, CaseSensitive: q.CaseSensitive, WholeWord: q.WholeWord,
		Include: q.Include, Exclude: q.Exclude, ReplaceOn: q.ReplaceOn, Replace: q.Replace, MaxResults: maxResults}
}

// ReplaceOutcome is the last replace, for its summary and Undo.
type ReplaceOutcome struct {
	Files, Replacements int
	Undoable            bool
}

// The web UI's limits and delays.
const (
	maxResults      = 5000 // store/search.ts
	quickOpenLimit  = 60   // QuickOpen.tsx MAX_RESULTS
	quickOpenStale  = 15 * time.Second
	defaultDebounce = 250 * time.Millisecond // SearchPanel.tsx DEBOUNCE_MS
)

// debounce is how long the panel waits after a change before searching
// (a variable for tests).
var debounce = defaultDebounce

// PanelID is the Search panel's id (panels/index.ts).
const PanelID = "search"

// Area is the search area. Everything is used on the UI goroutine.
type Area struct {
	s *shell.Shell
	b Backend

	roots []string

	params    Query
	running   string // the running search's id, "" for none
	seq       int
	matches   []search.Match
	summary   *search.Summary
	err       string
	excluded  map[string]bool // unticked files (fileKey) and lines (matchKey)
	replacing bool
	last      *ReplaceOutcome

	lastKey string // what the debounced search last ran (lastSearchKey)
	gen     int    // the latest change, for the debounce

	collapsed map[string]bool // files folded in the results
	rows      []row
	rowsDirty bool

	fileCount   int
	filesLoaded time.Time
	listing     bool
	relist      bool

	p *panel
}

// Install registers the area: the Search panel, the Navigate commands, the
// Go to File title bar button and the bus subscriptions.
func Install(s *shell.Shell, b Backend) *Area {
	a := &Area{s: s, b: b, excluded: map[string]bool{}, collapsed: map[string]bool{}}
	a.roots = slices.Clone(s.Workspace().Roots)
	a.p = newPanel(a)
	must(s.AddPanel(shell.SidePanel{ID: PanelID, Title: "Search", Icon: "search", Order: 20, Content: a.p,
		ShortcutCommand: "nav.findInFiles", Command: &shell.PanelCommand{Keywords: "find grep"}}))
	s.Commands.RegisterAll(
		shell.Command{ID: "nav.goToFile", Title: "Go to File…", Category: "Navigate", Keywords: "open quick", Run: a.QuickOpen},
		shell.Command{ID: "nav.findInFiles", Title: "Find in Files…", Category: "Navigate", Keywords: "search grep",
			Run: func() { s.FocusPanel(PanelID) }},
		shell.Command{ID: "nav.replaceInFiles", Title: "Replace in Files…", Category: "Navigate", Keywords: "search substitute rename text",
			Run: func() {
				a.SetParams(func(q *Query) { q.ReplaceOn = true })
				s.FocusPanel(PanelID)
			}},
		shell.Command{ID: "nav.undoReplace", Title: "Undo Last Replace in Files", Category: "Navigate", Keywords: "revert",
			When: func() bool { return a.last != nil && a.last.Undoable }, Run: a.UndoReplace},
	)
	s.AddTitleItem(shell.BarItem{ID: "search.goToFile", Side: shell.Right, Order: 30, Icon: "search", Field: true, Gap: 6,
		Text:    func() string { return "Go to file" },
		Kbd:     func() string { return s.KeyHint("nav.goToFile") },
		Tooltip: func() string { return withKeys("Go to file", s.KeyHint("nav.goToFile")) },
		OnClick: a.QuickOpen})

	shell.Subscribe(s.Bus, func(e Batch) { a.onBatch(e) })
	shell.Subscribe(s.Bus, func(e Done) { a.onDone(e) })
	shell.Subscribe(s.Bus, func(e FindInFolderRequest) { a.FindInFolder(e.Folder) })
	shell.Subscribe(s.Bus, func(e shell.WorkspaceChanged) {
		if slices.Equal(e.Workspace.Roots, a.roots) {
			return
		}
		a.roots = slices.Clone(e.Workspace.Roots)
		a.fileCount, a.filesLoaded = 0, time.Time{}
		a.refreshFiles()
		a.changed()
	})
	return a
}

// withKeys is a hint followed by its shortcut in parentheses, if any.
func withKeys(t, keys string) string {
	if keys == "" {
		return t
	}
	return t + " (" + keys + ")"
}

func must[T any](_ T, err error) {
	if err != nil {
		panic("search: " + err.Error())
	}
}

// Params is the current query.
func (a *Area) Params() Query { return a.params }

// SetParams changes the query (setParams); the search runs again after the
// debounce if anything changed.
func (a *Area) SetParams(f func(q *Query)) {
	before := a.params
	f(&a.params)
	if a.params != before {
		a.p.syncFields()
		a.changed()
	}
	a.s.Invalidate()
}

// changed starts the debounce of SearchPanel's effect: the search runs
// once the query, its options and the folders have been still for a beat,
// unless it is what last ran.
func (a *Area) changed() {
	a.gen++
	gen := a.gen
	time.AfterFunc(debounce, func() {
		a.s.Post(func() {
			if gen != a.gen || len(a.roots) == 0 {
				return
			}
			key := a.searchKey()
			if key == a.lastKey {
				return
			}
			a.lastKey = key
			a.Run()
		})
	})
}

func (a *Area) searchKey() string {
	b, _ := json.Marshal([]any{a.roots, a.params})
	return string(b)
}

// Run searches the folders, or only the scope folder when it is one of
// them (useSearch.run).
func (a *Area) Run() {
	targets := a.roots
	if a.params.Scope != "" && slices.Contains(a.roots, a.params.Scope) {
		targets = []string{a.params.Scope}
	}
	if a.params.Query == "" {
		a.running, a.matches, a.summary, a.err = "", nil, nil, ""
		a.rowsDirty = true
		shell.Go(a.s, func() (struct{}, error) { a.b.Cancel(); return struct{}{}, nil }, func(struct{}, error) {})
		a.s.Invalidate()
		return
	}
	a.seq++
	id := "native-" + strconv.Itoa(a.seq)
	a.running, a.matches, a.summary, a.err = id, nil, nil, ""
	a.excluded = map[string]bool{}
	a.rowsDirty = true
	targets = slices.Clone(targets)
	opts := a.params.options(maxResults)
	shell.Go(a.s, func() (struct{}, error) { a.b.Start(id, targets, opts); return struct{}{}, nil }, func(struct{}, error) {})
	a.s.Invalidate()
}

// Cancel stops the running search.
func (a *Area) Cancel() {
	shell.Go(a.s, func() (struct{}, error) { a.b.Cancel(); return struct{}{}, nil }, func(struct{}, error) {})
}

// Events carry the search id; anything stale is dropped.
func (a *Area) onBatch(e Batch) {
	if e.ID != a.running || a.running == "" {
		return
	}
	a.matches = append(a.matches, e.Matches...)
	a.rowsDirty = true
	a.s.Invalidate()
}

func (a *Area) onDone(e Done) {
	if e.ID != a.running || a.running == "" {
		return
	}
	sum := e.Summary
	a.running, a.summary, a.err = "", &sum, e.Error
	a.s.Invalidate()
}

// Running reports whether a search runs.
func (a *Area) Running() bool { return a.running != "" }

// Matches are the current search's matches, in the order they came.
func (a *Area) Matches() []search.Match { return a.matches }

// Status is the line under the form: the error, the progress or the
// summary.
func (a *Area) Status() (text string, isErr bool) {
	switch {
	case a.err != "":
		return a.err, true
	case a.running != "":
		return "Searching… " + strconv.Itoa(len(a.matches)) + " matches", false
	case a.summary != nil:
		t := strconv.Itoa(a.summary.Matches) + " matches in " + strconv.Itoa(a.summary.Files) + " files"
		if a.summary.Truncated {
			t += " (truncated)"
		}
		return t + " · " + strconv.FormatInt(a.summary.ElapsedMs, 10) + " ms", false
	}
	return "", false
}

// ToggleExcluded ticks a file (FileKey) or a line (MatchKey) in or out of
// a replace.
func (a *Area) ToggleExcluded(key string) {
	if a.excluded[key] {
		delete(a.excluded, key)
	} else {
		a.excluded[key] = true
	}
	a.s.Invalidate()
}

// Excluded reports whether key is ticked out.
func (a *Area) Excluded(key string) bool { return a.excluded[key] }

// ToggleFile folds or unfolds a file's matches (by its absolute path).
func (a *Area) ToggleFile(path string) {
	if a.collapsed[path] {
		delete(a.collapsed, path)
	} else {
		a.collapsed[path] = true
	}
	a.rowsDirty = true
	a.s.Invalidate()
}

// LastReplace is the last replace's outcome, nil before one or after Undo.
func (a *Area) LastReplace() *ReplaceOutcome { return a.last }

// Replacing reports whether a replace runs.
func (a *Area) Replacing() bool { return a.replacing }

// dirtyFiles are the paths of file tabs with unsaved edits.
func (a *Area) dirtyFiles() map[string]bool {
	out := map[string]bool{}
	for _, t := range a.s.TabsOfKind(files.TabKind) {
		if t.Dirty && t.Path != "" {
			out[filepath.Clean(t.Path)] = true
		}
	}
	return out
}

// ReplaceAll replaces every ticked match, except in files with unsaved
// edits, then searches again (useSearch.replaceAll).
func (a *Area) ReplaceAll() {
	if a.replacing || !a.params.ReplaceOn {
		return
	}
	targets, skippedDirty, count := replaceTargets(a.matches, a.excluded, a.dirtyFiles())
	if len(targets) == 0 {
		if len(skippedDirty) > 0 {
			a.s.Toast("Save or revert the edited files first", shell.ToastInfo)
		} else {
			a.s.Toast("Nothing to replace", shell.ToastInfo)
		}
		return
	}
	a.replacing = true
	opts := a.params.options(0)
	shell.Go(a.s, func() (search.ReplaceResult, error) { return a.b.Replace(opts, targets) }, func(res search.ReplaceResult, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		} else {
			a.last = &ReplaceOutcome{Files: res.Files, Replacements: res.Replacements, Undoable: res.Undoable}
			skipped := len(res.Skipped) + len(skippedDirty)
			msg := "Replaced " + strconv.Itoa(res.Replacements) + " of " + strconv.Itoa(count) + " in " + strconv.Itoa(res.Files) + " files"
			kind := shell.ToastInfo
			if skipped > 0 {
				msg += " · " + strconv.Itoa(skipped) + " skipped (edited or changed since the search)"
				kind = shell.ToastError
			}
			a.s.Toast(msg, kind)
		}
		a.replacing = false
		a.excluded = map[string]bool{}
		a.Run()
	})
	a.s.Invalidate()
}

// UndoReplace restores the files of the last replace, then searches again.
func (a *Area) UndoReplace() {
	shell.Go(a.s, a.b.UndoReplace, func(res UndoResult, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		} else {
			a.last = nil
			msg := "Restored " + strconv.Itoa(res.Restored) + " files"
			if len(res.Skipped) > 0 {
				msg += " · " + strconv.Itoa(len(res.Skipped)) + " edited since, left as they are"
			}
			a.s.Toast(msg, shell.ToastInfo)
		}
		a.Run()
	})
}

// FindInFolder opens the panel limited to folder: its workspace folder
// (with several) and an include glob (fileOps.findInFolder).
func (a *Area) FindInFolder(folder string) {
	root := shell.RootOf(a.roots, folder)
	if root == "" {
		root = folder
	}
	scope := ""
	if len(a.roots) > 1 {
		scope = root
	}
	a.SetParams(func(q *Query) { q.Include, q.Scope = folderGlob(root, folder), scope })
	a.p.showFilters = a.p.showFilters || a.params.Include != ""
	a.s.ShowPanel(PanelID)
}

// folderGlob is lib/fileTree.ts' folderGlob: "rel/**" for a folder under
// root, "" for root itself.
func folderGlob(root, folder string) string {
	rel, err := filepath.Rel(root, folder)
	if err != nil || rel == "." || rel == "" {
		return ""
	}
	return filepath.ToSlash(rel) + "/**"
}

// Scoped reports whether the search is limited to one of several folders.
func (a *Area) Scoped() bool {
	return len(a.roots) > 1 && slices.Contains(a.roots, a.params.Scope)
}

// Open opens a match's file at its line (the web UI also selects the
// match's first range; the files area's OpenFileRequest has no column yet).
func (a *Area) Open(m search.Match) {
	root := m.Root
	if root == "" && len(a.roots) > 0 {
		root = a.roots[0]
	}
	a.s.Bus.Publish(files.OpenFileRequest{Path: joinPath(root, m.Path), Line: m.Line})
}

func joinPath(root, rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) }
