package database

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"flint/nativeui/database/db"
	"flint/nativeui/widgets/grid"
)

// Ports of features/database/lib/{databases,sqlScripts,sqlStatement,
// queryHistory}.ts and lib/format.ts' formatDuration: pure strings, nothing
// here runs SQL.

// DefaultDatabase is the display name of a connection's default database
// until the server says otherwise (databases.ts defaultDatabase).
func DefaultDatabase(c db.Connection) string {
	if c.Database != "" {
		return c.Database
	}
	if c.Driver == db.ClickHouse {
		return "default"
	}
	return "postgres"
}

// ResolveDatabase is the database argument for Go and the schema cache key
// ("" = the profile's default).
func ResolveDatabase(c db.Connection, database string) string {
	if database != "" {
		return database
	}
	return c.Database
}

// DefaultDatabaseName is the default database flagged by the server's list,
// else DefaultDatabase.
func DefaultDatabaseName(list []db.DatabaseInfo, c db.Connection) string {
	for _, d := range list {
		if d.Default {
			return d.Name
		}
	}
	return DefaultDatabase(c)
}

// DatabaseChoices is the console's picker: the list, plus the current choice
// if the list doesn't have it.
func DatabaseChoices(list []db.DatabaseInfo, current string) []db.DatabaseInfo {
	if current == "" {
		return list
	}
	for _, d := range list {
		if d.Name == current {
			return list
		}
	}
	return append([]db.DatabaseInfo{{Name: current, CanConnect: true}}, list...)
}

var reserved = map[string]bool{}

func init() {
	for _, w := range strings.Fields("all analyse analyze and any array as asc asymmetric authorization between binary both case cast check collate collation column " +
		"concurrently constraint create cross current_catalog current_date current_role current_schema current_time current_timestamp " +
		"current_user default deferrable desc distinct do else end except false fetch final for foreign format freeze from full grant group " +
		"having ilike in initially inner intersect into is isnull join lateral leading left like limit localtime localtimestamp natural not " +
		"notnull null offset on only or order outer overlaps placing prewhere primary references returning right sample select session_user " +
		"settings similar some symmetric system_user table tablesample then to trailing true union unique user using variadic verbose when where window with") {
		reserved[w] = true
	}
}

var plainIdent = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// QuoteIdent quotes an identifier when it isn't plain lowercase (backticks
// for ClickHouse, double quotes for Postgres).
func QuoteIdent(driver, name string) string {
	if plainIdent.MatchString(name) && !reserved[name] {
		return name
	}
	q := `"`
	if driver == string(db.ClickHouse) {
		q = "`"
	}
	return q + strings.ReplaceAll(name, q, q+q) + q
}

// QualifiedTable is "schema.table", each part quoted as needed.
func QualifiedTable(driver, schema, name string) string {
	return QuoteIdent(driver, schema) + "." + QuoteIdent(driver, name)
}

// PreviewQuery is the statement a table preview opens with.
func PreviewQuery(driver string, t db.Table) string {
	return "SELECT *\nFROM " + QualifiedTable(driver, t.Schema, t.Name) + "\nLIMIT 100;\n"
}

// CountQuery counts a table's rows.
func CountQuery(driver string, t db.Table) string {
	return "SELECT count(*)\nFROM " + QualifiedTable(driver, t.Schema, t.Name) + ";\n"
}

// encodeURIComponent escapes as JavaScript's encodeURIComponent.
func encodeURIComponent(s string) string {
	e := url.QueryEscape(s)
	e = strings.ReplaceAll(e, "+", "%20")
	for _, c := range []string{"!", "'", "(", ")", "*"} {
		e = strings.ReplaceAll(e, url.QueryEscape(c), c)
	}
	return e
}

// ConnectionURL is the connection's URL without a password.
func ConnectionURL(c db.Connection) string {
	scheme := "postgresql"
	if c.Driver == db.ClickHouse {
		scheme = "clickhouse"
	}
	user := ""
	if c.User != "" {
		user = encodeURIComponent(c.User) + "@"
	}
	return fmt.Sprintf("%s://%s%s:%d/%s", scheme, user, c.Host, c.Port, encodeURIComponent(DefaultDatabase(c)))
}

// isNumber reports whether v is a finite JS number after the trip through
// JSON (Go's numeric types).
func isNumber(v any) (string, bool) {
	switch x := v.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return fmt.Sprint(x), true
	case float32:
		return isNumber(float64(x))
	case float64:
		if math.IsInf(x, 0) || math.IsNaN(x) {
			return "", false
		}
		return strconv.FormatFloat(x, 'f', -1, 64), true
	}
	return "", false
}

