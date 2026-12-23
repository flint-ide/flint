package rewind

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"flint/internal/agentsession"
	"flint/internal/feature"
	"flint/internal/pathcmp"
)

const (
	// snapshotTime is how long a turn waits for its snapshot at most.
	snapshotTime = 3 * time.Second
	// maxSlow is how many times in a row a folder may take longer before
	// Flint leaves it alone for slowPause.
	maxSlow   = 2
	slowPause = 10 * time.Minute
	// settleTime bounds looking at what a turn changed.
	settleTime = time.Minute
	// grace is how far a file's time may be outside the agent's call that
	// wrote it: the call's events and the write race.
	grace = time.Second
	// maxCalls bounds the tool calls noted of one turn.
	maxCalls = 5000
	// maxText bounds the user's message kept with a step.
	maxText = 200
	// pruneAfter is how many stored bytes start a cleanup before its hour.
	pruneAfter = 32 << 20
)

// call is one tool call of the running turn.
type call struct {
	kind       string
	paths      []string // absolute
	start, end time.Time
}

// writes reports whether the call can have changed files it does not name: a
// command, a sub-agent, another program's tool.
func (c *call) writes() bool {
	switch c.kind {
	case agentsession.ToolRead, agentsession.ToolSearch, agentsession.ToolFetch, agentsession.ToolThink:
		return false
	case agentsession.ToolEdit, agentsession.ToolDelete, agentsession.ToolMove:
		return len(c.paths) == 0
	}
	return true
}

func (c *call) edits() bool {
	return c.kind == agentsession.ToolEdit || c.kind == agentsession.ToolDelete || c.kind == agentsession.ToolMove
}

// names reports whether the call is an edit of the file p, or deleted or
// moved a folder it was in.
func (c *call) names(p string) bool {
	return c.edits() && slices.ContainsFunc(c.paths, func(q string) bool {
		return p == q || c.kind != agentsession.ToolEdit && strings.HasPrefix(p, q+string(filepath.Separator))
	})
}

// during reports whether the call ran at t.
func (c *call) during(t time.Time) bool {
	return !t.Before(c.start.Add(-grace)) && !t.After(c.end.Add(grace))
}

// live is what Flint sees of a chat's turn while it runs, and until its
// changes were looked at.
type live struct {
	cwd     string
	folders []string // resolved
	busy    bool
	ended   time.Time
	// position is where the conversation was when the turn ended.
	position string
	calls    map[string]*call
	asked    map[string]string // calls waiting for an answer, by the question
	// yours are files Flint wrote for the user meanwhile, others those that
	// another chat's edits named; shared: another chat worked in a folder.
	yours, others map[string]bool
	shared        bool
}

// tracker notes the files before each turn and what the turn changed.
type tracker struct {
	host  feature.Host
	store *store
	now   func() time.Time

	mu      sync.Mutex
	prompts map[string]string // the message of a turn that is starting
	turns   map[string]*live
	locks   map[string]*sync.Mutex
	slow    map[string]slowness
	// work counts the goroutines looking at turns that ended.
	work sync.WaitGroup
}

func newTracker(h feature.Host) *tracker {
	return &tracker{
		host: h, store: newStore(filepath.Join(h.ConfigDir(), "chat-history")), now: time.Now,
		prompts: map[string]string{}, turns: map[string]*live{}, locks: map[string]*sync.Mutex{}, slow: map[string]slowness{},
	}
}

func (t *tracker) settings() Settings { return Section.Get(t.host.Settings()) }

func (t *tracker) maxSize() int64 { return int64(t.settings().MaxFileKB) << 10 }

// lock takes the chat's record: a turn's start, its end and a restore of one
// chat wait for each other.
func (t *tracker) lock(chat string) (unlock func()) {
	mu := t.mutex(chat)
	mu.Lock()
	return mu.Unlock
}

func (t *tracker) tryLock(chat string) (unlock func(), ok bool) {
	mu := t.mutex(chat)
	return mu.Unlock, mu.TryLock()
}

func (t *tracker) mutex(chat string) *sync.Mutex {
	t.mu.Lock()
	defer t.mu.Unlock()
	mu := t.locks[chat]
	if mu == nil {
		mu = &sync.Mutex{}
		t.locks[chat] = mu
	}
	return mu
}

// record reads what is kept of a chat; continues is the id it had before it
// was reopened. nil when nothing is.
func (t *tracker) record(chat, continues string) (*Record, error) {
	r, err := t.store.load(chat)
	if r != nil || err != nil || continues == "" {
		return r, err
	}
	if r, err = t.store.load(continues); r != nil {
		r.Chat = chat
	}
	return r, err
}

