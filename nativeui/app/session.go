package app

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"flint/nativeui/files"
	"flint/nativeui/session"
	"flint/nativeui/shell"
)

// The session (store/session.ts, lib/sessionSave.ts, the fitting of
// lib/sessionSnapshot.ts): what was open in a project is saved per project
// through SessionAPI and comes back when the folder opens again. The areas
// save and restore their own tab kinds and state (session.Kind,
// session.Part, published on the bus); this file collects them.
//
// Saved: when the tabs change (opened, closed, hidden, shown), the active
// tab changes, the workspace's folders change, an area says so
// (session.Changed: a terminal's title, breakpoints, a run selection) or
// the window loses the focus, debounced by SaveDelay and at most
// SaveMaxWait behind; at once when another folder becomes the project (the
// previous one's) and when Flint quits. A saved tab of a kind no area
// restores here (an area that is not installed) is kept as it was in the
// next save.

// SaveDelay and SaveMaxWait are SAVE_DELAY_MS and SAVE_MAX_WAIT_MS.
const (
	SaveDelay   = 1500 * time.Millisecond
	SaveMaxWait = 10 * time.Second
)

// SaveResult is SessionAPI.Save's answer.
type SaveResult struct {
	Saved       bool
	Size, Limit int
}

type sessionState struct {
	root  string   // the project whose session is followed ("" none)
	roots []string // its workspace folders, the project's first

	kinds []session.Kind
	parts []session.Part

	restoring bool
	restored  string // the root whose restore finished
	after     []session.AfterRestore
	carried   []json.RawMessage // saved tabs no Kind restores here

	timer        *time.Timer
	firstPending time.Time
	gen          int // counts schedules, so a stale timer does nothing

	// sessionSaver's state (UI goroutine).
	written, refused map[string]string
	tooLarge, failed bool
	saving           bool
	again            bool
}

// SaveDelays: tests shorten them.
var (
	saveDelay   = SaveDelay
	saveMaxWait = SaveMaxWait
)

func (a *Area) installSession() {
	st := &a.session
	st.written, st.refused = map[string]string{}, map[string]string{}
	shell.Subscribe(a.s.Bus, func(k session.Kind) { st.kinds = append(st.kinds, k) })
	shell.Subscribe(a.s.Bus, func(p session.Part) { st.parts = append(st.parts, p) })
	shell.Subscribe(a.s.Bus, func(r session.AfterRestore) {
		if r.Root == st.restored || r.Root != st.root {
			r.Run()
			return
		}
		st.after = append(st.after, r)
	})
	shell.Subscribe(a.s.Bus, func(e shell.WorkspaceChanged) {
		roots := e.Workspace.Roots
		if len(roots) == 0 {
			return
		}
		if roots[0] != st.root {
			if st.root != "" {
				a.saveSession(st.root, false) // the previous project's, as it is now
			}
			st.root, st.roots = roots[0], slices.Clone(roots)
			a.restoreSession(st.root)
			return
		}
		if !slices.Equal(roots, st.roots) {
			st.roots = slices.Clone(roots)
			a.scheduleSave()
		}
	})
	schedule := func() { a.scheduleSave() }
	shell.Subscribe(a.s.Bus, func(shell.TabsChanged) { schedule() })
	shell.Subscribe(a.s.Bus, func(shell.ActiveTabChanged) { schedule() })
	shell.Subscribe(a.s.Bus, func(session.Changed) { schedule() })
	// Cursor moves and terminal output change no tab: caught when the
	// window loses the focus.
	shell.Subscribe(a.s.Bus, func(e shell.WindowFocus) {
		if !e.Focused {
			schedule()
		}
	})
}

// folders are the workspace folders saved with root's session.
func (a *Area) folders(root string) session.Folders {
	st := &a.session
	if len(st.roots) > 0 && st.roots[0] == root {
		return session.Folders{Roots: slices.Clone(st.roots), Exists: a.b.Exists}
	}
	return session.Folders{Roots: []string{root}, Exists: a.b.Exists}
}