// SQLLiteral renders a value as a SQL literal (sqlScripts.ts sqlLiteral).
func SQLLiteral(driver string, v any) string {
	if v == nil {
		return "NULL"
	}
	if n, ok := isNumber(v); ok {
		return n
	}
	if b, ok := v.(bool); ok {
		if b {
			return "true"
		}
		return "false"
	}
	var text string
	switch x := v.(type) {
	case string:
		text = x
	case map[string]any, []any:
		j, _ := json.Marshal(x)
		text = string(j)
	default:
		text = fmt.Sprint(x)
	}
	if driver == string(db.ClickHouse) {
		text = strings.ReplaceAll(text, `\`, `\\`)
	}
	return "'" + strings.ReplaceAll(text, "'", "''") + "'"
}

func columnList(driver string, t db.Table, sep string) string {
	parts := make([]string, len(t.Columns))
	for i, c := range t.Columns {
		parts[i] = QuoteIdent(driver, c.Name)
	}
	return strings.Join(parts, sep)
}

func qt(driver string, t db.Table) string { return QualifiedTable(driver, t.Schema, t.Name) }

// SelectStatement lists every column instead of *.
func SelectStatement(driver string, t db.Table) string {
	cols := "*"
	if len(t.Columns) > 0 {
		cols = columnList(driver, t, ",\n       ")
	}
	return "SELECT " + cols + "\nFROM " + qt(driver, t) + "\nLIMIT 100;\n"
}

// InsertStatement is an INSERT template with a NULL per column.
func InsertStatement(driver string, t db.Table) string {
	lines := make([]string, len(t.Columns))
	for i, c := range t.Columns {
		comma := ""
		if i < len(t.Columns)-1 {
			comma = ","
		}
		lines[i] = "    NULL" + comma + " -- " + c.Name + " " + c.Type
	}
	return "INSERT INTO " + qt(driver, t) + " (" + columnList(driver, t, ", ") + ")\nVALUES (\n" + strings.Join(lines, "\n") + "\n);\n"
}

// UpdateStatement is an UPDATE template (ClickHouse: ALTER TABLE … UPDATE).
func UpdateStatement(driver string, t db.Table) string {
	sets := make([]string, len(t.Columns))
	for i, c := range t.Columns {
		sets[i] = "    " + QuoteIdent(driver, c.Name) + " = NULL"
	}
	s := strings.Join(sets, ",\n")
	if driver == string(db.ClickHouse) {
		return "-- Remove the key columns (ORDER BY, PARTITION BY): ClickHouse can't update them.\nALTER TABLE " + qt(driver, t) + "\nUPDATE\n" + s + "\nWHERE false;\n"
	}
	return "UPDATE " + qt(driver, t) + "\nSET\n" + s + "\nWHERE false;\n"
}

// DeleteStatement is a DELETE template.
func DeleteStatement(driver string, t db.Table) string {
	return "DELETE FROM " + qt(driver, t) + "\nWHERE false;\n"
}

// DDLStatement is SHOW CREATE TABLE (ClickHouse) or a CREATE TABLE rebuilt
// from the columns (Postgres).
func DDLStatement(driver string, t db.Table) string {
	if driver == string(db.ClickHouse) {
		return "SHOW CREATE TABLE " + qt(driver, t) + ";\n"
	}
	cols := make([]string, len(t.Columns))
	for i, c := range t.Columns {
		cols[i] = "    " + QuoteIdent(driver, c.Name) + " " + c.Type
	}
	return "-- Rebuilt from the column list: constraints, defaults and indexes aren't included.\nCREATE TABLE " + qt(driver, t) + " (\n" + strings.Join(cols, ",\n") + "\n);\n"
}

func tableFilter(driver, schemaCol, tableCol string, t db.Table) string {
	return schemaCol + " = " + SQLLiteral(driver, t.Schema) + " AND " + tableCol + " = " + SQLLiteral(driver, t.Name)
}

// IndexesQuery lists the table's indexes.
func IndexesQuery(driver string, t db.Table) string {
	if driver == string(db.ClickHouse) {
		return "SELECT name, type_full, expr, granularity\nFROM system.data_skipping_indices\nWHERE " + tableFilter(driver, "database", "table", t) + ";\n"
	}
	return "SELECT indexname, indexdef\nFROM pg_indexes\nWHERE " + tableFilter(driver, "schemaname", "tablename", t) + ";\n"
}

// TableSizeQuery is the table's size on disk.
func TableSizeQuery(driver string, t db.Table) string {
	if driver == string(db.ClickHouse) {
		return "SELECT formatReadableSize(sum(bytes_on_disk)) AS size, sum(rows) AS rows, count() AS parts\nFROM system.parts\nWHERE active AND " + tableFilter(driver, "database", "table", t) + ";\n"
	}
	rel := SQLLiteral(driver, qt(driver, t))
	return "SELECT pg_size_pretty(pg_total_relation_size(" + rel + ")) AS total,\n       pg_size_pretty(pg_relation_size(" + rel + ")) AS data,\n       pg_size_pretty(pg_indexes_size(" + rel + ")) AS indexes;\n"
}

// TableSizesQuery lists the tables of a database (ClickHouse) or schema
// (Postgres), biggest first.
func TableSizesQuery(driver, name string) string {
	if driver == string(db.ClickHouse) {
		return "SELECT table, formatReadableSize(sum(bytes_on_disk)) AS size, sum(rows) AS rows\nFROM system.parts\nWHERE active AND database = " + SQLLiteral(driver, name) + "\nGROUP BY table\nORDER BY sum(bytes_on_disk) DESC;\n"
	}
	return "SELECT c.relname AS table, pg_size_pretty(pg_total_relation_size(c.oid)) AS size, c.reltuples::bigint AS approx_rows\nFROM pg_class c\nJOIN pg_namespace n ON n.oid = c.relnamespace\nWHERE n.nspname = " + SQLLiteral(driver, name) + " AND c.relkind IN ('r', 'p', 'm')\nORDER BY pg_total_relation_size(c.oid) DESC;\n"
}

// DatabaseSizeQuery is the size of a database.
func DatabaseSizeQuery(driver, name string) string {
	if driver == string(db.ClickHouse) {
		return "SELECT formatReadableSize(sum(bytes_on_disk)) AS size, sum(rows) AS rows\nFROM system.parts\nWHERE active AND database = " + SQLLiteral(driver, name) + ";\n"
	}
	return "SELECT pg_size_pretty(pg_database_size(current_database())) AS size;\n"
}

// DistinctValuesQuery lists a column's most frequent values.
func DistinctValuesQuery(driver string, t db.Table, column string) string {
	c := QuoteIdent(driver, column)
	return "SELECT " + c + ", count(*) AS count\nFROM " + qt(driver, t) + "\nGROUP BY " + c + "\nORDER BY count DESC\nLIMIT 100;\n"
}

// NullRowsQuery lists rows where a column is NULL.
func NullRowsQuery(driver string, t db.Table, column string) string {
	return "SELECT *\nFROM " + qt(driver, t) + "\nWHERE " + QuoteIdent(driver, column) + " IS NULL\nLIMIT 100;\n"
}

// TruncateStatement removes every row (opened in a console, never run).
func TruncateStatement(driver string, t db.Table) string {
	return "TRUNCATE TABLE " + qt(driver, t) + ";\n"
}

// DropStatement drops the table or view (opened in a console, never run).
func DropStatement(driver string, t db.Table) string {
	return "DROP " + dropKind(driver, t.Kind) + " " + qt(driver, t) + ";\n"
}

func dropKind(driver, kind string) string {
	switch {
	case kind == "materialized view":
		if driver == string(db.ClickHouse) {
			return "VIEW"
		}
		return "MATERIALIZED VIEW"
	case strings.Contains(kind, "view"):
		return "VIEW"
	case kind == "dictionary":
		return "DICTIONARY"
	}
	return "TABLE"
}

// InsertRowStatement is the INSERT of one row; table is already qualified.
func InsertRowStatement(driver, table string, columns []string, row []any) string {
	cols := make([]string, len(columns))
	for i, c := range columns {
		cols[i] = QuoteIdent(driver, c)
	}
	vals := make([]string, len(row))
	for i, v := range row {
		vals[i] = SQLLiteral(driver, v)
	}
	return "INSERT INTO " + table + " (" + strings.Join(cols, ", ") + ") VALUES (" + strings.Join(vals, ", ") + ");"
}

// InList is a column's distinct non-NULL values as an IN list.
func InList(driver string, values []any) string {
	seen := map[string]bool{}
	var out []string
	for _, v := range values {
		if v == nil {
			continue
		}
		l := SQLLiteral(driver, v)
		if !seen[l] {
			seen[l] = true
			out = append(out, l)
		}
	}
	return "(" + strings.Join(out, ", ") + ")"
}

// ---- statements (sqlStatement.ts) ----

// Statement is one statement of a text; From and To are byte offsets.
type Statement struct {
	From, To int
	SQL      string
}

var dollarRe = regexp.MustCompile(`^\$[A-Za-z_]?[A-Za-z0-9_]*\$`)

// SplitStatements splits SQL on ';', ignoring semicolons inside quotes,
// comments and dollar-quoted bodies.
func SplitStatements(text string) []Statement {
	var out []Statement
	start, i := 0, 0
	push := func(end int) {
		raw := text[start:end]
		lead := len(raw) - len(strings.TrimLeft(raw, " \t\r\n\f\v"))
		sql := strings.TrimSpace(raw)
		if sql != "" && !onlyComments(sql) {
			out = append(out, Statement{From: start + lead, To: start + lead + len(sql), SQL: sql})
		}
	}
	for i < len(text) {
		ch := text[i]
		var next byte
		if i+1 < len(text) {
			next = text[i+1]
		}
		switch {
		case ch == '-' && next == '-':
			i = skipUntil(text, i+2, "\n")
		case ch == '/' && next == '*':
			i = skipUntil(text, i+2, "*/")
		case ch == '\'' || ch == '"' || ch == '`':
			i = skipQuoted(text, i+1, ch)
		case ch == '$':
			end := min(i+64, len(text))
			if tag := dollarRe.FindString(text[i:end]); tag != "" {
				i = skipUntil(text, i+len(tag), tag)
			} else {
				i++
			}
		case ch == ';':
			push(i)
			start = i + 1
			i++
		default:
			i++
		}
	}
	push(len(text))
	return out
}

