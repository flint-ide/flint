package database

import (
	"gioui.org/io/key"
	"regexp"
	"strings"
	"sync"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"

	"flint/internal/scratch"
	"flint/nativeui/database/db"
	"flint/nativeui/editor"
	"flint/nativeui/editor/buffer"
	"flint/nativeui/editor/syntax"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
	"flint/nativeui/widgets/split"
)

// A SQL console (console/QueryPanel.tsx and the SQL half of
// components/editor/ScratchView.tsx): the scratchpad's text in an editor,
// the toolbar, and the result of the last run under a splitter.

var limits = []int{100, 1000, 10_000, 100_000}

// autosaveDelay is ScratchView.tsx's AUTOSAVE_MS.
var autosaveDelay = 600 * time.Millisecond

// runState is QueryPanel.tsx's RunState.
type runState struct {
	running bool
	explain bool // the run was an EXPLAIN
	analyze bool
	sql     string
	result  *db.QueryResult
	plan    *db.ExplainResult
	err     string
	notice  string
	// The connection and database the run went to, and the driver and
	// read-only flag at the time.
	connID, database, driver string
	readOnly                 bool
}

type console struct {
	a         *Area
	sc        scratch.Scratch
	consoleID string
	ed        *editor.Editor
	loaded    bool

	dirty   bool
	timer   *time.Timer
	saveMu  sync.Mutex
	saveSeq int // the last save started
	saved   int // the last save written

	st      runState
	queryID string
	limit   int

	connSel, dbSel, limitSel                              controls.Select
	runBtn, cancelBtn, explainBtn, analyzeBtn, historyBtn controls.Button
	askBtn                                                controls.Button
	split                                                 split.Split

	results *resultsView
	plan    *explainView

	seenConn    db.Connection
	seenConnOK  bool
	seenSchema  string
	historyOpen bool
}

func newConsole(a *Area, sc scratch.Scratch) *console {
	c := &console{a: a, sc: sc, consoleID: newID(), limit: 1000}
	c.ed = editor.New(editor.Config{Theme: a.s.Theme, Face: a.s.MonoFace, Shaper: a.s.MonoShaper, Glyphs: a.s.Glyphs, Highlighter: syntax.ForFile("console.sql")})
	c.ed.Hooks.Complete = c.complete
	c.split = split.Split{Axis: layout.Vertical, Ratio: 0.55, MinFirst: 40, MinSecond: 40}
	c.limitSel.Value = "1000"
	return c
}

func (c *console) tabID() string { return TabID(c.sc.ID) }

// setText puts the loaded text in the editor (not an edit).
func (c *console) setText(t string) {
	c.ed.SetText(t)
	c.ed.Changed()
	c.loaded = true
}

func (c *console) conn() (db.Connection, bool) { return c.a.conn(c.sc.ConnID) }

// ---- saving (ScratchView.tsx) ----

func (c *console) scheduleSave() {
	if c.timer != nil {
		c.timer.Stop()
	}
	c.timer = time.AfterFunc(autosaveDelay, func() { c.a.s.Post(func() { c.Save(nil) }) })
}

// Save writes the text now; saves land in the order they were started.
func (c *console) Save(done func(error)) {
	if c.timer != nil {
		c.timer.Stop()
	}
	if !c.loaded {
		if done != nil {
			done(nil)
		}
		return
	}
	text := c.ed.Text()
	c.saveSeq++
	seq := c.saveSeq
	c.dirty = false
	id := c.sc.ID
	shell.Go(c.a.s, func() (struct{}, error) {
		c.saveMu.Lock()
		defer c.saveMu.Unlock()
		if seq < c.saved {
			return struct{}{}, nil
		}
		c.saved = seq
		return struct{}{}, c.a.b.ScratchSave(id, text)
	}, func(_ struct{}, err error) {
		if err != nil {
			c.dirty = true
			c.a.s.Toast("Save failed: "+err.Error(), shell.ToastError)
		} else if c.ed.Text() == text {
			c.a.s.SetTabDirty(c.tabID(), false)
		}
		if done != nil {
			done(err)
		}
	})
}

// Dispose flushes pending edits and cancels what is still running.
func (c *console) Dispose() {
	if c.dirty {
		c.Save(nil)
	}
	c.cancel()
	delete(c.a.consoles, c.tabID())
}

