package workflows

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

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