// StatementAt is the statement containing pos (a byte offset); a cursor
// right after a ';' or between statements takes the preceding one.
func StatementAt(text string, pos int) (Statement, bool) {
	all := SplitStatements(text)
	if len(all) == 0 {
		return Statement{}, false
	}
	var best *Statement
	for i := range all {
		st := all[i]
		if pos >= st.From && pos <= st.To+1 {
			return st, true
		}
		if st.To < pos {
			best = &all[i]
		}
	}
	if best != nil {
		return *best, true
	}
	return all[0], true
}

func skipUntil(text string, from int, end string) int {
	if from > len(text) {
		return len(text)
	}
	idx := strings.Index(text[from:], end)
	if idx < 0 {
		return len(text)
	}
	return from + idx + len(end)
}

func skipQuoted(text string, from int, quote byte) int {
	i := from
	for i < len(text) {
		if text[i] == '\\' && quote != '"' {
			i += 2
			continue
		}
		if text[i] == quote {
			if i+1 < len(text) && text[i+1] == quote {
				i += 2
				continue
			}
			return i + 1
		}
		i++
	}
	return len(text)
}

var (
	lineComment  = regexp.MustCompile(`--[^\n]*`)
	blockComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
)

func onlyComments(sql string) bool {
	return strings.TrimSpace(blockComment.ReplaceAllString(lineComment.ReplaceAllString(sql, ""), "")) == ""
}

