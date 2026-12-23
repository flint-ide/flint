package testcheck

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"flint/internal/git"
	"flint/internal/testrun"
)

// repo is a repository whose branch "task" changed the files of now from
// those of before; "" deletes a file. The last change stays uncommitted.
func repo(t *testing.T, before, now map[string]string) *git.Repo {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	write(t, root, before)
	run("add", "-A")
	run("commit", "-q", "-m", "before")
	run("checkout", "-q", "-b", "task")
	write(t, root, now)
	r, err := git.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if text == "" {
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func checkOf(t *testing.T, r *git.Repo, test string, change func(*Job)) Report {
	t.Helper()
	job := Job{Repo: r, Base: "refs/heads/main", Checkout: r.Root, Test: test, Place: realTemp(t)}
	if change != nil {
		change(&job)
	}
	rep, err := Check(context.Background(), job)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func realTemp(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

const (
	goMod    = "module example.com/m\n\ngo 1.22\n"
	limitWas = "package m\n\nfunc Limit(n int) int { return n }\n"
	limitNow = "package m\n\nfunc Limit(n int) int { return min(n, Max()) }\n"
	maxNow   = "package m\n\nfunc Max() int { return 100 }\n"
)

func goTest(body string) string {
	return "package m\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nvar _ = os.Args\n\n" + body
}

func TestGoVerdicts(t *testing.T) {
	flag := filepath.Join(t.TempDir(), "ran")
	quoted, _ := json.Marshal(flag)
	r := repo(t, map[string]string{"go.mod": goMod, "limit.go": limitWas, "README.md": "a\n", "old/old.go": "package old\n\nfunc Old() int { return 1 }\n"},
		map[string]string{
			"limit.go": limitNow, "max.go": maxNow, "README.md": "b\n", "old/old.go": "",
			"testdata/want.txt": "100",
			"limit_test.go": goTest(`func TestFails(t *testing.T) {
	want, err := os.ReadFile("testdata/want.txt")
	if err != nil {
		t.Skip(err)
	}
	if got := Limit(200); string(want) != "100" || got != 100 {
		t.Errorf("got %d in %s", got, os.Getenv("PWD"))
	}
}

func TestPasses(t *testing.T) { Limit(1) }

func TestTable(t *testing.T) {
	for name, n := range map[string]int{"small one": 1, "large one": 500} {
		t.Run(name, func(t *testing.T) {
			if Limit(n) > 100 {
				t.Error("over")
			}
		})
	}
}

func TestSkipped(t *testing.T) { t.Skip("later") }

func TestNeverPasses(t *testing.T) { t.Fatal("no") }

func TestFlaky(t *testing.T) {
	if _, err := os.Stat(` + string(quoted) + `); err != nil {
		os.WriteFile(` + string(quoted) + `, nil, 0o600)
		t.Fatal("the first time")
	}
}

func TestPanics(t *testing.T) {
	t.Run("deep", func(t *testing.T) { panic("no") })
}
`),
			"sub/broken_test.go": "package sub\n\nimport (\n\t\"testing\"\n\n\t\"example.com/m\"\n)\n\nfunc TestBroken(t *testing.T) { m.Max() }\n",
		})
	for _, c := range []struct{ test, verdict, why, output string }{
		{"TestFails", Fails, "", "got 200"},
		{"TestPasses", Passes, "", ""},
		{"TestTable/large one", Fails, "", "over"},
		{"TestTable/small one", Passes, "", ""},
		{"TestTable/another", Unknown, "the test did not run, with the change", ""},
		{"TestBroken", Broken, "", "undefined: m.Max"},
		{"TestSkipped", Unknown, "the test was skipped, with the change", "later"},
		{"TestNeverPasses", Unknown, "it also fails with the change", "no"},
		{"TestPanics/deep", Unknown, "it also fails with the change", ""},
		{"TestFlaky", Unknown, "flaky", "the first time"},
		{"TestNothing", Unknown, "no Go, jest", ""},
	} {
		rep := checkOf(t, r, c.test, nil)
		if len(rep.Results) != 1 {
			t.Errorf("%s: %+v", c.test, rep)
			continue
		}
		got := rep.Results[0]
		if got.Verdict != c.verdict || !strings.Contains(got.Why, c.why) || (c.why == "") != (got.Why == "") || !strings.Contains(got.Output, c.output) || got.Test != c.test {
			t.Errorf("%s: %+v", c.test, got)
		}
		if strings.Contains(got.Output, "/tree") {
			t.Errorf("%s shows the copy's path: %s", c.test, got.Output)
		}
		if c.verdict != Unknown && (got.BackCount != 4 || !slices.Equal(got.Back, []string{"README.md", "limit.go", "max.go", "old/old.go"})) {
			t.Errorf("%s: put back %d: %q", c.test, got.BackCount, got.Back)
		}
	}
	// The work tree is as it was.
	if text, err := os.ReadFile(filepath.Join(r.Root, "limit.go")); err != nil || string(text) != limitNow {
		t.Errorf("limit.go is %q, %v", text, err)
	}
	if _, err := os.Stat(filepath.Join(r.Root, "old/old.go")); err == nil {
		t.Error("a deleted file is back in the work tree")
	}
}

func TestChangedTests(t *testing.T) {
	kept := "func TestKept(t *testing.T) { Limit(1) }\n"
	r := repo(t, map[string]string{"go.mod": goMod, "limit.go": limitWas, "limit_test.go": goTest(kept + "\nfunc TestEdited(t *testing.T) {}\n")},
		map[string]string{
			"limit.go":      limitNow,
			"max.go":        maxNow,
			"limit_test.go": goTest(kept + "\nfunc TestEdited(t *testing.T) { Limit(2) }\n\nfunc TestNew(t *testing.T) {\n\tif Limit(101) != 100 {\n\t\tt.Error(\"over\")\n\t}\n}\n"),
		})
	got := map[string]string{}
	rep := checkOf(t, r, "", nil)
	for _, res := range rep.Results {
		got[res.Test] = res.Verdict
	}
	if len(got) != 2 || got["TestEdited"] != Passes || got["TestNew"] != Fails || rep.Left != 0 || rep.Why != "" {
		t.Errorf("%+v", rep)
	}
}

func TestNothingToPutBack(t *testing.T) {
	r := repo(t, map[string]string{"go.mod": goMod, "limit.go": limitWas},
		map[string]string{"limit_test.go": goTest("func TestLimit(t *testing.T) { Limit(1) }\n"), "README.md": "new\n"})
	if rep := checkOf(t, r, "TestLimit", nil); rep.Results[0].Verdict != Unknown || !strings.Contains(rep.Results[0].Why, "no code besides tests") {
		t.Errorf("%+v", rep)
	}
	if rep := checkOf(t, r, "", nil); len(rep.Results) != 0 || !strings.Contains(rep.Why, "no code besides tests") {
		t.Errorf("%+v", rep)
	}
}

func TestSameNameTwice(t *testing.T) {
	one := func(pkg string) string {
		return "package " + pkg + "\n\nimport \"testing\"\n\nfunc TestLimit(t *testing.T) {}\n"
	}
	r := repo(t, map[string]string{"go.mod": goMod, "a/a_test.go": one("a"), "b/b_test.go": one("b")}, map[string]string{"c.go": "package m\n"})
	rep := checkOf(t, r, "TestLimit", nil)
	if rep.Results[0].Verdict != Unknown || !strings.Contains(rep.Results[0].Why, "a/a_test.go, b/b_test.go") {
		t.Errorf("%+v", rep)
	}
	// The one the task changed is meant.
	write(t, r.Root, map[string]string{"b/b_test.go": one("b") + "\nvar _ = 1\n"})
	if rep := checkOf(t, r, "TestLimit", nil); rep.Results[0].Verdict != Passes || rep.Results[0].File != "b/b_test.go" {
		t.Errorf("%+v", rep)
	}
}

func TestTimeLimitCancelAndRefusal(t *testing.T) {
	r := repo(t, map[string]string{"go.mod": goMod, "limit.go": limitWas}, map[string]string{
		"limit.go": limitNow, "max.go": maxNow,
		"limit_test.go": "package m\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestSlow(t *testing.T) { time.Sleep(time.Hour) }\n",
	})
	rep := checkOf(t, r, "TestSlow", func(j *Job) { j.RunTime = 3 * time.Second })
	if got := rep.Results[0]; got.Verdict != Unknown || !strings.Contains(got.Why, "did not end within 3 seconds, with the change") {
		t.Errorf("%+v", got)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := Check(ctx, Job{Repo: r, Base: "refs/heads/main", Test: "TestSlow", Place: realTemp(t)}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a cancelled check: %v", err)
	}

	no := errors.New("no sandbox here")
	_, err := Check(context.Background(), Job{Repo: r, Base: "refs/heads/main", Test: "TestSlow", Place: realTemp(t), Confine: func(*testrun.Plan) error { return no }})
	if err == nil || err.Error() != no.Error() {
		t.Errorf("a refused check: %v", err)
	}
}

func TestNodeTest(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no node")
	}
	head := "const { describe, it } = require('node:test')\nconst assert = require('node:assert')\nconst { price } = require('acme')\n"
	r := repo(t, map[string]string{".gitignore": "node_modules\n", "package.json": `{"scripts":{"test":"node --test"}}`, "limit.js": "exports.limit = (n) => n\n"},
		map[string]string{
			"limit.js":      "const { max } = require('./max.js')\nexports.limit = (n) => Math.min(n, max)\n",
			"max.js":        "exports.max = 100\n",
			"limit.test.js": head + "const { limit } = require('./limit.js')\ndescribe('limit', () => {\n  it('over 100', () => { assert.equal(limit(200), 100) })\n  it('small', () => { assert.equal(limit(price), price) })\n})\n",
			"max.test.js":   head + "const { max } = require('./max.js')\nit('max', () => { assert.equal(max, 100) })\n",
		})
	write(t, r.Root, map[string]string{"node_modules/acme/package.json": `{"main":"index.js"}`, "node_modules/acme/index.js": "exports.price = 7\n"})
	for test, want := range map[string]string{"limit > over 100": Fails, "limit > small": Passes, "max": Broken} {
		if got := checkOf(t, r, test, nil).Results[0]; got.Verdict != want {
			t.Errorf("%s: %+v, want %s", test, got, want)
		}
	}
}

func TestPytest(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	private := t.TempDir() // the runner's helper goes to the user's cache folder
	for _, name := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(name, private)
	}
	if exec.Command(python, "-c", "import pytest").Run() != nil {
		t.Skip("no pytest")
	}
	r := repo(t, map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\n", "src/shop/__init__.py": "x = 1\n", "src/shop/limit.py": "def limit(n):\n    return n\n"},
		map[string]string{
			"src/shop/limit.py":   "from shop.top import TOP\n\n\ndef limit(n):\n    return min(n, TOP)\n",
			"src/shop/top.py":     "TOP = 100\n",
			"tests/test_limit.py": "import pytest\nfrom shop.limit import limit\n\n\nclass TestLimit:\n    @pytest.mark.parametrize('n', [1, 200])\n    def test_over(self, n):\n        assert limit(n) <= 100\n\n    def test_small(self):\n        assert limit(1) == 1\n",
			"tests/test_top.py":   "from shop.top import TOP\n\n\ndef test_top():\n    assert TOP == 100\n",
		})
	of := func(root string) func(*Job) {
		return func(j *Job) {
			j.Python = func(dir string) (string, error) {
				if dir != root {
					t.Errorf("asked for the interpreter of %s", dir)
				}
				return python, nil
			}
		}
	}
	for test, want := range map[string]string{"TestLimit::test_over": Fails, "test_over[1]": Passes, "tests/test_limit.py::TestLimit::test_small": Passes, "test_top": Broken} {
		if got := checkOf(t, r, test, of(r.Root)).Results[0]; got.Verdict != want {
			t.Errorf("%s: %+v, want %s", test, got, want)
		}
	}
	// The code of another checkout says nothing about this one.
	other := t.TempDir()
	write(t, other, map[string]string{"src/shop/__init__.py": "x = 1\n", "src/shop/limit.py": "def limit(n):\n    return n\n"})
	write(t, r.Root, map[string]string{"tests/conftest.py": "import sys\nsys.path.insert(0, '" + filepath.Join(other, "src") + "')\n"})
	if got := checkOf(t, r, "test_small", of(r.Root)).Results[0]; got.Verdict != Unknown || !strings.Contains(got.Why, "somewhere else") {
		t.Errorf("another checkout: %+v", got)
	}
}