func (c *console) Focus() { c.ed.Focus() }

func (c *console) FocusScope() shell.Scope {
	if c.ed.Focused() {
		return shell.ScopeEditor
	}
	return 0
}

// ---- connection ----

// setConnection switches the console's connection and database,
// optimistically (store/scratch.ts setConnection).
func (c *console) setConnection(connID, database string) {
	prev := c.sc
	c.sc.ConnID, c.sc.Database = connID, database
	id := c.sc.ID
	shell.Go(c.a.s, func() (struct{}, error) { return struct{}{}, c.a.b.ScratchSetConnection(id, connID, database) }, func(_ struct{}, err error) {
		if err != nil {
			c.sc = prev
			c.a.fail(err)
		}
	})
}

// fallback is the name of the connection's default database.
func (c *console) fallback(conn db.Connection) string {
	var list []db.DatabaseInfo
	if e := c.a.dbs[conn.ID]; e != nil {
		list = e.list
	}
	return DefaultDatabaseName(list, conn)
}

// ---- running ----

// statementUnder is the statement under the cursor, or the selection.
func (c *console) statementUnder() string {
	cur := c.ed.Doc().PrimaryCursor()
	buf := c.ed.Doc().Buffer()
	if cur.Empty() {
		text := buf.Text()
		st, ok := StatementAt(text, byteOffset(buf, cur.Head))
		if !ok {
			return ""
		}
		return st.SQL
	}
	from, to := cur.Range()
	return strings.TrimSpace(buf.Slice(from, to))
}

// byteOffset is p as a byte offset into the buffer's text.
func byteOffset(b *buffer.Buffer, p buffer.Pos) int {
	off := 0
	for l := 0; l < p.Line && l < b.LineCount(); l++ {
		off += len(b.Line(l)) + 1
	}
	return off + p.Col
}

// begin starts a run: cancels the previous one and returns its id, or ""
// without a connection.
func (c *console) begin(sql string, explain, analyze bool) string {
	if c.sc.ConnID == "" {
		c.st.err, c.st.result, c.st.plan, c.st.notice = "Pick a connection first.", nil, nil, ""
		c.results, c.plan = nil, nil
		return ""
	}
	c.cancel()
	id := newID()
	c.queryID = id
	conn, _ := c.conn()
	c.st = runState{running: true, explain: explain, analyze: analyze, sql: sql, connID: c.sc.ConnID, database: c.sc.Database,
		driver: string(conn.Driver), readOnly: conn.ReadOnly}
	c.results, c.plan = nil, nil
	return id
}

// settle ends run id with patch, unless a newer run started.
func (c *console) settle(id string, patch func(*runState)) {
	if c.queryID != id {
		return
	}
	c.queryID = ""
	c.st.running = false
	patch(&c.st)
	if c.st.result != nil && c.st.err == "" {
		c.results = newResultsView(c, c.st.result, c.st.connID, c.st.database)
	}
	if c.st.plan != nil && c.st.err == "" {
		c.plan = newExplainView(c.a, c.st.plan, c.st.sql)
	}
}

func (c *console) run(sql string) {
	connID, database, limit := c.sc.ConnID, c.sc.Database, c.limit
	id := c.begin(sql, false, false)
	if id == "" {
		return
	}
	cid := c.consoleID
	shell.Go(c.a.s, func() (*db.QueryResult, error) {
		return c.a.b.RunQuery(connID, database, id, cid, sql, limit)
	}, func(r *db.QueryResult, err error) {
		c.settle(id, func(s *runState) {
			if err != nil {
				s.err = err.Error()
			} else {
				s.result = r
			}
		})
	})
}