// ---- formatting ----

var spaces = regexp.MustCompile(`\s+`)

// Abbreviate is a statement on one line, cut at 120 characters.
func Abbreviate(sql string) string {
	flat := []rune(spaces.ReplaceAllString(sql, " "))
	if len(flat) > 120 {
		return string(flat[:117]) + "…"
	}
	return string(flat)
}

// SQLPreview is one line of SQL for the history list, cut at max.
func SQLPreview(sql string, max int) string {
	flat := []rune(strings.TrimSpace(spaces.ReplaceAllString(sql, " ")))
	if len(flat) > max {
		return string(flat[:max-1]) + "…"
	}
	return string(flat)
}

// FormatDuration is lib/format.ts' formatDuration.
func FormatDuration(ms int64) string {
	switch {
	case ms < 1000:
		return fmt.Sprintf("%d ms", ms)
	case ms < 60_000:
		return fmt.Sprintf("%.2f s", float64(ms)/1000)
	}
	return fmt.Sprintf("%dm %ds", ms/60_000, int64(math.Round(float64(ms%60_000)/1000)))
}

// RelativeTime is queryHistory.ts' relativeTime (at and now in ms).
func RelativeTime(at, now int64) string {
	diff := max(0, now-at)
	if diff < 45_000 {
		return "just now"
	}
	if diff < 3_600_000 {
		return fmt.Sprintf("%d min ago", int64(math.Round(float64(diff)/60_000)))
	}
	then, today := time.UnixMilli(at), time.UnixMilli(now)
	day := func(t time.Time) string { return t.Format("2006-01-02") }
	if day(then) == day(today) {
		return fmt.Sprintf("%d h ago", diff/3_600_000)
	}
	hhmm := then.Format("15:04")
	if day(time.UnixMilli(now-86_400_000)) == day(then) {
		return "yesterday " + hhmm
	}
	return then.Format("2006-01-02") + " " + hhmm
}

// HistoryKindLabel is the badge of entries that weren't plain runs.
func HistoryKindLabel(kind, driver string) string {
	switch kind {
	case "explain":
		return "EXPLAIN"
	case "explain-analyze":
		if driver == string(db.ClickHouse) {
			return "PIPELINE"
		}
		return "ANALYZE"
	case "edit":
		return "EDIT"
	}
	return ""
}

// cellText is lib/format.ts' cellText.
func cellText(v any) string { return grid.CellText(v) }

// groupDigits formats n as toLocaleString does in English (1,234).
func groupDigits(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}