// restoreSession reopens root's saved session (restoreSession): the
// attached folders are attached, the areas' state applied, then the tabs
// reopen in order and the active one comes to the front.
func (a *Area) restoreSession(root string) {
	st := &a.session
	st.restoring = true
	st.carried = nil
	kinds := slices.Clone(st.kinds)
	type prepared struct {
		snap *session.Snapshot
		prep map[int]any // by index into kinds
	}
	shell.Go(a.s, func() (prepared, error) {
		snap := session.Parse(a.b.LoadSession(root))
		if snap == nil {
			return prepared{}, nil
		}
		f := session.Folders{Roots: append([]string{root}, snap.Roots...), Exists: a.b.Exists}
		p := prepared{snap: snap, prep: map[int]any{}}
		for i, k := range kinds {
			if k.Prepare == nil {
				continue
			}
			var mine []json.RawMessage
			for _, t := range snap.Tabs {
				if session.Match(kinds, t) == i {
					mine = append(mine, t)
				}
			}
			if len(mine) > 0 {
				p.prep[i] = k.Prepare(mine, f)
			}
		}
		return p, nil
	}, func(p prepared, _ error) {
		if st.root != root {
			return // another folder was opened meanwhile
		}
		if p.snap != nil {
			a.applySession(root, p.snap, kinds, p.prep)
		}
		st.restoring = false
		st.restored = root
		after := st.after
		st.after = nil
		for _, r := range after {
			if r.Root == root {
				r.Run()
			}
		}
	})
}

func (a *Area) applySession(root string, snap *session.Snapshot, kinds []session.Kind, prep map[int]any) {
	st := &a.session
	// The folders it attached come back (attachSaved); the tabs in them
	// are restored with the rest.
	for _, r := range snap.Roots {
		if !slices.Contains(st.roots, r) {
			a.s.Bus.Publish(files.AddRootRequest{Path: r})
		}
	}
	f := session.Folders{Roots: append([]string{root}, snap.Roots...), Exists: a.b.Exists}
	if snap.RunConfig != "" {
		if snap.RunConfigs == nil {
			snap.RunConfigs = map[string]string{}
		}
		if _, ok := snap.RunConfigs[root]; !ok {
			snap.RunConfigs[root] = snap.RunConfig
		}
	}
	for _, p := range st.parts {
		if p.Restore != nil {
			p.Restore(snap, f)
		}
	}
	ids := make([]string, len(snap.Tabs))
	for i, t := range snap.Tabs {
		k := session.Match(kinds, t)
		if k < 0 {
			st.carried = append(st.carried, t)
			continue
		}
		ids[i] = kinds[k].Restore(t, prep[k], f)
	}
	if snap.Active >= 0 && snap.Active < len(ids) && ids[snap.Active] != "" {
		a.s.ActivateTab(ids[snap.Active])
	}
}

// scheduleSave is the debounced save, at most saveMaxWait behind.
func (a *Area) scheduleSave() {
	st := &a.session
	if st.restoring || st.root == "" {
		return
	}
	now := time.Now()
	if st.firstPending.IsZero() {
		st.firstPending = now
	}
	wait := max(0, min(saveDelay, st.firstPending.Add(saveMaxWait).Sub(now)))
	st.gen++
	gen := st.gen
	if st.timer != nil {
		st.timer.Stop()
	}
	st.timer = time.AfterFunc(wait, func() {
		a.s.Post(func() {
			if st.gen == gen {
				a.saveSession(st.root, false)
			}
		})
	})
}

// SaveSessionNow saves the project's session before Flint quits
// (store/quit.ts): on the calling (UI) goroutine, so quitting can't outrun it.
func (a *Area) SaveSessionNow() { a.saveSession(a.session.root, true) }

// saveSession saves root's session now; pending autosaves are folded in.
func (a *Area) saveSession(root string, now bool) {
	st := &a.session
	st.gen++
	if st.timer != nil {
		st.timer.Stop()
	}
	st.firstPending = time.Time{}
	if root == "" || st.restoring {
		return
	}
	pending, active, snap := a.capture(root)
	carried := slices.Clone(st.carriedFor(root))
	build := func() (string, int, *session.Fitted) {
		var tabs []json.RawMessage
		act := -1
		for i, p := range pending {
			v := p()
			if v == nil {
				continue
			}
			raw, err := json.Marshal(v)
			if err != nil {
				continue
			}
			if i == active {
				act = len(tabs)
			}
			tabs = append(tabs, raw)
		}
		tabs = append(tabs, carried...)
		snap.Active, snap.Tabs = act, tabs
		return fit(snap)
	}
	if now {
		data, size, _ := build()
		a.send(root, data, size, true)
		return
	}
	if st.saving {
		st.again = true
		return
	}
	st.saving = true
	shell.Go(a.s, func() (fitted, error) {
		data, size, _ := build()
		return fitted{data, size}, nil
	}, func(f fitted, _ error) {
		a.send(root, f.data, f.size, false)
	})
}

