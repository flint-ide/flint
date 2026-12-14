package remote

import (
	"strings"

	"gioui.org/layout"

	"flint/internal/remoteproto"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// The Remote panel (RemotePanel.tsx, filesStore.ts, RemoteRun.tsx): the
// files, search, run configurations and git changes of the folder of the
// active remote tab. A click opens a remote file tab or a read-only diff,
// never anything on this computer.

// changesState is a workspace's git changes (ChangesState).
type changesState struct {
	branch, operation string
	files             []remoteproto.GitFile
	truncated         bool
	err               string
	loading, loaded   bool
	included          []string
	committing        bool
}

// runsState is the Run and Debug section's list.
type runsState struct {
	loaded  bool
	configs []RunConfig
	err     string // the list's own error
	failed  string // the read failed
}

// filesState is what the panel keeps per workspace.
type filesState struct {
	tree    *TreeState
	search  *SearchState
	changes changesState
	runs    runsState
}

func (a *Area) state(t Target) *filesState {
	st := a.files[t.key()]
	if st == nil {
		st = &filesState{}
		a.files[t.key()] = st
	}
	return st
}

// refreshAll reads a workspace again (refreshAll).
func (a *Area) refreshAll(t Target) {
	a.RefreshStatus(t.Machine)
	a.RefreshTree(t)
	a.ReadChanges(t)
}

// LoadDir lists a directory of the folder (loadDir).
func (a *Area) LoadDir(t Target, dir string) {
	shell.Go(a.s, func() (Listing, error) { return a.b.ListDir(t.Machine, t.Folder, dir) }, func(l Listing, err error) {
		st := a.state(t)
		if st.tree == nil {
			st.tree = NewTree()
		}
		if err != nil {
			st.tree.Error = CleanError(err)
			return
		}
		st.tree.SetListing(dir, l.Entries, MaxLoadedDirs)
		st.tree.Error = ""
		if l.Truncated {
			st.tree.Error = "Only the first 5,000 entries of a directory are shown."
		}
	})
}

// ToggleDir expands or collapses a directory (toggleDir).
func (a *Area) ToggleDir(t Target, dir string) {
	st := a.state(t)
	if st.tree == nil {
		st.tree = NewTree()
	}
	open := !st.tree.Expanded[dir]
	st.tree.Expanded[dir] = open
	if open && st.tree.Dirs[dir] == nil {
		a.LoadDir(t, dir)
	}
}

// RefreshTree reads the root and every expanded directory again.
func (a *Area) RefreshTree(t Target) {
	a.LoadDir(t, "")
	if tr := a.state(t).tree; tr != nil {
		for d, open := range tr.Expanded {
			if open {
				a.LoadDir(t, d)
			}
		}
	}
}

// Search starts a search of the folder (runSearch).
func (a *Area) Search(t Target, o SearchOptions) {
	if strings.TrimSpace(o.Query) == "" {
		return
	}
	a.searchSeq++
	id := "s" + itoa(a.searchSeq)
	st := a.state(t)
	st.search = &SearchState{ID: id}
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.StartSearch(t.Machine, t.Folder, id, o) }, func(_ struct{}, err error) {
		if err != nil {
			if st.search == nil || st.search.ID != id {
				return
			}
			st.search.Finish(id, nil, CleanError(err))
		}
	})
}

func (a *Area) searchOf(machine, id string) *SearchState {
	for k, st := range a.files {
		if strings.HasPrefix(k, machine+"\x00") && st.search != nil && st.search.ID == id {
			return st.search
		}
	}
	return nil
}

func (a *Area) searchBatch(e SearchBatch) {
	if s := a.searchOf(e.Machine, e.ID); s != nil {
		s.MergeBatch(e.ID, e.Matches)
	}
}

func (a *Area) searchDone(e SearchDone) {
	if s := a.searchOf(e.Machine, e.ID); s != nil {
		sum := e.Summary
		s.Finish(e.ID, &sum, e.Error)
	}
}

