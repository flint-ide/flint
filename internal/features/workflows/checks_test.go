package workflows

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"flint/internal/feature"
	"flint/internal/httpfile"
)

func gateStep(lines ...string) string {
	return "## Build\n\nBuild it.\n\n## Approve\ntype: gate\n" + strings.Join(lines, "\n") + "\n\nLook.\n"
}

func TestParseChecks(t *testing.T) {
	w, err := Parse("ship", []byte(gateStep(
		"environment: dev",
		"server: dev server",
		`request: api/limits.http#Over the limit expects 429, header Retry-After, body contains "too many, slow down", json error.code is limit`,
		`request: api/limits.http#Health expects status 2xx, header Content-Type contains json, json ok is "true"`,
	)))
	if err != nil {
		t.Fatal(err)
	}
	st := w.Steps[1]
	want := []Check{
		{ID: "over-the-limit", Kind: checkRequest, File: "api/limits.http", Name: "Over the limit", Expect: []Expectation{
			{What: "status", Op: "is", Value: "429"}, {What: "header", Name: "Retry-After", Op: "is there"},
			{What: "body", Op: "contains", Value: "too many, slow down"}, {What: "json", Name: "error.code", Op: "is", Value: "limit"},
		}},
		{ID: "health", Kind: checkRequest, File: "api/limits.http", Name: "Health", Expect: []Expectation{
			{What: "status", Op: "is", Value: "2xx"}, {What: "header", Name: "Content-Type", Op: "contains", Value: "json"}, {What: "json", Name: "ok", Op: "is", Value: "true"},
		}},
	}
	if st.Server != "dev server" || st.Environment != "dev" || !reflect.DeepEqual(st.Checks, want) {
		t.Errorf("read %+v", st)
	}
	// What Flint shows can be written back.
	for _, c := range want {
		again, err := parseRequest(c.String())
		if err != nil || !reflect.DeepEqual(again, c) {
			t.Errorf("%s read again: %+v, %v", c, again, err)
		}
	}
}

