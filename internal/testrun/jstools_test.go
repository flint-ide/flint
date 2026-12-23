package testrun

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// privateCache keeps the programs a plan writes out of the real cache folder.
func privateCache(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	t.Setenv("LocalAppData", dir)
	return dir
}

// jsProject writes files (path to content) into a new folder.
func jsProject(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const (
	jestPackage   = `{"version":"30.1.0","bin":"./bin/jest.js"}`
	vitestPackage = `{"version":"3.2.4","bin":{"vitest":"./vitest.mjs"}}`
)

func TestScriptTool(t *testing.T) {
	pkg := packageJSON{Scripts: map[string]string{
		"unit": "tsc && jest --ci", "loop": "npm run loop", "e2e": "playwright test",
	}}
	for script, want := range map[string]*jsTool{
		"jest":                       {name: "jest"},
		"vitest run":                 {name: "vitest", args: []string{"run"}},
		"vitest --config 'a b.ts'":   {name: "vitest", args: []string{"--config", "a b.ts"}},
		"TZ=UTC jest -c \"x y\"":     {name: "jest", env: []string{"TZ=UTC"}, args: []string{"-c", "x y"}},
		"cross-env NODE_ENV=t jest":  {name: "jest", env: []string{"NODE_ENV=t"}},
		"npx --no-install jest":      {name: "jest"},
		"pnpm exec vitest":           {name: "vitest"},
		"yarn jest --ci":             {name: "jest", args: []string{"--ci"}},
		"node_modules/.bin/jest":     {name: "jest"},
		"tsc -p . && jest":           {name: "jest", before: "tsc -p ."},
		"jest && eslint .":           {name: "jest", after: true},
		"CI=1 npm run unit":          {name: "jest", env: []string{"CI=1"}, before: "tsc", args: []string{"--ci"}},
		"node node_modules/x/run.js": nil,
		"node --experimental-vm-modules --import tsx node_modules/jest/bin/jest.js -i": {
			name: "jest", nodeFlags: []string{"--experimental-vm-modules", "--import", "tsx"}, args: []string{"-i"},
		},
		"":                         nil,
		"mocha":                    nil,
		"react-scripts test":       nil,
		"jest && jest -c e2e.json": nil,
		"jest || true":             nil,
		"jest $ARGS":               nil,
		"jest \"$ARGS\"":           nil,
		"jest src/**/*.js":         nil,
		"jest 'open":               nil,
		"vitest bench":             nil,
		"npm run loop":             nil,
		"npm run e2e":              nil,
		"npm run missing":          nil,
	} {
		got, ok := pkg.scriptTool(script, 0)
		if ok != (want != nil) {
			t.Errorf("%q: found %v (%+v)", script, ok, got)
			continue
		}
		if want == nil {
			continue
		}
		if got.name != want.name || got.before != want.before || got.after != want.after ||
			strings.Join(got.env, "\n") != strings.Join(want.env, "\n") ||
			strings.Join(got.args, "\n") != strings.Join(want.args, "\n") ||
			strings.Join(got.nodeFlags, "\n") != strings.Join(want.nodeFlags, "\n") {
			t.Errorf("%q: %+v, want %+v", script, got, *want)
		}
	}
}

func TestFindJSTool(t *testing.T) {
	root := jsProject(t, map[string]string{
		"package.json":                                `{"scripts":{"test":"vitest run"}}`,
		"node_modules/vitest/package.json":            vitestPackage,
		"packages/a/package.json":                     `{}`,
		"packages/a/a.test.ts":                        "import { it } from 'vitest'",
		"packages/a/n.test.ts":                        "import { it } from 'node:test'",
		"packages/dep/package.json":                   `{"devDependencies":{"vitest":"^3"}}`,
		"packages/both/package.json":                  `{"devDependencies":{"vitest":"^3","jest":"^30"}}`,
		"packages/placeholder/package.json":           `{"scripts":{"test":"echo \"Error: no test specified\" && exit 1"},"devDependencies":{"vitest":"^3"}}`,
		"packages/none/package.json":                  `{"scripts":{"test":"jest"}}`,
		"packages/old/package.json":                   `{"scripts":{"test":"jest"}}`,
		"packages/old/node_modules/jest/package.json": `{"version":"26.6.3","bin":"./bin/jest.js"}`,
		"store/jest/package.json":                     jestPackage,
		"packages/linked/package.json":                `{"scripts":{"test":"jest"}}`,
	})
	if err := os.MkdirAll(filepath.Join(root, "packages/linked/node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "store/jest"), filepath.Join(root, "packages/linked/node_modules/jest")); err != nil {
		t.Skip(err)
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ dir, file, name, cwd, pkg string }{
		{".", "", "vitest", ".", "node_modules/vitest"},
		{"packages/a", "packages/a/a.test.ts", "vitest", ".", "node_modules/vitest"},
		{"packages/a", "packages/a/n.test.ts", "", "", ""},
		{"packages/a", "", "", "", ""}, // all tests of a package aren't the whole repository's
		{"packages/dep", "", "vitest", "packages/dep", "node_modules/vitest"},
		{"packages/placeholder", "", "vitest", "packages/placeholder", "node_modules/vitest"},
		{"packages/both", "", "", "", ""},
		{"packages/none", "", "", "", ""}, // not installed
		{"packages/old", "", "", "", ""},
		{"packages/linked", "", "jest", "packages/linked", "store/jest"},
	} {
		file := c.file
		if file != "" {
			file = filepath.Join(root, file)
		}
		got, ok := findJSTool(filepath.Join(root, c.dir), file)
		if ok != (c.name != "") {
			t.Errorf("%s %s: found %v (%+v)", c.dir, c.file, ok, got)
			continue
		}
		if ok && (got.name != c.name || got.cwd != filepath.Join(root, c.cwd) || got.dir != filepath.Join(real, c.pkg)) {
			t.Errorf("%s: %+v", c.dir, got)
		}
	}
}

func TestPlanJSTool(t *testing.T) {
	cache := privateCache(t)
	root := jsProject(t, map[string]string{
		"package.json":                   `{"scripts":{"test":"tsc && TZ=UTC jest --ci"}}`,
		"node_modules/jest/package.json": jestPackage,
		"src/a.test.js":                  "describe('cart', () => {\n  it('costs $5?', () => {})\n})\n",
		"src/b.test.js":                  "",
		"after/package.json":             `{"scripts":{"test":"jest && eslint ."}}`,
	})
	file, other := filepath.Join(root, "src/a.test.js"), filepath.Join(root, "src/b.test.js")
	spec := func(p Plan) (jsRun, []string) {
		t.Helper()
		step := p.Steps[len(p.Steps)-1]
		var run jsRun
		var rest []string
		for _, kv := range step.Env {
			if v, ok := strings.CutPrefix(kv, "FLINT_TEST_RUN="); ok {
				if err := json.Unmarshal([]byte(v), &run); err != nil {
					t.Fatal(err)
				}
			} else {
				rest = append(rest, kv)
			}
		}
		if step.Program != "node" || !strings.HasPrefix(step.Args[len(step.Args)-1], cache) {
			t.Errorf("step runs %s %v", step.Program, step.Args)
		}
		return run, rest
	}
	plan := func(req Request) Plan {
		t.Helper()
		req.Lang = LangJS
		if req.Dirs == nil {
			req.Dirs = []string{root}
		}
		p, err := PlanRun(req)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}

	p := plan(Request{})
	run, env := spec(p)
	if p.Format != FormatJSTool || len(p.Steps) != 2 || p.Steps[0].Label != "tsc" || p.Steps[1].Label != "jest --ci" ||
		!reflect.DeepEqual(env, []string{"TZ=UTC"}) || !reflect.DeepEqual(run.Args, []string{"--ci"}) || !run.Report || len(run.Files) != 0 || run.Name != "" {
		t.Errorf("whole package: %+v, run %+v, env %v", p, run, env)
	}

	// One test of a file: only the file runs, without what the script does first.
	p = plan(Request{File: file, Tests: []string{"cart costs $5?"}})
	run, _ = spec(p)
	if len(p.Steps) != 1 || p.Title != "cart costs $5?" || p.Steps[0].Label != "jest --ci src/a.test.js -t 'cart costs $5?'" ||
		len(run.Files) != 1 || run.Name != `^ ?(?:cart(?: >)? costs(?: >)? \$5\?)$` {
		t.Errorf("one test: %+v, run %+v", p, run)
	}

	p = plan(Request{Files: []string{file, other}})
	if run, _ = spec(p); p.Title != "2 test files" || len(run.Files) != 2 {
		t.Errorf("files: %+v, run %+v", p, run)
	}

	debug, err := PlanJSDebug(Request{Lang: LangJS, Dirs: []string{root}, File: file, Tests: []string{"cart"}})
	if err != nil {
		t.Fatal(err)
	}
	if run, _ = spec(debug); !run.Debug || run.Report || len(debug.Steps) != 1 {
		t.Errorf("debug: %+v, run %+v", debug, run)
	}

	// What follows the runner can't be run after it: the script runs as it is.
	if p = plan(Request{Dirs: []string{filepath.Join(root, "after")}}); p.Format != FormatPlain || p.Steps[0].Label != "jest && eslint ." {
		t.Errorf("script with more after jest: %+v", p)
	}
}

func TestJSToolPattern(t *testing.T) {
	root := jsProject(t, map[string]string{"a.test.js": "describe('cart', () => {\n  it('adds', () => {})\n  it('adds (a|b) [x]', () => {})\n})\n"})
	files := []string{filepath.Join(root, "a.test.js")}
	for _, c := range []struct {
		tests     []string
		matches   []string
		unmatched []string
	}{
		{[]string{"cart adds"}, []string{"cart adds", " cart adds", "cart > adds"}, []string{"cart adds twice", "my cart adds", "cart"}},
		{[]string{"cart adds (a|b) [x]"}, []string{"cart adds (a|b) [x]"}, []string{"cart adds a"}},
		{[]string{"cart"}, []string{"cart adds", "cart > adds", "cart"}, []string{"cartoon", "a cart"}},
		{[]string{"cart adds", "made at run time"}, []string{"cart adds", "made at run time", "made at run time too"}, []string{"cart adds twice"}},
	} {
		re := regexp.MustCompile(jsToolPattern(c.tests, files))
		for _, name := range c.matches {
			if !re.MatchString(name) {
				t.Errorf("%v: %s doesn't match %q", c.tests, re, name)
			}
		}
		for _, name := range c.unmatched {
			if re.MatchString(name) {
				t.Errorf("%v: %s matches %q", c.tests, re, name)
			}
		}
	}
	if got := jsToolPattern(nil, files); got != "" {
		t.Errorf("no tests: %q", got)
	}
}
