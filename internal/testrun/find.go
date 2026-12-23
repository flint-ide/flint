package testrun

import (
	"cmp"
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Finding a test in the sources by the name its runner gives it, and running
// it in a copy of the work tree it was found in (internal/testcheck).

// Test is one test of a test file.
type Test struct {
	// Name is the test's full name as the runner reports it, Run what a
	// Request selects it by.
	Name string
	Run  string
	// Text is its source, to tell whether a change touched it.
	Text string
	// parts are its suites and its own name.
	parts []string
	// params: Run names one set of a pytest test's parameters.
	params bool
}

// FileLang is the language of a test file Flint finds tests in: Lang, and
// LangPy for pytest's.
func FileLang(path string) string {
	if isPyTest(path) && filepath.Base(path) != "conftest.py" {
		return LangPy
	}
	return Lang(path)
}

// TestsIn are the tests of a test file, by a line scan as Marks: a name the
// code computes is not found.
func TestsIn(path, content string) []Test {
	switch FileLang(path) {
	case LangGo:
		return goTests(content)
	case LangJS:
		return jsTests(content)
	case LangPy:
		return pyTests(content)
	}
	return nil
}

func goTests(content string) []Test {
	var out []Test
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		m := goTestFn.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		end := i + 1
		for end < len(lines) && !strings.HasPrefix(lines[end], "func ") {
			end++
		}
		out = append(out, Test{Name: m[1], Run: m[1], parts: m[1:2], Text: strings.TrimSpace(strings.Join(lines[i:end], "\n"))})
	}
	return out
}

func jsTests(content string) []Test {
	marks, parts := jsScan(content)
	lines := strings.Split(content, "\n")
	var out []Test
	for i, m := range marks {
		if m.Kind != MarkTest {
			continue
		}
		end := len(lines)
		if i+1 < len(marks) {
			end = marks[i+1].Line - 1
		}
		out = append(out, Test{Name: m.Name, Run: m.Name, parts: parts[i], Text: strings.TrimSpace(strings.Join(lines[m.Line-1:end], "\n"))})
	}
	return out
}

var (
	pyDef   = regexp.MustCompile(`^(\s*)(?:async\s+)?def\s+(\w+)\s*\(`)
	pyClass = regexp.MustCompile(`^(\s*)class\s+(\w+)`)
)

// pyTests finds pytest's functions and methods. A test's text starts with its
// decorators: they hold its parameters.
func pyTests(content string) []Test {
	var out []Test
	var classes []scope
	lines := strings.Split(content, "\n")
	start, body := 0, -1 // the first line that belongs to what comes next, and the indentation of the function a line may be in
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		indent := indentOf(line)
		if body >= 0 && indent > body {
			continue
		}
		if body >= 0 {
			start, body = i, -1
		}
		if m := pyClass.FindStringSubmatch(line); m != nil {
			classes = enter(classes, indent, m[2])
			start = i + 1
			continue
		}
		m := pyDef.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		from := start
		body = indent
		if !strings.HasPrefix(m[2], "test") {
			continue
		}
		end := i + 1
		for end < len(lines) && (strings.TrimSpace(lines[end]) == "" || indentOf(lines[end]) > indent) {
			end++
		}
		path := enter(classes, indent, m[2])
		name := join(path, "::")
		out = append(out, Test{Name: name, Run: name, parts: names(path), Text: strings.TrimSpace(strings.Join(lines[from:end], "\n"))})
	}
	return out
}

// NameFile splits the test file a name may start with off it, as pytest and
// vitest print it ("tests/test_a.py::test_b", "a.test.ts > adds").
func NameFile(name string) (file, rest string) {
	for _, sep := range []string{"::", " > ", " › "} {
		if first, after, ok := strings.Cut(name, sep); ok && FileLang(first) != "" {
			return filepath.ToSlash(strings.TrimSpace(first)), after
		}
	}
	return "", name
}

// Called is the test when name (without its file: NameFile) is its name, as
// Named matches them: how the parts are joined does not matter, and the outer
// ones may be missing. A Go name must be whole, and may be that of a subtest
// the scan does not see.
func (t Test) Called(lang, name string) (Test, bool) {
	name = strings.TrimSpace(name)
	want := plainName(name)
	switch lang {
	case LangGo:
		own := plainName(t.Name)
		if want == own {
			return t, true
		}
		if !strings.HasPrefix(want, own+" ") {
			return Test{}, false
		}
		if sub, ok := strings.CutPrefix(name, t.Name+"/"); ok {
			t.Run = t.Name + "/" + goSubtestName(sub)
		}
		t.Name = name
		return t, true
	case LangPy:
		if base, params, ok := strings.Cut(name, "["); ok {
			t.params = true
			t.Run += "[" + params
			want = plainName(base)
		}
	}
	for i := range t.parts {
		if plainName(strings.Join(t.parts[i:], " ")) == want {
			if t.params {
				t.Name = t.Run
			}
			return t, true
		}
	}
	return Test{}, false
}

