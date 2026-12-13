package ext

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type tableModel struct {
	v       View
	cols    []Column
	order   []int // row indexes in display order
	sortCol int   // -1 = extension's order
	desc    bool
	actions []Action
}

func cellText(c Column, v any) string {
	if v == nil {
		return ""
	}
	switch c.Type {
	case "number":
		if f, ok := v.(float64); ok {
			return strconv.FormatFloat(f, 'f', -1, 64)
		}
		return ""
	case "date":
		if t, ok := parseDate(v); ok {
			if len(fmt.Sprint(v)) <= 10 {
				return t.Format("2006-01-02")
			}
			return t.Local().Format("2006-01-02 15:04")
		}
		return ""
	}
	return fmt.Sprint(v)
}

func parseDate(v any) (time.Time, bool) {
	s, ok := v.(string)
	if !ok {
		return time.Time{}, false
	}
	for _, f := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(f, s, time.UTC); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// naturalLess compares text without case and with digit runs by value, as the protocol asks.
func naturalLess(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	for a != "" && b != "" {
		if unicode.IsDigit(rune(a[0])) && unicode.IsDigit(rune(b[0])) {
			i, j := 0, 0
			for i < len(a) && unicode.IsDigit(rune(a[i])) {
				i++
			}
			for j < len(b) && unicode.IsDigit(rune(b[j])) {
				j++
			}
			x, _ := strconv.ParseUint(a[:i], 10, 64)
			y, _ := strconv.ParseUint(b[:j], 10, 64)
			if x != y {
				return x < y
			}
			a, b = a[i:], b[j:]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func (m *tableModel) resort() {
	m.order = m.order[:0]
	for i := range m.v.Rows {
		m.order = append(m.order, i)
	}
	if m.sortCol < 0 {
		return
	}
	c := m.cols[m.sortCol]
	val := func(i int) any { return m.v.Rows[i].Cells[c.ID] }
	empty := func(i int) bool { return cellText(c, val(i)) == "" }
	sort.SliceStable(m.order, func(x, y int) bool {
		i, j := m.order[x], m.order[y]
		ei, ej := empty(i), empty(j)
		if ei || ej {
			return !ei && ej // empty cells last, in both directions
		}
		var less, greater bool
		switch c.Type {
		case "number":
			a, _ := val(i).(float64)
			b, _ := val(j).(float64)
			less, greater = a < b, a > b
		case "date":
			a, _ := parseDate(val(i))
			b, _ := parseDate(val(j))
			less, greater = a.Before(b), a.After(b)
		default:
			a, b := fmt.Sprint(val(i)), fmt.Sprint(val(j))
			less, greater = naturalLess(a, b), naturalLess(b, a)
		}
		if m.desc {
			return greater
		}
		return less
	})
}
