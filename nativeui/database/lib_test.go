package database

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"flint/nativeui/database/db"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/grid"
)

// Ports of the web UI's lib tests (features/database/lib/*.test.ts).

func TestSplitStatementsAndStatementAt(t *testing.T) {
	sqls := func(text string) []string {
		var out []string
		for _, s := range SplitStatements(text) {
			out = append(out, s.SQL)
		}
		return out
	}
	if got := sqls("select 1;\n  select 2  ;"); !reflect.DeepEqual(got, []string{"select 1", "select 2"}) {
		t.Errorf("split %q", got)
	}
	if got := sqls("select ';' as \"a;b\" -- x;y\n/* ; */;\nselect 2"); len(got) != 2 || got[1] != "select 2" {
		t.Errorf("quotes/comments %q", got)
	}
	if got := sqls("create function f() as $body$ select 1; $body$;\nselect 2"); len(got) != 2 || !strings.Contains(got[0], "$body$ select 1; $body$") {
		t.Errorf("dollar quoting %q", got)
	}
	if got := sqls("select 'a\\';b'; select 2"); !reflect.DeepEqual(got, []string{"select 'a\\';b'", "select 2"}) {
		t.Errorf("backslash %q", got)
	}
	if got := sqls("-- just a note\n;\n/* x */"); len(got) != 0 {
		t.Errorf("comment-only %q", got)
	}
	text := "select 1;\n\nselect 2;"
	second := SplitStatements(text)[1]
	if text[second.From:second.To] != "select 2" {
		t.Errorf("offsets %+v", second)
	}
	at := func(pos int) string {
		s, ok := StatementAt(text, pos)
		if !ok {
			return "<none>"
		}
		return s.SQL
	}
	if at(strings.Index(text, "2")) != "select 2" || at(strings.Index(text, ";")+1) != "select 1" || at(strings.Index(text, "\n\n")+1) != "select 1" {
		t.Error("statementAt")
	}
	if _, ok := StatementAt("  ", 0); ok {
		t.Error("empty input")
	}
}

func TestDatabasesAndQuoting(t *testing.T) {
	if DefaultDatabase(db.Connection{Driver: db.Postgres}) != "postgres" || DefaultDatabase(db.Connection{Driver: db.ClickHouse}) != "default" || DefaultDatabase(db.Connection{Driver: db.Postgres, Database: "app"}) != "app" {
		t.Error("defaultDatabase")
	}
	conn := db.Connection{Driver: db.Postgres, Database: "app"}
	if ResolveDatabase(conn, "billing") != "billing" || ResolveDatabase(conn, "") != "app" {
		t.Error("resolveDatabase")
	}
	list := []db.DatabaseInfo{{Name: "admindb", CanConnect: true}, {Name: "mail", CanConnect: true, Default: true}}
	if DefaultDatabaseName(list, db.Connection{Driver: db.ClickHouse}) != "mail" || DefaultDatabaseName(nil, db.Connection{Driver: db.ClickHouse}) != "default" {
		t.Error("defaultDatabaseName")
	}
	if got := DatabaseChoices(list, "admindb"); !reflect.DeepEqual(got, list) {
		t.Errorf("choices %v", got)
	}
	if got := DatabaseChoices(list, "gone"); got[0] != (db.DatabaseInfo{Name: "gone", CanConnect: true}) {
		t.Errorf("choices keep the current one %v", got)
	}
	if len(DatabaseChoices(nil, "")) != 0 {
		t.Error("no choices")
	}
	for in, want := range map[[2]string]string{
		{"postgres", "users"}: "users", {"postgres", "Users"}: `"Users"`, {"postgres", `a"b`}: `"a""b"`, {"postgres", "select"}: `"select"`,
		{"clickhouse", "events_2024"}: "events_2024", {"clickhouse", "my-table"}: "`my-table`", {"clickhouse", "a`b"}: "`a``b`",
	} {
		if got := QuoteIdent(in[0], in[1]); got != want {
			t.Errorf("QuoteIdent%v = %s, want %s", in, got, want)
		}
	}
	tbl := db.Table{Schema: "public", Name: "Order"}
	if got := PreviewQuery("postgres", tbl); got != "SELECT *\nFROM public.\"Order\"\nLIMIT 100;\n" {
		t.Errorf("preview %q", got)
	}
	if got := CountQuery("clickhouse", db.Table{Schema: "logs", Name: "hits"}); got != "SELECT count(*)\nFROM logs.hits;\n" {
		t.Errorf("count %q", got)
	}
	if got := ConnectionURL(db.Connection{Driver: db.Postgres, Host: "db.local", Port: 5432, User: "app", Database: ""}); got != "postgresql://app@db.local:5432/postgres" {
		t.Errorf("url %q", got)
	}
	if got := ConnectionURL(db.Connection{Driver: db.ClickHouse, Host: "ch", Port: 9000, Database: "x"}); got != "clickhouse://ch:9000/x" {
		t.Errorf("url %q", got)
	}
	if got := InList("postgres", []any{"a'b", nil, json.Number("3")}); got != "('a''b', '3')" {
		t.Errorf("InList %q", got)
	}
}