// ReadChanges reads the folder's git status (readChanges).
func (a *Area) ReadChanges(t Target) {
	a.state(t).changes.loading = true
	shell.Go(a.s, func() (remoteproto.GitStatus, error) { return a.b.GitStatus(t.Machine, t.Folder) }, func(g remoteproto.GitStatus, err error) {
		c := &a.state(t).changes
		c.loading, c.loaded = false, true
		if err != nil {
			c.files, c.err = nil, CleanError(err)
			return
		}
		c.branch, c.operation, c.files, c.truncated, c.err = g.Branch, g.Operation, g.Files, g.Truncated, ""
		c.included = StillChanged(c.included, g.Files)
	})
}

// refreshChangesIfShown: after a save, when the panel has them.
func (a *Area) refreshChangesIfShown(t Target) {
	if st := a.files[t.key()]; st != nil && st.changes.loaded {
		a.ReadChanges(t)
	}
}

// Commit commits the included files with message (commit).
func (a *Area) Commit(t Target, message string, done func(ok bool)) {
	c := &a.state(t).changes
	c.committing = true
	paths := CommitPaths(c.included, c.files)
	shell.Go(a.s, func() (string, error) { return a.b.GitCommit(t.Machine, t.Folder, message, paths) }, func(hash string, err error) {
		c := &a.state(t).changes
		c.committing = false
		if err != nil {
			a.s.Toast(CleanError(err), shell.ToastError)
		} else {
			c.included = nil
			a.s.Toast("Committed "+hash, shell.ToastInfo)
		}
		if done != nil {
			done(err == nil)
		}
		a.ReadChanges(t)
	})
}

// ReadRunConfigs reads the folder's run configurations (RunSection).
func (a *Area) ReadRunConfigs(t Target) {
	name := a.MachineName(t.Machine)
	shell.Go(a.s, func() (RunConfigs, error) { return a.b.RunConfigs(t.Machine, t.Folder) }, func(rc RunConfigs, err error) {
		r := &a.state(t).runs
		r.loaded = true
		if err != nil {
			r.failed = ErrorText(err)
			if IsTooOld(err) {
				r.failed = TooOldNotice(name)
			}
			return
		}
		r.failed, r.configs, r.err = "", rc.Configs, rc.Error
	})
}

// ShowGitDiff opens a read-only diff of HEAD against the file on the
// machine; a deleted file has an empty right side (showDiff).
func (a *Area) ShowGitDiff(t Target, f remoteproto.GitFile) {
	name := a.MachineName(t.Machine)
	type sides struct{ head, now *File }
	shell.Go(a.s, func() (sides, error) {
		var out sides
		if f.Kind != "untracked" {
			p := f.OrigPath
			if p == "" {
				p = f.Path
			}
			h, err := a.b.GitShow(t.Machine, t.Folder, p)
			if err != nil {
				return out, err
			}
			out.head = &h
		}
		if f.Kind != "deleted" {
			n, err := a.b.ReadFile(t.Machine, t.Folder, f.Path)
			if err != nil {
				return out, err
			}
			out.now = &n
		}
		return out, nil
	}, func(s sides, err error) {
		if err != nil {
			a.s.Toast(CleanError(err), shell.ToastError)
			return
		}
		d := DiffData{Path: f.Path, BaseLabel: "HEAD", Label: name}
		for _, x := range []*File{s.head, s.now} {
			if x != nil && (x.Binary || x.ReadOnly || x.Truncated) {
				d.Note = "Too large or binary to compare"
			}
		}
		if s.head != nil {
			d.Base = s.head.Content
		}
		if s.now != nil {
			d.Current = s.now.Content
		}
		a.OpenDiff(AddressName(Address{t.Machine, t.Folder, f.Path}), d)
	})
}

// ---- the panel -------------------------------------------------------------------

type panel struct {
	a      *Area
	u      *ui
	shown  string // the workspace last drawn, to read it when it changes
	closed map[string]bool
	regex  bool
	cased  bool
	word   bool
}

