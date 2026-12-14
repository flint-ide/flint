package database

import (
	"errors"
	"image"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"flint/internal/scratch"
	"flint/nativeui/database/db"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
	"flint/nativeui/widgets/grid"
)

func init() {
	autosaveDelay = 5 * time.Millisecond
	historyDebounce = 5 * time.Millisecond
}

// fakeBackend records the calls; every answer can be set per test.
type fakeBackend struct {
	mu       sync.Mutex
	calls    []string
	conns    []db.Connection
	notice   string
	dbs      []db.DatabaseInfo
	tables   []db.Table
	result   *db.QueryResult
	queryErr error
	explains []*db.ExplainResult // answers in order; the last repeats
	history  []db.HistoryEntry
	filters  []db.HistoryFilter
	target   *db.EditTarget
	batches  []db.EditBatch
	saved    map[string]string
	content  string
	cancels  []string
	queries  []string
	block    chan struct{} // RunQuery waits on it when set
}

func (f *fakeBackend) log(s string) { f.mu.Lock(); f.calls = append(f.calls, s); f.mu.Unlock() }
func (f *fakeBackend) called() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}
func (f *fakeBackend) has(prefix string) bool {
	return slices.ContainsFunc(f.called(), func(c string) bool { return strings.HasPrefix(c, prefix) })
}

func (f *fakeBackend) ListConnections() ([]db.Connection, error) {
	f.log("list")
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.conns), nil
}
func (f *fakeBackend) SaveConnection(c db.Connection, pw string, upd bool) (db.Connection, error) {
	f.log("save " + c.Name)
	if c.ID == "" {
		c.ID = "new"
	}
	return c, nil
}
func (f *fakeBackend) DeleteConnection(id string) error { f.log("delete " + id); return nil }
func (f *fakeBackend) TestConnection(c db.Connection, pw string, upd bool) error {
	f.log("test " + c.Host)
	return nil
}
func (f *fakeBackend) MigrationNotice() (string, error) { f.log("notice"); return f.notice, nil }
func (f *fakeBackend) Databases(connID string) ([]db.DatabaseInfo, error) {
	f.log("databases " + connID)
	return f.dbs, nil
}
func (f *fakeBackend) Schema(connID, database string, refresh bool) ([]db.Table, error) {
	f.log("schema " + connID + " " + database)
	return f.tables, nil
}
func (f *fakeBackend) RunQuery(connID, database, queryID, consoleID, sql string, limit int) (*db.QueryResult, error) {
	f.log("run " + connID + " " + database + " " + sql)
	f.mu.Lock()
	f.queries = append(f.queries, queryID)
	block := f.block
	f.mu.Unlock()
	if block != nil {
		<-block
		return nil, errors.New("canceled")
	}
	return f.result, f.queryErr
}
func (f *fakeBackend) CancelQuery(id string) {
	f.mu.Lock()
	f.cancels = append(f.cancels, id)
	f.mu.Unlock()
}
func (f *fakeBackend) Explain(connID, database, queryID, sql string, analyze, allow bool) (*db.ExplainResult, error) {
	f.log("explain " + sql + map[bool]string{true: " analyze", false: ""}[analyze] + map[bool]string{true: " allow", false: ""}[allow])
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.explains[0]
	if len(f.explains) > 1 {
		f.explains = f.explains[1:]
	}
	return r, nil
}
func (f *fakeBackend) QueryHistory(connID string, q db.HistoryFilter) ([]db.HistoryEntry, error) {
	f.mu.Lock()
	f.filters = append(f.filters, q)
	f.mu.Unlock()
	f.log("history " + connID)
	return f.history, nil
}
func (f *fakeBackend) ClearQueryHistory(connID string) error { f.log("clear " + connID); return nil }
func (f *fakeBackend) EditTarget(connID, database string, oid uint32) (*db.EditTarget, error) {
	f.log("target")
	return f.target, nil
}
func (f *fakeBackend) PreviewEdits(connID, database string, b db.EditBatch) (string, error) {
	f.log("preview")
	return "UPDATE items SET name = 'x';", nil
}
func (f *fakeBackend) ApplyEdits(connID, database string, b db.EditBatch) (*db.EditResult, error) {
	f.mu.Lock()
	f.batches = append(f.batches, b)
	f.mu.Unlock()
	f.log("apply")
	return &db.EditResult{Statements: 1, Affected: 1}, nil
}
func (f *fakeBackend) ScratchCreate(name, kind, connID, database string) (scratch.Scratch, error) {
	f.log("create " + kind + " " + connID + " " + database)
	return scratch.Scratch{ID: "s1", Name: "console", Kind: scratch.Kind(kind), ConnID: connID, Database: database}, nil
}
func (f *fakeBackend) ScratchContent(id string) (string, error) {
	f.log("content " + id)
	return f.content, nil
}
func (f *fakeBackend) ScratchSave(id, content string) error {
	f.mu.Lock()
	if f.saved == nil {
		f.saved = map[string]string{}
	}
	f.saved[id] = content
	f.mu.Unlock()
	f.log("scratchsave " + id)
	return nil
}
func (f *fakeBackend) ScratchSetConnection(id, connID, database string) error {
	f.log("setconn " + id + " " + connID + " " + database)
	return nil
}

