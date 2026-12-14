// Package todo is the TODO list area of Flint's native window
// (docs/design/native-ui.md): the TODO side panel of the todo feature
// module, ported from frontend/src/features/todo (index.ts, store.ts,
// todos.ts, TodoPanel.tsx). The panel lists the TODO / FIXME / HACK / XXX /
// BUG markers of the workspace by file; a click opens the file at the
// marker. It scans while it is shown: when shown, when the folders or the
// "todoExclude" setting change, and 3 s after files that can hold notes
// changed. Settings ▸ TODO List (TodoSection.tsx) is not ported: the
// settings area has no pages for feature modules yet.
package todo

import (
	"path"
	"regexp"
	"strings"
	"time"

	ftodo "flint/internal/features/todo"
	itodo "flint/internal/todo"
	"flint/nativeui/files"
	"flint/nativeui/settings"
	"flint/nativeui/shell"
)

// Backend is the todo feature's API (internal/features/todo.API).
type Backend interface {
	Scan(exclude []string) (itodo.Result, error)
	// AutoExcluded lists the folder names always skipped (Settings ▸ TODO List).
	AutoExcluded() []string
}

// PanelID is the web UI's panel id.
const PanelID = "todo"

// Tags are the markers the panel offers as filters, in the web UI's order.
var Tags = []string{"TODO", "FIXME", "HACK", "XXX", "BUG"}

// RescanDelay: edits come in bursts (an agent writing files); a rescan walks
// the whole workspace, so it waits until they settle (RESCAN_DELAY_MS).
var RescanDelay = 3 * time.Second

// Area is the TODO area. Its fields are used on the UI goroutine only.
type Area struct {
	s *shell.Shell
	b Backend

	items     []itodo.Item
	truncated bool
	skipped   []string
	auto      []string // AutoExcluded, for Settings ▸ TODO List
	scanning  bool
	again     bool // a scan was asked while one ran
	err       string
	tags      map[string]bool
	query     string
	exclude   []string
	excludeOK bool // the settings were heard once

	shown bool
	timer *time.Timer
	gen   int // the rescan timer that may still fire
	p     *panel
}

// Install registers the TODO panel (order 70) and its "TODO List" command.
func Install(s *shell.Shell, b Backend) *Area {
	a := &Area{s: s, b: b, tags: map[string]bool{}}
	a.p = newPanel(a)
	a.addSettingsPage()
	if _, err := s.AddPanel(shell.SidePanel{ID: PanelID, Title: "TODO", Icon: "checkbox", Order: 70, Content: a.p,
		Command: &shell.PanelCommand{Title: "TODO List", Keywords: "fixme hack xxx bug notes comments"}}); err != nil {
		panic("todo: " + err.Error())
	}
	shell.Subscribe(s.Bus, func(e settings.Changed) {
		ex := ftodo.Exclude.Get(e.Settings)
		same := a.excludeOK && strings.Join(ex, "\n") == strings.Join(a.exclude, "\n")
		a.exclude, a.excludeOK = append([]string(nil), ex...), true
		if !same && a.shown {
			a.Scan()
		}
	})
	shell.Subscribe(s.Bus, func(shell.WorkspaceChanged) {
		if a.shown {
			a.Scan()
		}
	})
	shell.Subscribe(s.Bus, func(e files.Changed) { a.filesChanged(e.Paths) })
	return a
}

// setShown is the panel being shown or hidden: it scans when shown.
func (a *Area) setShown(on bool) {
	if on == a.shown {
		return
	}
	a.shown = on
	if on {
		a.Scan()
	} else {
		a.stopTimer()
	}
}

func (a *Area) stopTimer() {
	a.gen++
	if a.timer != nil {
		a.timer.Stop()
		a.timer = nil
	}
}