func newPanel(a *Area) *panel {
	return &panel{a: a, u: newUI(a.s), closed: map[string]bool{"Search": true, "Run and Debug": true}}
}

// Focus is a no-op: the panel has no first field to focus.
func (p *panel) Focus() {}

func (p *panel) section(title string, body func() []layout.Widget) []layout.Widget {
	u := p.u
	mark := "▾ "
	if p.closed[title] {
		mark = "▸ "
	}
	out := []layout.Widget{u.link("sec:"+title, u.heading(mark+title, 14), func() { p.closed[title] = !p.closed[title] })}
	if !p.closed[title] {
		out = append(out, body()...)
	}
	return out
}

// Layout draws the panel for the workspace it shows.
func (p *panel) Layout(gtx C) D {
	a, u := p.a, p.u
	t, ok := a.panelTarget()
	if !ok {
		return u.page(gtx, []layout.Widget{u.text("Open a remote workspace to see its files.", "--fg-muted")})
	}
	connected := ActionsEnabled(a.Link(t.Machine))
	if key := t.key() + "|" + boolKey(connected); key != p.shown {
		// Read when shown and when the link comes up.
		p.shown = key
		if connected {
			u.later(func() {
				a.refreshAll(t)
				if st := a.state(t); !st.runs.loaded {
					a.ReadRunConfigs(t)
				}
			})
		}
	}
	name := a.MachineName(t.Machine)
	trusted := false
	for _, f := range a.folders[t.Machine] {
		if f.Path == t.Folder {
			trusted = f.Trusted
		}
	}
	rows := []layout.Widget{u.heading("Remote", 14)}
	if ts := a.openTargets(); len(ts) > 1 {
		sel := get(u.sels, "target")
		sel.Value = t.key()
		opts := make([]controls.Option, len(ts))
		for i, x := range ts {
			opts[i] = controls.Option{Value: x.key(), Label: a.MachineName(x.Machine) + " ▸ " + AddressName(Address{x.Machine, x.Folder, ""})}
		}
		rows = append(rows, func(gtx C) D {
			d := sel.Layout(gtx, u.k, controls.SelectProps{Options: opts, Size: controls.SM, Block: true})
			if sel.Changed() {
				for _, x := range ts {
					if x.key() == sel.Value {
						x := x
						u.later(func() { a.current = &x })
					}
				}
			}
			return d
		})
	} else {
		rows = append(rows, u.text(name+" ▸ "+AddressName(Address{t.Machine, t.Folder, ""}), ""))
	}
	trustColor := "--fg-muted"
	if !trusted {
		trustColor = "--warn"
	}
	rows = append(rows, u.wrap(TrustLine(trusted, name), trustColor))
	switch serves, known := a.serves[t.Machine]; {
	case !connected:
		rows = append(rows, u.text("Not connected to "+name+".", ""),
			u.small("connect", "Connect", controls.Primary, false, func() { a.Connect(t.Machine, nil) }))
	case known && !serves:
		rows = append(rows, u.wrap("Flint on "+name+" is too old to show its files: update it. Settings ▸ Machines shows the install steps.", ""))
	default:
		rows = append(rows, p.section("Files", func() []layout.Widget { return p.filesSection(t) })...)
		rows = append(rows, p.section("Search", func() []layout.Widget { return p.searchSection(t) })...)
		rows = append(rows, p.section("Run and Debug", func() []layout.Widget { return p.runSection(t, name, trusted) })...)
		rows = append(rows, p.section("Changes", func() []layout.Widget { return p.changesSection(t, name, trusted) })...)
	}
	return u.page(gtx, rows)
}

