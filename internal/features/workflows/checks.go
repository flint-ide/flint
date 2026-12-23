package workflows

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"flint/internal/agenttask"
	"flint/internal/cli"
	"flint/internal/httpfile"
	"flint/internal/textsafe"
)

// The checks of a gate (docs/design/evidence.md, "Checks at the gate"): what
// Flint asks itself when a run reaches it. This file is their line in a
// workflow file and what an answer must hold; gatecheck.go makes them. Only
// the workflow file declares a check: an agent can name one as evidence, not
// add or change it.

// Bounds of the checks of a gate.
const (
	MaxChecks = 8
	// MaxCheckLine bounds one declaration, in characters.
	MaxCheckLine = 400
	// maxExpect bounds what one check expects.
	maxExpect = 6
	// maxEnvironment bounds the name of an HTTP environment.
	maxEnvironment = 100
)

// checkRequest is a request of a committed .http file that Flint sends.
const checkRequest = "request"

// Check is one check a gate declares.
type Check struct {
	// ID names it in its gate: the request's name as a slug.
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// File is the committed file, relative to the repository's top; Name is
	// the request in it.
	File string `json:"file"`
	Name string `json:"name"`
	// Expect is what the answer must hold, all of it.
	Expect []Expectation `json:"expect"`
	// Sum identifies what was committed for it when the run started
	// (planCheck), so that Flint by itself only sends what no agent of the
	// run wrote; "" when there was nothing to send yet.
	Sum string `json:"sum,omitempty"`
}

// The things an Expectation is about.
const (
	expectStatus = "status"
	expectHeader = "header"
	expectBody   = "body"
	expectJSON   = "json"
)

// The ways it is compared.
const (
	opIs       = "is"
	opContains = "contains"
	opThere    = "is there"
)

// Expectation is one thing an answer must hold: "status is 429", "header
// Retry-After is there", `body contains "too many"`, "json error.code is 7".
type Expectation struct {
	What  string `json:"what"`
	Name  string `json:"name,omitempty"`
	Op    string `json:"op"`
	Value string `json:"value,omitempty"`
}

// String is the expectation as a workflow file writes it.
func (e Expectation) String() string {
	switch {
	case e.What == expectStatus:
		return e.Value
	case e.What == expectBody:
		return "body contains " + quoted(e.Value)
	case e.Op == opThere:
		return e.What + " " + e.Name
	}
	return fmt.Sprintf("%s %s %s %s", e.What, e.Name, e.Op, quoted(e.Value))
}

// quoted is a value as a workflow file writes it: in quotes when it needs them.
func quoted(v string) string {
	if v == "" || strings.ContainsAny(v, " ,\"\\") {
		return strconv.Quote(v)
	}
	return v
}

// String is the check as a workflow file writes it, without its key.
func (c Check) String() string {
	return c.File + "#" + c.Name + " " + c.expects()
}

// expects is "expects 429, header Retry-After".
func (c Check) expects() string {
	list := make([]string, len(c.Expect))
	for i, e := range c.Expect {
		list[i] = e.String()
	}
	return "expects " + strings.Join(list, ", ")
}

const errRequestForm = `request needs "<file.http>#<request name> expects <status>", then what else the answer must hold: ` +
	`header <name>, header <name> is|contains "…", body contains "…", json <path> is …`

// setCheck reads the keys request, server and environment.
func (s *Step) setCheck(key, value string) error {
	if utf8.RuneCountInString(value) > MaxCheckLine {
		return fmt.Errorf("%s is longer than %d characters", key, MaxCheckLine)
	}
	switch key {
	case "server":
		if value == "" || utf8.RuneCountInString(value) > MaxRunName {
			return fmt.Errorf("server needs the name of a run configuration (at most %d characters)", MaxRunName)
		}
		s.Server = value
		return nil
	case "environment":
		if value == "" || utf8.RuneCountInString(value) > maxEnvironment {
			return fmt.Errorf("environment needs a name from http-client.env.json (at most %d characters)", maxEnvironment)
		}
		s.Environment = value
		return nil
	}
	c, err := parseRequest(value)
	if err != nil {
		return err
	}
	if len(s.Checks) == MaxChecks {
		return fmt.Errorf("more than %d checks", MaxChecks)
	}
	s.Checks = append(s.Checks, c)
	return nil
}