// filesChanged schedules a rescan when a changed file can alter the list.
func (a *Area) filesChanged(paths []string) {
	if !a.shown {
		return
	}
	hit := false
	for _, p := range paths {
		if AffectsTodos(p, a.skipped) {
			hit = true
			break
		}
	}
	if !hit {
		return
	}
	a.stopTimer()
	gen := a.gen
	a.timer = time.AfterFunc(RescanDelay, func() {
		a.s.Post(func() {
			if gen == a.gen {
				a.timer = nil
				a.Scan()
			}
		})
	})
}

// Scan scans the workspace; a scan asked while one runs runs once after it
// (the web UI shares the running one; here the newer folders and excludes
// are not lost).
func (a *Area) Scan() {
	if a.scanning {
		a.again = true
		return
	}
	a.scanning = true
	a.s.Invalidate()
	exclude := append([]string(nil), a.exclude...)
	shell.Go(a.s, func() (itodo.Result, error) { return a.b.Scan(exclude) }, func(r itodo.Result, err error) {
		a.scanning = false
		if err != nil {
			a.err = err.Error()
		} else {
			a.items, a.truncated, a.skipped, a.err = r.Items, r.Truncated, r.Skipped, ""
		}
		if a.again {
			a.again = false
			a.Scan()
		}
	})
}

// Scanning reports whether a scan runs.
func (a *Area) Scanning() bool { return a.scanning }

// Items are the markers of the last scan.
func (a *Area) Items() []itodo.Item { return a.items }

// Error is why the last scan failed ("" when it worked).
func (a *Area) Error() string { return a.err }

// ToggleTag shows or stops showing a tag (no tag shown: all).
func (a *Area) ToggleTag(tag string) {
	if a.tags[tag] {
		delete(a.tags, tag)
	} else {
		a.tags[tag] = true
	}
	a.s.Invalidate()
}

// SetQuery sets the text filter.
func (a *Area) SetQuery(q string) { a.query = q; a.s.Invalidate() }

// Files are the shown markers grouped by file.
func (a *Area) Files() []File { return GroupTodos(a.items, a.tags, a.query) }

// Open opens an item's file with its tag selected.
func (a *Area) Open(it itodo.Item) {
	from := it.Column - 1
	a.s.Bus.Publish(files.OpenFileRequest{Path: joinPath(it.Root, it.Path), Line: it.Line, From: from, To: from + len(it.Tag)})
}

func joinPath(root, p string) string { return strings.TrimSuffix(root, "/") + "/" + p }

// File is the markers of one file (TodoFile).
type File struct {
	Key, Root, Path string
	Items           []itodo.Item
}

// GroupTodos is the items matching the tag filter (empty: all) and the text
// query, grouped by file in scan order (todos.ts groupTodos).
func GroupTodos(items []itodo.Item, tags map[string]bool, query string) []File {
	q := strings.ToLower(strings.TrimSpace(query))
	var out []File
	at := map[string]int{}
	for _, it := range items {
		if len(tags) > 0 && !tags[it.Tag] {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(it.Text+" "+it.Owner+" "+it.Path), q) {
			continue
		}
		key := it.Root + "/" + it.Path
		i, ok := at[key]
		if !ok {
			i = len(out)
			at[key] = i
			out = append(out, File{Key: key, Root: it.Root, Path: it.Path})
		}
		out[i].Items = append(out[i].Items, it)
	}
	return out
}

// CountTags is how many items carry each tag.
func CountTags(items []itodo.Item) map[string]int {
	out := map[string]int{}
	for _, it := range items {
		out[it.Tag]++
	}
	return out
}

// ignored: changes here never hold notes worth listing.
var ignored = regexp.MustCompile(`/(\.git|node_modules|\.venv|venv|__pycache__|vendor)/`)

// AffectsTodos: a change can alter the list unless it is in .git or a
// dependency folder the scan skipped.
func AffectsTodos(p string, skipped []string) bool {
	if ignored.MatchString(p) {
		return false
	}
	for _, d := range skipped {
		if strings.HasPrefix(p, d+"/") {
			return false
		}
	}
	return true
}

func basename(p string) string { return path.Base(p) }