var pg = db.Connection{ID: "c1", Name: "local", Driver: db.Postgres, Host: "localhost", Port: 5432, User: "app", Database: "app"}

func setup(t *testing.T, b *fakeBackend) (*shell.Shell, *shelltest.Host, *Area) {
	t.Helper()
	s, h := shelltest.New(t, false)
	var a *Area
	h.Do(func() { a = Install(s, b); a.Start() })
	h.Eventually(t, func() bool { return a.conns != nil || b.has("notice") })
	return s, h, a
}

func do[T any](h *shelltest.Host, f func() T) T {
	var v T
	h.Do(func() { v = f() })
	return v
}

// frame lays the whole window out once (the panel, tabs and modals).
type ui struct {
	h   *shelltest.Host
	s   *shell.Shell
	r   input.Router
	ops op.Ops
	now time.Time
}

func (u *ui) frame() {
	u.h.Do(func() {
		u.ops.Reset()
		u.now = u.now.Add(20 * time.Millisecond)
		gtx := layout.Context{Ops: &u.ops, Source: u.r.Source(), Constraints: layout.Exact(image.Pt(1200, 800)), Now: u.now,
			Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
		u.s.Layout(gtx)
		u.r.Frame(&u.ops)
	})
}

func answer(t *testing.T, s *shell.Shell, h *shelltest.Host, want string, i int) {
	t.Helper()
	h.Eventually(t, func() bool { d := s.Dialogs.Current(); return d != nil && strings.Contains(d.Title+d.Message, want) })
	s.Dialogs.Answer(s.Dialogs.Current(), i)
}

func TestInstallRegistersPanelTabKindAndCommands(t *testing.T) {
	b := &fakeBackend{conns: []db.Connection{pg}, notice: "Passwords moved to the keyring."}
	s, h, a := setup(t, b)
	answer(t, s, h, "Passwords moved", 0)
	h.Do(func() {
		if !slices.Contains(s.Panels(), PanelID) {
			t.Errorf("panels %v", s.Panels())
		}
		for _, id := range []string{"scratch.newSql", "sql.runQuery", "sql.explain", "sql.explainAnalyze", "sql.history", "db.newConnection", "view.databases"} {
			if _, ok := s.Commands.Get(id); !ok {
				t.Errorf("command %s missing", id)
			}
		}
		if k := s.KeyHint("sql.runQuery"); k != "Ctrl+Enter" {
			t.Errorf("sql.runQuery keys %q", k)
		}
		if k := s.KeyHint("scratch.newSql"); k != "Ctrl+N" {
			t.Errorf("scratch.newSql keys %q", k)
		}
		if len(a.Connections()) != 1 {
			t.Errorf("connections %v", a.Connections())
		}
	})
}

func openConsole(t *testing.T, s *shell.Shell, h *shelltest.Host, a *Area, b *fakeBackend, text string) *console {
	t.Helper()
	b.content = text
	h.Do(func() { a.OpenConsole(scratch.Scratch{ID: "s1", Name: "console", Kind: scratch.SQL, ConnID: "c1"}, "") })
	h.Eventually(t, func() bool { c := a.consoles[TabID("s1")]; return c != nil && c.loaded })
	return do(h, func() *console { return a.consoles[TabID("s1")] })
}

func TestNewConsoleCreatesAScratchpadAndOpensIt(t *testing.T) {
	b := &fakeBackend{conns: []db.Connection{pg}}
	s, h, a := setup(t, b)
	h.Do(func() { a.NewConsole("c1", "billing", "SELECT 1;") })
	h.Eventually(t, func() bool { return s.ActiveTab() == TabID("s1") })
	if !b.has("create sql c1 billing") || !b.has("scratchsave s1") {
		t.Errorf("calls %v", b.called())
	}
	h.Do(func() {
		if got := a.consoles[TabID("s1")].ed.Text(); got != "SELECT 1;" {
			t.Errorf("text %q", got)
		}
	})
	// scratch.newSql makes one without a connection.
	h.Do(func() { s.Commands.Run("scratch.newSql") })
	h.Eventually(t, func() bool { return b.has("create sql  ") })
}

func TestRunStatementUnderTheCursor(t *testing.T) {
	b := &fakeBackend{conns: []db.Connection{pg}, result: &db.QueryResult{
		Columns: []db.Column{{Name: "n"}}, Rows: [][]any{{1}, {2}}, Command: "SELECT 2", ElapsedMs: 3}}
	s, h, a := setup(t, b)
	c := openConsole(t, s, h, a, b, "select 1;\nselect 2;")
	h.Do(func() { s.Commands.Run("sql.runQuery") }) // the cursor is at the start
	h.Eventually(t, func() bool { return c.results != nil })
	if !b.has("run c1  select 1") {
		t.Errorf("calls %v", b.called())
	}
	h.Do(func() {
		if got := summary(c.st.result); !strings.Contains(got, "2 rows") {
			t.Errorf("summary %q", got)
		}
		if got := c.results.toTSV(); got != "n\n1\n2" {
			t.Errorf("tsv %q", got)
		}
	})
	u := &ui{h: h, s: s}
	u.frame()
	u.frame()

	// An error shows instead of the result.
	b.mu.Lock()
	b.queryErr, b.result = errors.New("relation \"x\" does not exist"), nil
	b.mu.Unlock()
	h.Do(func() { c.run("select * from x") })
	h.Eventually(t, func() bool { return c.st.err != "" })
	u.frame()

	// Without a connection a run asks for one.
	h.Do(func() { c.sc.ConnID = ""; c.run("select 1") })
	if got := do(h, func() string { return c.st.err }); got != "Pick a connection first." {
		t.Errorf("err %q", got)
	}
}

func TestANewRunCancelsTheRunningOne(t *testing.T) {
	block := make(chan struct{})
	b := &fakeBackend{conns: []db.Connection{pg}, block: block}
	s, h, a := setup(t, b)
	c := openConsole(t, s, h, a, b, "select pg_sleep(10)")
	h.Do(func() { c.run("select pg_sleep(10)") })
	h.Eventually(t, func() bool { b.mu.Lock(); defer b.mu.Unlock(); return len(b.queries) == 1 })
	h.Do(func() { c.cancel() })
	b.mu.Lock()
	q, cancels := b.queries[0], slices.Clone(b.cancels)
	b.mu.Unlock()
	if !slices.Equal(cancels, []string{q}) {
		t.Errorf("cancels %v, want %v", cancels, q)
	}
	close(block)
	h.Eventually(t, func() bool { return !c.st.running })
}

func TestExplainAnalyzeAsksBeforeWrites(t *testing.T) {
	plan := &db.ExplainResult{Driver: db.Postgres, Analyze: true, Plan: &db.PlanNode{NodeType: "Update", Children: []db.PlanNode{{NodeType: "Seq Scan", Relation: "t"}}}}
	b := &fakeBackend{conns: []db.Connection{pg}, explains: []*db.ExplainResult{{NeedsConfirm: true, ConfirmReason: "This statement writes."}, plan}}
	s, h, a := setup(t, b)
	c := openConsole(t, s, h, a, b, "update t set x = 1")
	h.Do(func() { s.Commands.Run("sql.explainAnalyze") })
	answer(t, s, h, "writes", 0)
	h.Eventually(t, func() bool { return c.plan != nil })
	if !b.has("explain update t set x = 1 analyze allow") {
		t.Errorf("calls %v", b.called())
	}
	u := &ui{h: h, s: s}
	u.frame()
	u.frame()

	// Cancelled: nothing runs, a notice says so.
	b.mu.Lock()
	b.explains = []*db.ExplainResult{{NeedsConfirm: true, ConfirmReason: "This statement writes."}}
	b.mu.Unlock()
	h.Do(func() { s.Commands.Run("sql.explainAnalyze") })
	answer(t, s, h, "writes", -1)
	h.Eventually(t, func() bool { return c.st.notice == "EXPLAIN ANALYZE not run." })
}

func TestConsoleAutosavesAndSwitchesConnection(t *testing.T) {
	b := &fakeBackend{conns: []db.Connection{pg}}
	s, h, a := setup(t, b)
	c := openConsole(t, s, h, a, b, "")
	h.Do(func() { c.ed.SetText("select 42"); c.dirty = true; c.scheduleSave() })
	h.Eventually(t, func() bool { b.mu.Lock(); defer b.mu.Unlock(); return b.saved["s1"] == "select 42" })
	h.Do(func() { c.setConnection("c1", "billing") })
	h.Eventually(t, func() bool { return b.has("setconn s1 c1 billing") })
	if got := do(h, func() string { return c.sc.Database }); got != "billing" {
		t.Errorf("database %q", got)
	}
	// Closing the tab drops the console.
	h.Do(func() { s.CloseTab(TabID("s1")) })
	h.Eventually(t, func() bool { return a.consoles[TabID("s1")] == nil })
}

func TestHistoryInsertsRunsAndClears(t *testing.T) {
	b := &fakeBackend{conns: []db.Connection{pg}, history: []db.HistoryEntry{
		{ID: 1, SQL: "select 7", Kind: "query", Database: "app", At: time.Now().UnixMilli()},
	}, result: &db.QueryResult{Columns: []db.Column{{Name: "n"}}, Rows: [][]any{{7}}}}
	s, h, a := setup(t, b)
	c := openConsole(t, s, h, a, b, "")
	h.Do(func() { s.Commands.Run("sql.history") })
	h.Eventually(t, func() bool { return b.has("history c1") })
	u := &ui{h: h, s: s}
	u.frame()
	var dlg *historyDlg
	h.Eventually(t, func() bool {
		return c.historyOpen && s.ModalOpen()
	})
	// Typing filters (debounced) with the text.
	h.Do(func() {
		// The modal's dialog is reached through the console's flag; open a
		// second one directly to drive it.
		s.CloseTopModal()
		dlg = &historyDlg{c: c, conn: pg, rows: map[int64]*historyRow{}}
		dlg.close = func() {}
		dlg.query.SetText("sel")
		dlg.load(historyDebounce)
	})
	h.Eventually(t, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return len(b.filters) > 0 && b.filters[len(b.filters)-1].Filter == "sel"
	})
	h.Eventually(t, func() bool { return dlg.loaded })
	h.Do(func() { dlg.insert(dlg.entries[0]) })
	if got := do(h, c.ed.Text); got != "select 7;" {
		t.Errorf("inserted %q", got)
	}
	h.Do(func() { dlg.rerun(dlg.entries[0]) })
	h.Eventually(t, func() bool { return b.has("run c1  select 7") })
	h.Do(func() { dlg.clear() })
	answer(t, s, h, "Clear the query history", 0)
	h.Eventually(t, func() bool { return b.has("clear c1") })
}