func TestParseChecksRefuses(t *testing.T) {
	many := make([]string, MaxChecks+1)
	for i := range many {
		many[i] = "request: a.http#r" + strings.Repeat("x", i) + " expects 200"
	}
	for _, c := range []struct{ name, file, want string }{
		{"no expectation", gateStep("request: a.http#x"), "expects <status>"},
		{"no status first", gateStep(`request: a.http#x expects body contains "a"`), "expects <status>"},
		{"two statuses", gateStep("request: a.http#x expects 200, 201"), "expects <status>"},
		{"a status that is none", gateStep("request: a.http#x expects status 999"), "cannot expect"},
		{"no request name", gateStep("request: a.http expects 200"), "expects <status>"},
		{"a name without letters", gateStep("request: a.http#!! expects 200"), "a letter or a digit"},
		{"another file", gateStep("request: a.sh#x expects 200"), "not a .http"},
		{"outside the repository", gateStep("request: ../a.http#x expects 200"), "from the repository's top"},
		{"an absolute path", gateStep("request: /etc/a.http#x expects 200"), "from the repository's top"},
		{"a revision", gateStep("request: main:a.http#x expects 200"), "from the repository's top"},
		{"a header with spaces", gateStep("request: a.http#x expects 200, header X is"), "expects <status>"},
		{"an open quote", gateStep(`request: a.http#x expects 200, body contains "a`), "expects <status>"},
		{"twice", gateStep("request: a.http#x expects 200", "request: b.http#X expects 200"), `two checks are named "x"`},
		{"too many", gateStep(many...), "more than 8 checks"},
		{"a server alone", gateStep("server: dev"), "it has none"},
		{"on another step", "## Test\ntype: script\nrun: test\nrequest: a.http#x expects 200\n", "a script step has no request"},
	} {
		if _, err := Parse("ship", []byte(c.file)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestParseQuery(t *testing.T) {
	w, err := Parse("ship", []byte(gateStep(
		"query: checks/orphans.sql on Local replica expects no rows",
		`query: checks/totals.sql on db expects at least 3 rows, total is 1200, Sum of "all" is "a, b"`,
	)))
	if err == nil {
		t.Fatalf("a quoted column was read: %+v", w.Steps)
	}
	w, err = Parse("ship", []byte(gateStep(
		"query: checks/orphans.sql on Local replica expects no rows",
		`query: checks/totals.sql on db expects at least 3 rows, total is 1200, the sum is "a, b"`,
		"query: checks/one.sql on db expects 1 row",
	)))
	if err != nil {
		t.Fatal(err)
	}
	want := []Check{
		{ID: "orphans", Kind: checkQuery, File: "checks/orphans.sql", Name: "orphans", On: "Local replica", Expect: []Expectation{{What: "rows", Op: "is", Value: "0"}}},
		{ID: "totals", Kind: checkQuery, File: "checks/totals.sql", Name: "totals", On: "db", Expect: []Expectation{
			{What: "rows", Op: "at least", Value: "3"}, {What: "column", Name: "total", Op: "is", Value: "1200"}, {What: "column", Name: "the sum", Op: "is", Value: "a, b"},
		}},
		{ID: "one", Kind: checkQuery, File: "checks/one.sql", Name: "one", On: "db", Expect: []Expectation{{What: "rows", Op: "is", Value: "1"}}},
	}
	if !reflect.DeepEqual(w.Steps[1].Checks, want) {
		t.Errorf("read %+v", w.Steps[1].Checks)
	}
	for _, c := range want {
		if again, err := parseQuery(c.String()); err != nil || !reflect.DeepEqual(again, c) {
			t.Errorf("%s read again: %+v, %v", c, again, err)
		}
	}
	for _, c := range []struct{ line, want string }{
		{"a.sql expects no rows", "<file.sql> on <connection>"},
		{"a.sql on db", "<file.sql> on <connection>"},
		{"a.txt on db expects no rows", "not a .sql file"},
		{"../a.sql on db expects no rows", "from the repository's top"},
		{"a.sql on db expects 501 rows", "cannot expect"},
		{"a.sql on db expects at least no rows", "cannot expect"},
		{"a.sql on db expects few rows", "<file.sql> on <connection>"},
		{"a.sql on db expects no rows, no rows, no rows, no rows, no rows, no rows, no rows", "between 1 and 6"},
	} {
		if _, err := Parse("ship", []byte(gateStep("query: "+c.line))); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.line, err)
		}
	}
	if _, err := Parse("ship", []byte(gateStep("server: dev", "query: a.sql on db expects no rows"))); err == nil {
		t.Error("a server without a request")
	}
}

func TestUnmetRows(t *testing.T) {
	rows := feature.SQLResult{Columns: []string{"n", "name", "twice", "twice"}, Rows: [][]string{{"3", "NULL", "", ""}, {"4", "b", "", ""}}}
	for _, c := range []struct {
		expect string
		res    feature.SQLResult
		want   string
	}{
		{"2 rows", rows, ""},
		{"at least 2 rows", rows, ""},
		{"at least 3 rows", rows, "it gave 2 rows, not at least 3 rows"},
		{"no rows", rows, "it gave 2 rows"},
		{"no rows", feature.SQLResult{}, ""},
		{"2 rows", feature.SQLResult{Rows: rows.Rows, More: true}, "it gave more than 2 rows, not 2 rows"},
		{"n is 3, name is NULL", rows, ""},
		{"n is 4", rows, `n in the first row is not "4"`},
		{"other is 4", rows, "it has no column other"},
		{"twice is 4", rows, "it has several columns named twice"},
		{"n is 3", feature.SQLResult{Columns: rows.Columns}, "it gave no rows"},
	} {
		check, err := parseQuery("a.sql on db expects " + c.expect)
		if err != nil {
			t.Fatalf("%s: %v", c.expect, err)
		}
		if got := check.unmetRows(c.res); got != c.want {
			t.Errorf("%s: %q", c.expect, got)
		}
	}
}

func TestCheckUnmet(t *testing.T) {
	answer := &httpfile.Answer{Status: 429, Header: http.Header{"Retry-After": {"30"}, "Vary": {"a", "b"}},
		Body: []byte(`{"error":{"code":"limit","n":1.0},"items":[{"id":7}],"none":null}`)}
	for _, c := range []struct{ expect, want string }{
		{`429`, ""},
		{`4xx`, ""},
		{`5xx`, "the status is 429, not 5xx"},
		{`200`, "the status is 429, not 200"},
		{`429, header retry-after`, ""},
		{`429, header retry-after is 30`, ""},
		{`429, header vary is b`, ""},
		{`429, header retry-after is 3`, `the header retry-after does not hold "3"`},
		{`429, header X-No`, "it has no header X-No"},
		{`429, body contains limit`, ""},
		{`429, body contains "no such"`, `the body does not contain "no such"`},
		{`429, json error.code is limit`, ""},
		{`429, json error.n is 1.0`, ""},
		{`429, json items.0.id is 7`, ""},
		{`429, json none is null`, ""},
		{`429, json items.1.id is 7`, "the body has no items.1.id"},
		{`429, json error.code is other`, `error.code is not "other"`},
		{`429, json error is x`, "error in the body is not a plain value"},
	} {
		check, err := parseRequest("a.http#x expects " + c.expect)
		if err != nil {
			t.Fatalf("%s: %v", c.expect, err)
		}
		if got := check.unmet(answer); got != c.want {
			t.Errorf("%s: %q", c.expect, got)
		}
	}
	json, _ := parseRequest("a.http#x expects 2xx, json a is 1")
	if got := json.unmet(&httpfile.Answer{Status: 200, Body: []byte("<html>")}); got != "the body is not JSON" {
		t.Errorf("a page: %q", got)
	}
	if got := json.unmet(&httpfile.Answer{Status: 200, Body: []byte(`{"a":1}`), Cut: true}); !strings.Contains(got, "too long to read") {
		t.Errorf("a cut body: %q", got)
	}
}