// turnStarting notes the folders of a chat before its agent gets the message.
func (t *tracker) turnStarting(ctx context.Context, turn feature.ChatTurn) {
	t.mu.Lock()
	text := t.prompts[turn.Session]
	delete(t.prompts, turn.Session)
	t.mu.Unlock()

	unlock := t.lock(turn.Session)
	defer unlock()
	rec, err := t.record(turn.Session, turn.Continues)
	if !t.settings().Enabled {
		t.forget(turn.Session)
		if err == nil && rec != nil {
			rec.At = Point{} // the conversation moves on unseen
			_ = t.store.save(rec)
		}
		return
	}
	if err != nil || rec == nil {
		rec = &Record{Chat: turn.Session}
	}
	t.settle(rec)
	rec.Agent, rec.Engine, rec.Cwd = turn.Agent, turn.Engine, turn.Cwd

	step := Step{ID: turn.ID, Kind: stepTurn, Time: t.now().UnixMilli(), Text: text, From: rec.At, First: turn.First, Open: true}
	folders := make([]string, 0, 1+len(turn.Folders))
	for _, f := range slices.Concat([]string{turn.Cwd}, turn.Folders) {
		if real, err := filepath.EvalSymlinks(f); err == nil && filepath.IsAbs(real) && !slices.Contains(folders, real) {
			folders = append(folders, real)
		}
	}
	t.begin(turn.Session, turn.Cwd, folders)

	before := make([]Snapshot, 0, len(folders))
	ctx, cancel := context.WithTimeout(ctx, snapshotTime)
	defer cancel()
	for _, f := range folders {
		sn, err := t.snapshot(ctx, f, rec.Before)
		if err != nil {
			step.Note, step.Open, before = err.Error(), false, nil
			break
		}
		before = append(before, sn)
		step.Folders = append(step.Folders, sn.Folder)
	}
	rec.Before = before
	rec.At = Point{}
	rec.add(step)
	if err := t.store.save(rec); err != nil {
		t.forget(turn.Session) // a full disk: this turn can't be gone back on
	}
}

// slowness is how often in a row a folder took too long, and until when
// that keeps Flint from trying.
type slowness struct {
	times int
	until time.Time
}

var errSlow = errors.New("the folder takes too long to look through before a turn")

func (t *tracker) snapshot(ctx context.Context, folder string, prev []Snapshot) (Snapshot, error) {
	t.mu.Lock()
	slow := t.slow[folder].times >= maxSlow && t.now().Before(t.slow[folder].until)
	t.mu.Unlock()
	if slow {
		return Snapshot{}, errSlow
	}
	var last Snapshot
	if i := slices.IndexFunc(prev, func(s Snapshot) bool { return s.Root == folder }); i >= 0 {
		last = prev[i]
	}
	sn, err := takeSnapshot(ctx, folder, last, t.store.blobs, t.maxSize())
	t.mu.Lock()
	defer t.mu.Unlock()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.slow[folder] = slowness{t.slow[folder].times + 1, t.now().Add(slowPause)}
		return sn, errSlow
	}
	delete(t.slow, folder)
	return sn, err
}

// begin starts following a turn.
func (t *tracker) begin(chat, cwd string, folders []string) {
	l := &live{
		cwd: cwd, folders: folders, busy: true,
		calls: map[string]*call{}, asked: map[string]string{}, yours: map[string]bool{}, others: map[string]bool{},
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for id, o := range t.turns {
		if id != chat && o.busy && overlap(o.folders, folders) {
			o.shared, l.shared = true, true
		}
	}
	t.turns[chat] = l
}

func overlap(a, b []string) bool {
	return slices.ContainsFunc(a, func(x string) bool {
		return slices.ContainsFunc(b, func(y string) bool { return pathcmp.Within(x, y) || pathcmp.Within(y, x) })
	})
}

func (t *tracker) forget(chat string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.turns, chat)
}

// chatEvent takes one event of a chat.
func (t *tracker) chatEvent(e feature.ChatEvent) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if e.Event.Kind == agentsession.KindTurnStart {
		t.prompts[e.Chat] = cutLine(e.Prompt)
		return
	}
	l := t.turns[e.Chat]
	if l == nil || !l.busy {
		return
	}
	now := t.now()
	switch e.Event.Kind {
	case agentsession.KindToolCall, agentsession.KindToolCallUpdate:
		if e.Event.ToolCall != nil {
			t.tool(e.Chat, l, *e.Event.ToolCall, now)
		}
	case agentsession.KindPermission:
		if p := e.Event.Permission; p != nil && p.ToolCall.ID != "" {
			l.asked[p.ID] = p.ToolCall.ID
		}
	case agentsession.KindPermissionSettled:
		// Nothing was written while the question was open.
		if c := l.calls[l.asked[e.Event.RequestID]]; c != nil {
			c.start = now
		}
		delete(l.asked, e.Event.RequestID)
	case agentsession.KindTurnEnd:
		l.busy, l.ended, l.position = false, now, e.Event.Position
		for _, c := range l.calls {
			if c.end.IsZero() {
				c.end = now
			}
		}
		t.work.Go(func() { t.finish(e.Chat) })
	}
}