func (c *console) explain(sql string, analyze bool) {
	connID, database := c.sc.ConnID, c.sc.Database
	id := c.begin(sql, true, analyze)
	if id == "" {
		return
	}
	fail := func(err error) { c.settle(id, func(s *runState) { s.err = err.Error() }) }
	shell.Go(c.a.s, func() (*db.ExplainResult, error) {
		return c.a.b.Explain(connID, database, id, sql, analyze, false)
	}, func(r *db.ExplainResult, err error) {
		if err != nil {
			fail(err)
			return
		}
		if !r.NeedsConfirm {
			c.settle(id, func(s *runState) { s.plan = r })
			return
		}
		if c.queryID != id {
			return
		}
		c.a.s.Confirm(r.ConfirmReason+" Run EXPLAIN ANALYZE of “"+Abbreviate(sql)+"”?", "Explain Analyze", func(ok bool) {
			if !ok {
				c.settle(id, func(s *runState) { s.notice = "EXPLAIN ANALYZE not run." })
				return
			}
			if c.queryID != id {
				return
			}
			shell.Go(c.a.s, func() (*db.ExplainResult, error) {
				return c.a.b.Explain(connID, database, id, sql, analyze, true)
			}, func(r *db.ExplainResult, err error) {
				if err != nil {
					fail(err)
					return
				}
				c.settle(id, func(s *runState) { s.plan = r })
			})
		})
	})
}

func (c *console) runAtCursor() {
	if sql := c.statementUnder(); sql != "" {
		c.run(sql)
	}
}

func (c *console) explainAtCursor(analyze bool) {
	if sql := c.statementUnder(); sql != "" {
		c.explain(sql, analyze)
	}
}

// cancel aborts the running query.
func (c *console) cancel() {
	if c.queryID != "" {
		c.a.b.CancelQuery(c.queryID)
	}
}

var endsStatement = regexp.MustCompile(`;\s*$|--[^\n]*$`)

// insertSQL puts a statement at the cursor on lines of its own
// (QueryPanel.tsx insertSql).
func (c *console) insertSQL(sql string) {
	doc := c.ed.Doc()
	buf := doc.Buffer()
	from, to := doc.PrimaryCursor().Range()
	body := strings.TrimSpace(sql)
	text := body
	if !endsStatement.MatchString(body) {
		text += ";"
	}
	before, after := "", ""
	if strings.TrimSpace(buf.Line(from.Line)[:from.Col]) != "" {
		before = "\n"
	}
	if len(buf.Line(to.Line)) > to.Col {
		after = "\n"
	}
	c.ed.ApplyEdits([]buffer.Edit{{From: from, To: to, Text: before + text + after}})
	// The cursor goes after the statement.
	off := buf.RuneOffset(from) + len([]rune(before+text))
	p := buf.PosAtRune(off)
	doc.SetCursors([]buffer.Cursor{buffer.Caret(p)}, 0)
	c.ed.RevealCursor()
	c.ed.Focus()
}

func (c *console) showHistory() {
	if conn, ok := c.conn(); ok && !c.historyOpen {
		openHistory(c, conn)
	}
}

// ---- drawing ----

func (c *console) Layout(gtx C) D {
	a := c.a
	if c.ed.Changed() {
		c.dirty = true
		a.s.SetTabDirty(c.tabID(), true)
		c.scheduleSave()
	}
	conn, hasConn := c.conn()
	// Load the databases and the schema when the connection changes
	// (QueryPanel.tsx and ScratchView.tsx effects).
	if hasConn != c.seenConnOK || conn != c.seenConn {
		c.seenConn, c.seenConnOK, c.seenSchema = conn, hasConn, ""
		if hasConn {
			a.LoadDatabases(conn.ID, false)
		}
	}
	if hasConn {
		if k := schemaKey(conn.ID, ResolveDatabase(conn, c.sc.Database)); k != c.seenSchema {
			c.seenSchema = k
			a.LoadSchema(conn.ID, ResolveDatabase(conn, c.sc.Database), false)
		}
	}
	shell.FillMax(gtx, a.s.Color("--bg-editor"))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return c.toolbar(gtx, conn, hasConn) }),
		layout.Rigid(func(gtx C) D { return hline(gtx, a) }),
		layout.Flexed(1, func(gtx C) D {
			return c.split.Layout(gtx, a.s.Theme, func(gtx C) D {
				if !c.loaded {
					return placeholder(gtx, a, "Loading…", "--fg-muted")
				}
				return c.ed.Layout(gtx)
			}, c.resultArea)
		}))
}

