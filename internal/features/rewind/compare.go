package rewind

import (
	"cmp"
	"context"
	"maps"
	"path"
	"slices"

	"flint/internal/filehistory"
	"flint/internal/git"
	"flint/internal/redact"
	"flint/internal/workspace"
)

const (
	// maxChanges bounds the files listed of one turn.
	maxChanges = 2000
	// maxBatch bounds the bytes read from a commit at once.
	maxBatch = 32 << 20
)

// compare lists what is different in the folder of before now, with the
// texts from before in the store. partial: something could not be compared.
func compare(ctx context.Context, before Snapshot, blobs *filehistory.Blobs, maxSize int64) (changes []Change, partial bool, err error) {
	repo, prefix, err := repoOf(ctx, before.Root)
	if err != nil {
		return nil, true, err
	}
	paths := map[string]bool{}
	for p := range before.Files {
		paths[p] = true
	}
	if (repo != nil) != (before.Head != "" || before.Branch != "") {
		// git init or its opposite: only what was read before can be told.
		repo, partial = nil, true
	} else if repo != nil {
		st, err := repo.Status(ctx)
		if err != nil {
			return nil, true, err
		}
		for _, p := range dirty(st, prefix) {
			paths[p] = true
		}
		if before.Head != "" && st.Head != "" && st.Head != before.Head {
			moved, over, err := repo.ChangedBetween(ctx, before.Head, st.Head, 4*maxChanges)
			if err != nil {
				return nil, true, err
			}
			partial = over
			for _, p := range below(prefix, moved) {
				paths[p] = true
			}
		}
	} else {
		files, err := workspace.ListFiles(ctx, before.Root)
		if err != nil {
			return nil, true, err
		}
		for _, p := range files[:min(len(files), maxPlainEntries)] {
			if validRel(p) {
				paths[p] = true
			}
		}
		partial = len(files) > maxPlainEntries
	}

	now, err := openReader(before.Root, nil, maxSize)
	if err != nil {
		return nil, true, err
	}
	defer now.close()
	committed := map[string]State{} // now, of files that were as committed
	ignoring := false
	for _, p := range slices.Sorted(maps.Keys(paths)) {
		if ctx.Err() != nil {
			return nil, true, ctx.Err()
		}
		was, noted := before.Files[p]
		after := now.state(p, was, before.Taken)
		if !noted && before.Head != "" {
			committed[p] = after
			continue
		}
		if !noted {
			was = State{Gone: true}
		}
		if !was.same(after) {
			changes = append(changes, Change{Path: p, Before: was, After: after})
			ignoring = ignoring || ignoreFile(p)
		}
	}
	if len(committed) > 0 {
		more, err := fromCommit(ctx, repo, prefix, before.Head, committed, blobs, maxSize)
		if err != nil {
			return nil, true, err
		}
		for _, c := range more {
			ignoring = ignoring || ignoreFile(c.Path)
		}
		changes = append(changes, more...)
	}
	for i := range changes {
		// A new file that is older than the turn, or that appears when the
		// ignore rules change, was ignored: it may have been there.
		if c := &changes[i]; c.Before.Gone && !c.After.Gone && (ignoring || c.After.ModTime < before.Taken) {
			c.Before = State{Skip: skipIgnored}
		}
	}
	slices.SortFunc(changes, func(a, b Change) int { return cmp.Compare(a.Path, b.Path) })
	if len(changes) > maxChanges {
		changes, partial = changes[:maxChanges], true
	}
	return changes, partial, nil
}

// ignoreFile: git's or ripgrep's list of what not to look at.
func ignoreFile(p string) bool {
	switch path.Base(p) {
	case ".gitignore", ".ignore", ".rgignore":
		return true
	}
	return false
}

// fromCommit compares files that were as commit head has them with what they
// are now. Only texts that changed are stored.
func fromCommit(ctx context.Context, repo *git.Repo, prefix, head string, now map[string]State, blobs *filehistory.Blobs, maxSize int64) ([]Change, error) {
	paths := make([]string, 0, len(now))
	for p := range now {
		paths = append(paths, prefix+p)
	}
	slices.Sort(paths)
	tree, err := repo.FilesAt(ctx, head, paths)
	if err != nil {
		return nil, err
	}
	var out []Change
	add := func(p string, before State) {
		if after := now[p]; !before.same(after) {
			out = append(out, Change{Path: p, Before: before, After: after})
		}
	}
	batch, size := map[string]git.TreeFile{}, int64(0)
	flush := func() error {
		texts, err := repo.CheckoutTexts(ctx, head, batch)
		if err != nil {
			return err
		}
		for full, f := range batch {
			p := full[len(prefix):]
			text, ok := texts[full]
			if !ok {
				add(p, State{Skip: skipFilter, Size: f.Size})
				continue
			}
			before := State{Hash: filehistory.Hash(text), Size: int64(len(text)), Exec: f.Exec && hasExec}
			if !before.same(now[p]) {
				if _, err := blobs.Put(text); err != nil {
					return err
				}
			}
			add(p, before)
		}
		batch, size = map[string]git.TreeFile{}, 0
		return nil
	}
	for _, full := range paths {
		p := full[len(prefix):]
		f, ok := tree[full]
		switch {
		case !ok:
			add(p, State{Gone: true})
		case !f.Regular:
			add(p, State{Skip: skipLink, Size: f.Size})
		case redact.SecretFile(p):
			add(p, State{Skip: skipSecret, Size: f.Size})
		case f.Size > maxSize:
			add(p, State{Skip: skipLarge, Size: f.Size})
		default:
			if size += f.Size; size > maxBatch && len(batch) > 0 {
				if err := flush(); err != nil {
					return nil, err
				}
				size = f.Size
			}
			batch[full] = f
		}
	}
	return out, flush()
}
