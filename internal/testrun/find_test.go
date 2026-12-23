package testrun

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const findGo = "package a\n\nfunc TestLimit(t *testing.T) {\n\tt.Run(\"over 100\", func(t *testing.T) {})\n}\n\nfunc helper() {}\n\nfunc Test_under_score(t *testing.T) {}\n"

const findJS = `describe('limits', () => {
  it('over 100', () => {
    expect(1).toBe(1)
  })
  it('never over 100', () => {})
})
`

const findPy = `import pytest

LIMIT = 100


@pytest.mark.parametrize("n", [
    1,
    2,
])
def test_limit(n):
    def test_inner():
        pass
    assert n


def helper():
    pass


class TestLimits:
    def setup_method(self):
        pass

    async def test_over(self):
        pass

    @pytest.mark.slow
    def test_under(self):
        pass


def test_last():
    pass
`

func TestTestsIn(t *testing.T) {
	for _, c := range []struct {
		path, content string
		want          []string
	}{
		{"a_test.go", findGo, []string{"TestLimit", "Test_under_score"}},
		{"a.test.ts", findJS, []string{"limits over 100", "limits never over 100"}},
		{"test_a.py", findPy, []string{"test_limit", "TestLimits::test_over", "TestLimits::test_under", "test_last"}},
		{"conftest.py", findPy, nil},
		{"a.go", findGo, nil},
	} {
		var got []string
		for _, tt := range TestsIn(c.path, c.content) {
			got = append(got, tt.Name)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.path, got, c.want)
		}
	}
	text := func(path, content string, i int) string { return TestsIn(path, content)[i].Text }
	if got := text("a_test.go", findGo, 0); !strings.Contains(got, "over 100") || strings.Contains(got, "helper") {
		t.Errorf("Go text: %q", got)
	}
	if got := text("a.test.ts", findJS, 0); !strings.Contains(got, "toBe(1)") || strings.Contains(got, "never") {
		t.Errorf("JavaScript text: %q", got)
	}
	if got := text("test_a.py", findPy, 0); !strings.Contains(got, "parametrize") || !strings.Contains(got, "assert n") || strings.Contains(got, "helper") {
		t.Errorf("Python text: %q", got)
	}
	if got := text("test_a.py", findPy, 2); !strings.HasPrefix(got, "@pytest.mark.slow") || strings.Contains(got, "test_last") {
		t.Errorf("Python method: %q", got)
	}
}

func TestCalled(t *testing.T) {
	for _, c := range []struct {
		path, content, name string
		run, full           string // "": not found
	}{
		{"a_test.go", findGo, "TestLimit", "TestLimit", "TestLimit"},
		{"a_test.go", findGo, "TestLimit/over 100", "TestLimit/over_100", "TestLimit/over 100"},
		{"a_test.go", findGo, "TestLimit/from a table", "TestLimit/from_a_table", "TestLimit/from a table"},
		{"a_test.go", findGo, "TestLimit > over 100", "TestLimit", "TestLimit > over 100"},
		{"a_test.go", findGo, "Limit", "", ""},
		{"a_test.go", findGo, "TestLimits", "", ""},
		{"a.test.ts", findJS, "limits > over 100", "limits over 100", "limits over 100"},
		{"a.test.ts", findJS, "over 100", "limits over 100", "limits over 100"},
		{"a.test.ts", findJS, "100", "", ""},
		{"a.test.ts", findJS, "limits", "", ""},
		{"test_a.py", findPy, "TestLimits::test_over", "TestLimits::test_over", "TestLimits::test_over"},
		{"test_a.py", findPy, "test_over", "TestLimits::test_over", "TestLimits::test_over"},
		{"test_a.py", findPy, "test_limit[1]", "test_limit[1]", "test_limit[1]"},
		{"test_a.py", findPy, "test_inner", "", ""},
	} {
		var run, full string
		for _, tt := range TestsIn(c.path, c.content) {
			if got, ok := tt.Called(FileLang(c.path), c.name); ok {
				run, full = run+got.Run, full+got.Name
			}
		}
		if run != c.run || full != c.full {
			t.Errorf("%s %q: %q %q, want %q %q", c.path, c.name, run, full, c.run, c.full)
		}
	}
}

