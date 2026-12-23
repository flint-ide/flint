//go:build integration

package db

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func schemaTable(t *testing.T, s Schema, schema, name string) Table {
	t.Helper()
	i := slices.IndexFunc(s.Tables, func(tb Table) bool { return tb.Schema == schema && tb.Name == name })
	if i < 0 {
		t.Fatalf("%s.%s not in %+v", schema, name, s.Tables)
	}
	return s.Tables[i]
}

func TestPostgresSchemaDetails(t *testing.T) {
	m, conn := integrationManager(t, "FLINT_TEST_PG", Connection{Driver: Postgres, Database: "postgres", User: "postgres"})
	drop := "DROP SCHEMA IF EXISTS flint_it_api, flint_it_data CASCADE"
	query(t, m, conn.ID, drop, 10)
	t.Cleanup(func() { query(t, m, conn.ID, drop, 10) })
	for _, sql := range []string{
		"CREATE SCHEMA flint_it_api",
		"CREATE FUNCTION flint_it_api.ping(a int) RETURNS int LANGUAGE sql AS 'SELECT a'",
		"CREATE FUNCTION flint_it_api.ping(a text) RETURNS text LANGUAGE sql AS 'SELECT a'",
		"CREATE PROCEDURE flint_it_api.tidy() LANGUAGE sql AS 'SELECT 1'",
		"CREATE SCHEMA flint_it_data",
		"CREATE SEQUENCE flint_it_data.numbers",
		"CREATE TABLE flint_it_data.parent (id int PRIMARY KEY) PARTITION BY RANGE (id)",
		"CREATE TABLE flint_it_data.parent_1 PARTITION OF flint_it_data.parent FOR VALUES FROM (0) TO (10)",
		`CREATE TABLE flint_it_data.child (b int, a int, parent_id int REFERENCES flint_it_data.parent, code text,
			PRIMARY KEY (a, b), CONSTRAINT child_code_key UNIQUE (code))`,
		"CREATE INDEX child_lower ON flint_it_data.child (lower(code), b) INCLUDE (parent_id)",
	} {
		query(t, m, conn.ID, sql, 10)
	}
	got, err := m.Schema(context.Background(), conn.ID, "", true)
	if err != nil {
		t.Fatal(err)
	}

	var objects []string
	for _, o := range got.Objects {
		if strings.HasPrefix(o.Schema, "flint_it_") {
			objects = append(objects, o.Kind+" "+o.Schema+"."+o.Name+"("+o.Arguments+") "+o.Returns)
		}
	}
	want := []string{
		"function flint_it_api.ping(a integer) integer",
		"function flint_it_api.ping(a text) text",
		"procedure flint_it_api.tidy() ",
		"sequence flint_it_data.numbers() ",
	}
	if !slices.Equal(objects, want) {
		t.Errorf("objects = %q, want %q", objects, want)
	}

	child := schemaTable(t, got, "flint_it_data", "child")
	var keys []string
	for _, k := range child.Keys {
		keys = append(keys, k.Kind+" "+strings.Join(k.Columns, ","))
	}
	if wantKeys := []string{"primary key a,b", "unique code", "foreign key parent_id"}; !slices.Equal(keys, wantKeys) {
		t.Errorf("keys = %q, want %q (%+v)", keys, wantKeys, child.Keys)
	}
	i := slices.IndexFunc(child.Indexes, func(x TableIndex) bool { return x.Name == "child_lower" })
	if i < 0 || !slices.Equal(child.Indexes[i].Columns, []string{"lower(code)", "b"}) || child.Indexes[i].Unique {
		t.Errorf("indexes = %+v", child.Indexes)
	}
}

