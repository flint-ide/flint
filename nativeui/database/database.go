// Package database is the database area of Flint's native window
// (docs/design/native-ui.md): the Databases side panel (PostgreSQL and
// ClickHouse connections, the databases on each server, their schema tree
// and its menus, the connection form), SQL consoles in tabs (an editor with
// SQL highlighting and completion, connection and database pickers, Run,
// Explain, Analyze/Pipeline, the row limit and the query history) and their
// results (a grid with local sort, filters and search, copying, row editing
// with Submit, and the EXPLAIN plan).
//
// It ports frontend/src/features/database/* (index.ts, commands.ts,
// store/{database,sqlConsole}.ts, sidebar/*, console/*, results/*, lib/*)
// and the SQL half of components/editor/ScratchView.tsx. A SQL console is a
// scratchpad (internal/scratch): its text and its connection are saved
// through ScratchAPI.
package database

import (
	"crypto/rand"
	"encoding/hex"
	"runtime"

	"gioui.org/gesture"

	"flint/internal/scratch"
	"flint/nativeui/database/db"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// Backend is what the area calls: the database feature's API
// (internal/features/database) and, for the consoles' text and connection,
// ScratchAPI (api_scratch.go; prefixed with Scratch). Every call is made off
// the UI goroutine except CancelQuery.
type Backend interface {
	ListConnections() ([]db.Connection, error)
	SaveConnection(c db.Connection, password string, updatePassword bool) (db.Connection, error)
	DeleteConnection(id string) error
	TestConnection(c db.Connection, password string, updatePassword bool) error
	MigrationNotice() (string, error)
	Databases(connID string) ([]db.DatabaseInfo, error)
	Schema(connID, database string, refresh bool) ([]db.Table, error)
	RunQuery(connID, database, queryID, consoleID, sql string, limit int) (*db.QueryResult, error)
	CancelQuery(queryID string)
	Explain(connID, database, queryID, sql string, analyze, allowWrites bool) (*db.ExplainResult, error)
	QueryHistory(connID string, q db.HistoryFilter) ([]db.HistoryEntry, error)
	ClearQueryHistory(connID string) error
	EditTarget(connID, database string, tableOID uint32) (*db.EditTarget, error)
	PreviewEdits(connID, database string, batch db.EditBatch) (string, error)
	ApplyEdits(connID, database string, batch db.EditBatch) (*db.EditResult, error)

	ScratchCreate(name, kind, connID, database string) (scratch.Scratch, error)
	ScratchContent(id string) (string, error)
	ScratchSave(id, content string) error
	ScratchSetConnection(id, connID, database string) error
}

// OpenConsoleRequest opens a SQL scratchpad in a console tab (for the
// scratch area's list; the web UI's useEditor.openScratch of a "sql" one).
type OpenConsoleRequest struct {
	Scratch scratch.Scratch
}

// Ids of the web UI.
const (
	PanelID  = "database"
	TabKind  = "database.console"
	tabIDPre = "scratch:"
)

// TabID is a console's tab id (store/editor.ts scratchTabId).
func TabID(scratchID string) string { return tabIDPre + scratchID }

type dbsEntry struct {
	list    []db.DatabaseInfo
	loading bool
	err     string
}

type schemaEntry struct {
	tables  []db.Table
	loading bool
	err     string
}

// Area is the database area.
type Area struct {
	s   *shell.Shell
	b   Backend
	kit *controls.Kit

	conns   []db.Connection
	dbs     map[string]*dbsEntry
	schemas map[string]*schemaEntry // by schemaKey

	panel    *panel
	consoles map[string]*console // by tab id
	form     *connForm
	hovers   map[*int]*gesture.Hover
}

func schemaKey(connID, database string) string { return connID + "\x00" + database }

// Install registers the Databases panel, the console tab kind, the commands
// and the subscriptions.
func Install(s *shell.Shell, b Backend) *Area {
	a := &Area{s: s, b: b, kit: controls.NewKit(s.Theme, s.UIShaper),
		dbs: map[string]*dbsEntry{}, schemas: map[string]*schemaEntry{}, consoles: map[string]*console{}}
	a.panel = newPanel(a)
	if _, err := s.AddPanel(shell.SidePanel{ID: PanelID, Title: "Databases", Icon: "database", Order: 50, Content: a.panel,
		Command: &shell.PanelCommand{ID: "view.databases", Keywords: "sql postgres clickhouse"}}); err != nil {
		s.Toast(err.Error(), shell.ToastError)
	}
	if _, err := s.RegisterTabKind(shell.TabKind{ID: TabKind, Icon: "database"}); err != nil {
		s.Toast(err.Error(), shell.ToastError)
	}
	inConsole := func() bool { return a.active() != nil }
	s.Commands.RegisterAll(
		shell.Command{ID: "scratch.newSql", Title: "New SQL Console", Category: "Database", Keywords: "scratch query",
			Run: func() { a.NewConsole("", "", "") }},
		// The web UI binds Mod+Enter in the console's editor (a hint key);
		// here it is the command's shortcut while a console is the active tab.
		shell.Command{ID: "sql.runQuery", Title: "Run Query", Category: "Database", Keys: "Mod+Enter", Keywords: "execute statement",
			When: inConsole, Run: func() { a.active().runAtCursor() }},
		shell.Command{ID: "sql.explain", Title: "Explain Plan", Category: "Database", Keywords: "query plan explain",
			When: inConsole, Run: func() { a.active().explainAtCursor(false) }},
		shell.Command{ID: "sql.explainAnalyze", Title: "Explain Analyze", Category: "Database",
			Keywords: "query plan explain execute timing buffers pipeline",
			When:     inConsole, Run: func() { a.active().explainAtCursor(true) }},
		shell.Command{ID: "sql.history", Title: "Query History…", Category: "Database", Keywords: "recent statements log rerun",
			When: inConsole, Run: func() { a.active().showHistory() }},
		a.askAgentCommand(),
		shell.Command{ID: "db.newConnection", Title: "New Database Connection…", Category: "Database", Keywords: "postgres clickhouse add",
			Run: func() { s.ShowPanel(PanelID); a.EditConnection(nil) }},
	)
	shell.Subscribe(s.Bus, func(r OpenConsoleRequest) { a.OpenConsole(r.Scratch, "") })
	return a
}

// Start loads the connections (index.ts activate).
func (a *Area) Start() { a.LoadConnections() }

// active is the console of the active tab, if it is one.
func (a *Area) active() *console { return a.consoles[a.s.ActiveTab()] }

// Connections are the saved profiles (tests).
func (a *Area) Connections() []db.Connection { return a.conns }

func (a *Area) conn(id string) (db.Connection, bool) {
	for _, c := range a.conns {
		if c.ID == id {
			return c, true
		}
	}
	return db.Connection{}, false
}

// toast shows an error.
func (a *Area) fail(err error) { a.s.Toast(err.Error(), shell.ToastError) }

// LoadConnections lists the profiles, then shows the migration notice once
// (store/database.ts loadConnections).
func (a *Area) LoadConnections() {
	type res struct {
		conns  []db.Connection
		notice string
	}
	shell.Go(a.s, func() (res, error) {
		cs, err := a.b.ListConnections()
		if err != nil {
			return res{}, err
		}
		n, err := a.b.MigrationNotice()
		return res{cs, n}, err
	}, func(r res, err error) {
		if r.conns != nil || err == nil {
			a.conns = r.conns
		}
		if err != nil {
			a.fail(err)
			return
		}
		if r.notice != "" {
			a.s.Confirm(r.notice, "OK", func(bool) {})
		}
	})
}

// LoadDatabases lists the databases of a connection's server; a loaded list
// is kept unless refresh.
func (a *Area) LoadDatabases(connID string, refresh bool) {
	cur := a.dbs[connID]
	if cur != nil && (cur.loading || (cur.err == "" && !refresh)) {
		return
	}
	e := &dbsEntry{loading: true}
	if cur != nil {
		e.list = cur.list
	}
	a.dbs[connID] = e
	shell.Go(a.s, func() ([]db.DatabaseInfo, error) { return a.b.Databases(connID) }, func(list []db.DatabaseInfo, err error) {
		if a.dbs[connID] != e { // the profile changed meanwhile
			return
		}
		if err != nil {
			a.dbs[connID] = &dbsEntry{err: err.Error()}
			return
		}
		a.dbs[connID] = &dbsEntry{list: list}
	})
}

// LoadSchema loads the tables of one database (resolved name, "" = the
// profile's default).
func (a *Area) LoadSchema(connID, database string, refresh bool) {
	key := schemaKey(connID, database)
	cur := a.schemas[key]
	if cur != nil && (cur.loading || (cur.err == "" && !refresh)) {
		return
	}
	e := &schemaEntry{loading: true}
	if cur != nil {
		e.tables = cur.tables
	}
	a.schemas[key] = e
	shell.Go(a.s, func() ([]db.Table, error) { return a.b.Schema(connID, database, refresh) }, func(t []db.Table, err error) {
		if a.schemas[key] != e {
			return
		}
		if err != nil {
			a.schemas[key] = &schemaEntry{err: err.Error()}
			return
		}
		a.schemas[key] = &schemaEntry{tables: t}
	})
}

// forget drops a connection's cached databases and schemas.
func (a *Area) forget(connID string) {
	delete(a.dbs, connID)
	if a.panel != nil {
		a.panel.forget(connID)
	}
	for k := range a.schemas {
		if len(k) > len(connID) && k[:len(connID)+1] == connID+"\x00" {
			delete(a.schemas, k)
		}
	}
}

// upsert puts a saved profile into the list (refetched lazily).
func (a *Area) upsert(c db.Connection) {
	found := false
	for i := range a.conns {
		if a.conns[i].ID == c.ID {
			a.conns[i], found = c, true
		}
	}
	if !found {
		a.conns = append(a.conns, c)
	}
	a.forget(c.ID)
}

// keyringName is lib/platform.ts' keyringName.
func (a *Area) keyringName() string {
	if a.s.Mac {
		return "Keychain"
	}
	return "system keyring"
}

// RemoveConnection asks, then deletes a profile (ConnectionNode remove).
func (a *Area) RemoveConnection(c db.Connection) {
	a.s.Confirm("Delete connection \""+c.Name+"\"? Its password is removed from the "+a.keyringName()+".", "Delete", func(ok bool) {
		if !ok {
			return
		}
		shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.DeleteConnection(c.ID) }, func(_ struct{}, err error) {
			if err != nil {
				a.fail(err)
				return
			}
			for i := range a.conns {
				if a.conns[i].ID == c.ID {
					a.conns = append(a.conns[:i:i], a.conns[i+1:]...)
					break
				}
			}
			a.forget(c.ID)
		})
	})
}

