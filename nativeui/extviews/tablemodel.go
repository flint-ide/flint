package extviews

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// The data side of a table view, a port of frontend/src/lib/viewTable.ts:
// cell text, the order of the rows for a sort and column widths. The host
// already typed every cell by its column (a string, a float64, or nil).

// parseDate reads an ISO 8601 date or date and time; without a zone it is
// UTC (protocol.md, "Table views"; host.parseDate accepts the same layouts).
func parseDate(s string) (time.Time, bool) {
	if len(s) < 10 || len(s) > 40 {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// formatDate shows an ISO date as written and a date and time as
// "2026-11-01 09:30" in loc; "" when s is not a date.
func formatDate(s string, loc *time.Location) string {
	t, ok := parseDate(s)
	if !ok {
		return ""
	}
	if len(s) == 10 {
		return s
	}
	return t.In(loc).Format("2006-01-02 15:04")
}

// formatNumber shows a number with thousands separators and at most four
// decimals: 1,234,567.25 (formatNumber in viewTable.ts).
func formatNumber(n float64) string {
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return ""
	}
	if math.Abs(n) >= 1e15 {
		return strconv.FormatFloat(n, 'e', 3, 64)
	}
	r := math.Round(n*1e4) / 1e4
	if r == 0 {
		r = 0 // no "-0"
	}
	s := strconv.FormatFloat(r, 'f', -1, 64)
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	whole, frac, hasFrac := strings.Cut(s, ".")
	var b strings.Builder
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	out := sign + b.String()
	if hasFrac {
		out += "." + frac
	}
	return out
}

// cellText is the text a cell shows ("" for a missing value).
func cellText(col Column, v any, loc *time.Location) string {
	switch x := v.(type) {
	case nil:
		return ""
	case float64:
		if col.Type == "date" {
			return ""
		}
		if col.Type == "number" {
			return formatNumber(x)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case string:
		switch col.Type {
		case "number":
			return ""
		case "date":
			return formatDate(x, loc)
		}
		return x
	}
	return ""
}

// badgeSeverity is a badge cell's severity (info, ok, warning, error), "" for
// a value the column doesn't map (a neutral badge).
func badgeSeverity(col Column, v any) string {
	s, ok := v.(string)
	if col.Type != "badge" || !ok {
		return ""
	}
	if sev := col.Badges[s]; slices.Contains([]string{"info", "ok", "warning", "error"}, sev) {
		return sev
	}
	return ""
}

// naturalCompare compares text without case and with digit runs by value, as
// protocol.md asks ("text without case and with the numbers in it by value").
// The web UI uses Intl.Collator with numeric and base sensitivity; this is an
// approximation that does not fold accents.
func naturalCompare(a, b string) int {
	ra, rb := []rune(strings.ToLower(a)), []rune(strings.ToLower(b))
	i, j := 0, 0
	for i < len(ra) && j < len(rb) {
		if unicode.IsDigit(ra[i]) && unicode.IsDigit(rb[j]) {
			si, sj := i, j
			for i < len(ra) && unicode.IsDigit(ra[i]) {
				i++
			}
			for j < len(rb) && unicode.IsDigit(rb[j]) {
				j++
			}
			x := strings.TrimLeft(string(ra[si:i]), "0")
			y := strings.TrimLeft(string(rb[sj:j]), "0")
			if len(x) != len(y) {
				return cmpInt(len(x), len(y))
			}
			if c := strings.Compare(x, y); c != 0 {
				return c
			}
			continue
		}
		if ra[i] != rb[j] {
			return cmpInt(int(ra[i]), int(rb[j]))
		}
		i++
		j++
	}
	return cmpInt(len(ra)-i, len(rb)-j)
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// sortKey is the value a cell sorts by: a float64, a string, or nil for a
// missing or mistyped one.
func sortKey(typ string, v any) any {
	switch typ {
	case "number":
		if n, ok := v.(float64); ok && !math.IsNaN(n) && !math.IsInf(n, 0) {
			return n
		}
	case "date":
		if s, ok := v.(string); ok {
			if t, ok := parseDate(s); ok {
				return float64(t.UnixMilli())
			}
		}
	default:
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	return nil
}

// sortRows returns the rows' indices in the order to show them: by the sort's
// column (numbers and dates by value, text without case and with numbers in
// it by value), missing values last in both directions, ties in the
// extension's order. Without a sort, or for a column that isn't there, it is
// the extension's order.
func sortRows(columns []Column, rows []Row, sort *TableSort) []int {
	order := make([]int, len(rows))
	for i := range order {
		order[i] = i
	}
	if sort == nil {
		return order
	}
	ci := slices.IndexFunc(columns, func(c Column) bool { return c.ID == sort.Column })
	if ci < 0 {
		return order
	}
	typ := columns[ci].Type
	keys := make([]any, len(rows))
	for i, r := range rows {
		if ci < len(r.Cells) {
			keys[i] = sortKey(typ, r.Cells[ci])
		}
	}
	dir := 1
	if sort.Descending {
		dir = -1
	}
	slices.SortStableFunc(order, func(a, b int) int {
		x, y := keys[a], keys[b]
		if x == nil || y == nil {
			switch {
			case x == nil && y == nil:
				return 0
			case x == nil:
				return 1
			}
			return -1
		}
		var c int
		if nx, ok := x.(float64); ok {
			c = cmpFloat(nx, y.(float64))
		} else {
			c = naturalCompare(x.(string), y.(string))
		}
		return c * dir
	})
	return order
}

func cmpFloat(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// toggleSort is a click on a column's header: ascending, then descending,
// then the extension's order again (nil).
func toggleSort(sort *TableSort, column string) *TableSort {
	switch {
	case sort == nil || sort.Column != column:
		return &TableSort{Column: column}
	case sort.Descending:
		return nil
	}
	return &TableSort{Column: column, Descending: true}
}

// Column widths in dp: frontend/src/lib/viewTable.ts uses CSS px with 7.3 px
// per character, 60 to 360 px.
const (
	charWidth   = 7.3
	minColWidth = 60
	maxColWidth = 360
)

// columnWidths is the width in dp of each column, from the titles and the
// first sample rows' text.
func columnWidths(columns []Column, rows []Row, sample int) []float32 {
	out := make([]float32, len(columns))
	for ci, col := range columns {
		chars := len([]rune(col.Title)) + 3 // the sort mark
		for i := 0; i < len(rows) && i < sample; i++ {
			if ci >= len(rows[i].Cells) {
				continue
			}
			n := len([]rune(cellText(col, rows[i].Cells[ci], time.UTC)))
			if col.Type == "badge" {
				n += 2
			}
			chars = max(chars, n)
		}
		out[ci] = float32(math.Round(math.Min(maxColWidth, math.Max(minColWidth, float64(chars)*charWidth+18))))
	}
	return out
}

// tableTSV is the rows at the given indices as tab-separated text with a
// header line, for the clipboard.
func tableTSV(columns []Column, rows []Row, order []int, loc *time.Location) string {
	clean := func(s string) string {
		return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == '\t' || r == '\n' || r == '\r' }), " ")
	}
	head := make([]string, len(columns))
	for i, c := range columns {
		head[i] = clean(c.Title)
	}
	lines := []string{strings.Join(head, "\t")}
	for _, ri := range order {
		cells := make([]string, len(columns))
		for ci, c := range columns {
			if ci < len(rows[ri].Cells) {
				cells[ci] = clean(cellText(c, rows[ri].Cells[ci], loc))
			}
		}
		lines = append(lines, strings.Join(cells, "\t"))
	}
	return strings.Join(lines, "\n")
}