func TestPostgresCallParameters(t *testing.T) {
	m, conn := integrationManager(t, "FLINT_TEST_PG", Connection{Driver: Postgres, Database: "postgres", User: "postgres"})
	drop := "DROP SCHEMA IF EXISTS flint_it_call CASCADE"
	query(t, m, conn.ID, drop, 10)
	t.Cleanup(func() { query(t, m, conn.ID, drop, 10) })
	for _, sql := range []string{
		"CREATE SCHEMA flint_it_call",
		`CREATE FUNCTION flint_it_call.defaults(p_id bigint, OUT total int, p_limit int DEFAULT 10, p_note text DEFAULT 'x')
			LANGUAGE sql AS 'SELECT p_limit'`,
		"CREATE FUNCTION flint_it_call.rows(p_id int) RETURNS TABLE (a int, b text) LANGUAGE sql AS $$SELECT p_id, 'b'$$",
		"CREATE FUNCTION flint_it_call.sum_all(VARIADIC p_values int[]) RETURNS bigint LANGUAGE sql AS 'SELECT sum(v) FROM unnest(p_values) v'",
		"CREATE FUNCTION flint_it_call.unnamed(int, text DEFAULT 'x') RETURNS int LANGUAGE sql AS 'SELECT $1'",
		"CREATE FUNCTION flint_it_call.none() RETURNS int LANGUAGE sql AS 'SELECT 1'",
		`CREATE PROCEDURE flint_it_call.outs(p_in int, INOUT p_both text, OUT p_out int, p_extra int DEFAULT 1)
			LANGUAGE plpgsql AS 'BEGIN p_out := p_in; END'`,
	} {
		query(t, m, conn.ID, sql, 10)
	}
	got, err := m.Schema(context.Background(), conn.ID, "", true)
	if err != nil {
		t.Fatal(err)
	}
	params := map[string][]Parameter{}
	for _, o := range got.Objects {
		if o.Schema == "flint_it_call" {
			params[o.Name] = o.Parameters
		}
	}
	want := map[string][]Parameter{
		"defaults": {{Name: "p_id", Type: "bigint"}, {Name: "p_limit", Type: "integer", HasDefault: true}, {Name: "p_note", Type: "text", HasDefault: true}},
		"rows":     {{Name: "p_id", Type: "integer"}},
		"sum_all":  {{Name: "p_values", Type: "integer[]", Variadic: true}},
		"unnamed":  {{Type: "integer"}, {Type: "text", HasDefault: true}},
		"none":     {},
		"outs":     {{Name: "p_in", Type: "integer"}, {Name: "p_both", Type: "text"}, {Name: "p_out", Type: "integer"}, {Name: "p_extra", Type: "integer", HasDefault: true}},
	}
	if !reflect.DeepEqual(params, want) {
		t.Errorf("parameters = %+v, want %+v", params, want)
	}

	// The shapes callStatement (frontend lib/sqlScripts.ts) generates, as is and with the
	// optional lines uncommented from the top.
	for _, sql := range []string{
		"SELECT *\nFROM flint_it_call.defaults(\n    p_id => NULL::bigint\n    -- , p_limit => NULL::integer -- optional\n    -- , p_note => NULL::text -- optional\n);\n",
		"SELECT *\nFROM flint_it_call.defaults(\n    p_id => NULL::bigint\n    , p_limit => NULL::integer -- optional\n    -- , p_note => NULL::text -- optional\n);\n",
		"SELECT *\nFROM flint_it_call.sum_all(\n    VARIADIC p_values => NULL::integer[]\n);\n",
		"SELECT *\nFROM flint_it_call.unnamed(\n    NULL::integer\n    , NULL::text -- optional\n);\n",
		"SELECT *\nFROM flint_it_call.none();\n",
		"CALL flint_it_call.outs(\n    p_in => NULL::integer\n    , p_both => NULL::text\n    , p_out => NULL::integer\n    -- , p_extra => NULL::integer -- optional\n);\n",
	} {
		query(t, m, conn.ID, sql, 10)
	}
}

func TestClickHouseSchemaDetails(t *testing.T) {
	m, conn := chManager(t, Connection{})
	for _, sql := range []string{
		"DROP TABLE IF EXISTS flint_it_keys",
		`CREATE TABLE flint_it_keys (id UInt32, ts DateTime, v String, INDEX v_bloom v TYPE bloom_filter GRANULARITY 1)
			ENGINE = MergeTree ORDER BY (ts, id)`,
	} {
		if _, err := chQuery(t, m, context.Background(), conn, "", sql); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _, _ = chQuery(t, m, context.Background(), conn, "", "DROP TABLE IF EXISTS flint_it_keys") })
	got, err := m.Schema(context.Background(), conn.ID, "", true)
	if err != nil {
		t.Fatal(err)
	}
	table := schemaTable(t, got, "default", "flint_it_keys")
	if len(table.Keys) != 1 || !slices.Equal(table.Keys[0].Columns, []string{"ts", "id"}) {
		t.Errorf("keys = %+v", table.Keys)
	}
	if len(table.Indexes) != 1 || table.Indexes[0].Name != "v_bloom" || !slices.Equal(table.Indexes[0].Columns, []string{"v"}) {
		t.Errorf("indexes = %+v", table.Indexes)
	}
}
