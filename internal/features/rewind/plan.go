package rewind

import (
	"cmp"
	"slices"
)

// planned is one file going back would touch.
type planned struct {
	folder, path string
	// target is what going back makes of it, expect what the last known
	// change left.
	target, expect State
	// why the file is left alone unless the user picks it, "" for a file
	// only the agent changed.
	why string
}

// plan works out what taking steps back means, oldest step first: each file
// returns to what it was before the first of them. A file someone else
// changed on the way is marked, because their change would go too.
func plan(steps []Step) []planned {
	type place struct{ folder, path string }
	at := map[place]int{}
	var out []planned
	for _, s := range steps {
		for _, c := range s.Changes {
			if c.Folder >= len(s.Folders) {
				continue // a damaged record
			}
			id := place{s.Folders[c.Folder].Root, c.Path}
			i, seen := at[id]
			if !seen {
				at[id] = len(out)
				out = append(out, planned{folder: id.folder, path: id.path, target: c.Before, expect: c.After, why: c.Why})
				continue
			}
			p := &out[i]
			if p.why == "" {
				if p.why = c.Why; p.why == "" && !p.expect.same(c.Before) {
					p.why = whyEdited
				}
			}
			p.expect = c.After
		}
	}
	slices.SortFunc(out, func(a, b planned) int { return cmp.Or(cmp.Compare(a.folder, b.folder), cmp.Compare(a.path, b.path)) })
	return out
}
