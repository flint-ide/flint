package testrun

import (
	"slices"
	"strings"
	"testing"
)

// The outputs are the runners' own, shortened.
func TestResults(t *testing.T) {
	for _, c := range []struct {
		name, text string
		want       []string
	}{
		{"go test -v", "=== RUN   TestLimit\n=== RUN   TestLimit/over_the_limit\n    x_test.go:3: no\n--- PASS: TestLimit (0.00s)\n    --- PASS: TestLimit/over_the_limit (0.00s)\n    --- SKIP: TestLimit/s (0.00s)\n--- FAIL: TestB (1.20s)\nPASS\nok  \tx\t0.002s\n",
			[]string{"passed TestLimit", "passed TestLimit/over_the_limit", "skipped TestLimit/s", "failed TestB"}},
		{"go test -json", `{"Time":"2026-12-23T09:13:08Z","Action":"run","Package":"x","Test":"TestLimit"}
{"Time":"2026-12-23T09:13:08Z","Action":"output","Package":"x","Test":"TestLimit","Output":"--- PASS: TestOther (0.00s)\\n"}
{"Time":"2026-12-23T09:13:08Z","Action":"pass","Package":"x","Test":"TestLimit","Elapsed":0}
{"Action":"pass","Package":"x","Elapsed":0.1}`, []string{"passed TestLimit"}},
		{"node, spec", "▶ limits\n  ✔ over 100 (0.774128ms)\n  ﹣ later (0.184651ms) # SKIP\n  ▶ deep\n    ✔ works # really (0.211991ms)\n  ✔ deep (0.396233ms)\n✔ limits (2.92227ms)\n✖ top (1ms)\nℹ tests 5\n",
			[]string{"passed limits|over 100", "skipped limits|later", "passed limits|deep|works # really", "passed limits|deep", "passed limits", "failed top"}},
		{"TAP", "TAP version 13\n# Subtest: limits\n    # Subtest: over 100\n    ok 1 - over 100\n      ---\n      duration_ms: 0.4\n      ...\n    # Subtest: later\n    ok 2 - later # SKIP\n    1..2\nnot ok 1 - limits\n1..1\n# tests 5\n",
			[]string{"passed limits|over 100", "skipped limits|later", "failed limits"}},
		{"jest --verbose", "PASS src/limit.test.js (5.1 s)\n  limits\n    ✓ over 100 (3 ms)\n    ○ skipped later\n    deep\n      ✕ works\n  ✓ top\n\nTest Suites: 1 passed, 1 total\n",
			[]string{"passed limits|over 100", "skipped limits|skipped later", "failed limits|deep|works", "passed top"}},
		{"vitest", " ✓ src/limit.test.ts > limits > over 100 3ms\n × src/limit.test.ts > limits > wrong 12ms\n ↓ src/limit.test.ts > later\n\n Test Files  1 failed (1)\n",
			[]string{"passed src/limit.test.ts|limits|over 100", "failed src/limit.test.ts|limits|wrong", "skipped src/limit.test.ts|later"}},
		{"pytest -v", "tests/test_limit.py::TestLimit::test_over[a b] PASSED     [ 50%]\ntests/test_limit.py::test_later SKIPPED (no)   [100%]\n",
			[]string{"passed tests/test_limit.py|TestLimit|test_over[a b]", "skipped tests/test_limit.py|test_later"}},
		{"no test names", "ok  \tx\t0.002s\nPASS\n....\n4 passed in 0.1s\n", nil},
	} {
		var got []string
		for _, r := range Results(c.text) {
			got = append(got, string(r.Status)+" "+strings.Join(r.Parts, "|"))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s:\n%q\nwant\n%q", c.name, got, c.want)
		}
	}
}

func TestNamed(t *testing.T) {
	results := []Result{
		{Parts: []string{"src/a.test.ts", "limits", "over 100"}}, {Parts: []string{"src/b.test.ts", "limits", "over 100"}},
		{Parts: []string{"TestLimit/over_the_limit"}}, {Parts: []string{"tests/test_a.py", "test_over"}},
	}
	for name, want := range map[string]int{
		"over 100": 2, "limits > over 100": 2, "limits over 100": 2, "limits › over 100": 2, "src/a.test.ts > limits > over 100": 1,
		"100": 0, "limits": 0, "": 0, " > ": 0,
		"TestLimit/over the limit": 1, "TestLimit/over_the_limit": 1, "over_the_limit": 0, "TestLimit": 0,
		"tests/test_a.py::test_over": 1, "test_over": 1,
	} {
		if got := Named(results, name); len(got) != want {
			t.Errorf("%q: %d results, want %d", name, len(got), want)
		}
	}
}

func BenchmarkResults(b *testing.B) {
	text := strings.Repeat("=== RUN   TestLimit/over_the_limit\n    --- PASS: TestLimit/over_the_limit (0.00s)\n", 1<<20/80)
	for b.Loop() {
		Results(text)
	}
}
