package db

import (
	"reflect"
	"strings"
	"testing"
)

func TestMySQLConfig(t *testing.T) {
	c := Connection{Driver: MySQL, Host: "db.local", User: "app"}.Normalized()
	for _, tt := range []struct {
		tls, insecure bool
		want          string
	}{{false, false, "preferred"}, {true, false, "true"}, {true, true, "skip-verify"}} {
		c.TLS, c.TLSInsecure = tt.tls, tt.insecure
		if got := mysqlConfig(c, "").TLSConfig; got != tt.want {
			t.Errorf("TLS %v, insecure %v = %q, want %q", tt.tls, tt.insecure, got, tt.want)
		}
	}
	cfg := mysqlConfig(c.WithDatabase("shop/a?b"), "p@ss:/?")
	if cfg.Addr != "db.local:3306" || cfg.User != "app" || cfg.Passwd != "p@ss:/?" || cfg.DBName != "shop/a?b" {
		t.Errorf("config = %+v", cfg)
	}
	if cfg.MultiStatements || cfg.AllowAllFiles || cfg.AllowCleartextPasswords || cfg.ParseTime {
		t.Errorf("unsafe options on: %+v", cfg)
	}
	c.Host = "::1"
	if got := mysqlConfig(c, "").Addr; got != "[::1]:3306" {
		t.Errorf("IPv6 address = %q", got)
	}
}

func TestMySQLReads(t *testing.T) {
	for sql, allowed := range map[string]bool{
		"SELECT * FROM t WHERE a = 1":                           true,
		"(SELECT 1) UNION (SELECT 2)":                           true,
		"SELECT /*+ MAX_EXECUTION_TIME(10) */ 1 /* plain */":    true,
		"# note\nSHOW TABLES":                                   true,
		"DELETE FROM t":                                         false,
		"SET SESSION TRANSACTION READ WRITE":                    false,
		"CALL p()":                                              false,
		"/*!50000 DELETE FROM t */":                             false,
		"SELECT * FROM t INTO OUTFILE '/tmp/x'":                 false,
		"TABLE t into dumpfile '/tmp/x'":                        false,
		"SELECT 1 /*!50000 INTO OUTFILE '/tmp/x' */":            false,
		"/*! SET GLOBAL x = ( */ SELECT 1 /*! ) */":             false,
		"/*M!100100 SET GLOBAL x = ( */ SELECT 1 /*M!100100)*/": false,
	} {
		if err := mysqlReads(sql); (err == nil) != allowed {
			t.Errorf("mysqlReads(%q) = %v, want allowed %v", sql, err, allowed)
		}
	}
}

func TestParseMySQLTree(t *testing.T) {
	got := parseMySQLTree("-> Sort: n\n    -> Inner hash join (o.id = u.id)  (cost=1.16 rows=1)\n        -> Table scan on o\n        -> Hash\n            -> Table scan on u\n")
	want := []ExplainLine{{0, "Sort: n"}, {1, "Inner hash join (o.id = u.id)  (cost=1.16 rows=1)"}, {2, "Table scan on o"}, {2, "Hash"}, {3, "Table scan on u"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("lines = %+v", got)
	}
	if got := parseMySQLTree(""); got == nil || len(got) != 0 {
		t.Errorf("empty plan = %#v", got)
	}
}

func TestParseMariaDBPlan(t *testing.T) {
	got, err := parseMariaDBPlan(`{"query_block": {"select_id": 1, "nested_loop": [
		{"table": {"table_name": "o", "access_type": "ALL", "rows": 12345678901234567890, "attached_condition": "o.id > 1"}},
		{"table": {"table_name": "u", "possible_keys": ["PRIMARY", "email"], "ref": []}}
	], "subqueries": [], "last": null}}`)
	if err != nil {
		t.Fatal(err)
	}
	want := []ExplainLine{
		{0, "plan"},
		{1, "query_block  select_id: 1"},
		{2, "nested_loop"},
		{3, "table  table_name: o, access_type: ALL, rows: 12345678901234567890, attached_condition: o.id > 1"},
		{3, "table  table_name: u, possible_keys: PRIMARY, email"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("lines = %+v", got)
	}
	for _, bad := range []string{"", "[]", `{"a": `, `{"a": [{}, 1]}`} {
		if _, err := parseMariaDBPlan(bad); err == nil || !strings.Contains(err.Error(), "parse the plan") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