// checkChecks refuses the keys of a gate's checks where they mean nothing,
// and two checks an agent could not tell apart.
func (s Step) checkChecks() error {
	if s.Kind != KindGate {
		if len(s.Checks) > 0 || s.Server != "" || s.Environment != "" {
			return fmt.Errorf("a %s step has no request, server or environment: Flint makes these checks at a gate", s.Kind)
		}
		return nil
	}
	requests := 0
	for i, c := range s.Checks {
		if slices.ContainsFunc(s.Checks[:i], func(o Check) bool { return o.ID == c.ID }) {
			return fmt.Errorf("two checks are named %q", c.ID)
		}
		if c.Kind == checkRequest {
			requests++
		}
	}
	if requests == 0 && (s.Server != "" || s.Environment != "") {
		return errors.New("server and environment are for the gate's request lines: it has none")
	}
	return nil
}

// parseRequest reads "api/limits.http#Over the limit expects 429, …".
func parseRequest(value string) (Check, error) {
	what, expect, ok := strings.Cut(value, " expects ")
	file, name, named := strings.Cut(what, "#")
	file, name = strings.TrimSpace(file), strings.TrimSpace(name)
	if !ok || !named || name == "" {
		return Check{}, errors.New(errRequestForm)
	}
	if ext := strings.ToLower(path.Ext(file)); ext != ".http" && ext != ".rest" {
		return Check{}, fmt.Errorf("request: %q is not a .http or .rest file", file)
	}
	c := Check{ID: agenttask.Slug(name), Kind: checkRequest, File: file, Name: name}
	for i, part := range splitList(expect) {
		e, err := parseAnswer(part)
		if err != nil {
			return Check{}, err
		}
		// Without a status an error page could hold everything else.
		if (i == 0) != (e.What == expectStatus) {
			return Check{}, errors.New(errRequestForm)
		}
		c.Expect = append(c.Expect, e)
	}
	return c, c.valid()
}

// valid checks a check, from a file or a stored run.
func (c Check) valid() error {
	if err := checkRepoFile(c.File); err != nil {
		return err
	}
	switch {
	case c.Kind != checkRequest:
		return errors.New("unknown kind of check")
	case c.ID != agenttask.Slug(c.Name) || !strings.ContainsFunc(c.Name, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }):
		return fmt.Errorf("the name %q needs a letter or a digit", cli.Cut(c.Name, gateName))
	case !storedLine(c.Name, MaxCheckLine):
		return errors.New("invalid name of a check")
	case len(c.Expect) == 0 || len(c.Expect) > maxExpect:
		return fmt.Errorf("a check expects between 1 and %d things", maxExpect)
	case c.Sum != "" && !sha256Hex.MatchString(c.Sum):
		return errors.New("invalid sum of a check")
	}
	for _, e := range c.Expect {
		if err := e.valid(); err != nil {
			return err
		}
	}
	return nil
}

var (
	// statusForm is a status, or a class of them ("2xx").
	statusForm = regexp.MustCompile(`^[1-5](\d\d|xx)$`)
	headerForm = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]{1,100}$")
	jsonForm   = regexp.MustCompile(`^[^\s"]{1,200}$`)
)

func (e Expectation) valid() error {
	ok := storedLine(e.Value, MaxCheckLine)
	switch e.What {
	case expectStatus:
		ok = ok && e.Op == opIs && e.Name == "" && statusForm.MatchString(e.Value)
	case expectHeader:
		ok = ok && headerForm.MatchString(e.Name) && (e.Op == opThere && e.Value == "" || e.Op == opIs || e.Op == opContains && e.Value != "")
	case expectBody:
		ok = ok && e.Op == opContains && e.Name == "" && e.Value != ""
	case expectJSON:
		ok = ok && e.Op == opIs && jsonForm.MatchString(e.Name)
	default:
		ok = false
	}
	if !ok {
		return fmt.Errorf("a check cannot expect %q", cli.Cut(oneLine(textsafe.Plain(e.What+" "+e.Name+" "+e.Value)), gateName))
	}
	return nil
}

// checkRepoFile: a file of the repository, written like an artifact's path.
func checkRepoFile(p string) error {
	switch {
	case p == "" || len(p) > MaxArtifactPath || strings.HasPrefix(p, "/") || strings.ContainsAny(p, `\:`) || strings.ContainsFunc(p, unicode.IsControl):
	case path.Clean(p) != p || p == ".." || strings.HasPrefix(p, "../"):
	default:
		return nil
	}
	return fmt.Errorf("%q must be a file's path from the repository's top, with / between folders", cli.Cut(p, gateName))
}

