package filehistory

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"flint/internal/config"
)

// Limits bound a store.
type Limits struct {
	// Age is how long a version is kept after another one replaced it, or
	// after the file was deleted.
	Age time.Duration
	// Versions bounds the versions of one file.
	Versions int
	// Bytes bounds the store on disk.
	Bytes int64
}

// fileList is one version list during a Prune.
type fileList struct {
	path     string // of the list
	versions []Version
	changed  bool
}

// Prune drops what is past the limits: versions replaced longer ago than
// Age, the oldest ones over Versions, and over Bytes whatever was replaced
// longest ago. The newest version of a file that exists is dropped only for
// the size. Texts no version names are deleted. When ctx ends it stops
// before changing anything.
func (s *Store) Prune(ctx context.Context, l Limits, now time.Time) error {
	if _, err := os.Lstat(s.dir); errors.Is(err, fs.ErrNotExist) {
		return nil // nothing was ever recorded
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()

	var all []*fileList
	var readErr error
	err = s.lists(func(p string) {
		if readErr != nil || ctx.Err() != nil {
			return
		}
		vs, err := readList(p)
		if err != nil {
			// Unread versions would lose their texts below.
			readErr = err
			return
		}
		all = append(all, &fileList{path: p, versions: vs})
	})
	if err = errors.Join(err, readErr, ctx.Err()); err != nil {
		return err
	}
	cutoff := now.Add(-l.Age).UnixMilli()
	for _, f := range all {
		f.trim(cutoff, l.Versions)
	}

	sizes, err := s.blobSizes()
	if err != nil {
		return err
	}
	trimToSize(all, sizes, l.Bytes)
	if ctx.Err() != nil {
		return ctx.Err()
	}

	used := map[string]bool{}
	for _, f := range all {
		if err := f.write(); err != nil {
			return err
		}
		for _, v := range f.versions {
			used[v.Hash] = true
		}
	}
	for hash := range sizes {
		if !used[hash] {
			if err := os.Remove(s.blobPath(hash)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	s.added.Store(0)
	return nil
}

// trim applies the age and the count.
func (f *fileList) trim(cutoff int64, count int) {
	n := len(f.versions)
	if n == 0 {
		f.changed = true // an empty or unreadable list goes
		return
	}
	last := f.versions[n-1]
	if last.Seen < cutoff && gone(last) {
		f.versions, f.changed = nil, true
		return
	}
	first := 0
	for first < n-1 && (f.versions[first+1].Seen < cutoff || n-first > count) {
		first++
	}
	if first > 0 {
		f.versions, f.changed = f.versions[first:], true
	}
}

// gone reports whether the file of a newest version is not there any more.
func gone(v Version) bool {
	if v.Deleted {
		return true
	}
	_, err := os.Lstat(v.Path)
	return errors.Is(err, fs.ErrNotExist)
}

// trimToSize drops the versions replaced longest ago, then whole files that
// changed longest ago, until the rest fits.
func trimToSize(all []*fileList, sizes map[string]int64, limit int64) {
	refs := map[string]int{}
	var total int64
	for _, f := range all {
		if len(f.versions) > 0 {
			total += block
		}
		for _, v := range f.versions {
			if refs[v.Hash]++; refs[v.Hash] == 1 {
				total += sizes[v.Hash]
			}
		}
	}
	if total <= limit {
		return
	}
	limit -= limit / 10 // room, so the next change doesn't start this again
	type drop struct {
		f    *fileList
		when int64 // replaced at
	}
	var olds, lasts []drop
	for _, f := range all {
		for i := range f.versions {
			if i+1 < len(f.versions) {
				olds = append(olds, drop{f, f.versions[i+1].Seen})
			} else {
				lasts = append(lasts, drop{f, f.versions[i].Seen})
			}
		}
	}
	byWhen := func(a, b drop) int { return cmp.Compare(a.when, b.when) }
	slices.SortStableFunc(olds, byWhen)
	slices.SortStableFunc(lasts, byWhen)
	for _, d := range slices.Concat(olds, lasts) {
		if total <= limit {
			return
		}
		// Each list loses its oldest version, whichever entry asked for it.
		v := d.f.versions[0]
		d.f.versions, d.f.changed = d.f.versions[1:], true
		if refs[v.Hash]--; refs[v.Hash] == 0 {
			total -= sizes[v.Hash]
		}
		if len(d.f.versions) == 0 {
			total -= block
		}
	}
}

// write replaces the list when Prune changed it.
func (f *fileList) write() error {
	if !f.changed {
		return nil
	}
	if len(f.versions) == 0 {
		return os.Remove(f.path)
	}
	var data []byte
	for _, v := range f.versions {
		line, err := json.Marshal(v)
		if err != nil {
			return err
		}
		data = append(append(data, line...), '\n')
	}
	return config.WriteFileAtomic(f.path, data, 0o600)
}

// blobSizes are the stored texts and what they take on disk; it deletes the
// temporary files a crash left behind.
func (s *Store) blobSizes() (map[string]int64, error) {
	out := map[string]int64{}
	err := filepath.WalkDir(filepath.Join(s.dir, "blobs"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if strings.HasPrefix(d.Name(), "tmp-") {
			return os.Remove(p)
		}
		if !validHash(d.Name()) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out[d.Name()] = max(info.Size(), block)
		return nil
	})
	return out, err
}
