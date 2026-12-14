//go:build gio && !headless

package main

import (
	"flint/internal/search"
	nativesearch "flint/nativeui/search"
)

func init() {
	m := search.Match{Root: "/p", Path: "a.go", Line: 3, Text: "x := 1", Ranges: []search.Range{{Start: 0, End: 1}}}
	sum := search.Summary{Matches: 1, Files: 1, Engine: "rg", ElapsedMs: 4}
	gioEventCases = append(gioEventCases,
		gioEventCase{eventSearchBatch, []any{SearchBatch{ID: "s1", Matches: []search.Match{m}}}, nativesearch.Batch{ID: "s1", Matches: []search.Match{m}}},
		gioEventCase{eventSearchBatch, []any{&SearchBatch{ID: "s1"}}, nativesearch.Batch{ID: "s1"}},
		gioEventCase{eventSearchDone, []any{SearchDone{ID: "s1", Summary: sum, Error: "bad"}}, nativesearch.Done{ID: "s1", Summary: sum, Error: "bad"}},
	)
	gioWantAreas = append(gioWantAreas, "search")
}