type fitted struct {
	data string // "" when over the limit
	size int
}

// carriedFor: the carried tabs belong to the session they were read from.
func (st *sessionState) carriedFor(root string) []json.RawMessage {
	if root != st.root {
		return nil
	}
	return st.carried
}

// capture asks the areas for root's session (captureAll): the saved tabs
// as functions to run off the UI goroutine, the index among them of the
// active tab, and the snapshot with the areas' other state.
func (a *Area) capture(root string) (pending []func() any, active int, snap *session.Snapshot) {
	st := &a.session
	f := a.folders(root)
	snap = &session.Snapshot{Version: session.Version, Active: -1, Breakpoints: map[string][]int{}}
	active = -1
	for _, id := range a.s.Tabs() {
		t, ok := a.s.Tab(id)
		if !ok {
			continue
		}
		for _, k := range st.kinds {
			if k.Tab != t.Kind || k.Save == nil {
				continue
			}
			if p := k.Save(t, f); p != nil {
				if id == a.s.ActiveTab() {
					active = len(pending)
				}
				pending = append(pending, p)
				break
			}
		}
	}
	for _, p := range st.parts {
		if p.Save != nil {
			p.Save(snap, f)
		}
	}
	if len(f.Roots) > 1 {
		snap.Roots = f.Roots[1:]
	}
	return pending, active, snap
}

// send is sessionSaver: the JSON goes to Go when it differs from what was
// last written and from what Go last refused; two problems are told once
// each until a save succeeds.
func (a *Area) send(root, data string, size int, now bool) {
	st := &a.session
	finish := func() {
		if now {
			return
		}
		st.saving = false
		if st.again {
			st.again = false
			a.saveSession(st.root, false)
		}
	}
	if data == "" {
		a.notSaved(size, session.Limit)
		finish()
		return
	}
	if st.written[root] == data || st.refused[root] == data {
		finish()
		return
	}
	done := func(res SaveResult, err error) {
		switch {
		case err != nil:
			if !st.failed {
				a.s.Toast("Could not save open tabs: "+err.Error(), shell.ToastError)
			}
			st.failed = true
		case !res.Saved:
			st.refused[root] = data
			a.notSaved(res.Size, res.Limit)
		default:
			st.written[root] = data
			delete(st.refused, root)
			st.tooLarge, st.failed = false, false
		}
		finish()
	}
	if now {
		done(a.b.SaveSession(root, data))
		return
	}
	shell.Go(a.s, func() (SaveResult, error) { return a.b.SaveSession(root, data) }, done)
}

func (a *Area) notSaved(size, limit int) {
	st := &a.session
	if st.tooLarge {
		return
	}
	st.tooLarge = true
	text := fmt.Sprintf("Open tabs are no longer being saved: the session is %s even after shortening chats (limit %s). The last saved session is kept.",
		megabytes(size), megabytes(limit))
	a.s.Toast(text, shell.ToastError)
	go a.b.LogSession(text)
}

// megabytes is lib/sessionSave.ts's.
func megabytes(n int) string {
	s := fmt.Sprintf("%.1f", float64(n)/(1<<20))
	return strings.TrimSuffix(s, ".0") + " MB"
}

// terminalLines is TERMINAL_LINES: what fitting keeps of a terminal's output first.
const terminalLines = 100