// tool notes a tool call or an update of one.
func (t *tracker) tool(chat string, l *live, tc agentsession.ToolCall, now time.Time) {
	c := l.calls[tc.ID]
	if c == nil {
		if len(l.calls) >= maxCalls {
			return
		}
		c = &call{start: now}
		l.calls[tc.ID] = c
	}
	if tc.Kind != "" {
		c.kind = tc.Kind
	}
	paths := slices.Clone(tc.Paths)
	for _, d := range tc.Diffs {
		paths = append(paths, d.Path)
	}
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			p = filepath.Join(l.cwd, p)
		}
		if p = key(realPath(p)); !slices.Contains(c.paths, p) {
			c.paths = append(c.paths, p)
		}
	}
	if c.edits() {
		for id, o := range t.turns {
			if id == chat {
				continue
			}
			for _, p := range c.paths {
				o.others[p] = true
			}
		}
	}
	if tc.Status == agentsession.StatusCompleted || tc.Status == agentsession.StatusFailed {
		c.end = now
	}
}

// fileWrites hears that Flint writes files for the user.
func (t *tracker) fileWrites(files []feature.FileWrite) func() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, l := range t.turns {
		for _, f := range files {
			for _, p := range []string{f.Path, f.From} {
				if p != "" {
					l.yours[key(realPath(p))] = true
				}
			}
		}
	}
	return nil
}

// finish looks at what a turn that ended changed.
func (t *tracker) finish(chat string) {
	unlock := t.lock(chat)
	defer unlock()
	t.mu.Lock()
	l := t.turns[chat]
	done := l == nil || l.busy
	t.mu.Unlock()
	if done {
		return // the next turn's start did it
	}
	if rec, err := t.store.load(chat); err == nil && rec != nil {
		t.settle(rec)
		_ = t.store.save(rec)
	}
	t.forget(chat)
}

// settle ends rec's open turn: it compares the folders with its start and
// says of each change whether the agent made it. The chat's lock is held.
func (t *tracker) settle(rec *Record) {
	t.mu.Lock()
	l := t.turns[rec.Chat]
	position := ""
	if l != nil {
		position = l.position
	}
	t.mu.Unlock()
	if n := len(rec.Steps); n > 0 && rec.At == (Point{}) && rec.Steps[n-1].Kind == stepTurn && position != "" {
		rec.At = Point{Session: rec.Chat, Position: position}
	}
	step := rec.open()
	if step == nil {
		return
	}
	if t.host.Context().Err() != nil {
		return // Flint quits: the next start of it looks
	}
	step.Open = false
	ctx, cancel := context.WithTimeout(t.host.Context(), settleTime)
	defer cancel()
	for i, before := range rec.Before {
		changes, partial, err := compare(ctx, before, t.store.blobs, t.maxSize())
		if t.host.Context().Err() != nil {
			step.Open, step.Changes, step.Partial = true, nil, false
			return
		}
		if err != nil {
			step.Partial = true
			continue
		}
		step.Partial = step.Partial || partial
		t.mu.Lock()
		for _, c := range changes {
			c.Folder = i
			c.Why = l.why(filepath.Join(before.Root, filepath.FromSlash(c.Path)), c)
			step.Changes = append(step.Changes, c)
		}
		t.mu.Unlock()
	}
}

// why says why the change c of the file at path may be someone else's than
// the turn's agent; "" when one of its calls explains it. t.mu is held.
func (l *live) why(path string, c Change) string {
	if l == nil {
		return whyRestart
	}
	p := key(path)
	if l.yours[p] {
		return whyYou
	}
	if l.others[p] {
		return whyOther
	}
	// A deletion or a changed mode leaves no time to compare.
	timed := !c.After.Gone && c.Before.Hash != c.After.Hash
	at := time.Unix(0, c.After.ModTime)
	command := false
	for _, call := range l.calls {
		if timed && !call.during(at) {
			continue
		}
		if call.names(p) {
			return ""
		}
		command = command || call.writes()
	}
	switch {
	case l.shared:
		return whyOther
	case command:
		return ""
	}
	return whyUnknown
}

// key names a path for comparing: without case where the file system usually
// has none.
func key(path string) string {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}

// realPath resolves the links of path's folder, not of its last part. A
// folder that is gone keeps its name.
func realPath(path string) string {
	path = filepath.Clean(path)
	dir, rest := filepath.Dir(path), filepath.Base(path)
	for {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return path
		}
		dir, rest = parent, filepath.Join(filepath.Base(dir), rest)
	}
}

// cutLine is the beginning of the first line of text that says something.
func cutLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if r := []rune(strings.TrimSpace(line)); len(r) > maxText {
		return string(r[:maxText]) + "…"
	}
	return strings.TrimSpace(line)
}

// run cleans up until ctx ends.
func (t *tracker) run(ctx context.Context) {
	wait := time.NewTimer(time.Minute)
	defer wait.Stop()
	var last time.Time
	for ; ; wait.Reset(time.Minute) {
		select {
		case <-ctx.Done():
			return
		case <-wait.C:
		}
		if t.now().Sub(last) > time.Hour || t.store.blobs.Added() > pruneAfter {
			// A failure (a full disk) is tried again at the next one.
			_ = t.store.prune(ctx, t.settings().limits(), t.now(), t.tryLock)
			last = t.now()
		}
	}
}