func editableResult() (*db.QueryResult, *db.EditTarget) {
	r, tg := editFixture()
	r.TableOID = 99
	tg.Schema = "public"
	return r, tg
}

func TestResultEditsSubmitAsOneBatch(t *testing.T) {
	r, tg := editableResult()
	b := &fakeBackend{conns: []db.Connection{pg}, result: r, target: tg}
	s, h, a := setup(t, b)
	c := openConsole(t, s, h, a, b, "select line, id, name, doc, 1 + 1 from items")
	h.Do(func() { c.run("select line, id, name, doc, 1 + 1 from items") })
	h.Eventually(t, func() bool { return c.results != nil && c.results.editable() })
	h.Do(func() {
		v := c.results
		v.commitEdit(grid.Edit{Row: 0, Col: 2, Text: "renamed"})
		v.commitEdit(grid.Edit{Row: 0, Col: 0, Text: "abc"}) // not a number: refused
		if ChangeCount(v.edits) != 1 {
			t.Errorf("changes %d", ChangeCount(v.edits))
		}
		if !slices.ContainsFunc(s.Toasts(), func(m string) bool { return m == "Not a number" }) {
			t.Errorf("toasts %v", s.Toasts())
		}
		v.openSubmit()
	})
	h.Eventually(t, func() bool { return c.results.submitDlg != nil })
	u := &ui{h: h, s: s}
	u.frame()
	h.Do(func() { c.results.submitDlg.apply() })
	h.Eventually(t, func() bool { return b.has("apply") })
	b.mu.Lock()
	batch := b.batches[0]
	b.mu.Unlock()
	if batch.TableOID != 99 || len(batch.Edits) != 1 || batch.Edits[0].Values["name"] != "renamed" {
		t.Errorf("batch %+v", batch)
	}
	// The query runs again after the edits are applied.
	h.Eventually(t, func() bool {
		n := 0
		for _, c := range b.called() {
			if strings.HasPrefix(c, "run ") {
				n++
			}
		}
		return n == 2
	})
}

