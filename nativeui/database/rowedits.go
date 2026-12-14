package database

import (
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"

	"flint/nativeui/database/db"
)

// Staged row edits of a result grid (features/database/lib/rowEdits.ts):
// cell changes, deleted rows and new rows, kept until Submit sends them as
// one batch. A value is the text typed in a SQL literal, or NULL.

// CellValue is a staged value: Text, or SQL NULL.
type CellValue struct {
	Text string
	Null bool
}

// Any is the value as db.RowEdit takes it (a string or nil).
func (c CellValue) Any() any {
	if c.Null {
		return nil
	}
	return c.Text
}

// StagedEdits are a grid's pending changes. Rows index result.Rows; new rows
// follow them. A new row's missing column is DEFAULT.
type StagedEdits struct {
	Updates  map[int]map[int]CellValue
	Deleted  map[int]bool
	Inserted []map[int]CellValue
}

func (e StagedEdits) clone() StagedEdits {
	n := StagedEdits{Updates: map[int]map[int]CellValue{}, Deleted: maps.Clone(e.Deleted), Inserted: make([]map[int]CellValue, len(e.Inserted))}
	for r, m := range e.Updates {
		n.Updates[r] = maps.Clone(m)
	}
	for i, m := range e.Inserted {
		n.Inserted[i] = maps.Clone(m)
	}
	if n.Deleted == nil {
		n.Deleted = map[int]bool{}
	}
	return n
}

// Editability says whether a result can be edited and, per result column,
// the table column it edits (nil: read-only).
type Editability struct {
	Editable bool
	Reason   string
	Columns  []*db.EditColumn
}

