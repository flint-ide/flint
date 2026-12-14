//go:build gio && !headless

package main

import (
	"reflect"
	"testing"

	idb "flint/internal/db"
	"flint/nativeui/database/db"
)

func init() { gioWantAreas = append(gioWantAreas, "database") }

// The mirrors keep internal/db's fields: a round trip loses nothing.
func TestGioDatabaseConvertsTheMirroredTypes(t *testing.T) {
	plan := &idb.ExplainResult{Driver: idb.Postgres, Analyze: true, Raw: "[]", Plan: &idb.PlanNode{NodeType: "Seq Scan", Relation: "public.t",
		Buffers: &idb.ExplainBuffers{SharedHit: 3}, Details: []idb.PlanDetail{{Key: "k", Value: "v"}}, Warnings: []string{"w"},
		Children: []idb.PlanNode{{NodeType: "Hash", Details: []idb.PlanDetail{}, Warnings: []string{}}}}, Lines: []idb.ExplainLine{{Depth: 1, Text: "x"}}}
	if got := gioConv[*idb.ExplainResult](gioConv[*db.ExplainResult](plan)); !reflect.DeepEqual(got, plan) {
		t.Fatalf("explain: %+v", got)
	}
	c := idb.Connection{ID: "c", Name: "n", Driver: idb.ClickHouse, Host: "h", Port: 1, Database: "d", User: "u", TLS: true, TLSInsecure: true, ReadOnly: true}
	if got := gioConn(gioConv[db.Connection](c)); got != c {
		t.Fatalf("connection: %+v", got)
	}
	tgt := &idb.EditTarget{TableOID: 7, Schema: "s", Table: "t", Key: []string{"id"}, Columns: []idb.EditColumn{{Attnum: 1, Name: "id", Kind: idb.KindNumber, PrimaryKey: true, Editable: true}}}
	if got := gioConv[*idb.EditTarget](gioConv[*db.EditTarget](tgt)); !reflect.DeepEqual(got, tgt) {
		t.Fatalf("target: %+v", got)
	}
	b := db.EditBatch{TableOID: 7, Edits: []db.RowEdit{{Op: db.EditUpdate, Key: map[string]any{"id": "1"}, Values: map[string]any{"v": nil}}}}
	if got := gioConv[idb.EditBatch](b); got.TableOID != 7 || got.Edits[0].Values["v"] != nil || got.Edits[0].Key["id"] != "1" {
		t.Fatalf("batch: %+v", got)
	}
	h := idb.HistoryEntry{ID: 1, Database: "d", SQL: "s", At: 2, DurationMs: 3, Rows: 4, Error: "e", Kind: "edit", Truncated: true}
	if got := gioConv[[]idb.HistoryEntry](gioConv[[]db.HistoryEntry]([]idb.HistoryEntry{h})); got[0] != h {
		t.Fatalf("history: %+v", got)
	}
}