func TestRemoveConnectionAsksFirst(t *testing.T) {
	b := &fakeBackend{conns: []db.Connection{pg}}
	s, h, a := setup(t, b)
	h.Eventually(t, func() bool { return len(a.Connections()) == 1 })
	h.Do(func() { a.RemoveConnection(pg) })
	answer(t, s, h, "Delete connection", 0)
	h.Eventually(t, func() bool { return len(a.Connections()) == 0 })
	if !b.has("delete c1") {
		t.Errorf("calls %v", b.called())
	}
}

func TestPanelLoadsDatabasesAndSchema(t *testing.T) {
	b := &fakeBackend{conns: []db.Connection{pg},
		dbs:    []db.DatabaseInfo{{Name: "app", CanConnect: true, Default: true}, {Name: "secret"}},
		tables: []db.Table{{Schema: "public", Name: "users", Kind: "table", Columns: []db.Column{{Name: "id", Type: "int4"}}}}}
	s, h, a := setup(t, b)
	h.Eventually(t, func() bool { return len(a.Connections()) == 1 })
	h.Do(func() { a.LoadDatabases("c1", false); a.LoadSchema("c1", "app", false) })
	h.Eventually(t, func() bool {
		return a.dbs["c1"] != nil && len(a.dbs["c1"].list) == 2 && a.schemas[schemaKey("c1", "app")] != nil && len(a.schemas[schemaKey("c1", "app")].tables) == 1
	})
	h.Do(func() { s.ShowPanel(PanelID) })
	u := &ui{h: h, s: s}
	u.frame()
	u.frame()
	// db.newConnection opens the form; saving adds the profile.
	h.Do(func() { s.Commands.Run("db.newConnection") })
	u.frame()
	h.Eventually(t, func() bool { return s.ModalOpen() })
	h.Do(func() {
		f := a.form
		f.name.SetText("other")
		f.host.SetText("db2")
		f.runSave()
	})
	h.Eventually(t, func() bool { return len(a.Connections()) == 2 })
	if !b.has("save other") {
		t.Errorf("calls %v", b.called())
	}
}