func (c *console) toolbar(gtx C, conn db.Connection, hasConn bool) D {
	a := c.a
	k := a.kit
	if c.connSel.Changed() {
		c.setConnection(c.connSel.Value, "")
	}
	if c.dbSel.Changed() && hasConn {
		name := c.dbSel.Value
		if name == c.fallback(conn) {
			name = ""
		}
		c.setConnection(conn.ID, name)
	}
	if c.limitSel.Changed() {
		for _, l := range limits {
			if itoa(l) == c.limitSel.Value {
				c.limit = l
			}
		}
	}
	if c.runBtn.Clicked() {
		c.runAtCursor()
	}
	if c.cancelBtn.Clicked() {
		c.cancel()
	}
	if c.explainBtn.Clicked() && !c.st.running && hasConn {
		c.explainAtCursor(false)
	}
	if c.analyzeBtn.Clicked() && !c.st.running && hasConn {
		c.explainAtCursor(true)
	}
	if c.historyBtn.Clicked() && hasConn {
		c.showHistory()
	}
	if m, ok := c.askBtn.ClickedWith(); ok {
		c.askAgent(m.Contain(key.ModAlt)) // ⌥-click sends it right away (QueryPanel.tsx)
	}
	c.connSel.Value = c.sc.ConnID
	ch := hasConn && conn.Driver == db.ClickHouse
	tip := func(b *controls.Button, t string) {
		if b.Hovered() {
			a.s.Tooltip(t)
		}
	}
	sp := layout.Rigid(layout.Spacer{Width: 6}.Layout)
	kids := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			opts := make([]controls.Option, len(a.conns))
			for i, cn := range a.conns {
				h := "PostgreSQL"
				if cn.Driver == db.ClickHouse {
					h = "ClickHouse"
				}
				opts[i] = controls.Option{Value: cn.ID, Label: cn.Name, Hint: h}
			}
			return c.connSel.Layout(gtx, k, controls.SelectProps{Size: controls.SM, Options: opts, AllowEmpty: true,
				EmptyLabel: "— no connection —", Placeholder: "Connection"})
		}),
	}
	if hasConn {
		kids = append(kids, sp, layout.Rigid(func(gtx C) D {
			e := a.dbs[conn.ID]
			var list []db.DatabaseInfo
			if e != nil {
				list = e.list
			}
			fallback := c.fallback(conn)
			current := c.sc.Database
			if current == "" {
				current = fallback
			}
			c.dbSel.Value = current
			var opts []controls.Option
			for _, d := range DatabaseChoices(list, current) {
				o := controls.Option{Value: d.Name, Label: d.Name, Icon: "database", Disabled: !d.CanConnect}
				switch {
				case !d.CanConnect:
					o.Hint, o.Icon = "no access", "lock"
				case d.Name == fallback:
					o.Hint = "default"
				}
				opts = append(opts, o)
			}
			return c.dbSel.Layout(gtx, k, controls.SelectProps{Size: controls.SM, Options: opts, Search: controls.SearchOn})
		}))
	}
	kids = append(kids, sp, layout.Rigid(func(gtx C) D {
		if c.st.running {
			return c.cancelBtn.Layout(gtx, k, controls.ButtonProps{Label: "■ Cancel", Variant: controls.Danger, Size: controls.SM})
		}
		tip(&c.runBtn, "Run statement under cursor or selection ("+a.s.FormatKeys("Mod+Enter")+")")
		return c.runBtn.Layout(gtx, k, controls.ButtonProps{Label: "▶ Run", Variant: controls.Primary, Size: controls.SM})
	}), sp, layout.Rigid(func(gtx C) D {
		t := "EXPLAIN"
		if ch {
			t = "EXPLAIN PLAN of"
		}
		tip(&c.explainBtn, t+" the statement under the cursor ("+a.s.FormatKeys("Mod+Shift+E")+")")
		return c.explainBtn.Layout(gtx, k, controls.ButtonProps{Label: "Explain", Variant: controls.Plain, Size: controls.SM, Disabled: c.st.running || !hasConn})
	}), sp, layout.Rigid(func(gtx C) D {
		label, t := "Analyze", "EXPLAIN ANALYZE: runs the statement in a rolled-back transaction ("+a.s.FormatKeys("Mod+Shift+A")+")"
		if ch {
			label, t = "Pipeline", "EXPLAIN PIPELINE of the statement under the cursor ("+a.s.FormatKeys("Mod+Shift+A")+")"
		}
		tip(&c.analyzeBtn, t)
		return c.analyzeBtn.Layout(gtx, k, controls.ButtonProps{Label: label, Variant: controls.Plain, Size: controls.SM, Disabled: c.st.running || !hasConn})
	}), sp, layout.Rigid(func(gtx C) D {
		opts := make([]controls.Option, len(limits))
		for i, l := range limits {
			opts[i] = controls.Option{Value: itoa(l), Label: groupDigits(l)}
		}
		return c.limitSel.Layout(gtx, k, controls.SelectProps{Size: controls.SM, Label: "limit", Options: opts})
	}), layout.Flexed(1, layout.Spacer{}.Layout), layout.Rigid(func(gtx C) D {
		tip(&c.historyBtn, "Statements run on this connection ("+a.s.FormatKeys("Mod+Shift+H")+")")
		return c.historyBtn.Layout(gtx, k, controls.ButtonProps{Label: "History", Variant: controls.Plain, Size: controls.SM, Disabled: !hasConn})
	}))
	return layout.UniformInset(unit.Dp(6)).Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
	})
}

