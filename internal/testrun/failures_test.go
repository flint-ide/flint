package testrun

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestFailures(t *testing.T) {
	var okLines strings.Builder
	for i := range 80 {
		fmt.Fprintf(&okLines, "ok  \tflint/internal/pkg%02d\t0.%03ds\n", i, i)
	}
	tests := []struct {
		name string
		text string
		want []Failure
	}{
		{
			name: "one failing test early in a long go test ./...",
			text: "ok  \tflint\t1.204s\n" +
				"--- FAIL: TestParseResult (0.00s)\n" +
				"    --- FAIL: TestParseResult/blocked (0.00s)\n" +
				"        run_test.go:212: ParseResult(\"RESULT: BLOCKED\") = \"\", want \"BLOCKED\"\n" +
				"FAIL\n" +
				"FAIL\tflint/internal/features/workflows\t0.412s\n" +
				okLines.String() +
				"FAIL\n",
			want: []Failure{{
				Kind: FailureTest, Name: "TestParseResult/blocked", Package: "flint/internal/features/workflows",
				Detail: []string{`run_test.go:212: ParseResult("RESULT: BLOCKED") = "", want "BLOCKED"`},
			}},
		},
		{
			name: "t.Fatal with a multi-line message and two packages",
			text: "--- FAIL: TestDiff (0.01s)\n" +
				"    diff_test.go:40: got:\n" +
				"        a\n" +
				"        b\n" +
				"        want:\n" +
				"        a\n" +
				"FAIL\n" +
				"FAIL\tflint/internal/diff\t0.020s\n" +
				"ok  \tflint/internal/git\t0.300s\n" +
				"--- FAIL: TestDiff (0.00s)\n" +
				"    other_test.go:9: boom\n" +
				"FAIL\n" +
				"FAIL\tflint/internal/other\t0.010s\n",
			want: []Failure{
				{Kind: FailureTest, Name: "TestDiff", Package: "flint/internal/diff", Detail: []string{"diff_test.go:40: got:", "    a", "    b", "    want:", "    a"}},
				{Kind: FailureTest, Name: "TestDiff", Package: "flint/internal/other", Detail: []string{"other_test.go:9: boom"}},
			},
		},
		{
			name: "a panic in a test with its goroutine trace",
			text: "--- FAIL: TestCrash (0.00s)\n" +
				"panic: runtime error: index out of range [3] with length 2 [recovered]\n" +
				"\tpanic: runtime error: index out of range [3] with length 2\n" +
				"\n" +
				"goroutine 7 [running]:\n" +
				"testing.tRunner.func1.2({0x5f2a40, 0xc000016150})\n" +
				"\t/usr/local/go/src/testing/testing.go:1631 +0x24a\n" +
				"flint/internal/x.TestCrash(0xc0001024e0)\n" +
				"\t/src/flint/internal/x/x_test.go:12 +0x1d\n" +
				"exit status 2\n" +
				"FAIL\tflint/internal/x\t0.007s\n",
			want: []Failure{
				{Kind: FailureTest, Name: "TestCrash", Package: "flint/internal/x"},
				{Kind: FailurePanic, Name: "runtime error: index out of range [3] with length 2 [recovered]", Package: "flint/internal/x", Detail: []string{
					"\tpanic: runtime error: index out of range [3] with length 2",
					"goroutine 7 [running]:",
					"testing.tRunner.func1.2({0x5f2a40, 0xc000016150})",
					"\t/usr/local/go/src/testing/testing.go:1631 +0x24a",
					"flint/internal/x.TestCrash(0xc0001024e0)",
					"\t/src/flint/internal/x/x_test.go:12 +0x1d",
				}},
			},
		},
		{
			name: "a build failure",
			text: "# flint/internal/testrun [flint/internal/testrun.test]\n" +
				"internal/testrun/failures.go:41:9: undefined: lineKind\n" +
				"internal/testrun/failures.go:52:2: declared and not used: x\n" +
				"ok  \tflint/internal/git\t0.300s\n" +
				"FAIL\tflint/internal/testrun [build failed]\n" +
				"FAIL\n",
			want: []Failure{{Kind: FailureBuild, Name: "flint/internal/testrun", Package: "flint/internal/testrun", Detail: []string{
				"internal/testrun/failures.go:41:9: undefined: lineKind",
				"internal/testrun/failures.go:52:2: declared and not used: x",
			}}},
		},
		{
			name: "go vet errors",
			text: "# flint/internal/x\n" +
				"# [flint/internal/x]\n" +
				"internal/x/a.go:10:2: fmt.Sprintf format %d has arg s of wrong type string\n",
			want: []Failure{{Kind: FailureBuild, Name: "flint/internal/x", Package: "flint/internal/x", Detail: []string{
				"internal/x/a.go:10:2: fmt.Sprintf format %d has arg s of wrong type string",
			}}},
		},
		{
			name: "setup failed",
			text: "# flint/internal/y\n" +
				"internal/y/y_test.go:4:2: package nothere is not in std\n" +
				"FAIL\tflint/internal/y [setup failed]\n",
			want: []Failure{{Kind: FailureBuild, Name: "flint/internal/y", Package: "flint/internal/y", Detail: []string{
				"internal/y/y_test.go:4:2: package nothere is not in std",
			}}},
		},
		{
			name: "a package that failed without a test failing",
			text: "TestMain: cannot open the database\nFAIL\tflint/internal/db\t0.004s\n",
			want: []Failure{{Kind: FailurePackage, Name: "flint/internal/db", Package: "flint/internal/db"}},
		},
		{
			name: "go test -v with RUN and PASS noise",
			text: "=== RUN   TestA\n" +
				"--- PASS: TestA (0.00s)\n" +
				"=== RUN   TestB\n" +
				"=== RUN   TestB/empty\n" +
				"    b_test.go:21: got 1, want 2\n" +
				"=== RUN   TestB/full\n" +
				"--- FAIL: TestB (0.00s)\n" +
				"    --- FAIL: TestB/empty (0.00s)\n" +
				"    --- PASS: TestB/full (0.00s)\n" +
				"FAIL\n" +
				"exit status 1\n" +
				"FAIL\tflint/internal/b\t0.003s\n",
			want: []Failure{{Kind: FailureTest, Name: "TestB/empty", Package: "flint/internal/b", Detail: []string{"b_test.go:21: got 1, want 2"}}},
		},
		{
			name: "TAP from node --test with nested subtests",
			text: "TAP version 13\n" +
				"# Subtest: parse\n" +
				"    # Subtest: empty input\n" +
				"    ok 1 - empty input\n" +
				"      ---\n" +
				"      duration_ms: 0.4\n" +
				"      ...\n" +
				"    # Subtest: bad input\n" +
				"    not ok 2 - bad input\n" +
				"      ---\n" +
				"      duration_ms: 0.9\n" +
				"      location: '/w/src/parse.test.ts:9:3'\n" +
				"      failureType: 'testCodeFailure'\n" +
				"      error: |-\n" +
				"        Expected values to be strictly equal:\n" +
				"\n" +
				"        1 !== 2\n" +
				"      code: 'ERR_ASSERTION'\n" +
				"      expected: 2\n" +
				"      actual: 1\n" +
				"      operator: 'strictEqual'\n" +
				"      stack: |-\n" +
				"        TestContext.<anonymous> (file:///w/src/parse.test.ts:10:12)\n" +
				"        Test.runInAsyncScope (node:async_hooks:206:9)\n" +
				"        Test.run (node:internal/test_runner/test:631:25)\n" +
				"        Test.start (node:internal/test_runner/test:542:17)\n" +
				"      ...\n" +
				"    1..2\n" +
				"not ok 1 - parse\n" +
				"  ---\n" +
				"  duration_ms: 2.1\n" +
				"  failureType: 'subtestsFailed'\n" +
				"  error: '1 subtest failed'\n" +
				"  ...\n" +
				"not ok 2 - later # SKIP not on this system\n" +
				"not ok 3 - wip # TODO\n" +
				"1..3\n" +
				"# fail 1\n",
			want: []Failure{{Kind: FailureTest, Name: "bad input", Detail: []string{
				"location: '/w/src/parse.test.ts:9:3'",
				"failureType: 'testCodeFailure'",
				"error: |-",
				"  Expected values to be strictly equal:",
				"  1 !== 2",
				"expected: 2",
				"actual: 1",
				"operator: 'strictEqual'",
				"  TestContext.<anonymous> (file:///w/src/parse.test.ts:10:12)",
				"  Test.runInAsyncScope (node:async_hooks:206:9)",
				"  Test.run (node:internal/test_runner/test:631:25)",
			}}},
		},
		{
			name: "node's spec reporter",
			text: "▶ parse\n" +
				"  ✖ bad input (0.9ms)\n" +
				"✖ parse (2.1ms)\n" +
				"ℹ tests 2\n" +
				"ℹ fail 1\n" +
				"\n" +
				"✖ failing tests:\n" +
				"\n" +
				"test at src/parse.test.ts:9:3\n" +
				"✖ bad input (0.9ms)\n" +
				"  AssertionError [ERR_ASSERTION]: Expected values to be strictly equal:\n" +
				"\n" +
				"  1 !== 2\n" +
				"\n" +
				"      at TestContext.<anonymous> (file:///w/src/parse.test.ts:10:12)\n" +
				"\n" +
				"test at src/parse.test.ts:3:1\n" +
				"✖ parse (2.1ms)\n" +
				"  '1 subtest failed'\n",
			want: []Failure{{Kind: FailureTest, Name: "bad input", Package: "src/parse.test.ts:9:3", Detail: []string{
				"AssertionError [ERR_ASSERTION]: Expected values to be strictly equal:",
				"1 !== 2",
				"    at TestContext.<anonymous> (file:///w/src/parse.test.ts:10:12)",
			}}},
		},
		{
			name: "pytest with the short test summary and an E section",
			text: "============================= test session starts ==============================\n" +
				"collected 3 items\n" +
				"\n" +
				"tests/test_calc.py .F.                                                   [100%]\n" +
				"\n" +
				"=================================== FAILURES ===================================\n" +
				"____________________________ TestCalc.test_divide _____________________________\n" +
				"\n" +
				"self = <tests.test_calc.TestCalc object at 0x7f>\n" +
				"\n" +
				"    def test_divide(self):\n" +
				">       assert divide(1, 0) == 0\n" +
				"E       ZeroDivisionError: division by zero\n" +
				"\n" +
				"tests/test_calc.py:12: ZeroDivisionError\n" +
				"=========================== short test summary info ============================\n" +
				"FAILED tests/test_calc.py::TestCalc::test_divide - ZeroDivisionError: division by zero\n" +
				"ERROR tests/test_db.py::test_connect - ConnectionRefusedError\n" +
				"========================= 1 failed, 2 passed in 0.12s ==========================\n",
			want: []Failure{
				{Kind: FailureTest, Name: "tests/test_calc.py::TestCalc::test_divide", Package: "tests/test_calc.py", Detail: []string{
					"ZeroDivisionError: division by zero",
					"E       ZeroDivisionError: division by zero",
					"tests/test_calc.py:12: ZeroDivisionError",
				}},
				{Kind: FailureTest, Name: "tests/test_db.py::test_connect", Package: "tests/test_db.py", Detail: []string{"ConnectionRefusedError"}},
			},
		},
		{
			name: "jest",
			text: " FAIL  src/sum.test.js\n" +
				"  sum\n" +
				"    ✕ adds (3 ms)\n" +
				"\n" +
				"  ● sum › adds\n" +
				"\n" +
				"    expect(received).toBe(expected) // Object.is equality\n" +
				"\n" +
				"    Expected: 3\n" +
				"    Received: 4\n" +
				"\n" +
				"      at Object.<anonymous> (src/sum.test.js:4:20)\n" +
				"\n" +
				" PASS  src/other.test.js\n" +
				"\n" +
				"Test Suites: 1 failed, 1 passed, 2 total\n",
			want: []Failure{{Kind: FailureTest, Name: "sum › adds", Package: "src/sum.test.js", Detail: []string{
				"expect(received).toBe(expected) // Object.is equality",
				"Expected: 3",
				"Received: 4",
				"  at Object.<anonymous> (src/sum.test.js:4:20)",
			}}},
		},
		{
			name: "vitest",
			text: " ❯ src/sum.test.ts (2 tests | 1 failed) 4ms\n" +
				"   × sum > adds\n" +
				"\n" +
				"⎯⎯⎯⎯⎯⎯⎯ Failed Tests 1 ⎯⎯⎯⎯⎯⎯⎯\n" +
				"\n" +
				" FAIL  src/sum.test.ts > sum > adds\n" +
				"AssertionError: expected 4 to be 3 // Object.is equality\n" +
				" ❯ src/sum.test.ts:5:20\n" +
				"\n" +
				"⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯⎯[1/1]⎯\n" +
				"\n" +
				" Test Files  1 failed (1)\n",
			want: []Failure{{Kind: FailureTest, Name: "sum > adds", Package: "src/sum.test.ts", Detail: []string{
				"AssertionError: expected 4 to be 3 // Object.is equality",
				" ❯ src/sum.test.ts:5:20",
			}}},
		},
		{
			name: "nothing recognised",
			text: "make: *** [Makefile:12: lint] Error 1\nsomething went wrong\n# a comment\nFAIL\n",
			want: nil,
		},
		{
			name: "tape's message, operator, expected and actual, at",
			text: "TAP version 13\n" +
				"# sum\n" +
				"ok 1 should be strictly equal\n" +
				"not ok 2 adds negatives\n" +
				"  ---\n" +
				"    operator: equal\n" +
				"    expected: -3\n" +
				"    actual:   3\n" +
				"    at: Test.<anonymous> (/w/test/sum.js:9:5)\n" +
				"    stack: |-\n" +
				"      Error: adds negatives\n" +
				"          at Test.assert [as _assert] (/w/node_modules/tape/lib/test.js:228:54)\n" +
				"          at Test.strictEqual (/w/node_modules/tape/lib/test.js:392:10)\n" +
				"          at Test.<anonymous> (/w/test/sum.js:9:5)\n" +
				"          at Test.run (/w/node_modules/tape/lib/test.js:96:28)\n" +
				"  ...\n" +
				"\n" +
				"1..2\n# tests 2\n# pass  1\n# fail  1\n",
			want: []Failure{{Kind: FailureTest, Name: "adds negatives", Detail: []string{
				"operator: equal",
				"expected: -3",
				"actual:   3",
				"at: Test.<anonymous> (/w/test/sum.js:9:5)",
				"  Error: adds negatives",
				"      at Test.assert [as _assert] (/w/node_modules/tape/lib/test.js:228:54)",
				"      at Test.strictEqual (/w/node_modules/tape/lib/test.js:392:10)",
			}}},
		},
		{
			name: "node-tap's found, wanted and at, a long diff bounded",
			text: "TAP version 14\n" +
				"# Subtest: test/parse.js\n" +
				"    not ok 1 - parses a header\n" +
				"      ---\n" +
				"      message: should be equivalent\n" +
				"      found:\n" +
				"        name: x\n" +
				"        size: 1\n" +
				"      wanted:\n" +
				"        name: y\n" +
				"        a: 1\n        b: 2\n        c: 3\n        d: 4\n        e: 5\n        f: 6\n        g: 7\n        h: 8\n" +
				"      at:\n" +
				"        fileName: test/parse.js\n" +
				"        lineNumber: 12\n" +
				"      source: |\n" +
				"        t.same(parse(\"x\"), { name: \"y\" })\n" +
				"      ...\n" +
				"    1..1\n",
			want: []Failure{{Kind: FailureTest, Name: "parses a header", Detail: []string{
				"message: should be equivalent",
				"found:",
				"  name: x",
				"  size: 1",
				"wanted:",
				"  name: y",
				"  a: 1", "  b: 2", "  c: 3", "  d: 4", "  e: 5", "  f: 6", "  g: 7",
				"at:",
				"  fileName: test/parse.js",
				"  lineNumber: 12",
			}}},
		},
		{
			name: "a data race in a test",
			text: "=== RUN   TestPut\n" + "==================\n" +
				"WARNING: DATA RACE\n" +
				"Write at 0x00c0000a4018 by goroutine 9:\n" +
				"  flint/internal/cache.(*Cache).Put()\n" +
				"      /w/internal/cache/cache.go:41 +0x64\n" +
				"  flint/internal/cache.TestPut.func1()\n" +
				"      /w/internal/cache/cache_test.go:18 +0x3c\n" +
				"  testing.tRunner()\n" +
				"      /usr/local/go/src/testing/testing.go:1792 +0x1c8\n" +
				"\n" +
				"Previous read at 0x00c0000a4018 by goroutine 8:\n" +
				"  flint/internal/cache.(*Cache).Get()\n" +
				"      /w/internal/cache/cache.go:30 +0x48\n" +
				"  flint/internal/cache.TestPut()\n" +
				"      /w/internal/cache/cache_test.go:22 +0x90\n" +
				"\n" +
				"Goroutine 9 (running) created at:\n" +
				"  flint/internal/cache.TestPut()\n" +
				"      /w/internal/cache/cache_test.go:17 +0x84\n" +
				"==================\n" +
				"--- FAIL: TestPut (0.01s)\n" +
				"    testing.go:1490: race detected during execution of test\n" +
				"FAIL\n" +
				"FAIL\tflint/internal/cache\t0.03s\n",
			want: []Failure{{Kind: FailureTest, Name: "TestPut", Package: "flint/internal/cache", Detail: []string{
				"testing.go:1490: race detected during execution of test",
				"WARNING: DATA RACE",
				"Write at 0x00c0000a4018 by goroutine 9:",
				"  flint/internal/cache.(*Cache).Put()",
				"      /w/internal/cache/cache.go:41 +0x64",
				"  flint/internal/cache.TestPut.func1()",
				"      /w/internal/cache/cache_test.go:18 +0x3c",
				"",
				"Previous read at 0x00c0000a4018 by goroutine 8:",
				"  flint/internal/cache.(*Cache).Get()",
				"      /w/internal/cache/cache.go:30 +0x48",
				"  flint/internal/cache.TestPut()",
				"      /w/internal/cache/cache_test.go:22 +0x90",
			}}},
		},
		{
			name: "a data race outside a test",
			text: "==================\n" +
				"WARNING: DATA RACE\n" +
				"Write at 0x00c0000a4018 by goroutine 9:\n" +
				"  flint/internal/cache.(*Cache).Put()\n" +
				"      /w/internal/cache/cache.go:41 +0x64\n" +
				"  flint/internal/cache.TestPut.func1()\n" +
				"      /w/internal/cache/cache_test.go:18 +0x3c\n" +
				"  testing.tRunner()\n" +
				"      /usr/local/go/src/testing/testing.go:1792 +0x1c8\n" +
				"\n" +
				"Previous read at 0x00c0000a4018 by goroutine 8:\n" +
				"  flint/internal/cache.(*Cache).Get()\n" +
				"      /w/internal/cache/cache.go:30 +0x48\n" +
				"  flint/internal/cache.TestPut()\n" +
				"      /w/internal/cache/cache_test.go:22 +0x90\n" +
				"\n" +
				"Goroutine 9 (running) created at:\n" +
				"  flint/internal/cache.TestPut()\n" +
				"      /w/internal/cache/cache_test.go:17 +0x84\n" +
				"==================\n" +
				"FAIL\tflint/internal/cache\t0.03s\n",
			want: []Failure{{Kind: FailureRace, Name: "data race", Package: "flint/internal/cache", Detail: []string{
				"WARNING: DATA RACE",
				"Write at 0x00c0000a4018 by goroutine 9:",
				"  flint/internal/cache.(*Cache).Put()",
				"      /w/internal/cache/cache.go:41 +0x64",
				"  flint/internal/cache.TestPut.func1()",
				"      /w/internal/cache/cache_test.go:18 +0x3c",
				"",
				"Previous read at 0x00c0000a4018 by goroutine 8:",
				"  flint/internal/cache.(*Cache).Get()",
				"      /w/internal/cache/cache.go:30 +0x48",
				"  flint/internal/cache.TestPut()",
				"      /w/internal/cache/cache_test.go:22 +0x90",
			}}},
		},
		{
			name: "a failure printed twice is kept once with the longer detail",
			text: " FAIL  src/sum.test.js\n  ● sum › adds\n\n    Expected: 3\n\nSummary of all failing tests\n FAIL  src/sum.test.js\n  ● sum › adds\n\n    Expected: 3\n    Received: 4\n",
			want: []Failure{{Kind: FailureTest, Name: "sum › adds", Package: "src/sum.test.js", Detail: []string{"Expected: 3", "Received: 4"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Failures(tt.text)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Failures =\n%#v\nwant\n%#v", got, tt.want)
			}
		})
	}
}

func TestFailuresBounds(t *testing.T) {
	var many strings.Builder
	for i := range 60 {
		fmt.Fprintf(&many, "--- FAIL: Test%d (0.00s)\n    x_test.go:1: bad\n", i)
	}
	many.WriteString("FAIL\tflint/x\t0.1s\n")
	var long strings.Builder
	long.WriteString("--- FAIL: TestLong (0.00s)\n")
	for i := range 1000 {
		fmt.Fprintf(&long, "    line %d\n", i)
	}
	tests := []struct {
		name  string
		text  string
		count int
		lines int
		width int
	}{
		{"60 failures", many.String(), maxFailures, 1, 0},
		{"a 1000-line detail", long.String(), 1, maxDetailLines, 0},
		{"a 10 KB line", "--- FAIL: TestWide (0.00s)\n    " + strings.Repeat("é", 5000) + "\n", 1, 1, maxFailureLine},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Failures(tt.text)
			if len(got) != tt.count {
				t.Fatalf("%d failures, want %d", len(got), tt.count)
			}
			if len(got[0].Detail) != tt.lines {
				t.Errorf("%d detail lines, want %d", len(got[0].Detail), tt.lines)
			}
			if tt.width > 0 && (len(got[0].Detail[0]) > tt.width || len(got[0].Detail[0]) < tt.width-4 || !strings.HasPrefix(got[0].Detail[0], "é")) {
				t.Errorf("detail line of %d bytes", len(got[0].Detail[0]))
			}
		})
	}
}
