package grid

import (
	"regexp"
	"sort"
	"strconv"
)

// SortKey is one column of the sort, by priority in a slice.
type SortKey struct {
	Col  int
	Desc bool
}

// ToggleSort is the sort after a header click (toggleSort in lib/gridView.ts):
// the column cycles ascending, descending, off. With add (Shift-click) the
// other keys stay; without it the column is the only key.
func ToggleSort(keys []SortKey, col int, add bool) []SortKey {
	cur := -1
	for i, k := range keys {
		if k.Col == col {
			cur = i
		}
	}
	var next *SortKey
	switch {
	case cur < 0:
		next = &SortKey{Col: col}
	case !keys[cur].Desc:
		next = &SortKey{Col: col, Desc: true}
	}
	if !add {
		if next == nil {
			return nil
		}
		return []SortKey{*next}
	}
	out := make([]SortKey, 0, len(keys)+1)
	for i, k := range keys {
		switch {
		case i != cur:
			out = append(out, k)
		case next != nil:
			out = append(out, *next)
		}
	}
	if cur < 0 {
		out = append(out, *next)
	}
	return out
}

// SetSort sorts by one column only, or clears the sort (desc nil).
func SetSort(col int, desc *bool) []SortKey {
	if desc == nil {
		return nil
	}
	return []SortKey{{Col: col, Desc: *desc}}
}

var numeric = regexp.MustCompile(`^[-+]?(\d+\.?\d*|\.\d+)([eE][-+]?\d+)?$`)

// sortKey is a value's key: numbers (also numeric text) rank before text and
// compare by value, text by code point (sortKey in lib/gridView.ts).
type sortKey struct {
	num   float64
	isNum bool
	text  string
}

func keyOf(v Value) sortKey {
	if numeric.MatchString(v.Text) {
		if f, err := strconv.ParseFloat(v.Text, 64); err == nil {
			return sortKey{num: f, isNum: true, text: v.Text}
		}
	}
	return sortKey{text: v.Text}
}

func compareKeys(a, b sortKey) int {
	switch {
	case a.isNum && b.isNum:
		if a.num != b.num {
			if a.num < b.num {
				return -1
			}
			return 1
		}
	case a.isNum != b.isNum:
		if a.isNum {
			return -1
		}
		return 1
	}
	switch {
	case a.text < b.text:
		return -1
	case a.text > b.text:
		return 1
	}
	return 0
}

// CompareValues orders two non-NULL values as a sorted column does.
func CompareValues(a, b Value) int { return compareKeys(keyOf(a), keyOf(b)) }

// Order returns the source rows in display order for the sort keys, as
// applyView in lib/gridView.ts: a stable sort; NULLs last when ascending and
// first when descending. No keys gives nil, which means the source's order.
// The keys are computed once per row, not per comparison.
func Order(src Source, keys []SortKey) []int {
	if len(keys) == 0 {
		return nil
	}
	n := src.Rows()
	type col struct {
		dir   int
		keys  []sortKey
		nulls []bool
	}
	cols := make([]col, len(keys))
	for i, k := range keys {
		c := col{dir: 1, keys: make([]sortKey, n), nulls: make([]bool, n)}
		if k.Desc {
			c.dir = -1
		}
		for r := 0; r < n; r++ {
			v := src.Cell(r, k.Col)
			if v.Null || v.Default {
				c.nulls[r] = true
				continue
			}
			c.keys[r] = keyOf(v)
		}
		cols[i] = c
	}
	idx := make([]int, n)
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(x, y int) bool {
		a, b := idx[x], idx[y]
		for _, c := range cols {
			na, nb := c.nulls[a], c.nulls[b]
			var d int
			switch {
			case na || nb:
				if na == nb {
					continue
				}
				d = -1
				if na {
					d = 1
				}
			default:
				d = compareKeys(c.keys[a], c.keys[b])
			}
			if d != 0 {
				return d*c.dir < 0
			}
		}
		return false
	})
	return idx
}
