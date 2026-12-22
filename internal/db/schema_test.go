package db

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestWithDetailsAndComplete(t *testing.T) {
	tables := []Table{{Schema: "a", Name: "t"}, {Schema: "b", Name: "t"}}
	got := withDetails(tables,
		[]keyRow{{tableRef{"b", "t"}, TableKey{Name: "pk"}}},
		[]indexRow{{tableRef{"a", "t"}, TableIndex{Name: "ix"}}, {tableRef{"a", "gone"}, TableIndex{}}})
	if len(got[0].Indexes) != 1 || len(got[0].Keys) != 0 || len(got[1].Keys) != 1 || tables[1].Keys != nil {
		t.Errorf("withDetails() = %+v (input %+v)", got, tables)
	}
	raw, err := json.Marshal(Schema{Tables: []Table{{}}, Objects: []SchemaObject{{}}}.complete())
	if err != nil || strings.Contains(string(raw), "null") {
		t.Errorf("complete() = %s, %v", raw, err)
	}
}

func TestIsUndefinedColumn(t *testing.T) {
	if !isUndefinedColumn(fmt.Errorf("objects: %w", &pgconn.PgError{Code: "42703"})) {
		t.Error("42703 not recognised")
	}
	if isUndefinedColumn(&pgconn.PgError{Code: "42501"}) || isUndefinedColumn(errors.New("x")) || isUndefinedColumn(nil) {
		t.Error("another error was taken for 42703")
	}
}

func TestClickHouseKeyOrderAndExpressions(t *testing.T) {
	if got, want := splitTopLevel("cityHash64(a, b), c"), []string{"cityHash64(a, b)", "c"}; !reflect.DeepEqual(got, want) {
		t.Errorf("splitTopLevel() = %q", got)
	}
	if got, want := chIndexColumns("(a, lower(b))"), []string{"a", "lower(b)"}; !reflect.DeepEqual(got, want) {
		t.Errorf("chIndexColumns(tuple) = %q", got)
	}
	if got, want := chIndexColumns("(a + 1) * (b)"), []string{"(a + 1) * (b)"}; !reflect.DeepEqual(got, want) {
		t.Errorf("chIndexColumns(expression) = %q", got)
	}
	if got, want := chKeyOrder([]string{"id", "ts", "x"}, "ts, id"), []string{"ts", "id", "x"}; !reflect.DeepEqual(got, want) {
		t.Errorf("chKeyOrder() = %q", got)
	}
}
