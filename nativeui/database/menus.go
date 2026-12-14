package database

import (
	"strings"

	"flint/nativeui/database/db"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// The right-click menus of the Databases panel (sidebar/databaseMenu.ts) and
// the result grid (results/gridMenu.ts). Pure: the caller passes what each
// item does. Statements that change data only open in a console.

// MenuActions are what the panel's menu items do.
type MenuActions struct {
	NewConsole func()
	Refresh    func()
	Edit       func()
	Remove     func()
	// Query opens a SQL console with the statement.
	Query func(sql string)
	// Copy puts text on the clipboard (and says so).
	Copy func(text string)
}

func item(label string, run func()) shell.MenuItem { return shell.MenuItem{Label: label, Run: run} }
func sep() shell.MenuItem                          { return shell.MenuItem{Separator: true} }
func section(label string) shell.MenuItem          { return shell.MenuItem{Label: label, Section: true} }

// ConnectionMenu is a connection's menu.
func ConnectionMenu(c db.Connection, a MenuActions) []shell.MenuItem {
	return []shell.MenuItem{
		item("New SQL Console", a.NewConsole),
		item("Refresh Databases", a.Refresh),
		item("Edit Connection…", a.Edit),
		sep(),
		item("Copy Name", func() { a.Copy(c.Name) }),
		{Label: "Copy Connection URL", Hint: "no password", Run: func() { a.Copy(ConnectionURL(c)) }},
		item("Copy Host and Port", func() { a.Copy(c.Host + ":" + itoa(c.Port)) }),
		sep(),
		item("Delete Connection…", a.Remove),
	}
}

// DatabaseMenu is a database's menu.
func DatabaseMenu(driver string, info db.DatabaseInfo, a MenuActions) []shell.MenuItem {
	copyName := item("Copy Name", func() { a.Copy(info.Name) })
	if !info.CanConnect {
		return []shell.MenuItem{copyName}
	}
	out := []shell.MenuItem{
		item("New SQL Console", a.NewConsole),
		item("Refresh Schema", a.Refresh),
		section("Information"),
		item("Database Size", func() { a.Query(DatabaseSizeQuery(driver, info.Name)) }),
	}
	if driver == string(db.ClickHouse) {
		out = append(out, item("Table Sizes", func() { a.Query(TableSizesQuery(driver, info.Name)) }))
	}
	return append(out, sep(), copyName)
}

// SchemaMenu is a Postgres schema's menu.
func SchemaMenu(driver, name string, a MenuActions) []shell.MenuItem {
	return []shell.MenuItem{
		item("Table Sizes", func() { a.Query(TableSizesQuery(driver, name)) }),
		sep(),
		item("Copy Name", func() { a.Copy(name) }),
	}
}

// TableMenu is a table's (or view's) menu; a.Refresh may be nil.
func TableMenu(driver string, t db.Table, a MenuActions) []shell.MenuItem {
	isView := strings.Contains(t.Kind, "view") || t.Kind == "dictionary"
	q := func(f func(string, db.Table) string) func() { return func() { a.Query(f(driver, t)) } }
	out := []shell.MenuItem{
		{Label: "Preview Data", Hint: "double-click", Run: q(PreviewQuery)},
		item("Count Rows", q(CountQuery)),
	}
	if a.Refresh != nil {
		out = append(out, item("Refresh Schema", a.Refresh))
	}
	out = append(out, section("SQL Scripts"), item("SELECT Statement", q(SelectStatement)))
	if !isView {
		out = append(out, item("INSERT Statement", q(InsertStatement)), item("UPDATE Statement", q(UpdateStatement)), item("DELETE Statement", q(DeleteStatement)))
	}
	if driver == string(db.ClickHouse) {
		out = append(out, item("Show DDL", q(DDLStatement)))
	} else {
		out = append(out, shell.MenuItem{Label: "Generate DDL", Hint: "columns only", Run: q(DDLStatement)})
	}
	out = append(out, section("Information"), item("Indexes", q(IndexesQuery)))
	if !isView {
		out = append(out, item("Table Size", q(TableSizeQuery)))
	}
	out = append(out, section("Copy"),
		item("Copy Name", func() { a.Copy(t.Name) }),
		item("Copy Qualified Name", func() { a.Copy(QualifiedTable(driver, t.Schema, t.Name)) }))
	if len(t.Columns) > 0 {
		cols := columnList(driver, t, ", ")
		out = append(out, item("Copy Column Names", func() { a.Copy(cols) }))
	}
	out = append(out, item("Copy SELECT Statement", func() { a.Copy(SelectStatement(driver, t)) }), sep())
	if !isView {
		out = append(out, shell.MenuItem{Label: "Truncate…", Hint: "opens in console", Run: q(TruncateStatement)})
	}
	return append(out, shell.MenuItem{Label: "Drop…", Hint: "opens in console", Run: q(DropStatement)})
}

// ColumnMenu is a column's menu.
func ColumnMenu(driver string, t db.Table, c db.Column, a MenuActions) []shell.MenuItem {
	return []shell.MenuItem{
		item("Most Frequent Values", func() { a.Query(DistinctValuesQuery(driver, t, c.Name)) }),
		item("Rows Where NULL", func() { a.Query(NullRowsQuery(driver, t, c.Name)) }),
		sep(),
		item("Copy Name", func() { a.Copy(c.Name) }),
		item("Copy Qualified Name", func() { a.Copy(QualifiedTable(driver, t.Schema, t.Name) + "." + QuoteIdent(driver, c.Name)) }),
		item("Copy Name and Type", func() { a.Copy(c.Name + " " + c.Type) }),
	}
}

// ---- result grid ----

// GridMenuActions are what the grid's menu items do.
type GridMenuActions struct {
	SetView    func(GridView)
	OpenFilter func(col int)
	Copy       func(text, what string)
}

// CellCopies build the texts of the "Copy …" items.
type CellCopies struct {
	RowJSON, RowInsert, ColumnIn func() string
}

// CellEditActions are present when the grid's rows can be edited.
type CellEditActions struct {
	Deleted      bool
	ToggleDelete func()
}

// CellMenuInput is the clicked cell.
type CellMenuInput struct {
	View       GridView
	Col        int
	ColumnName string
	// Value is the fetched value, which filters match.
	Value  any
	Copies CellCopies
	Edit   *CellEditActions
}

func entry(label string, run func()) controls.Entry {
	return controls.Entry{Label: label, OnSelect: run}
}

func filterEntries(v GridView, col int, a GridMenuActions) []controls.Entry {
	out := []controls.Entry{entry("Filter Column Values…", func() { a.OpenFilter(col) })}
	if _, ok := v.Filters[col]; ok {
		out = append(out, entry("Clear Column Filter", func() { a.SetView(v.SetFilter(col, nil)) }))
	}
	if v.IsFiltered() {
		out = append(out, entry("Clear All Filters", func() { a.SetView(v.ClearFilters()) }))
	}
	return out
}

// CellMenu is the part of gridMenu.ts' cellMenu the grid widget doesn't
// have itself (it has Copy, Copy row and column, Edit and Set NULL, and the
// sort items on the header): the filters, the copies as JSON, INSERT and IN
// list, and deleting the row.
func CellMenu(in CellMenuInput, kbd func(string) string, a GridMenuActions) []controls.Entry {
	label := ShortValue(in.Value)
	out := []controls.Entry{
		controls.Section("Filter · " + in.ColumnName),
		entry("Show Only = "+label, func() { a.SetView(in.View.OnlyValue(in.Col, in.Value)) }),
		entry("Exclude ≠ "+label, func() { a.SetView(in.View.ExcludeValue(in.Col, in.Value)) }),
	}
	out = append(out, filterEntries(in.View, in.Col, a)...)
	out = append(out, controls.Section("Copy"),
		entry("Copy Row as JSON", func() { a.Copy(in.Copies.RowJSON(), "row as JSON") }),
		entry("Copy Row as INSERT", func() { a.Copy(in.Copies.RowInsert(), "row as INSERT") }),
		controls.Entry{Label: "Copy Column as IN (…)", Hint: "shown rows", OnSelect: func() { a.Copy(in.Copies.ColumnIn(), "IN list") }},
	)
	if e := in.Edit; e != nil {
		l := "Delete Row"
		if e.Deleted {
			l = "Restore Row"
		}
		out = append(out, controls.Section("Edit"), controls.Entry{Label: l, Kbd: kbd("Mod+Backspace"), Danger: !e.Deleted, OnSelect: e.ToggleDelete})
	}
	return out
}

// HeaderMenu is the filter part of gridMenu.ts' headerMenu (the grid widget
// has the sort and copy items).
func HeaderMenu(v GridView, col int, a GridMenuActions) []controls.Entry {
	return filterEntries(v, col, a)
}