// parseAnswer reads one thing an answer must hold.
func parseAnswer(s string) (Expectation, error) {
	word, rest, _ := strings.Cut(s, " ")
	rest = strings.TrimSpace(rest)
	bad := errors.New(errRequestForm)
	switch word {
	case expectStatus:
		return Expectation{What: expectStatus, Op: opIs, Value: rest}, nil
	case expectHeader:
		name, how, more := strings.Cut(rest, " ")
		if !more {
			return Expectation{What: expectHeader, Name: name, Op: opThere}, nil
		}
		op, v, ok := parseOp(how)
		if !ok {
			return Expectation{}, bad
		}
		return Expectation{What: expectHeader, Name: name, Op: op, Value: v}, nil
	case expectBody:
		op, v, ok := parseOp(rest)
		if !ok || op != opContains {
			return Expectation{}, bad
		}
		return Expectation{What: expectBody, Op: op, Value: v}, nil
	case expectJSON:
		name, how, _ := strings.Cut(rest, " ")
		op, v, ok := parseOp(how)
		if !ok || op != opIs {
			return Expectation{}, bad
		}
		return Expectation{What: expectJSON, Name: name, Op: op, Value: v}, nil
	}
	if rest == "" && statusForm.MatchString(word) {
		return Expectation{What: expectStatus, Op: opIs, Value: word}, nil
	}
	return Expectation{}, bad
}

// parseOp reads `is "x"` or `contains "x"`; the quotes are needed only for
// a value with a comma or spaces at its ends.
func parseOp(s string) (op, value string, ok bool) {
	op, value, _ = strings.Cut(strings.TrimSpace(s), " ")
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, `"`) {
		v, err := strconv.Unquote(value)
		return op, v, err == nil && (op == opIs || op == opContains)
	}
	return op, value, value != "" && (op == opIs || op == opContains)
}

// splitList cuts s at its commas outside double quotes.
func splitList(s string) []string {
	var out []string
	quoted, from := false, 0
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && quoted:
			i++
		case s[i] == '"':
			quoted = !quoted
		case s[i] == ',' && !quoted:
			out = append(out, strings.TrimSpace(s[from:i]))
			from = i + 1
		}
	}
	return append(out, strings.TrimSpace(s[from:]))
}

// ---- what an answer holds ----

// unmet says why the answer does not hold what c expects, "" when it does.
func (c Check) unmet(a *httpfile.Answer) string {
	for _, e := range c.Expect {
		if why := e.unmet(a); why != "" {
			return why
		}
	}
	return ""
}

func (e Expectation) unmet(a *httpfile.Answer) string {
	switch e.What {
	case expectStatus:
		got := strconv.Itoa(a.Status)
		if got == e.Value || strings.HasSuffix(e.Value, "xx") && got[:1] == e.Value[:1] {
			return ""
		}
		return fmt.Sprintf("the status is %s, not %s", got, e.Value)
	case expectHeader:
		values := a.Header[http.CanonicalHeaderKey(e.Name)]
		if slices.ContainsFunc(values, func(v string) bool {
			return e.Op == opThere || e.Op == opIs && v == e.Value || e.Op == opContains && strings.Contains(v, e.Value)
		}) {
			return ""
		}
		if len(values) == 0 {
			return fmt.Sprintf("it has no header %s", e.Name)
		}
		return fmt.Sprintf("the header %s does not hold %q", e.Name, e.Value)
	case expectBody:
		if strings.Contains(string(a.Body), e.Value) {
			return ""
		}
		if a.Cut {
			return fmt.Sprintf("the first %d KiB of the body do not contain %q", maxProbeBody>>10, e.Value)
		}
		return fmt.Sprintf("the body does not contain %q", e.Value)
	case expectJSON:
		if a.Cut {
			return fmt.Sprintf("the body is longer than %d KiB, too long to read as JSON", maxProbeBody>>10)
		}
		got, ok, why := jsonAt(a.Body, e.Name)
		switch {
		case why != "":
			return why
		case !ok:
			return fmt.Sprintf("the body has no %s", e.Name)
		case got != e.Value:
			return fmt.Sprintf("%s is not %q", e.Name, e.Value)
		}
		return ""
	}
	return "Flint does not know what it should hold"
}

// jsonAt is the plain value at name ("items.0.id") in body, as text.
func jsonAt(body []byte, name string) (value string, ok bool, why string) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber() // as written: 1.0 stays 1.0
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", false, "the body is not JSON"
	}
	for key := range strings.SplitSeq(name, ".") {
		switch x := v.(type) {
		case map[string]any:
			if v, ok = x[key]; !ok {
				return "", false, ""
			}
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(x) {
				return "", false, ""
			}
			v = x[i]
		default:
			return "", false, ""
		}
	}
	switch x := v.(type) {
	case map[string]any, []any:
		return "", false, name + " in the body is not a plain value"
	case nil:
		return "null", true, ""
	default:
		return fmt.Sprint(x), true, ""
	}
}
