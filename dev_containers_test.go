package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"flint/internal/devcontainer"
	"flint/internal/devcontainer/devcontainertest"
	"flint/internal/feature"
	"flint/internal/lsp"
	"flint/internal/runconfig"
	"flint/internal/runner"
	"flint/internal/testrun"
)

// containerFixture is an open Go project whose (fake) dev container runs.
type containerFixture struct {
	t    *testing.T
	app  *App
	fake *devcontainertest.Fake
	c    *devcontainer.Container
	root string

	mu     sync.Mutex
	out    map[string]string
	tests  map[string][]testrun.Node
	exits  map[string]runner.Result
	adopts []RunAdopt
}

func newContainerFixture(t *testing.T) *containerFixture {
	t.Helper()
	root := t.TempDir()
	for name, text := range map[string]string{
		".devcontainer.json": `{"image":"x"}`,
		"go.mod":             "module example.com/m\n\ngo 1.22\n",
		"a.go":               "package a\n\nfunc A() int {\n\treturn 1\n}\n",
		"a_test.go":          "package a\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestIn(t *testing.T) {\n\tif os.Getenv(\"IN_CONTAINER\") != \"yes\" || A() != 1 {\n\t\tt.Fatal(\"not in the container\")\n\t}\n\twd, _ := os.Getwd()\n\tt.Error(wd + \"/a.go:3: said here\")\n}\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f := &containerFixture{t: t, root: root, out: map[string]string{}, tests: map[string][]testrun.Node{}, exits: map[string]runner.Result{}}
	f.fake = devcontainertest.New(t, root)
	f.fake.Environ("PATH="+os.Getenv("PATH"), "HOME="+os.Getenv("HOME"), "GOFLAGS=-mod=mod", "GOWORK=off", "IN_CONTAINER=yes")
	f.c = f.fake.Attach(root, ".devcontainer.json")

	a := &App{ctx: t.Context(), configDir: t.TempDir(), roots: []string{root}, profiles: newProfiles()}
	a.state.TrustedFolders = []string{cleanFolder(root)}
	a.emitHook = f.event
	a.runEvents = newRunEvents(a)
	a.runs = runner.NewManager(a.runEvents)
	a.lsp = lsp.NewManager()
	a.mcp, a.mcpSources = newMCP(a)
	a.features = feature.New([]feature.Module{{ID: "x", New: func(feature.Host) feature.Instance {
		return feature.Instance{Container: func(context.Context, string) (*devcontainer.Container, error) { return f.c, nil }}
	}}}, nil)
	t.Cleanup(func() {
		a.runs.CloseAll()
		a.lsp.Shutdown()
		_ = a.mcp.Close()
		a.profiles.closeAll()
	})
	f.app = a
	return f
}

func (f *containerFixture) event(name string, data ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch name {
	case eventRunAdopt:
		f.adopts = append(f.adopts, data[0].(RunAdopt))
	case eventRun:
		ev := data[0].(RunEvent)
		f.out[ev.ID] += string(ev.Data)
		f.tests[ev.ID] = append(f.tests[ev.ID], ev.Tests...)
		if ev.Exit != nil {
			f.exits[ev.ID] = *ev.Exit
		}
	}
}

func (f *containerFixture) wait(id string) (string, runner.Result) {
	f.t.Helper()
	for i := 0; ; i++ {
		f.mu.Lock()
		res, ok := f.exits[id]
		out := f.out[id]
		f.mu.Unlock()
		if ok {
			return out, res
		}
		if i > 6000 {
			f.t.Fatalf("%s did not end:\n%s", id, out)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRunConfigurationInContainer(t *testing.T) {
	f := newContainerFixture(t)
	cfg := runconfig.Config{ID: "1", Name: "Say", Type: runconfig.TypeCommand, Command: `echo "$PWD $IN_CONTAINER $WHERE"; test -t 1 && echo tty`, Env: map[string]string{"WHERE": f.root + "/x"}}
	if err := f.app.startConfig("r1", f.root, cfg, 200, 24); err != nil {
		t.Fatal(err)
	}
	out, res := f.wait("r1")
	if want := f.fake.Folder + " yes " + f.fake.Folder + "/x"; res.Code != 0 || !strings.Contains(out, want) || !strings.Contains(out, "tty") || !strings.Contains(out, containerBanner) {
		t.Errorf("code %d, output %q, want %q", res.Code, out, want)
	}

	// Workflow steps and folders that are not open stay on this computer.
	if err := f.app.startConfigWith("r2", f.root, cfg, runconfig.Tools{}, 200, 24, nil); err != nil {
		t.Fatal(err)
	}
	if out, _ := f.wait("r2"); strings.Contains(out, "yes") {
		t.Errorf("a workflow step ran in the container: %q", out)
	}
	if err := f.app.startConfig("r3", t.TempDir(), cfg, 200, 24); err != nil {
		t.Fatal(err)
	}
	if out, _ := f.wait("r3"); strings.Contains(out, "yes") {
		t.Errorf("another folder's run was in the container: %q", out)
	}

	if _, err := inContainer(f.c, runconfig.Launch{Cwd: "/elsewhere"}); err == nil {
		t.Error("a working folder the container does not have was accepted")
	}
	f.c.Unmapped = "a volume"
	if err := f.app.startConfig("r5", f.root, cfg, 200, 24); err != nil {
		t.Fatal(err)
	}
	if out, _ := f.wait("r5"); strings.Contains(out, "yes") {
		t.Errorf("ran in a container without the project: %q", out)
	}
}

// Stopping reaches the processes in the container, which go on when only
// docker's own program ends.
func TestStopRunInContainer(t *testing.T) {
	if _, err := os.Stat("/proc/self/environ"); err != nil {
		t.Skip("needs /proc, which the container has")
	}
	f := newContainerFixture(t)
	pid := filepath.Join(f.root, "pid")
	plan := testrun.Plan{Title: "slow", Cwd: f.root, Root: f.root, Steps: []runconfig.Command{runconfig.Shell("trap 'echo bye; exit 5' INT; echo $$ >pid; while :; do sleep 0.05; done")}}
	if err := f.app.startTestPlan("s", plan, testsInContainer); err != nil {
		t.Fatal(err)
	}
	for i := 0; ; i++ {
		if _, err := os.Stat(pid); err == nil {
			break
		}
		if i > 1000 {
			t.Fatal("did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.app.runs.Stop("s")
	if out, res := f.wait("s"); !res.Stopped || !strings.Contains(out, "bye") {
		t.Errorf("result %+v, output %q", res, out)
	}
}

func TestTestsInContainer(t *testing.T) {
	f := newContainerFixture(t)
	run := &RunAPI{app: f.app}
	if _, err := run.StartTests("t", testrun.Request{Lang: testrun.LangGo, Dirs: []string{f.root}}); err != nil {
		t.Fatal(err)
	}
	out, _ := f.wait("t")
	if !strings.Contains(out, f.root+"/a.go:3: said here") || strings.Contains(out, "not in the container") || strings.Contains(out, f.fake.Folder) {
		t.Errorf("output %q", out)
	}
	f.mu.Lock()
	nodes := f.tests["t"]
	f.mu.Unlock()
	if last := nodes[len(nodes)-1]; last.Status != testrun.Failed {
		t.Errorf("tests = %+v", nodes)
	}
}

func TestCoverageInContainer(t *testing.T) {
	f := newContainerFixture(t)
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(filepath.Join(f.root, "a.go"), old, old); err != nil {
		t.Fatal(err)
	}
	cov := &CoverageAPI{app: f.app}
	if _, err := cov.StartTests("c", testrun.Request{Lang: testrun.LangGo, Dirs: []string{f.root}}); err != nil {
		t.Fatal(err)
	}
	profile := cov.runs["c"].containerDir + "/cover.out"
	out, _ := f.wait("c")
	sum, err := cov.Load("c")
	if err != nil || sum.Covered != 1 || sum.Files[0].Path != filepath.Join(f.root, "a.go") {
		t.Errorf("coverage = %+v, %v\n%s", sum, err, out)
	}
	if _, err := os.Stat(filepath.Dir(profile)); err == nil || !strings.HasPrefix(profile, containerTemp) {
		t.Errorf("%s stays in the container", profile)
	}
}

// The container's own interpreter runs pytest, and the report's paths are this
// computer's again.
func TestPytestCoverageInContainer(t *testing.T) {
	f := newContainerFixture(t)
	bin := t.TempDir()
	const python = `#!/bin/sh
[ "$IN_CONTAINER" = yes ] || exit 9
if [ "$1" = -c ]; then exit; fi
[ -f "$1" ] || exit 8
dir=$(printf %s "$FLINT_TEST_RUN" | sed 's/.*"coverage":"\([^"]*\)".*/\1/')
echo "at $dir"
printf 'SF:%s/shop.py\nDA:1,1\nDA:2,0\nend_of_record\n' "$PWD" >"$dir/lcov.info"
printf '\036{"kind":"file","file":"%s/test_shop.py"}\n' "$PWD"
`
	old := time.Now().Add(-time.Minute)
	for name, text := range map[string]string{
		filepath.Join(bin, "python3"):       python,
		filepath.Join(f.root, "pytest.ini"): "",
		filepath.Join(f.root, "shop.py"):    "def a():\n    return 1\n",
	} {
		if err := os.WriteFile(name, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(name, old, old); err != nil {
			t.Fatal(err)
		}
	}
	f.fake.Environ("PATH="+bin+":"+os.Getenv("PATH"), "HOME="+os.Getenv("HOME"), "IN_CONTAINER=yes")
	f.c = f.fake.Attach(f.root, ".devcontainer.json")
	t.Cleanup(func() { _ = os.RemoveAll(containerTemp + "/testrun") })

	cov := &CoverageAPI{app: f.app}
	if _, err := cov.StartTests("c", testrun.Request{Lang: testrun.LangPy, Dirs: []string{f.root}, Related: []string{filepath.Join(f.root, "shop.py")}}); err != nil {
		t.Fatal(err)
	}
	dir := cov.runs["c"].containerDir
	out, res := f.wait("c")
	if res.Code != 0 || !strings.Contains(out, "at "+dir) {
		t.Errorf("code %d\n%s", res.Code, out)
	}
	sum, err := cov.Load("c")
	if err != nil || len(sum.Files) != 1 || sum.Files[0].Path != filepath.Join(f.root, "shop.py") || sum.Covered != 1 || sum.Statements != 2 {
		t.Errorf("coverage = %+v, %v", sum, err)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Errorf("%s stays in the container", dir)
	}

	// A run that wrote no report says so.
	if err := os.WriteFile(filepath.Join(bin, "python3"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.fake.Environ("PATH="+bin+":"+os.Getenv("PATH"), "HOME="+os.Getenv("HOME"), "IN_CONTAINER=yes")
	f.c = f.fake.Attach(f.root, ".devcontainer.json")
	if _, err := cov.StartTests("n", testrun.Request{Lang: testrun.LangPy, Dirs: []string{f.root}}); err != nil {
		t.Fatal(err)
	}
	f.wait("n")
	if _, err := cov.Load("n"); err == nil {
		t.Error("a run without a report has coverage")
	}
}

func TestJavaScriptProgramsInContainer(t *testing.T) {
	f := newContainerFixture(t)
	dir, files, err := testrun.Programs()
	if err != nil {
		t.Fatal(err)
	}
	there := containerTemp + "/testrun"
	t.Cleanup(func() { _ = os.RemoveAll(there) })
	plan := testrun.Plan{Format: testrun.FormatJSTool, Env: []string{"R=" + dir + "/report.cjs"}, Steps: []runconfig.Command{runconfig.NewCommand("node", dir+"/jest-run.cjs", f.root+"/a.test.js")}}
	if err := f.app.containerPrograms.copy(f.c, &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Env[0] != "R="+there+"/report.cjs" || plan.Steps[0].Args[0] != there+"/jest-run.cjs" || plan.Steps[0].Args[1] != f.root+"/a.test.js" {
		t.Errorf("plan = %+v", plan)
	}
	for name, want := range files {
		if got, err := os.ReadFile(filepath.Join(there, name)); err != nil || string(got) != string(want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestLanguageServerPlace(t *testing.T) {
	f := newContainerFixture(t)
	p := f.app.languagePlace(f.root)
	if p == nil {
		t.Fatal("no place")
	}
	if there, ok := p.There(f.root + "/a.go"); !ok || there != f.fake.Folder+"/a.go" {
		t.Errorf("There = %q, %v", there, ok)
	}
	cmd, stop := p.Command([]string{"sh", "-c", "cat; pwd"})
	cmd.Stdin = strings.NewReader("hello ")
	out, err := cmd.Output()
	if err != nil || string(out) != "hello "+f.fake.Folder+"\n" {
		t.Errorf("command = %q, %v", out, err)
	}
	stop()
	if _, err := p.LookPath("no-such-server"); err == nil {
		t.Error("found a server that is not there")
	}
	f.c = nil
	if f.app.languagePlace(f.root) != nil {
		t.Error("a place without a container")
	}
}

func TestRunTool(t *testing.T) {
	f := newContainerFixture(t)
	t.Setenv("DEVC_SECRET", "x")
	h := featureHost{f.app}
	var lines []string
	id := ""
	tool := runconfig.NewCommand("sh", "-c", "echo log >&2; echo \"$A$DEVC_SECRET\"; echo hidden; exit 4")
	tool.Label = "devcontainer up"
	res, err := h.RunTool(t.Context(), feature.ToolRun{
		Title: "Dev container", Root: f.root, Env: []string{"PATH=" + os.Getenv("PATH"), "A=1"},
		Command: tool,
		Started: func(run string) { id = run },
		Line:    func(l []byte) bool { lines = append(lines, string(l)); return !strings.Contains(string(l), "hidden") },
	})
	if err != nil || res.Code != 4 || res.ID != id || strings.Join(lines, "") != "1\nhidden\n" {
		t.Errorf("RunTool = %+v, %v, lines %q", res, err, lines)
	}
	out, _ := f.wait(id)
	if !strings.Contains(out, "log") || strings.Contains(out, "hidden") {
		t.Errorf("output %q", out)
	}
	if len(f.adopts) != 1 || f.adopts[0].Kind != "tool" || f.adopts[0].Root != f.root {
		t.Errorf("adopted %+v", f.adopts)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip(err)
	}
	if _, err := h.RunTool(ctx, feature.ToolRun{Title: "x", Root: f.root, Command: runconfig.NewCommand(sleep, "60")}); err == nil {
		t.Error("a tool outlived its context")
	}
}
