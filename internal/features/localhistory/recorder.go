package localhistory

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"flint/internal/feature"
	"flint/internal/filehistory"
	"flint/internal/git"
	"flint/internal/osfile"
	"flint/internal/pathcmp"
	"flint/internal/settings"
	"flint/internal/workspace"
)

const (
	// maxBatch bounds the files one batch or one scan records.
	maxBatch = 2000
	// maxPending bounds the changed paths waiting for a batch; over it the
	// folder is scanned instead.
	maxPending = 10000
	// maxHeld bounds the texts of Flint's own writes waiting in memory; over
	// it only the paths wait.
	maxHeld = 32 << 20
	// scanTimeout bounds listing a folder's files.
	scanTimeout = time.Minute
	// maxGitWait is how long a batch waits for git's index.lock.
	maxGitWait = 30 * time.Second
	// pruneAfter is how many stored bytes start a cleanup before its hour.
	pruneAfter = 32 << 20

	eventChanged = "localhistory:changed" // the paths that got a version
)

// recorder turns what the app reports into versions, one batch at a time on
// one goroutine; the methods the app calls only take notes.
type recorder struct {
	store *filehistory.Store
	host  feature.Host
	// settle is how long a batch waits for more changes.
	settle time.Duration
	now    func() time.Time
	wake   chan struct{}

	mu      sync.Mutex
	changed map[string]time.Time // changed on disk, when first seen
	scans   map[string]string    // folders to scan, the What of what is found
	writes  []write              // Flint's own, oldest first
	held    int
	chats   chats
	roots   []string // the folders already scanned

	// went are the paths Flint itself renamed or deleted in the last
	// minute; only the goroutine of run uses it.
	went []write
}

// write is one file Flint wrote.
type write struct {
	path, from    string
	what          string
	at            time.Time
	before, after *text // nil: none, or not held
	gone          bool  // the file is not there after it
}

func newRecorder(h feature.Host) *recorder {
	r := &recorder{
		store: filehistory.New(filepath.Join(h.ConfigDir(), "file-history")), host: h,
		settle: time.Second, now: time.Now, wake: make(chan struct{}, 1),
		changed: map[string]time.Time{}, scans: map[string]string{},
	}
	r.chats = chats{byID: map[string]*chat{}, now: func() time.Time { return r.now() }}
	return r
}

func (r *recorder) on() bool { return Section.Get(r.host.Settings()).Enabled }

func (r *recorder) wakeUp() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// filesChanged notes what the watcher saw; no paths means it lost some.
func (r *recorder) filesChanged(root string, paths []string) {
	if !r.on() {
		return
	}
	r.mu.Lock()
	if len(paths) == 0 || len(r.changed)+len(paths) > maxPending {
		r.scans[root] = filehistory.WhatAway
	} else {
		now := r.now()
		for _, p := range paths {
			if _, seen := r.changed[p]; !seen {
				r.changed[p] = now
			}
		}
	}
	r.mu.Unlock()
	r.wakeUp()
}

// fileWrites is called before Flint writes files itself: it reads the texts
// about to be replaced, and the function it returns the new ones.
func (r *recorder) fileWrites(files []feature.FileWrite) func() {
	if !r.on() {
		return nil
	}
	f := newFilter(r.host.Roots(), r.host.ConfigDir(), r.host.Settings())
	r.mu.Lock()
	room := maxHeld - r.held
	r.mu.Unlock()
	hold := func(path string) *text {
		if room <= 0 || !f.named(path) {
			return nil
		}
		t, err := f.read(path)
		if err != nil {
			return nil
		}
		room -= len(t.data)
		return &t
	}
	files = slices.Clone(files)
	before := make([]*text, len(files))
	for i, w := range files {
		// A git operation names files under the repository's resolved path.
		if p, ok := underRoot(f.roots, w.Path); ok {
			files[i].Path = p
		}
		before[i] = hold(files[i].Path)
	}
	return func() {
		at := r.now()
		writes := make([]write, len(files))
		held := 0
		for i, w := range files {
			writes[i] = write{path: w.Path, from: w.From, what: w.What, at: at, before: before[i], after: hold(w.Path), gone: missing(w.Path)}
			held += writes[i].size()
		}
		r.mu.Lock()
		r.writes = append(r.writes, writes...)
		r.held += held
		r.mu.Unlock()
		r.wakeUp()
	}
}

func (w write) size() int {
	n := 0
	for _, t := range []*text{w.before, w.after} {
		if t != nil {
			n += len(t.data)
		}
	}
	return n
}

