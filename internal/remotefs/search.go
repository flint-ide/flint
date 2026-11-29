package remotefs

import (
	"context"
	"errors"

	"flint/internal/remoteproto"
	"flint/internal/search"
)

// Search runs a search in folder and hands the matches to emit in batches of
// at most MaxBatchMatches matches and MaxBatchBytes bytes. It ends at
// MaxSearchResults matches, at MaxSearchBytes of match data or after
// SearchWait, and then says Truncated; ctx ending (the desktop cancelled)
// ends it with ctx's error. ripgrep runs with fixed arguments and never
// follows links, and so does the Go walker.
func (f *FS) Search(ctx context.Context, p remoteproto.SearchParams, emit func([]remoteproto.Match)) (remoteproto.SearchSummary, error) {
	root, real, err := f.open(p.Folder)
	if err != nil {
		return remoteproto.SearchSummary{}, err
	}
	root.Close()
	max := p.MaxResults
	if max <= 0 || max > remoteproto.MaxSearchResults {
		max = remoteproto.MaxSearchResults
	}
	sctx, cancel := context.WithTimeout(ctx, remoteproto.SearchWait)
	defer cancel()

	var (
		sent      int
		bytes     int
		hitLimit  bool
		pending   []remoteproto.Match
		pendBytes int
	)
	flush := func() {
		if len(pending) > 0 {
			emit(pending)
			pending, pendBytes = nil, 0
		}
	}
	opts := search.Options{
		Root: real, Query: p.Query, Regex: p.Regex, CaseSensitive: p.CaseSensitive, WholeWord: p.WholeWord,
		Include: p.Include, Exclude: p.Exclude, MaxResults: max, NoLinks: true,
	}
	sum, err := search.Run(sctx, opts, func(ms []search.Match) {
		for _, m := range ms {
			if hitLimit || sent >= max {
				return
			}
			rm := remoteproto.Match{Path: m.Path, Line: m.Line, Text: remoteproto.CalmText(m.Text)}
			for _, r := range m.Ranges {
				rm.Ranges = append(rm.Ranges, remoteproto.Range{Start: r.Start, End: r.End})
			}
			if len(rm.Ranges) > 256 {
				rm.Ranges = rm.Ranges[:256]
			}
			if rm.Check() != nil { // a name the desktop would refuse, a line past the bound
				continue
			}
			size := rm.Size()
			if bytes+size > remoteproto.MaxSearchBytes {
				hitLimit = true
				cancel()
				return
			}
			if len(pending) >= remoteproto.MaxBatchMatches || pendBytes+size > remoteproto.MaxBatchBytes {
				flush()
			}
			pending = append(pending, rm)
			pendBytes += size
			bytes += size
			sent++
		}
	})
	flush()
	out := remoteproto.SearchSummary{Matches: sent, Files: sum.Files, Truncated: sum.Truncated || hitLimit, Engine: sum.Engine, ElapsedMs: sum.ElapsedMs}
	if sent >= max && max > 0 && sum.Truncated {
		out.Truncated = true
	}
	switch {
	case err == nil:
	case ctx.Err() != nil:
		return out, ctx.Err() // the desktop cancelled or the session ended
	case hitLimit || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled):
		out.Truncated = true // our own bound ended it
	default:
		return out, fail("search", err)
	}
	return out, nil
}
