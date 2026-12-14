package database

import (
	"errors"
	"strings"
	"testing"

	"flint/nativeui/agents/agentreq"
	"flint/nativeui/database/db"
	"flint/nativeui/shell"
)

func TestSQLErrorPrompt(t *testing.T) {
	got := SQLErrorPrompt(SQLErrorInfo{Driver: "postgres", Database: "app", ReadOnly: true, SQL: " select * from \"Orders\" o join users u ",
		Error: "boom", Tables: []db.Table{{Schema: "public", Name: "users"}, {Name: "a"}, {Schema: "s", Name: "orders"}}})
	want := "This SQL failed on a PostgreSQL database \"app\" (read-only connection). Find out why and give me a corrected statement. Investigate read-only first; do not run statements that change data or schema without asking me.\n\n" +
		"```sql\nselect * from \"Orders\" o join users u\n```\n\nError:\n\n```\nboom\n```\n\n" +
		"Tables in \"app\" (the ones the statement names first): public.users, s.orders, a"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	got = SQLErrorPrompt(SQLErrorInfo{Driver: "duck", SQL: "x", Error: "e"})
	if !strings.HasPrefix(got, "This SQL failed on a duck database. ") || strings.Contains(got, "Tables") {
		t.Error(got)
	}
	many := make([]db.Table, 103)
	for i := range many {
		many[i] = db.Table{Name: "t"}
	}
	if _, more := OrderTables(many, "", SQLMaxTables); more != 3 {
		t.Error(more)
	}
}

func TestAskAgentAboutAQueryError(t *testing.T) {
	b := &fakeBackend{conns: []db.Connection{pg}, queryErr: errors.New("relation \"x\" does not exist"),
		tables: []db.Table{{Schema: "public", Name: "x"}}}
	s, h, a := setup(t, b)
	var asks []agentreq.AskRequest
	h.Do(func() { shell.Subscribe(s.Bus, func(r agentreq.AskRequest) { asks = append(asks, r) }) })
	c := openConsole(t, s, h, a, b, "select * from x")
	if do(h, func() bool { cmd, _ := s.Commands.Get("database.askAgent"); return shell.Available(cmd) }) {
		t.Fatal("available before a failure")
	}
	h.Do(func() { c.run("select * from x") })
	h.Eventually(t, func() bool { return c.st.err != "" })
	u := &ui{h: h, s: s}
	u.frame() // draws the error with Ask agent
	h.Do(func() {
		if !s.Commands.Run("database.askAgent") {
			t.Error("database.askAgent did not run")
		}
	})
	h.Eventually(t, func() bool { return len(asks) == 1 })
	r := asks[0]
	if !strings.Contains(r.Prompt, "PostgreSQL database \"app\"") || !strings.Contains(r.Prompt, "relation \"x\" does not exist") ||
		!strings.HasSuffix(r.Prompt, "(the ones the statement names first): public.x") || r.Send || strings.Contains(r.Prompt, "localhost") {
		t.Errorf("%q", r.Prompt)
	}
	if !b.has("schema c1 app") {
		t.Error(b.called())
	}
}
