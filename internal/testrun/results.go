package testrun

import (
	"encoding/json"
	"regexp"
	"strings"
)

// Results in plain text: which tests a test runner's console output names,
// and how each ended, for a script step that ran one with a reporter that
// lists tests: `go test -v` or `-json`, `node --test`, TAP, jest --verbose,
// vitest's verbose reporter, pytest -v. Like Failures, the rules are line
// based and ignore what they do not name.

// Result is one test, or suite, of an output.
type Result struct {
	// Parts are its suites and its own name; a Go test is one part,
	// "TestLimit/over".
	Parts  []string
	Status Status // Passed, Failed or Skipped
}

var (
	goResultRe     = regexp.MustCompile(`^\s*--- (PASS|FAIL|SKIP): (\S+) \([0-9.]+s\)\s*$`)
	tapSubtestRe   = regexp.MustCompile(`^\s*# Subtest: (.+)$`)
	tapResultRe    = regexp.MustCompile(`^\s*(ok|not ok) \d+(?: -)? (.+)$`)
	specSuiteRe    = regexp.MustCompile(`^\s*▶ (.+?)(?: \([0-9.]+m?s\))?\s*$`)
	specResultRe   = regexp.MustCompile(`^\s*([✔✖﹣]) (.+?)(?: \([0-9.]+m?s\))?(?: # (?:SKIP|TODO).*)?\s*$`)
	jestFileLineRe = regexp.MustCompile(`^(?:PASS|FAIL) +\S+(?: +\(.*\))?$`)
	tickResultRe   = regexp.MustCompile(`^\s*([✓✕×○✎↓]) (.+?)(?: \([0-9.]+ ?m?s\)| +[0-9.]+m?s)?\s*$`)
	pytestLineRe   = regexp.MustCompile(`^(\S+\.py::.+?) (PASSED|FAILED|ERROR|SKIPPED|XFAIL|XPASS)\b`)
)

// statusWords are the runners' words and signs for how a test ended.
var statusWords = map[string]Status{
	"PASS": Passed, "FAIL": Failed, "SKIP": Skipped,
	"pass": Passed, "fail": Failed, "skip": Skipped,
	"ok": Passed, "not ok": Failed,
	"✔": Passed, "✖": Failed, "﹣": Skipped,
	"✓": Passed, "✕": Failed, "×": Failed, "○": Skipped, "✎": Skipped, "↓": Skipped,
	"PASSED": Passed, "FAILED": Failed, "ERROR": Failed, "SKIPPED": Skipped, "XFAIL": Skipped, "XPASS": Passed,
}

// Results reads the tests that text names, in its order.
func Results(text string) []Result {
	var out []Result
	var open []scope // the suites around a line, by indentation
	jest := false    // below a "PASS file" line of jest
	nested := func(indent int, name string, status Status) {
		path := enter(open, indent, name)
		parts := make([]string, len(path))
		for i, s := range path {
			parts[i] = s.name
		}
		out = append(out, Result{Parts: parts, Status: status})
	}
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimRight(line, "\r")
		indent := indentOf(line)
		if m := goResultRe.FindStringSubmatch(line); m != nil {
			out = append(out, Result{Parts: []string{m[2]}, Status: statusWords[m[1]]})
		} else if strings.HasPrefix(line, `{"Time":`) || strings.HasPrefix(line, `{"Action":`) {
			var ev goEvent
			if json.Unmarshal([]byte(line), &ev) == nil && ev.Test != "" && statusWords[ev.Action] != "" {
				out = append(out, Result{Parts: []string{ev.Test}, Status: statusWords[ev.Action]})
			}
		} else if m := tapSubtestRe.FindStringSubmatch(line); m != nil {
			open = enter(open, indent, unescapeTAP(m[1]))
		} else if m := tapResultRe.FindStringSubmatch(line); m != nil {
			name, directive := splitDirective(m[2])
			status := statusWords[m[1]]
			if directive != "" {
				status = Skipped
			}
			nested(indent, name, status)
		} else if m := specSuiteRe.FindStringSubmatch(line); m != nil {
			open = enter(open, indent, m[1])
		} else if m := specResultRe.FindStringSubmatch(line); m != nil {
			nested(indent, m[2], statusWords[m[1]])
		} else if m := pytestLineRe.FindStringSubmatch(line); m != nil {
			out = append(out, Result{Parts: strings.Split(m[1], "::"), Status: statusWords[m[2]]})
		} else if m := tickResultRe.FindStringSubmatch(line); m != nil {
			if !jest && strings.Contains(m[2], " > ") {
				out = append(out, Result{Parts: strings.Split(m[2], " > "), Status: statusWords[m[1]]})
			} else {
				nested(indent, m[2], statusWords[m[1]])
			}
		} else if jestFileLineRe.MatchString(line) {
			jest, open = true, nil
		} else if strings.TrimSpace(line) == "" {
			jest = false
		} else if jest && indent > 0 {
			open = enter(open, indent, strings.TrimSpace(line)) // a describe block
		}
	}
	return out
}

// Named are the results of the test called name: its full name, or for
// others than Go the last parts of it. How the parts are joined does not
// matter: "limits > over 100", "limits over 100" and "limits::over_100" are
// the same.
func Named(results []Result, name string) []Result {
	want := plainName(name)
	if want == "" {
		return nil
	}
	var out []Result
	for _, r := range results {
		for i := range r.Parts {
			if plainName(strings.Join(r.Parts[i:], " ")) == want {
				out = append(out, r)
				break
			}
		}
	}
	return out
}

// plainName is a test's name without what joins its parts and with single
// spaces.
func plainName(s string) string {
	s = strings.NewReplacer(" > ", " ", " › ", " ", "::", " ", "/", " ", "_", " ").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}
