//go:build gio && !headless

package main

import (
	"encoding/json"

	idb "flint/internal/db"
	dbfeature "flint/internal/features/database"
	"flint/internal/scratch"
	nativedb "flint/nativeui/database"
	"flint/nativeui/database/db"
)

// The database area (nativeui/database): the Databases panel and the SQL
// consoles on the database feature's API, the consoles' text and connection
// on ScratchAPI. internal/db's types are mirrored in nativeui/database/db
// (same fields and JSON tags) and converted here.

func init() {
	registerGioArea(gioArea{name: "database", order: 50, install: func(env *gioAreaEnv) func() {
		d, ok := gioService[*dbfeature.API](env)
		if !ok {
			return nil // the feature is off: SQL scratchpads are plain text
		}
		sc, ok := gioService[*ScratchAPI](env)
		if !ok {
			return nil
		}
		a := nativedb.Install(env.shell, gioDatabase{d, sc})
		return a.Start
	}})
}

// gioDatabase is the area's Backend.
type gioDatabase struct {
	d  *dbfeature.API
	sc *ScratchAPI
}

// gioConv converts between internal/db's types and their mirrors (same JSON).
func gioConv[T any](v any) T {
	var out T
	b, err := json.Marshal(v)
	if err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

func gioConn(c db.Connection) idb.Connection { return gioConv[idb.Connection](c) }

func (g gioDatabase) ListConnections() ([]db.Connection, error) {
	cs, err := g.d.ListConnections()
	return gioConv[[]db.Connection](cs), err
}

func (g gioDatabase) SaveConnection(c db.Connection, password string, updatePassword bool) (db.Connection, error) {
	saved, err := g.d.SaveConnection(gioConn(c), password, updatePassword)
	return gioConv[db.Connection](saved), err
}

func (g gioDatabase) DeleteConnection(id string) error { return g.d.DeleteConnection(id) }

func (g gioDatabase) TestConnection(c db.Connection, password string, updatePassword bool) error {
	return g.d.TestConnection(gioConn(c), password, updatePassword)
}

func (g gioDatabase) MigrationNotice() (string, error) { return g.d.MigrationNotice() }

func (g gioDatabase) Databases(connID string) ([]db.DatabaseInfo, error) {
	l, err := g.d.Databases(connID)
	return gioConv[[]db.DatabaseInfo](l), err
}

func (g gioDatabase) Schema(connID, database string, refresh bool) ([]db.Table, error) {
	t, err := g.d.Schema(connID, database, refresh)
	return gioConv[[]db.Table](t), err
}

// RunQuery keeps the rows as internal/db normalized them (no JSON trip).
func (g gioDatabase) RunQuery(connID, database, queryID, consoleID, sql string, limit int) (*db.QueryResult, error) {
	r, err := g.d.RunQuery(connID, database, queryID, consoleID, sql, limit)
	if err != nil || r == nil {
		return nil, err
	}
	return &db.QueryResult{Columns: gioConv[[]db.Column](r.Columns), Rows: r.Rows, Truncated: r.Truncated, Affected: r.Affected,
		Command: r.Command, ElapsedMs: r.ElapsedMs, TableOID: r.TableOID, Attnums: r.Attnums, EditBlocked: r.EditBlocked}, nil
}

func (g gioDatabase) CancelQuery(queryID string) { g.d.CancelQuery(queryID) }

func (g gioDatabase) Explain(connID, database, queryID, sql string, analyze, allowWrites bool) (*db.ExplainResult, error) {
	r, err := g.d.Explain(connID, database, queryID, sql, analyze, allowWrites)
	if err != nil || r == nil {
		return nil, err
	}
	return gioConv[*db.ExplainResult](r), nil
}

func (g gioDatabase) QueryHistory(connID string, q db.HistoryFilter) ([]db.HistoryEntry, error) {
	l, err := g.d.QueryHistory(connID, gioConv[idb.HistoryFilter](q))
	return gioConv[[]db.HistoryEntry](l), err
}

func (g gioDatabase) ClearQueryHistory(connID string) error { return g.d.ClearQueryHistory(connID) }

func (g gioDatabase) EditTarget(connID, database string, tableOID uint32) (*db.EditTarget, error) {
	t, err := g.d.EditTarget(connID, database, tableOID)
	if err != nil || t == nil {
		return nil, err
	}
	return gioConv[*db.EditTarget](t), nil
}

func (g gioDatabase) PreviewEdits(connID, database string, batch db.EditBatch) (string, error) {
	return g.d.PreviewEdits(connID, database, gioConv[idb.EditBatch](batch))
}

func (g gioDatabase) ApplyEdits(connID, database string, batch db.EditBatch) (*db.EditResult, error) {
	r, err := g.d.ApplyEdits(connID, database, gioConv[idb.EditBatch](batch))
	if err != nil || r == nil {
		return nil, err
	}
	return gioConv[*db.EditResult](r), nil
}

func (g gioDatabase) ScratchCreate(name, kind, connID, database string) (scratch.Scratch, error) {
	return g.sc.Create(name, kind, connID, database)
}
func (g gioDatabase) ScratchContent(id string) (string, error) { return g.sc.Content(id) }
func (g gioDatabase) ScratchSave(id, content string) error     { return g.sc.Save(id, content) }
func (g gioDatabase) ScratchSetConnection(id, connID, database string) error {
	return g.sc.SetConnection(id, connID, database)
}

var _ nativedb.Backend = gioDatabase{}