func TestIsAndInside(t *testing.T) {
	test := func(path, content, name string) Test {
		t.Helper()
		for _, tt := range TestsIn(path, content) {
			if got, ok := tt.Called(FileLang(path), name); ok {
				return got
			}
		}
		t.Fatalf("no %s", name)
		return Test{}
	}
	sub := test("a_test.go", findGo, "TestLimit/over 100")
	js := test("a.test.ts", findJS, "over 100")
	all := test("test_a.py", findPy, "test_limit")
	one := test("test_a.py", findPy, "test_limit[1]")
	for _, c := range []struct {
		test       Test
		kind, name string
		is, inside bool
	}{
		{sub, KindTest, "TestLimit/over_100", true, false},
		{sub, KindTest, "TestLimit", false, true},
		{sub, KindPackage, "", false, false},
		{sub, KindTest, "TestLimi", false, false},
		{js, KindTest, "limits over 100", true, false},
		{js, KindTest, "other over 100", false, false},
		{js, KindSuite, "limits", false, true},
		{all, KindTest, "tests/test_a.py::test_limit[1]", true, false},
		{all, KindTest, "tests/test_a.py::test_limit", true, false},
		{one, KindTest, "tests/test_a.py::test_limit[1]", true, false},
		{one, KindTest, "tests/test_a.py::test_limit[2]", false, false},
	} {
		n := Node{Kind: c.kind, Test: c.name}
		if c.test.Is(n) != c.is || c.test.Inside(n) != c.inside {
			t.Errorf("%s and %q: is %v, inside %v", c.test.Name, c.name, c.test.Is(n), c.test.Inside(n))
		}
	}
}

func TestNameFile(t *testing.T) {
	for name, want := range map[string][2]string{
		"tests/test_a.py::TestA::test_b":    {"tests/test_a.py", "TestA::test_b"},
		"src/a.test.ts > limits > over 100": {"src/a.test.ts", "limits > over 100"},
		"limits > over 100":                 {"", "limits > over 100"},
		"TestA/b":                           {"", "TestA/b"},
	} {
		if file, rest := NameFile(name); file != want[0] || rest != want[1] {
			t.Errorf("%s: %q %q", name, file, rest)
		}
	}
}

func TestPlanCopy(t *testing.T) {
	work, copied := t.TempDir(), t.TempDir()
	for _, root := range []string{work, copied} {
		writeFiles(t, root, map[string]string{"go.mod": "module x\n", "a/a_test.go": findGo})
	}
	plan, err := PlanCopy(Request{Lang: LangGo, Dirs: []string{filepath.Join(work, "a")}, Tests: []string{"TestLimit"}}, work, copied, Tools{})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"test", "-json", "-count=1", "-vet=off", "-run", "^TestLimit$", "./a"}; plan.Cwd != copied || !slices.Equal(plan.Steps[0].Args, want) {
		t.Errorf("in %s: %q", plan.Cwd, plan.Steps[0].Args)
	}
	if _, err := PlanCopy(Request{Lang: LangGo, Dirs: []string{filepath.Dir(work)}}, work, copied, Tools{}); err == nil {
		t.Error("a folder outside the worktree")
	}
	// The project must be in the copy, not in a folder above it.
	above := t.TempDir()
	writeFiles(t, above, map[string]string{"go.mod": "module above\n", "copy/a/a_test.go": findGo})
	if _, err := PlanCopy(Request{Lang: LangGo, Dirs: []string{filepath.Join(work, "a")}}, work, filepath.Join(above, "copy"), Tools{}); err == nil {
		t.Error("a project above the copy")
	}
}
