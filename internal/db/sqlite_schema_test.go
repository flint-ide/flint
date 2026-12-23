package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const sqliteKeysFixture = `
CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT UNIQUE, name TEXT);
CREATE INDEX by_name ON users (name DESC, lower(replace(email, ',', '(')), id) WHERE name <> '';
CREATE UNIQUE INDEX "by ""email""" ON users (email);
CREATE TABLE "order items" (
	line INT, "order" INT, buyer INT REFERENCES users, seller INT REFERENCES users (id) ON UPDATE CASCADE ON DELETE SET NULL,
	PRIMARY KEY ("order", line)
) WITHOUT ROWID;
CREATE TABLE parts (
	a INT, b INT, FOREIGN KEY (a, b) REFERENCES "order items" ("order", line)
);
CREATE VIEW names AS SELECT name FROM users;`

func TestSQLiteKeysAndIndexes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys.db")
	file, err := sql.Open("sqlite", strings.Replace(sqliteDSN(path, false), "&mode=rw", "&mode=rwc", 1))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.Exec(sqliteKeysFixture); err != nil {
		t.Fatal(err)
	}
	m, id := sqliteManager(t, path, true)
	schema, err := m.Schema(context.Background(), id, "", false)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Table{}
	for _, table := range schema.Tables {
		got[table.Name] = table
	}

	const expression = "lower(replace(email, ',', '('))"
	for name, want := range map[string]Table{
		"users": {
			Keys: []TableKey{
				{"primary key", "primary key", []string{"id"}, "PRIMARY KEY (id)"},
				{"sqlite_autoindex_users_1", "unique", []string{"email"}, "UNIQUE (email)"},
			},
			Indexes: []TableIndex{
				{Name: `by "email"`, Columns: []string{"email"}, Unique: true, Definition: `CREATE UNIQUE INDEX "by ""email""" ON users (email)`},
				{Name: "by_name", Columns: []string{"name", expression, "id"}, Definition: "CREATE INDEX by_name ON users (name DESC, " + expression + ", id) WHERE name <> ''"},
				{Name: "sqlite_autoindex_users_1", Columns: []string{"email"}, Unique: true, Definition: "UNIQUE (email)"},
			},
		},
		"order items": {
			Keys: []TableKey{
				{"primary key", "primary key", []string{"order", "line"}, "PRIMARY KEY (order, line)"},
				{"→ users", "foreign key", []string{"buyer"}, "FOREIGN KEY (buyer) REFERENCES users"},
				{"→ users", "foreign key", []string{"seller"}, "FOREIGN KEY (seller) REFERENCES users (id) ON UPDATE CASCADE ON DELETE SET NULL"},
			},
			Indexes: []TableIndex{
				{Name: "sqlite_autoindex_order items_1", Columns: []string{"order", "line"}, Unique: true, Primary: true, Definition: "PRIMARY KEY (order, line)"},
			},
		},
		"parts": {
			Keys: []TableKey{
				{"→ order items", "foreign key", []string{"a", "b"}, `FOREIGN KEY (a, b) REFERENCES "order items" (order, line)`},
			},
			Indexes: []TableIndex{},
		},
		"names": {Keys: []TableKey{}, Indexes: []TableIndex{}},
	} {
		if !reflect.DeepEqual(got[name].Keys, want.Keys) {
			t.Errorf("%s: keys = %+v\nwant %+v", name, got[name].Keys, want.Keys)
		}
		if !reflect.DeepEqual(got[name].Indexes, want.Indexes) {
			t.Errorf("%s: indexes = %+v\nwant %+v", name, got[name].Indexes, want.Indexes)
		}
	}
}

func TestSQLiteIndexTerms(t *testing.T) {
	for statement, want := range map[string][]string{
		`CREATE INDEX "a(b" ON [t,(x] ("c, d", e COLLATE NOCASE)`:   {`"c, d"`, "e COLLATE NOCASE"},
		"CREATE INDEX i ON t (coalesce(a, 'it''s ('), b) WHERE (a)": {"coalesce(a, 'it''s (')", "b"},
		"CREATE INDEX i ON t (a":                                    nil,
		"CREATE INDEX i ON 't":                                      nil,
		"":                                                          nil,
	} {
		if got := sqliteIndexTerms(statement); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %q, want %q", statement, got, want)
		}
	}
}