// copyText copies a menu's text and confirms it (DatabaseTree.tsx copyText).
func (a *Area) copyText(text string) {
	a.s.CopyText(text)
	r := []rune(text)
	if len(r) > 60 {
		text = string(r[:57]) + "…"
	}
	a.s.Toast("Copied "+text, shell.ToastInfo)
}

// NewConsole creates a SQL scratchpad on a connection and database ("" =
// none / the profile's default) and opens it, with initial text if given
// (store/scratch.ts create).
func (a *Area) NewConsole(connID, database, initial string) {
	shell.Go(a.s, func() (scratch.Scratch, error) {
		sc, err := a.b.ScratchCreate("", string(scratch.SQL), connID, database)
		if err == nil && initial != "" {
			err = a.b.ScratchSave(sc.ID, initial)
		}
		return sc, err
	}, func(sc scratch.Scratch, err error) {
		if err != nil {
			a.fail(err)
			return
		}
		a.OpenConsole(sc, initial)
	})
}

// OpenConsole opens a SQL scratchpad's console tab (or activates it).
// initial, if set, is its text (not read back).
func (a *Area) OpenConsole(sc scratch.Scratch, initial string) {
	id := TabID(sc.ID)
	if _, ok := a.s.Tab(id); ok {
		a.s.ActivateTab(id)
		return
	}
	c := newConsole(a, sc)
	a.consoles[id] = c
	a.s.OpenTab(shell.Tab{ID: id, Kind: TabKind, Title: sc.Name, Content: c})
	if initial != "" {
		c.setText(initial)
		return
	}
	shell.Go(a.s, func() (string, error) { return a.b.ScratchContent(sc.ID) }, func(t string, err error) {
		if err != nil {
			a.fail(err)
			return
		}
		c.setText(t)
	})
}

func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func isMac() bool { return runtime.GOOS == "darwin" }