func (r *recorder) chatEvent(e feature.ChatEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.chats.observe(e)
}

// rootsChanged scans the folders that were opened since.
func (r *recorder) rootsChanged() {
	if !r.on() {
		return
	}
	roots := r.host.Roots()
	r.mu.Lock()
	for _, root := range roots {
		if !slices.Contains(r.roots, root) {
			r.scans[root] = filehistory.WhatOpened
		}
	}
	r.roots = roots
	r.mu.Unlock()
	r.wakeUp()
}

func (r *recorder) settingsChanged(prev, next settings.Settings) {
	was, is := Section.Get(prev), Section.Get(next)
	switch {
	case is.Enabled && !was.Enabled:
		r.mu.Lock()
		r.roots = nil
		r.mu.Unlock()
		r.rootsChanged()
	case !is.Enabled && was.Enabled:
		r.mu.Lock()
		clear(r.changed)
		clear(r.scans)
		r.writes, r.held = nil, 0
		r.mu.Unlock()
	}
}

// run records until ctx ends.
func (r *recorder) run(ctx context.Context) {
	prune := time.NewTimer(30 * time.Second)
	defer prune.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-prune.C:
			r.prune(ctx)
			prune.Reset(time.Hour)
		case <-r.wake:
			if !sleep(ctx, r.settle) {
				return
			}
			r.batch(ctx)
			if r.store.Added() > pruneAfter {
				r.prune(ctx)
			}
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// prune keeps the store within the limits. A failure (a full disk) is tried
// again at the next one.
func (r *recorder) prune(ctx context.Context) {
	_ = r.store.Prune(ctx, Section.Get(r.host.Settings()).limits(), r.now())
}

// batch records everything noted so far.
func (r *recorder) batch(ctx context.Context) {
	r.mu.Lock()
	writes, changed, scans := r.writes, r.changed, r.scans
	r.writes, r.held, r.changed, r.scans = nil, 0, map[string]time.Time{}, map[string]string{}
	r.mu.Unlock()
	if !r.on() {
		return
	}
	b := &batch{r: r, ctx: ctx, filter: newFilter(r.host.Roots(), r.host.ConfigDir(), r.host.Settings()), recorded: map[string]bool{}}
	b.ownWrites(writes)
	for root, what := range scans {
		b.scan(root, what)
	}
	b.outside(changed)
	if len(b.recorded) > 0 {
		r.host.Emit(eventChanged, slices.Sorted(maps.Keys(b.recorded)))
	}
}

// batch is one run of the recorder.
type batch struct {
	r        *recorder
	ctx      context.Context
	filter   *filter
	recorded map[string]bool
}

// add records a text; a store that fails (a full disk) loses this version
// and nothing else.
func (b *batch) add(path string, t text, v filehistory.Version) {
	v.ModTime = t.mtime
	if ok, err := b.r.store.Add(path, t.data, v); err == nil && ok {
		b.recorded[path] = true
	}
}

func (b *batch) deleted(path, moved string, v filehistory.Version) {
	if ok, err := b.r.store.AddDeleted(path, moved, v); err == nil && ok {
		b.recorded[path] = true
	}
}

// ownWrites records what Flint wrote for the user, from the texts read at
// the write, so an agent's change a moment later is a version of its own.
func (b *batch) ownWrites(writes []write) {
	paths := map[string]bool{}
	for _, w := range writes {
		paths[w.path] = true
	}
	files := map[string]file{}
	for _, f := range b.filter.admit(b.ctx, slices.Collect(maps.Keys(paths))) {
		files[f.path] = f
	}
	heads := b.heads(slices.Collect(maps.Values(files)))
	r := b.r
	r.went = slices.DeleteFunc(r.went, func(w write) bool { return r.now().Sub(w.at) > time.Minute })
	for _, w := range writes {
		f, ok := files[w.path]
		if w.from != "" || w.gone {
			r.went = append(r.went, write{path: w.path, from: w.from, at: w.at, gone: w.gone})
		}
		if w.from != "" {
			b.renamed(w, ok)
			continue
		}
		if !ok || w.before != nil && w.after != nil && bytes.Equal(w.before.data, w.after.data) {
			continue
		}
		v := filehistory.Version{Time: w.at.UnixMilli(), Cause: filehistory.Cause{Kind: filehistory.You, What: w.what}}
		if w.before != nil {
			b.replaced(f, *w.before, heads)
		}
		switch {
		case w.gone:
			b.deleted(w.path, "", v)
		case w.after != nil:
			b.add(w.path, *w.after, v)
		}
	}
}

// replaced records the text a write of Flint's replaced, unless it is the
// newest version already.
func (b *batch) replaced(f file, before text, heads map[string]headText) {
	v := filehistory.Version{Time: before.mtime / int64(time.Millisecond), Cause: filehistory.Cause{Kind: filehistory.Before}}
	if last, ok := b.r.store.Last(f.path); ok && !last.Deleted {
		v.Cause.Kind = filehistory.Outside
	}
	if h, ok := heads[f.path]; ok && sameText(h.data, before.data) {
		v.Cause.What, v.Time = filehistory.WhatCommit, h.time
	}
	b.add(f.path, before, v)
}

// renamed carries the history of a file, or of the files of a folder, over
// to the path it was renamed to in Flint.
func (b *batch) renamed(w write, admitted bool) {
	v := filehistory.Version{Time: w.at.UnixMilli(), Cause: filehistory.Cause{Kind: filehistory.You, What: filehistory.WhatRename}}
	if w.after != nil { // one file
		if admitted {
			b.add(w.path, *w.after, withFrom(v, w.from))
		}
		b.deleted(w.from, w.path, v)
		return
	}
	// A folder: only the files with a history have one to carry over.
	olds, err := b.r.store.Within(w.from)
	if err != nil {
		return
	}
	moved := map[string]string{}
	for _, old := range olds {
		if rel, ok := pathcmp.Rel(w.from, old.Path); ok && !old.Deleted {
			moved[filepath.Join(w.path, filepath.FromSlash(rel))] = old.Path
		}
	}
	for _, f := range b.filter.admit(b.ctx, slices.Collect(maps.Keys(moved))) {
		if t, err := b.filter.read(f.real); err == nil {
			b.add(f.path, t, withFrom(v, moved[f.path]))
			b.deleted(moved[f.path], f.path, v)
		}
	}
}

func withFrom(v filehistory.Version, from string) filehistory.Version {
	v.From = from
	return v
}

// outside records changes the watcher saw. What Flint wrote itself is among
// them, and is the newest version already.
func (b *batch) outside(changed map[string]time.Time) {
	if len(changed) == 0 {
		return
	}
	for p := range changed {
		// The watcher's word for a rename Flint made.
		if missing(p) && slices.ContainsFunc(b.r.went, func(w write) bool { return w.from != "" && pathcmp.Within(w.from, p) }) {
			delete(changed, p)
		}
	}
	b.record(b.filter.admit(b.ctx, slices.Collect(maps.Keys(changed))), func(f file, data []byte) filehistory.Version {
		at := changed[f.path]
		if at.IsZero() {
			// Below a folder that went: the folder's own time.
			at = b.r.now()
		}
		if data == nil && slices.ContainsFunc(b.r.went, func(w write) bool { return w.gone && pathcmp.Within(w.path, f.path) }) {
			return filehistory.Version{Time: at.UnixMilli(), Cause: filehistory.Cause{Kind: filehistory.You, What: filehistory.WhatDelete}}
		}
		b.r.mu.Lock()
		defer b.r.mu.Unlock()
		cause, ok := b.r.chats.author(f.real, data, at)
		if !ok {
			cause, _ = b.r.chats.working(f.real, at)
			cause.Kind = filehistory.Outside
		}
		return filehistory.Version{Time: at.UnixMilli(), Cause: cause}
	})
}

// record adds the current text of files that differ from their newest
// version, or that they are gone; before a file's first version comes the
// last commit's. version gives the times and cause of a file's change.
func (b *batch) record(files []file, version func(f file, data []byte) filehistory.Version) {
	// Files with a history first: over the limit those are the ones worked on.
	known := map[string]filehistory.Version{}
	var with, without []file
	for _, f := range files {
		if last, ok := b.r.store.Last(f.path); ok {
			known[f.path] = last
			with = append(with, f)
		} else {
			without = append(without, f)
		}
	}
	files = append(with, without...)
	files = files[:min(len(files), maxBatch)]
	b.waitForGit(files)

	texts := map[string]text{}
	var changed, gone []file
	for _, f := range files {
		if b.ctx.Err() != nil {
			return
		}
		last, some := known[f.path]
		if missing(f.path) {
			gone = append(gone, f)
			continue
		}
		if some && !last.Deleted && b.untouched(f, last) {
			continue
		}
		t, err := b.filter.read(f.real)
		if err != nil || some && !last.Deleted && filehistory.Hash(t.data) == last.Hash {
			continue
		}
		texts[f.path] = t
		changed = append(changed, f)
	}
	gone = append(gone, b.below(gone)...)

	heads := b.heads(append(slices.Clone(changed), gone...))
	for _, f := range changed {
		t, h, committed := texts[f.path], headText{}, false
		if h, committed = heads[f.path]; committed && sameText(h.data, t.data) {
			if _, some := known[f.path]; !some {
				continue // as committed, and never seen otherwise
			}
		}
		v := version(f, t.data)
		if _, some := known[f.path]; !some && committed {
			b.committed(f.path, h, t.data)
		}
		if committed && sameText(h.data, t.data) && v.Cause.Kind == filehistory.Outside {
			v.Cause.What = filehistory.WhatCommit
		}
		b.add(f.path, t, v)
	}
	for _, f := range gone {
		if !missing(f.path) {
			continue // it came back meanwhile: the watcher says so
		}
		if _, some := b.r.store.Last(f.path); !some {
			h, ok := heads[f.path]
			if !ok {
				continue
			}
			b.committed(f.path, h, nil)
		}
		b.deleted(f.path, "", version(f, nil))
	}
}

// untouched reports whether the file is as it was when last was recorded,
// by its size and time.
func (b *batch) untouched(f file, last filehistory.Version) bool {
	h, err := osfile.OpenRegular(f.real)
	if err != nil {
		return false
	}
	defer h.Close()
	info, err := h.Stat()
	return err == nil && last.ModTime != 0 && info.Size() == last.Size && info.ModTime().UnixNano() == last.ModTime
}

// below are the files below the paths that are gone, those with a history
// and those of the last commit: a folder that went is one change to the
// watcher.
func (b *batch) below(gone []file) []file {
	if len(gone) == 0 {
		return nil
	}
	have := map[string]bool{}
	for _, f := range gone {
		have[f.path] = true
	}
	var paths []string
	for _, root := range b.filter.roots {
		all, err := b.r.store.Within(root)
		if err != nil {
			return nil
		}
		for _, v := range all {
			if !v.Deleted && !have[v.Path] && slices.ContainsFunc(gone, func(f file) bool { return pathcmp.Within(f.path, v.Path) }) {
				have[v.Path] = true
				paths = append(paths, v.Path)
			}
		}
	}
	byRepo := map[*git.Repo][]file{}
	for _, f := range gone {
		if f.repo != nil {
			byRepo[f.repo] = append(byRepo[f.repo], f)
		}
	}
	for repo, files := range byRepo {
		rels := make([]string, len(files))
		for i, f := range files {
			rels[i] = f.rel
		}
		entries, err := repo.HeadFiles(b.ctx, rels)
		if err != nil {
			continue
		}
		for _, f := range files {
			for rel := range entries {
				if sub, ok := strings.CutPrefix(rel, f.rel+"/"); ok {
					if p := filepath.Join(f.path, filepath.FromSlash(sub)); !have[p] {
						have[p] = true
						paths = append(paths, p)
					}
				}
			}
		}
	}
	return b.filter.admit(b.ctx, paths[:min(len(paths), maxBatch)])
}

// committed records the last commit's text as what was there before now's.
func (b *batch) committed(path string, h headText, now []byte) {
	data := h.data
	if bytes.Contains(now, []byte("\r\n")) && !bytes.Contains(data, []byte("\r\n")) {
		// git stores LF where core.autocrlf checks out CRLF: keep the file's own.
		data = bytes.ReplaceAll(data, []byte("\n"), []byte("\r\n"))
	}
	b.add(path, text{data: data}, filehistory.Version{
		Time: h.time, Cause: filehistory.Cause{Kind: filehistory.Before, What: filehistory.WhatCommit},
	})
}

// headText is a file's text in the last commit and when that was made (unix
// milliseconds).
type headText struct {
	data []byte
	time int64
}

// lfsPointer starts a file git LFS keeps elsewhere: the commit doesn't hold
// its text.
var lfsPointer = []byte("version https://git-lfs.github.com/spec/")

// heads are the texts the last commit has of files, by path.
func (b *batch) heads(files []file) map[string]headText {
	out := map[string]headText{}
	byRepo := map[*git.Repo][]file{}
	for _, f := range files {
		if f.repo != nil {
			byRepo[f.repo] = append(byRepo[f.repo], f)
		}
	}
	for repo, files := range byRepo {
		rels := make([]string, len(files))
		for i, f := range files {
			rels[i] = f.rel
		}
		entries, err := repo.HeadFiles(b.ctx, rels)
		if err != nil {
			continue
		}
		var ids []string
		room := int64(maxHeld)
		for _, rel := range rels {
			if e, ok := entries[rel]; ok && e.Size <= b.filter.maxSize && room > 0 {
				room -= e.Size
				ids = append(ids, e.Hash)
			}
		}
		blobs, err := repo.Blobs(b.ctx, ids)
		if err != nil {
			continue
		}
		at, err := repo.HeadTime(b.ctx)
		if err != nil {
			continue
		}
		for _, f := range files {
			if data, ok := blobs[entries[f.rel].Hash]; ok && b.filter.keeps(data) && !bytes.HasPrefix(data, lfsPointer) {
				out[f.path] = headText{data: data, time: at * 1000}
			}
		}
	}
	return out
}

// sameText compares a committed text with a file's, whose line ends git may
// have converted.
func sameText(committed, file []byte) bool {
	return bytes.Equal(committed, file) ||
		bytes.Equal(bytes.ReplaceAll(committed, []byte("\r\n"), []byte("\n")), bytes.ReplaceAll(file, []byte("\r\n"), []byte("\n")))
}

// waitForGit waits while git rewrites the work tree of a file's repository (a
// checkout, a rebase), so its steps are one change and HEAD is the new one.
func (b *batch) waitForGit(files []file) {
	locks := map[string]bool{}
	for _, f := range files {
		if f.repo != nil {
			locks[filepath.Join(f.repo.GitDir, "index.lock")] = true
		}
	}
	deadline := time.Now().Add(maxGitWait)
	for lock := range locks {
		for !missing(lock) && time.Now().Before(deadline) {
			if !sleep(b.ctx, 200*time.Millisecond) {
				return
			}
		}
	}
}

// scan records what git doesn't have of a folder: the files changed or new
// against the last commit (every file, in a folder git doesn't know), and
// the ones with a history that changed while nobody watched.
func (b *batch) scan(root, what string) {
	ctx, cancel := context.WithTimeout(b.ctx, scanTimeout)
	defer cancel()
	paths := map[string]bool{}
	if repo, err := git.Open(ctx, root); err == nil {
		st, err := repo.Status(ctx)
		if err != nil {
			return
		}
		resolved, err := filepath.EvalSymlinks(root)
		if err != nil {
			return
		}
		for _, c := range st.Files {
			// Named under root as the user opened it, not as git resolved it.
			if rel, ok := pathcmp.Rel(resolved, filepath.Join(repo.Root, filepath.FromSlash(c.Path))); ok {
				paths[filepath.Join(root, filepath.FromSlash(rel))] = true
			}
		}
	} else if errors.Is(err, git.ErrNotRepository) {
		list, err := workspace.ListFiles(ctx, root)
		if err != nil {
			return
		}
		for _, rel := range list[:min(len(list), maxBatch)] {
			paths[filepath.Join(root, filepath.FromSlash(rel))] = true
		}
	} else {
		return
	}
	if known, err := b.r.store.Within(root); err == nil {
		for _, v := range known {
			if !v.Deleted || !missing(v.Path) {
				paths[v.Path] = true
			}
		}
	}
	files := b.filter.admit(ctx, slices.Collect(maps.Keys(paths)))
	var first, rest []file
	for _, f := range files {
		if _, ok := b.r.store.Last(f.path); ok {
			rest = append(rest, f)
		} else {
			first = append(first, f)
		}
	}
	// A first version is the text as it was found, not a change to it.
	for _, f := range first[:min(len(first), maxBatch)] {
		if ctx.Err() != nil {
			return
		}
		if t, err := b.filter.read(f.real); err == nil {
			b.add(f.path, t, filehistory.Version{
				Time:  t.mtime / int64(time.Millisecond),
				Cause: filehistory.Cause{Kind: filehistory.Before, What: filehistory.WhatOpened},
			})
		}
	}
	b.record(rest, func(f file, data []byte) filehistory.Version {
		v := filehistory.Version{Cause: filehistory.Cause{Kind: filehistory.Outside, What: filehistory.WhatAway}}
		if t, err := b.filter.read(f.real); err == nil && data != nil {
			v.Time = t.mtime / int64(time.Millisecond)
		}
		return v
	})
}

// restorable reports whether a version may be written to path: Flint's own
// folder is never written this way.
func (r *recorder) restorable(path string) error {
	real := realPath(path)
	if inConfig(r.host.ConfigDir(), real) {
		return errors.New("local history does not write Flint's own configuration folder")
	}
	for _, root := range r.host.Roots() {
		resolved, err := filepath.EvalSymlinks(root)
		if err == nil && pathcmp.Within(root, path) && pathcmp.Within(resolved, real) {
			return nil
		}
	}
	return errors.New(path + " is not inside an open folder")
}