func boolKey(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func (p *panel) filesSection(t Target) []layout.Widget {
	a, u := p.a, p.u
	st := a.state(t)
	in, inW := u.input("open", controls.InputProps{Size: controls.SM, Placeholder: "Open file: src/main.go"})
	field := func(gtx C) D {
		d := inW(gtx)
		if text, ok := in.Submitted(); ok && strings.TrimSpace(text) != "" {
			u.later(func() {
				rel, why := CheckOpenPath(text)
				if why != "" {
					a.s.Toast(why, shell.ToastError)
					return
				}
				a.OpenFile(Address{t.Machine, t.Folder, rel}, 0)
				in.SetText("")
			})
		}
		return d
	}
	out := []layout.Widget{row(0, field, u.small("refreshtree", "Refresh", controls.Plain, false, func() { a.RefreshTree(t) }))}
	if st.tree == nil {
		return append(out, u.text("Loading…", "--fg-muted"))
	}
	if st.tree.Error != "" {
		out = append(out, u.wrap(st.tree.Error, "--danger"))
	}
	for _, r := range st.tree.VisibleRows() {
		r := r
		mark := "  "
		if r.Kind == "dir" {
			mark = "▸ "
			if r.Expanded {
				mark = "▾ "
			}
		}
		color := ""
		label := r.Name
		if r.Disabled {
			color, label = "--fg-faint", r.Name+" "+r.Reason
		}
		var size layout.Widget
		if r.Kind == "file" && r.Size > 0 {
			size = u.text(FormatSize(r.Size), "--fg-muted")
		}
		line := indent(r.Depth*14, row(0, u.text(mark+label, color), size))
		if r.Disabled {
			out = append(out, line)
			continue
		}
		out = append(out, u.link("tree:"+r.Path, line, func() {
			if r.Kind == "dir" {
				a.ToggleDir(t, r.Path)
			} else {
				a.OpenFile(Address{t.Machine, t.Folder, r.Path}, 0)
			}
		}))
	}
	return out
}

func (p *panel) searchSection(t Target) []layout.Widget {
	a, u := p.a, p.u
	st := a.state(t)
	q, qW := u.input("query", controls.InputProps{Size: controls.SM, Placeholder: "Search"})
	inc, incW := u.input("include", controls.InputProps{Size: controls.SM, Placeholder: "Include: *.go, src/**"})
	exc, excW := u.input("exclude", controls.InputProps{Size: controls.SM, Placeholder: "Exclude: vendor/**"})
	go1 := func() {
		a.Search(t, SearchOptions{Query: q.Text(), Regex: p.regex, CaseSensitive: p.cased, WholeWord: p.word, Include: inc.Text(), Exclude: exc.Text()})
	}
	query := func(gtx C) D {
		d := qW(gtx)
		if _, ok := q.Submitted(); ok {
			u.later(go1)
		}
		return d
	}
	running := st.search != nil && !st.search.Done
	var stop layout.Widget
	if running {
		stop = u.small("stop", "Stop", controls.Plain, false, func() {
			go func() { _ = a.b.CancelSearch(t.Machine) }()
		})
	}
	out := []layout.Widget{query,
		row(-1,
			u.check("regex", p.regex, controls.CheckboxProps{Label: "Regex"}, func() { p.regex = !p.regex }),
			u.check("case", p.cased, controls.CheckboxProps{Label: "Case"}, func() { p.cased = !p.cased }),
			u.check("word", p.word, controls.CheckboxProps{Label: "Word"}, func() { p.word = !p.word })),
		incW, excW,
		row(-1, u.small("search", "Search", controls.Primary, strings.TrimSpace(q.Text()) == "", go1), stop),
	}
	if st.search == nil {
		return out
	}
	color := "--fg-muted"
	if st.search.Error != "" {
		color = "--danger"
	}
	out = append(out, u.wrap(st.search.Note(), color))
	for _, g := range GroupByFile(st.search.Matches) {
		out = append(out, row(-1, u.text(g.Path, ""), u.text(itoa(len(g.Matches)), "--fg-muted")))
		for i, m := range g.Matches {
			m := m
			out = append(out, u.link("match:"+g.Path+":"+itoa(i), indent(8, row(1, u.text(itoa(m.Line), "--fg-muted"), u.text(strings.TrimSpace(m.Text), ""))),
				func() { a.OpenFile(Address{t.Machine, t.Folder, m.Path}, m.Line) }))
		}
	}
	return out
}

func (p *panel) runSection(t Target, name string, trusted bool) []layout.Widget {
	a, u := p.a, p.u
	r := a.state(t).runs
	if !r.loaded {
		return []layout.Widget{u.text("Loading…", "--fg-muted")}
	}
	if r.failed != "" {
		return []layout.Widget{u.wrap(r.failed, "--danger")}
	}
	out := []layout.Widget{u.small("refreshruns", "Refresh", controls.Plain, false, func() { a.ReadRunConfigs(t) })}
	if r.err != "" {
		out = append(out, u.wrap(r.err, "--danger"))
	}
	if !trusted {
		out = append(out, u.wrap("Debugging runs this folder’s code, so "+name+" refuses it in Restricted Mode.", "--warn"))
	}
	if len(r.configs) == 0 {
		out = append(out, u.text("No run configurations in this folder on "+name+".", "--fg-muted"))
	}
	for _, c := range r.configs {
		kind := c.Type
		if c.Detected {
			kind += " · detected"
		}
		// Debug runs in the run area's debugger (store/debug.ts); a
		// configuration that can't be debugged shows why.
		act := u.text(DebugWhy(c), "--fg-faint")
		if DebugWhy(c) == "" {
			c := c
			act = u.small("debug:"+t.key()+":"+c.ID, "Debug", controls.Plain, a.debugging, func() { a.DebugConfig(t, name, c) })
		}
		out = append(out, row(0, u.text(c.Name, ""), u.text(kind, "--fg-muted"), act))
	}
	return out
}

func (p *panel) changesSection(t Target, name string, trusted bool) []layout.Widget {
	a, u := p.a, p.u
	c := &a.state(t).changes
	head := ""
	switch {
	case c.branch != "":
		head = "Branch " + c.branch
	case c.loaded && c.err == "":
		head = "Detached HEAD"
	}
	out := []layout.Widget{row(0, u.text(head, "--fg-muted"), u.small("refreshchanges", "Refresh", controls.Plain, c.loading, func() { a.ReadChanges(t) }))}
	if c.err != "" {
		out = append(out, u.wrap(c.err, "--danger"))
	}
	if c.operation != "" {
		out = append(out, u.text(c.operation, "--fg-muted"))
	}
	groups := GroupChanges(c.files)
	if c.loaded && c.err == "" && len(groups) == 0 {
		out = append(out, u.text("No changes", "--fg-muted"))
	}
	for _, g := range groups {
		g := g
		out = append(out, u.check("group:"+g.ID, GroupIncluded(c.included, g),
			controls.CheckboxProps{Label: g.Title + " " + itoa(len(g.Files))},
			func() { c.included = ToggleGroup(c.included, g) }))
		for _, f := range g.Files {
			f := f
			out = append(out, indent(16, row(1,
				u.check("file:"+f.Path, containsStr(c.included, f.Path), controls.CheckboxProps{}, func() { c.included = ToggleIncluded(c.included, f.Path) }),
				u.link("diff:"+f.Path, row(0, u.text(f.Path, ""), u.text(f.Kind, "--fg-muted")), func() { a.ShowGitDiff(t, f) }))))
		}
	}
	if c.truncated {
		out = append(out, u.text("Only the first 5,000 changed files are shown.", "--fg-muted"))
	}
	msg, msgW := u.area("commitmsg:"+t.key(), controls.TextAreaProps{Size: controls.SM, Placeholder: "Commit message"})
	ok, why := CommitState(trusted, name, msg.Text(), len(c.included))
	out = append(out, msgW, u.small("commit", "Commit", controls.Primary, !ok || c.committing, func() {
		a.Commit(t, msg.Text(), func(done bool) {
			if done {
				msg.SetText("")
			}
		})
	}))
	if !ok && why != "" && len(c.included) > 0 {
		out = append(out, u.wrap(why, "--fg-muted"))
	}
	return out
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