// Is reports whether n is a result of the test.
func (t Test) Is(n Node) bool {
	if n.Kind != KindTest {
		return false
	}
	return t.plain(n) == plainName(t.Name)
}

// Inside reports whether n is a suite or a test around the test.
func (t Test) Inside(n Node) bool {
	outer := t.plain(n)
	return n.Kind != KindPackage && outer != "" && strings.HasPrefix(plainName(t.Name), outer+" ")
}

// plain is the name of n to compare with the test's: pytest's starts with the
// file and ends with the parameters.
func (t Test) plain(n Node) string {
	name := n.Test
	if file, rest, ok := strings.Cut(name, "::"); ok && strings.HasSuffix(file, ".py") {
		name = rest
		if !t.params {
			name, _, _ = strings.Cut(name, "[")
		}
	}
	return plainName(name)
}

// PyElsewhere is the exit code of a PlanCopy run of pytest whose tests
// imported a file of req.Related from outside the copy: an installed one.
const PyElsewhere = 86

// PlanCopy plans req, whose paths are in worktree, in the copy of worktree at
// copied. The same request gives the same plan for any copy at that path. It
// always runs the tests: Go's cache of results is left out, and so is vet,
// which is no test. For Python, Related are the changed files that must not
// come from elsewhere (PyElsewhere).
func PlanCopy(req Request, worktree, copied string, tools Tools) (Plan, error) {
	if len(req.Dirs) == 0 {
		return Plan{}, errors.New("no test directory given")
	}
	in := func(p string) (string, error) {
		rel, err := filepath.Rel(worktree, p)
		if err != nil || !filepath.IsLocal(rel) {
			return "", errors.New("the test is outside the worktree")
		}
		return filepath.Join(copied, rel), nil
	}
	work := req
	moved := func(list []string) ([]string, error) {
		out := make([]string, len(list))
		for i, p := range list {
			var err error
			if out[i], err = in(p); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	var errs [4]error
	req.Dirs, errs[0] = moved(req.Dirs)
	req.Files, errs[1] = moved(req.Files)
	req.Related, errs[2] = moved(req.Related)
	if req.File != "" {
		req.File, errs[3] = in(req.File)
	}
	if err := cmp.Or(errs[:]...); err != nil {
		return Plan{}, err
	}
	var plan Plan
	var err error
	if req.Lang == LangPy {
		plan, err = copiedPytest(req, work, in, tools)
	} else {
		plan, err = PlanRun(req)
	}
	if err != nil {
		return Plan{}, err
	}
	if !within(plan.Root, copied) {
		return Plan{}, errors.New("the test's project is not in the repository")
	}
	if req.Lang == LangGo {
		plan = plan.withGoFlags("-count=1", "-vet=off")
	}
	return plan, nil
}

// copiedPytest: the project's folder and its interpreter are those of the work
// tree, which has the .git and the virtualenv the copy has not. The copy's own
// code comes first on the path, before what is installed.
func copiedPytest(req, work Request, in func(string) (string, error), tools Tools) (Plan, error) {
	root := pyRoot(work.Dirs[0])
	copied, err := in(root)
	if err != nil {
		return Plan{}, errors.New("the test's project is not in the repository")
	}
	req.root = copied
	if req.File != "" {
		rel, err := filepath.Rel(copied, req.File)
		if err != nil {
			return Plan{}, err
		}
		req.Tests = slices.Clone(req.Tests)
		for i, t := range req.Tests {
			req.Tests[i] = rel + "::" + t
		}
	}
	find := tools.Python
	if find != nil {
		tools.Python = func(string) (string, error) { return find(root) }
	}
	plan, err := planPytest(req, "", tools)
	if err != nil {
		return Plan{}, err
	}
	plan.Env = append(plan.Env, "PYTHONPATH="+strings.Join([]string{copied, filepath.Join(copied, "src")}, string(filepath.ListSeparator)))
	return plan, nil
}
