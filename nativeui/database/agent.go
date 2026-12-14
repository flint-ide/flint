package database

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"flint/nativeui/agents/agentreq"
	"flint/nativeui/database/db"
	"flint/nativeui/shell"
)

// "Ask agent" under a SQL console's error (store/sqlAgent.ts): the
// statement, the error, the driver and the database's table names
// (lib/failurePrompts.ts sqlErrorPrompt). The connection's host, user,
// password and name never go along.

// The limits of the prompt (failurePrompts.ts SQL_MAX_TABLES,
// SQL_MAX_CHARS) and how long the table list may take to load before the
// hand-off goes without it (sqlAgent.ts SCHEMA_WAIT_MS).
const (
	SQLMaxTables = 100
	SQLMaxChars  = 8000
	schemaWait   = 3 * time.Second
)

var driverNames = map[string]string{
	"postgres": "PostgreSQL", "pgx": "PostgreSQL", "mysql": "MySQL", "mariadb": "MariaDB", "sqlite": "SQLite", "sqlite3": "SQLite",
	"sqlserver": "SQL Server", "mssql": "SQL Server", "clickhouse": "ClickHouse", "oracle": "Oracle",
}

var identRE = regexp.MustCompile("\"((?:[^\"]|\"\")+)\"|`([^`]+)`|\\[([^\\]]+)\\]|([A-Za-z_][\\w$]*)")

// SQLIdentifiers are the identifiers a statement names, lower-cased
// ("public.users" gives public and users).
func SQLIdentifiers(sql string) map[string]bool {
	out := map[string]bool{}
	for _, m := range identRE.FindAllStringSubmatch(sql, -1) {
		id := m[4]
		switch {
		case m[1] != "":
			id = strings.ReplaceAll(m[1], `""`, `"`)
		case m[2] != "":
			id = m[2]
		case m[3] != "":
			id = m[3]
		}
		out[strings.ToLower(id)] = true
	}
	return out
}

// OrderTables puts the tables the statement names first, then the rest in
// order; at most max, more is how many were left out.
func OrderTables(tables []db.Table, sql string, max int) (shown []db.Table, more int) {
	ids := SQLIdentifiers(sql)
	var named, rest []db.Table
	for _, t := range tables {
		if ids[strings.ToLower(t.Name)] {
			named = append(named, t)
		} else {
			rest = append(rest, t)
		}
	}
	all := append(named, rest...)
	if len(all) > max {
		return all[:max], len(all) - max
	}
	return all, 0
}

// SQLErrorInfo is a failed statement (failurePrompts.ts SqlErrorInfo).
// There is no field for the host, port, user, password, connection string
// or connection name: the prompt cannot leak them.
type SQLErrorInfo struct {
	Driver, Database string
	ReadOnly         bool
	SQL, Error       string
	Tables           []db.Table
}

// SQLErrorPrompt asks why a statement failed (sqlErrorPrompt).
func SQLErrorPrompt(q SQLErrorInfo) string {
	engine := driverNames[strings.ToLower(q.Driver)]
	if engine == "" {
		engine = q.Driver
	}
	dbs, in := " database", " the database"
	if q.Database != "" {
		dbs, in = fmt.Sprintf(" database %q", q.Database), fmt.Sprintf(" %q", q.Database)
	}
	ro := ""
	if q.ReadOnly {
		ro = " (read-only connection)"
	}
	parts := []string{
		"This SQL failed on a " + engine + dbs + ro + ". Find out why and give me a corrected statement. Investigate read-only first; do not run statements that change data or schema without asking me.",
		agentreq.Fenced(agentreq.Cut(strings.TrimSpace(q.SQL), SQLMaxChars), "sql"),
		"Error:\n\n" + agentreq.Fenced(agentreq.Cut(strings.TrimSpace(q.Error), SQLMaxChars), ""),
	}
	if len(q.Tables) > 0 {
		shown, more := OrderTables(q.Tables, q.SQL, SQLMaxTables)
		names := make([]string, len(shown))
		for i, t := range shown {
			names[i] = t.Name
			if t.Schema != "" {
				names[i] = t.Schema + "." + t.Name
			}
		}
		list := strings.Join(names, ", ")
		if more > 0 {
			list += fmt.Sprintf(", …and %d more", more)
		}
		parts = append(parts, "Tables in"+in+" (the ones the statement names first): "+list)
	}
	return strings.Join(parts, "\n\n")
}

// canAskAgent: the last run ended with an error on a connection
// (QueryPanel.tsx failedOnConnection).
func (c *console) canAskAgent() bool {
	st := &c.st
	return !st.running && st.err != "" && st.connID != "" && st.sql != ""
}

// askAgent hands the failed run to the agent chat (askAgentAboutSql); false
// when the last run did not fail.
func (c *console) askAgent(send bool) bool {
	if !c.canAskAgent() {
		return false
	}
	a, st := c.a, c.st
	database := st.database
	if conn, ok := a.conn(st.connID); ok && database == "" {
		database = c.fallback(conn)
	}
	ask := func(tables []db.Table) {
		a.s.Bus.Publish(agentreq.AskRequest{Send: send, Prompt: SQLErrorPrompt(SQLErrorInfo{Driver: st.driver, Database: database,
			ReadOnly: st.readOnly, SQL: st.sql, Error: st.err, Tables: tables})})
	}
	if database == "" {
		ask(nil)
		return true
	}
	a.tablesOf(st.connID, database, ask)
	return true
}

// tablesOf gets the tables of a database, loading them if needed; none when
// they can't be had within schemaWait (sqlAgent.ts tablesOf).
func (a *Area) tablesOf(connID, database string, then func([]db.Table)) {
	key := schemaKey(connID, database)
	if e := a.schemas[key]; e == nil || e.err != "" {
		a.LoadSchema(connID, database, false)
	}
	deadline := time.Now().Add(schemaWait)
	var poll func()
	poll = func() {
		e := a.schemas[key]
		if e != nil && !e.loading && e.err == "" {
			then(e.tables)
			return
		}
		if e == nil || !e.loading || !time.Now().Before(deadline) {
			then(nil)
			return
		}
		time.AfterFunc(50*time.Millisecond, func() { a.s.Post(poll) })
	}
	poll()
}

func (a *Area) askAgentCommand() shell.Command {
	return shell.Command{ID: "database.askAgent", Title: "Ask Agent about Query Error", Category: "Agent", Keywords: "claude codex sql error fix",
		When: func() bool { c := a.active(); return c != nil && c.canAskAgent() },
		Run: func() {
			if c := a.active(); c != nil {
				c.askAgent(false)
			}
		}}
}
