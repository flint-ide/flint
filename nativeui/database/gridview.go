package database

import (
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"flint/nativeui/widgets/grid"
)

// The result grid's local view (features/database/lib/gridView.ts): sorting
// and per-value filters over the fetched rows, without re-running the query.

// ColumnFilter keeps rows whose value key is (In) or isn't one of Keys.
type ColumnFilter struct {
	In   bool
	Keys []string
}

// GridView is a grid's sort, value filters and search text.
type GridView struct {
	Sort    []grid.SortKey
	Filters map[int]ColumnFilter
	Search  string
}

const nullKey = "\x00NULL"

// ValueKey is a value's identity for filtering; NULL is kept apart from 'NULL'.
func ValueKey(v any) string {
	if v == nil {
		return nullKey
	}
	return cellText(v)
}

// IsNullKey reports whether key is NULL's.
func IsNullKey(key string) bool { return key == nullKey }

// IsFiltered reports whether some rows may be hidden.
func (v GridView) IsFiltered() bool {
	return len(v.Filters) > 0 || strings.TrimSpace(v.Search) != ""
}

func (v GridView) clone() GridView {
	return GridView{Sort: slices.Clone(v.Sort), Filters: maps.Clone(v.Filters), Search: v.Search}
}

// ClearFilters drops the value filters and the search.
func (v GridView) ClearFilters() GridView {
	n := v.clone()
	n.Filters, n.Search = nil, ""
	return n
}

func (v GridView) matcher(skipCol int) func(row []any) bool {
	type f struct {
		col  int
		keep bool
		keys map[string]bool
	}
	var fs []f
	for c, fl := range v.Filters {
		if c == skipCol {
			continue
		}
		set := map[string]bool{}
		for _, k := range fl.Keys {
			set[k] = true
		}
		fs = append(fs, f{c, fl.In, set})
	}
	needle := strings.ToLower(strings.TrimSpace(v.Search))
	return func(row []any) bool {
		for _, x := range fs {
			var val any
			if x.col < len(row) {
				val = row[x.col]
			}
			if x.keys[ValueKey(val)] != x.keep {
				return false
			}
		}
		if needle == "" {
			return true
		}
		for _, c := range row {
			t := "null"
			if c != nil {
				t = strings.ToLower(cellText(c))
			}
			if strings.Contains(t, needle) {
				return true
			}
		}
		return false
	}
}

// ApplyView is the indices of the rows shown, in display order (stable).
func ApplyView(rows [][]any, v GridView) []int {
	m := v.matcher(-1)
	out := make([]int, 0, len(rows))
	for i, r := range rows {
		if m(r) {
			out = append(out, i)
		}
	}
	if len(v.Sort) == 0 {
		return out
	}
	src := grid.Table{Data: make([][]any, 0, len(out))}
	for _, i := range out {
		src.Data = append(src.Data, rows[i])
	}
	order := grid.Order(src, v.Sort)
	sorted := make([]int, len(order))
	for p, i := range order {
		sorted[p] = out[i]
	}
	return sorted
}

// DistinctValue is one value of a column's filter list.
type DistinctValue struct {
	Key, Label string
	Count      int
}

// DistinctValues are a column's values among the rows the other filters let
// through, most frequent first.
func DistinctValues(rows [][]any, col int, v GridView, limit int) []DistinctValue {
	m := v.matcher(col)
	counts := map[string]int{}
	for _, r := range rows {
		if !m(r) {
			continue
		}
		var val any
		if col < len(r) {
			val = r[col]
		}
		counts[ValueKey(val)]++
	}
	out := make([]DistinctValue, 0, len(counts))
	for k, n := range counts {
		label := k
		if IsNullKey(k) {
			label = "NULL"
		} else if k == "" {
			label = "(empty)"
		}
		out = append(out, DistinctValue{k, label, n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return grid.CompareValues(grid.Value{Text: out[i].Key}, grid.Value{Text: out[j].Key}) < 0
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// SetSort sorts by one column only, or clears the sort (dir "").
func (v GridView) SetSort(col int, dir string) GridView {
	n := v.clone()
	n.Sort = nil
	if dir != "" {
		n.Sort = []grid.SortKey{{Col: col, Desc: dir == "desc"}}
	}
	return n
}

// SetFilter replaces a column's filter; nil (or an empty "not in") removes it.
func (v GridView) SetFilter(col int, f *ColumnFilter) GridView {
	n := v.clone()
	if n.Filters == nil {
		n.Filters = map[int]ColumnFilter{}
	}
	delete(n.Filters, col)
	if f != nil && (f.In || len(f.Keys) > 0) {
		n.Filters[col] = *f
	}
	if len(n.Filters) == 0 {
		n.Filters = nil
	}
	return n
}

// OnlyValue keeps only rows whose column has value.
func (v GridView) OnlyValue(col int, value any) GridView {
	return v.SetFilter(col, &ColumnFilter{In: true, Keys: []string{ValueKey(value)}})
}

// ExcludeValue hides rows whose column has value.
func (v GridView) ExcludeValue(col int, value any) GridView {
	key := ValueKey(value)
	f, ok := v.Filters[col]
	if ok && f.In {
		return v.SetFilter(col, &ColumnFilter{In: true, Keys: slices.DeleteFunc(slices.Clone(f.Keys), func(k string) bool { return k == key })})
	}
	keys := slices.Clone(f.Keys)
	if !slices.Contains(keys, key) {
		keys = append(keys, key)
	}
	return v.SetFilter(col, &ColumnFilter{Keys: keys})
}

// IsKeyShown reports whether a value is shown by the column's filter.
func IsKeyShown(f *ColumnFilter, key string) bool {
	if f == nil {
		return true
	}
	if f.In {
		return slices.Contains(f.Keys, key)
	}
	return !slices.Contains(f.Keys, key)
}

// ShortValue is a value short enough for a menu label (gridMenu.ts).
func ShortValue(v any) string {
	if v == nil {
		return "NULL"
	}
	t := spaces.ReplaceAllString(cellText(v), " ")
	if t == "" {
		return "''"
	}
	r := []rune(t)
	if len(r) > 32 {
		return string(r[:31]) + "…"
	}
	return t
}

func itoa(n int) string { return strconv.Itoa(n) }