// fit is fitSnapshot: under session.Budget the snapshot is kept as it is;
// over it, only replay is shortened, in a fixed order that loses the least
// first, until it fits: terminal output to its last lines, chats' older
// items and long text (two levels), terminal output dropped, chats' items
// dropped. Chats go from settled, to dormant (snap.Dormant), to the others,
// the active tab's last. Tabs, drafts and everything else are never
// changed. It returns the JSON ("" when it is still over session.Limit),
// its size, and what was shortened.
func fit(snap *session.Snapshot) (string, int, *session.Fitted) {
	data, _ := json.Marshal(snap)
	if len(data) <= session.Budget {
		return string(data), len(data), nil
	}
	orig := snap.Tabs
	tabs := slices.Clone(orig)
	sizes := make([]int, len(tabs))
	total := 0
	for i, t := range tabs {
		sizes[i] = len(t)
		total += len(t)
	}
	// Everything but the tabs (and the commas between them).
	rest := *snap
	rest.Tabs, rest.Fitted = []json.RawMessage{}, nil
	restJSON, _ := json.Marshal(&rest)
	total += len(restJSON) + max(0, len(tabs)-1)
	terms, chats := map[int]bool{}, map[int]bool{}
	fittedSize := func() int {
		if len(terms) == 0 && len(chats) == 0 {
			return 0
		}
		b, _ := json.Marshal(session.Fitted{Chats: len(chats), Terminals: len(terms)})
		return len(`,"fitted":`) + len(b)
	}
	fits := func() bool { return total+fittedSize() <= session.Budget }
	replace := func(i int, v any, changed map[int]bool) {
		raw, err := json.Marshal(v)
		if err != nil {
			return
		}
		total += len(raw) - sizes[i]
		sizes[i] = len(raw)
		tabs[i] = raw
		changed[i] = true
	}
	var termIdx []int
	for i, t := range tabs {
		if session.KindOf(t) == "terminal" {
			termIdx = append(termIdx, i)
		}
	}
	cutTerminals := func(cut func(string) string) bool {
		for _, i := range termIdx {
			var t session.TerminalTab
			if json.Unmarshal(tabs[i], &t) == nil {
				if out := cut(t.Output); out != t.Output {
					t.Output = out
					replace(i, t, terms)
				}
			}
			if fits() {
				return true
			}
		}
		return false
	}
	chatIdx, saved := chatOrder(snap)
	cutChats := func(level int) bool {
		for _, i := range chatIdx {
			o := saved[i]
			c, changed := session.ChatAtLevel(o.Chat.Chat, level)
			if changed {
				t := o
				t.Chat.Chat = c
				// "messages" once items were left out (here or in an earlier
				// save), "details" when only long text and diffs were cut.
				t.Chat.Shortened = session.ShortenedDetails
				if o.Chat.Shortened == session.ShortenedMessages || len(c.Items) < len(o.Chat.Chat.Items) {
					t.Chat.Shortened = session.ShortenedMessages
				}
				replace(i, t, chats)
			}
			if fits() {
				return true
			}
		}
		return false
	}
	_ = cutTerminals(lastLines) || cutChats(0) || cutChats(1) || cutTerminals(func(string) string { return "" }) || cutChats(2)
	if len(terms) > 0 || len(chats) > 0 {
		snap.Tabs = tabs
		snap.Fitted = &session.Fitted{Chats: len(chats), Terminals: len(terms)}
	}
	data, _ = json.Marshal(snap)
	if len(data) > session.Limit {
		return "", len(data), snap.Fitted
	}
	return string(data), len(data), snap.Fitted
}

// chatOrder are the indexes of the chat tabs, from the one whose replay
// matters least to the active one, and the chats as saved.
func chatOrder(snap *session.Snapshot) ([]int, map[int]session.ChatTab) {
	saved := map[int]session.ChatTab{}
	rank := map[int]int{}
	var idx []int
	for i, raw := range snap.Tabs {
		var t session.ChatTab
		if session.KindOf(raw) != "chat" || json.Unmarshal(raw, &t) != nil {
			continue
		}
		saved[i] = t
		switch {
		case i == snap.Active:
			rank[i] = 3
		case t.Settled:
			rank[i] = 0
		case snap.Dormant[t.Chat.ID]:
			rank[i] = 1
		default:
			rank[i] = 2
		}
		idx = append(idx, i)
	}
	slices.SortStableFunc(idx, func(a, b int) int { return rank[a] - rank[b] })
	return idx, saved
}

// lastLines is the last terminalLines lines of output.
func lastLines(output string) string {
	at := len(output)
	for n := 0; n < terminalLines; n++ {
		at = strings.LastIndexByte(output[:at], '\n')
		if at < 0 {
			return output
		}
	}
	return output[at+1:]
}