func TestHistoryHelpers(t *testing.T) {
	if FormatDuration(12) != "12 ms" || FormatDuration(1500) != "1.50 s" {
		t.Errorf("durations %q %q", FormatDuration(12), FormatDuration(1500))
	}
	if got := SQLPreview("select\n   *\n from t", 100); got != "select * from t" {
		t.Errorf("preview %q", got)
	}
	if got := SQLPreview(strings.Repeat("x", 50), 10); len([]rune(got)) != 10 || !strings.HasSuffix(got, "…") {
		t.Errorf("cut %q", got)
	}
}

var rows = [][]any{{"b", 10, nil}, {"a", 2, "x"}, {"c", 2, "y"}, {"a", 33, nil}}

func TestApplyView(t *testing.T) {
	check := func(name string, v GridView, want ...int) {
		t.Helper()
		if got := ApplyView(rows, v); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
	check("identity", GridView{}, 0, 1, 2, 3)
	check("numbers asc", GridView{Sort: []grid.SortKey{{Col: 1}}}, 1, 2, 0, 3)
	check("numbers desc", GridView{Sort: []grid.SortKey{{Col: 1, Desc: true}}}, 3, 0, 1, 2)
	check("nulls last", GridView{Sort: []grid.SortKey{{Col: 2}}}, 1, 2, 0, 3)
	check("several keys", GridView{Sort: []grid.SortKey{{Col: 0}, {Col: 1, Desc: true}}}, 3, 1, 0, 2)
	check("only a", GridView{}.OnlyValue(0, "a"), 1, 3)
	check("only NULL", GridView{}.OnlyValue(2, nil), 0, 3)
	check("exclude", GridView{}.ExcludeValue(0, "a").ExcludeValue(0, "c"), 0)
	check("search", GridView{Search: " X "}, 1)
	check("search null", GridView{Search: "null"}, 0, 3)
	if got := ApplyView([][]any{{"NULL"}, {nil}}, GridView{}.OnlyValue(0, nil)); !reflect.DeepEqual(got, []int{1}) {
		t.Errorf("NULL vs 'NULL' %v", got)
	}
	v := GridView{}.OnlyValue(0, "a")
	if !v.IsFiltered() || v.ClearFilters().IsFiltered() {
		t.Error("IsFiltered/ClearFilters")
	}
	dv := DistinctValues(rows, 0, GridView{}, 100)
	if len(dv) != 3 || dv[0].Label != "a" || dv[0].Count != 2 {
		t.Errorf("distinct %+v", dv)
	}
	f := v.Filters[0]
	if !IsKeyShown(&f, "a") || IsKeyShown(&f, "b") || !IsKeyShown(nil, "b") {
		t.Error("IsKeyShown")
	}
	if ShortValue(nil) != "NULL" || ShortValue("") != "''" || ShortValue("a\n b") != "a b" {
		t.Error("ShortValue")
	}
}

func editFixture() (*db.QueryResult, *db.EditTarget) {
	col := func(n int, name, kind string, pk bool) db.EditColumn {
		return db.EditColumn{Attnum: n, Name: name, Kind: kind, NotNull: pk, PrimaryKey: pk, Editable: true}
	}
	target := &db.EditTarget{TableOID: 99, Table: "items", Key: []string{"id", "line"}, Columns: []db.EditColumn{
		col(1, "id", "number", true), col(2, "line", "number", true), col(3, "name", "text", false), col(4, "doc", "json", false),
	}}
	result := &db.QueryResult{
		Columns: []db.Column{{Name: "line"}, {Name: "id"}, {Name: "name"}, {Name: "doc"}, {Name: "?column?"}},
		Attnums: []int{2, 1, 3, 4, 0},
		Rows:    [][]any{{1, 10, "a", map[string]any{"x": 1}, 2}, {2, 10, "b", nil, 2}},
	}
	return result, target
}

func TestRowEdits(t *testing.T) {
	r, tg := editFixture()
	e := EditabilityOf(r, tg, false)
	var names []string
	for _, c := range e.Columns {
		if c == nil {
			names = append(names, "")
		} else {
			names = append(names, c.Name)
		}
	}
	if !e.Editable || !reflect.DeepEqual(names, []string{"line", "id", "name", "doc", ""}) {
		t.Errorf("editability %+v %v", e, names)
	}
	if !strings.Contains(EditabilityOf(r, tg, true).Reason, "read-only") || !strings.Contains(EditabilityOf(r, nil, false).Reason, "single table") {
		t.Error("reasons")
	}
	noKey := *tg
	noKey.Key = nil
	if !strings.Contains(EditabilityOf(r, &noKey, false).Reason, "no primary key") {
		t.Error("no key reason")
	}

	none := StagedEdits{}
	e1 := SetCell(r, none, 0, 2, CellValue{Text: "renamed"})
	if none.Updates != nil {
		t.Error("noEdits touched")
	}
	if v, _ := DisplayValue(r, e1, 0, 2); v != "renamed" || !IsCellChanged(r, e1, 0, 2) || ChangeCount(e1) != 1 {
		t.Errorf("staged %v", v)
	}
	if ChangeCount(SetCell(r, e1, 0, 2, CellValue{Text: "a"})) != 0 {
		t.Error("typing the original back drops the change")
	}
	if ChangeCount(SetCell(r, none, 0, 3, CellValue{Text: `{"x":1}`})) != 0 {
		t.Error("JSON compares by text")
	}
	if v, _ := DisplayValue(r, SetCell(r, none, 0, 2, CellValue{Null: true}), 0, 2); v != nil {
		t.Error("NULL")
	}
	a1 := AddRow(none)
	if _, def := DisplayValue(r, a1, 2, 0); !def {
		t.Error("unset cells are DEFAULT")
	}
	a2 := SetCell(r, a1, 2, 1, CellValue{Text: "11"})
	if ChangeCount(a2) != 1 || ChangeCount(ToggleDelete(r, a2, 2)) != 0 {
		t.Error("new rows")
	}
	d1 := ToggleDelete(r, SetCell(r, none, 1, 2, CellValue{Text: "x"}), 1)
	if ChangeCount(d1) != 1 || ChangeCount(ToggleDelete(r, d1, 1)) != 1 {
		t.Error("deletes")
	}

	b := SetCell(r, none, 1, 2, CellValue{Null: true})
	b = SetCell(r, b, 1, 1, CellValue{Text: "12"})
	b = ToggleDelete(r, SetCell(r, b, 0, 2, CellValue{Text: "gone anyway"}), 0)
	b = SetCell(r, AddRow(b), 2, 3, CellValue{Text: `{"y": 2}`})
	batch, err := BuildBatch(r, tg, b)
	if err != nil {
		t.Fatal(err)
	}
	want := []db.RowEdit{
		{Op: "delete", Key: map[string]any{"line": "1", "id": "10"}, Values: map[string]any{}},
		{Op: "update", Key: map[string]any{"line": "2", "id": "10"}, Values: map[string]any{"name": nil, "id": "12"}},
		{Op: "insert", Key: map[string]any{}, Values: map[string]any{"doc": `{"y": 2}`}},
	}
	if batch.TableOID != 99 || !reflect.DeepEqual(batch.Edits, want) {
		t.Errorf("batch %+v", batch)
	}
	if _, err := BuildBatch(r, tg, SetCell(r, none, 0, 4, CellValue{Text: "3"})); err == nil || !strings.Contains(err.Error(), "?column?") {
		t.Errorf("expression column: %v", err)
	}
	if ValidateCell("number", CellValue{Text: "1e3"}, nil) != "" || ValidateCell("number", CellValue{Text: "abc"}, nil) == "" ||
		ValidateCell("bool", CellValue{Text: "maybe"}, nil) == "" || ValidateCell("text", CellValue{Null: true}, &tg.Columns[0]) == "" {
		t.Error("ValidateCell")
	}
}

func TestExplainTree(t *testing.T) {
	root := &db.PlanNode{NodeType: "Hash Join", TotalCost: 100, Children: []db.PlanNode{
		{NodeType: "Seq Scan", Relation: "a", TotalCost: 40},
		{NodeType: "Hash", TotalCost: 50, Children: []db.PlanNode{{NodeType: "Seq Scan", Relation: "b", TotalCost: 45}}},
	}}
	rowsAll := VisiblePlanRows(root, nil)
	if len(rowsAll) != 4 || rowsAll[3].Depth != 2 {
		t.Fatalf("rows %+v", rowsAll)
	}
	paths := ParentPaths(root)
	if len(paths) != 2 {
		t.Errorf("parents %v", paths)
	}
	if got := VisiblePlanRows(root, map[string]bool{paths[1]: true}); len(got) != 3 {
		t.Errorf("collapsed %d", len(got))
	}
	if NodeLabel(&root.Children[0]) != "Seq Scan on a" {
		t.Errorf("label %q", NodeLabel(&root.Children[0]))
	}
	if CompactCount(15000) != "15k" || CompactCount(12) != "12" {
		t.Errorf("compact %q %q", CompactCount(15000), CompactCount(12))
	}
	lines := []db.ExplainLine{{Text: "a", Depth: 0}, {Text: "b", Depth: 1}, {Text: "c", Depth: 2}, {Text: "d", Depth: 1}}
	if p := TextParents(lines); !reflect.DeepEqual(p, []bool{true, true, false, false}) {
		t.Errorf("text parents %v", p)
	}
	if v := VisibleTextLines(lines, map[int]bool{1: true}); !reflect.DeepEqual(v, []int{0, 1, 3}) {
		t.Errorf("visible lines %v", v)
	}
}

func TestMenus(t *testing.T) {
	var got []string
	acts := MenuActions{
		NewConsole: func() {}, Refresh: func() {}, Edit: func() {}, Remove: func() {},
		Query: func(sql string) { got = append(got, "query "+sql) },
		Copy:  func(text string) { got = append(got, "copy "+text) },
	}
	labels := func(items []shell.MenuItem) []string {
		var l []string
		for _, i := range items {
			l = append(l, i.Label)
		}
		return l
	}
	tbl := db.Table{Schema: "public", Name: "users", Columns: []db.Column{{Name: "id"}}}
	items := TableMenu("postgres", tbl, acts)
	if l := strings.Join(labels(items), "|"); !strings.Contains(l, "Preview Data") {
		t.Errorf("table menu %s", l)
	}
	for _, i := range items {
		if i.Label == "Preview Data" {
			i.Run()
		}
	}
	if len(got) != 1 || !strings.Contains(got[0], `FROM public.users`) {
		t.Errorf("preview action %v", got)
	}
	for _, i := range ConnectionMenu(db.Connection{ID: "c1", Driver: db.Postgres, Host: "h", Port: 5432}, acts) {
		if i.Label == "Copy Host and Port" {
			i.Run()
		}
	}
	if got[len(got)-1] != "copy h:5432" {
		t.Errorf("connection menu copy %v", got)
	}
}

func TestCompletions(t *testing.T) {
	tables := []db.Table{
		{Schema: "public", Name: "users", Columns: []db.Column{{Name: "id"}, {Name: "email"}}},
		{Schema: "audit", Name: "events", Columns: []db.Column{{Name: "at"}}},
	}
	labels := func(line string) (int, []string) {
		from, items := Completions("postgres", "app", tables, line, len(line))
		var l []string
		for _, i := range items {
			l = append(l, i.Label)
		}
		return from, l
	}
	_, l := labels("select * from us")
	if !contains(l, "users") || !contains(l, "audit") {
		t.Errorf("bare words %v", l)
	}
	from, l := labels("select users.")
	if from != len("select users.") || !contains(l, "email") {
		t.Errorf("columns of a default-schema table %d %v", from, l)
	}
	if _, l := labels("select audit."); !contains(l, "events") {
		t.Errorf("tables of a schema %v", l)
	}
	if _, l := labels("select audit.events."); !contains(l, "at") {
		t.Errorf("columns of schema.table %v", l)
	}
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