// EditabilityOf: the result must come from one table with a primary key
// whose columns are all in it, on a connection that isn't read-only.
func EditabilityOf(r *db.QueryResult, t *db.EditTarget, readOnly bool) Editability {
	none := func(reason string) Editability {
		return Editability{Reason: reason, Columns: make([]*db.EditColumn, len(r.Columns))}
	}
	if readOnly {
		return none("the connection is read-only")
	}
	if t == nil {
		return none("the result doesn’t come from a single table")
	}
	if len(t.Key) == 0 {
		return none(t.Table + " has no primary key")
	}
	cols := make([]*db.EditColumn, len(r.Columns))
	present := map[string]bool{}
	for i := range r.Columns {
		att := 0
		if i < len(r.Attnums) {
			att = r.Attnums[i]
		}
		for j := range t.Columns {
			if t.Columns[j].Attnum == att && att != 0 {
				cols[i] = &t.Columns[j]
				present[t.Columns[j].Name] = true
				break
			}
		}
	}
	var missing []string
	for _, k := range t.Key {
		if !present[k] {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		return Editability{Reason: "primary key column " + strings.Join(missing, ", ") + " isn’t in the result", Columns: cols}
	}
	return Editability{Editable: true, Columns: cols}
}

// ToCellValue is a result value's text form.
func ToCellValue(v any) CellValue {
	if v == nil {
		return CellValue{Null: true}
	}
	return CellValue{Text: cellText(v)}
}

// DisplayValue is what a cell shows: staged if changed, else the original;
// def is true for a new row's unset (DEFAULT) cell.
func DisplayValue(r *db.QueryResult, e StagedEdits, row, col int) (v any, def bool) {
	base := len(r.Rows)
	if row >= base {
		i := row - base
		if i < len(e.Inserted) {
			if c, ok := e.Inserted[i][col]; ok {
				return c.Any(), false
			}
		}
		return nil, true
	}
	if c, ok := e.Updates[row][col]; ok {
		return c.Any(), false
	}
	if col < len(r.Rows[row]) {
		return r.Rows[row][col], false
	}
	return nil, false
}

// IsCellChanged reports whether a cell has a staged value.
func IsCellChanged(r *db.QueryResult, e StagedEdits, row, col int) bool {
	base := len(r.Rows)
	if row >= base {
		i := row - base
		if i >= len(e.Inserted) {
			return false
		}
		_, ok := e.Inserted[i][col]
		return ok
	}
	_, ok := e.Updates[row][col]
	return ok
}

// SetCell stages a value; an existing row's cell set back to its original
// drops the change.
func SetCell(r *db.QueryResult, e StagedEdits, row, col int, v CellValue) StagedEdits {
	base := len(r.Rows)
	n := e.clone()
	if row >= base {
		i := row - base
		if i >= len(n.Inserted) {
			return e
		}
		n.Inserted[i][col] = v
		return n
	}
	cur := n.Updates[row]
	if cur == nil {
		cur = map[int]CellValue{}
	}
	if v == ToCellValue(r.Rows[row][col]) {
		delete(cur, col)
	} else {
		cur[col] = v
	}
	if len(cur) > 0 {
		n.Updates[row] = cur
	} else {
		delete(n.Updates, row)
	}
	return n
}

// AddRow appends an empty new row.
func AddRow(e StagedEdits) StagedEdits {
	n := e.clone()
	n.Inserted = append(n.Inserted, map[int]CellValue{})
	return n
}

// ToggleDelete marks an existing row deleted (again: restores it); a new row
// is dropped.
func ToggleDelete(r *db.QueryResult, e StagedEdits, row int) StagedEdits {
	n := e.clone()
	base := len(r.Rows)
	if row >= base {
		i := row - base
		if i < len(n.Inserted) {
			n.Inserted = slices.Delete(n.Inserted, i, i+1)
		}
		return n
	}
	if n.Deleted[row] {
		delete(n.Deleted, row)
	} else {
		n.Deleted[row] = true
	}
	return n
}

// ChangeCount counts the staged changes.
func ChangeCount(e StagedEdits) int {
	updated := 0
	for r := range e.Updates {
		if !e.Deleted[r] {
			updated++
		}
	}
	return updated + len(e.Deleted) + len(e.Inserted)
}

// BuildBatch is the batch for Go: updates and deletes by row, then inserts.
func BuildBatch(r *db.QueryResult, t *db.EditTarget, e StagedEdits) (db.EditBatch, error) {
	ab := EditabilityOf(r, t, false)
	if !ab.Editable {
		return db.EditBatch{}, errors.New("Rows can’t be edited: " + ab.Reason)
	}
	keyOf := func(row int) map[string]any {
		k := map[string]any{}
		for i, c := range ab.Columns {
			if c != nil && c.PrimaryKey {
				k[c.Name] = ToCellValue(r.Rows[row][i]).Any()
			}
		}
		return k
	}
	valuesOf := func(cells map[int]CellValue) (map[string]any, error) {
		v := map[string]any{}
		for col, c := range cells {
			if col >= len(ab.Columns) || ab.Columns[col] == nil {
				name := itoa(col)
				if col < len(r.Columns) {
					name = r.Columns[col].Name
				}
				return nil, errors.New("Column " + name + " can’t be edited")
			}
			v[ab.Columns[col].Name] = c.Any()
		}
		return v, nil
	}
	set := map[int]bool{}
	for row := range e.Updates {
		set[row] = true
	}
	for row := range e.Deleted {
		set[row] = true
	}
	rows := slices.Collect(maps.Keys(set))
	sort.Ints(rows)
	out := db.EditBatch{TableOID: t.TableOID}
	for _, row := range rows {
		if e.Deleted[row] {
			out.Edits = append(out.Edits, db.RowEdit{Op: db.EditDelete, Key: keyOf(row), Values: map[string]any{}})
			continue
		}
		vals, err := valuesOf(e.Updates[row])
		if err != nil {
			return db.EditBatch{}, err
		}
		out.Edits = append(out.Edits, db.RowEdit{Op: db.EditUpdate, Key: keyOf(row), Values: vals})
	}
	for _, cells := range e.Inserted {
		vals, err := valuesOf(cells)
		if err != nil {
			return db.EditBatch{}, err
		}
		out.Edits = append(out.Edits, db.RowEdit{Op: db.EditInsert, Key: map[string]any{}, Values: vals})
	}
	return out, nil
}

var (
	numberRe  = regexp.MustCompile(`^\s*[-+]?(\d+(\.\d*)?|\.\d+)([eE][-+]?\d+)?\s*$`)
	specialRe = regexp.MustCompile(`(?i)^\s*[-+]?(Infinity|NaN)\s*$`)
	boolRe    = regexp.MustCompile(`(?i)^(true|false|t|f|yes|no|on|off|1|0)$`)
)

// ValidateCell checks typed text for a column kind; "" when valid.
func ValidateCell(kind string, v CellValue, c *db.EditColumn) string {
	if v.Null {
		if c != nil && c.NotNull {
			return c.Name + " can’t be NULL"
		}
		return ""
	}
	switch kind {
	case db.KindNumber:
		if numberRe.MatchString(v.Text) || specialRe.MatchString(v.Text) {
			return ""
		}
		return "Not a number"
	case db.KindBool:
		if boolRe.MatchString(strings.TrimSpace(v.Text)) {
			return ""
		}
		return "Expected true or false"
	case db.KindJSON:
		var x any
		if err := json.Unmarshal([]byte(v.Text), &x); err != nil {
			return "Invalid JSON: " + err.Error()
		}
	}
	return ""
}

// sameJSON reports whether edited text is the original JSON document, only
// re-formatted (ResultsGrid.tsx).
func sameJSON(v CellValue, original any) bool {
	if v.Null || original == nil {
		return false
	}
	switch original.(type) {
	case map[string]any, []any:
	default:
		return false
	}
	var x any
	if json.Unmarshal([]byte(v.Text), &x) != nil {
		return false
	}
	a, _ := json.Marshal(x)
	b, _ := json.Marshal(original)
	return string(a) == string(b)
}
