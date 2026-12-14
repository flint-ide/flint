package extviews

import (
	"strings"
	"time"
)

// The toolbar filter (protocol.md, "Toolbar"): never sent to the extension;
// Flint filters what it has loaded, case-insensitively, a tree's or list's
// items by their label and a table's rows by the text of their cells. A tree
// item is shown when it or a loaded descendant matches, and the ancestors of a
// match are shown open. These are pure functions over the model, tested like
// tablemodel.go.

// filterQuery normalises the text typed in a filter: "" is no filter.
func filterQuery(typed string) string { return strings.ToLower(typed) }

// matchesFilter says whether text contains the query (already normalised by
// filterQuery); the empty query matches everything.
func matchesFilter(query, text string) bool {
	return query == "" || strings.Contains(strings.ToLower(text), query)
}

// filterItems returns the indexes of the items of a list whose label matches.
func filterItems(items []Item, query string) []int {
	out := make([]int, 0, len(items))
	for i, it := range items {
		if matchesFilter(query, it.Label) {
			out = append(out, i)
		}
	}
	return out
}

// filterTableRows keeps, of the rows in order (indexes into rows), those with
// a cell whose shown text matches.
func filterTableRows(columns []Column, rows []Row, order []int, query string, loc *time.Location) []int {
	if query == "" {
		return order
	}
	out := make([]int, 0, len(order))
	for _, ri := range order {
		cells := rows[ri].Cells
		for ci, col := range columns {
			if ci < len(cells) && matchesFilter(query, cellText(col, cells[ci], loc)) {
				out = append(out, ri)
				break
			}
		}
	}
	return out
}