// resultArea is QueryPanel.tsx's ResultArea.
func (c *console) resultArea(gtx C) D {
	a := c.a
	st := &c.st
	switch {
	case st.running:
		what := "Running…"
		if st.explain {
			what = "Explaining…"
			if st.analyze {
				what = "Analyzing…"
			}
		}
		return placeholder(gtx, a, what+" "+Abbreviate(st.sql), "--fg-muted")
	case st.err != "" && c.canAskAgent():
		return layout.UniformInset(12).Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return a.kit.Text(gtx, st.err, controls.TextStyle{Size: 13, Wrap: true, Color: a.s.Color("--danger")})
				}),
				layout.Rigid(layout.Spacer{Height: 8}.Layout),
				layout.Rigid(func(gtx C) D {
					if c.askBtn.Hovered() {
						a.s.Tooltip("Send the statement, the error, the driver and the table names to the agent chat, never the connection's credentials (" + altName(a.s) + "-click sends right away)")
					}
					return c.askBtn.Layout(gtx, a.kit, controls.ButtonProps{Label: "Ask agent", Variant: controls.Plain, Size: controls.SM})
				}))
		})
	case st.err != "":
		return placeholder(gtx, a, st.err, "--danger")
	case st.notice != "":
		return placeholder(gtx, a, st.notice, "--fg-muted")
	case c.plan != nil:
		return c.plan.Layout(gtx)
	case st.result == nil:
		return placeholder(gtx, a, "Results appear here.", "--fg-muted")
	}
	if c.results != nil && len(st.result.Columns) > 0 {
		if _, ok := a.conn(st.connID); ok {
			return c.results.Layout(gtx)
		}
	}
	return layout.UniformInset(8).Layout(gtx, func(gtx C) D {
		return a.kit.Text(gtx, summary(st.result)+"   "+Abbreviate(st.sql), controls.TextStyle{Size: 12, Color: a.s.Color("--fg-muted")})
	})
}

// summary is the result's "N rows · M affected · 12 ms".
func summary(r *db.QueryResult) string {
	var parts []string
	if len(r.Columns) > 0 {
		s := groupDigits(len(r.Rows)) + " rows"
		if r.Truncated {
			s += " (limit reached)"
		}
		parts = append(parts, s)
	} else if r.Command != "" {
		parts = append(parts, r.Command)
	}
	if r.Affected != 0 {
		parts = append(parts, itoa(int(r.Affected))+" affected")
	}
	parts = append(parts, FormatDuration(r.ElapsedMs))
	return strings.Join(parts, " · ")
}

func placeholder(gtx C, a *Area, text, colorVar string) D {
	return layout.UniformInset(12).Layout(gtx, func(gtx C) D {
		return a.kit.Text(gtx, text, controls.TextStyle{Size: 13, Wrap: true, Color: a.s.Color(colorVar)})
	})
}

func hline(gtx C, a *Area) D {
	h := max(gtx.Dp(1), 1)
	shell.Fill(gtx, a.s.Color("--border"), imageRect(gtx.Constraints.Max.X, h))
	return D{Size: imagePt(gtx.Constraints.Max.X, h)}
}

// altName is the Alt key as the platform calls it (lib/platform.ts modifierName).
func altName(s *shell.Shell) string {
	if s.Mac {
		return "⌥"
	}
	return "Alt"
}
