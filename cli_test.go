//go:build !server || headless

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"flint/internal/cli"
	"flint/internal/cli/clisock"
	"flint/internal/feature"
	"flint/internal/features/projects"
	"flint/internal/features/workflows"
	"flint/internal/orchestrate"
	"flint/internal/progress"
	"flint/internal/remoteproto"
)

// cliApp is a task fixture with the Projects and Workflows features built,
// whose command line answers on a socket in a short temporary folder.
func cliApp(t *testing.T) (*taskFixture, *cli.Registry) {
	t.Helper()
	if err := registerFeatures(); err != nil {
		t.Fatal(err)
	}
	f := queueFixture(t, 0)
	f.app.features = feature.New([]feature.Module{projects.Module, workflows.Module}, featureHost{f.app})
	reg, err := cli.NewRegistry(f.app.cliCommands())
	if err != nil {
		t.Fatal(err)
	}
	return f, reg
}

// Every command says whether it reads or acts, and this table is the
// review of that choice: a new command fails here until it is added.
func TestCLICommandKinds(t *testing.T) {
	_, reg := cliApp(t)
	acts := []string{
		"workflow new", "workflow run",
		"run approve", "run send-back", "run check", "run evidence", "run testcheck", "run retry", "run continue", "run pause", "run resume", "run stop", "run remove", "run pr",
		"project open", "project new", "project close", "project add", "project status", "project delegate",
		"project start-when-ready", "project cancel-start", "project context", "project locate", "project clone",
		"project cancel-clone", "project rename-config",
		"project import-issues", "project refresh-issues", "project use-issue-title", "project report", "project watch-issues",
		"task new", "task start", "task update", "task merge", "task pr", "task remove", "task revert", "task stop", "task reviewed", "task coverage", "task testcheck", "task prepare",
		"task repair", "task repair-push", "task repair-stop",
		"chat questions", "chat allow", "chat deny", "chat list", "chat show", "chat send", "chat stop",
	}
	reads := []string{
		"workflow list", "workflow show", "workflow coordinate", "workflow metrics",
		"run list", "run show", "run wait", "run artifact", "run log",
		"project list", "project show", "project items", "project plan", "project issues",
		"task list", "task show", "task diff", "task compare", "task overlaps",
		"code definition", "code usages", "code implementations", "code callers", "code calls", "code symbols", "code path",
		"usage show",
	}
	// The commands that act which an agent outside Flint may run after the
	// user's yes in Flint; every other one is refused to every agent. Not
	// here, on purpose: the user's decisions (run approve, run continue, run evidence,
	// run check), starting an item when ready (an agent never delegates a
	// waiting item), a clone (trusted at once inside a trusted folder) and
	// run remove (no agent tool removes runs), and project report (it writes
	// to an issue under the user's name).
	agentAsks := []string{
		"workflow new", "workflow run",
		"run send-back", "run retry", "run pause", "run resume", "run stop",
		"project open", "project new", "project close", "project add", "project status", "project delegate",
		"project cancel-start", "project context", "project locate", "project cancel-clone", "project rename-config",
		"project import-issues", "project refresh-issues", "project use-issue-title",
		"task new", "task start", "task update", "task merge", "task pr", "task remove", "task revert",
	}
	// The user's own decisions and statements: whoever runs them, Flint asks
	// in its own dialog first, and every agent is refused with no dialog.
	// "task reviewed" says that the user read a file's change: an agent's
	// mark would be a false statement in the user's name.
	human := []string{"run approve", "run continue", "run evidence", "chat allow", "task reviewed", "task repair", "task repair-push"}
	var got []string
	for _, c := range reg.Commands() {
		got = append(got, c.Path)
		if c.Human != slices.Contains(human, c.Path) {
			t.Errorf("%q is a human decision: %v", c.Path, c.Human)
		}
		if asks := c.Agents == cli.AgentAsks; asks != slices.Contains(agentAsks, c.Path) {
			t.Errorf("%q lets agents ask: %v", c.Path, asks)
		}
		want := cli.Reads
		if slices.Contains(acts, c.Path) {
			want = cli.Acts
		} else if !slices.Contains(reads, c.Path) {
			t.Errorf("%q is in neither list: decide whether it reads or acts", c.Path)
			continue
		}
		if c.Kind != want {
			t.Errorf("%q is %v, want %v", c.Path, c.Kind, want)
		}
		if !slices.Contains(cli.Groups, c.Group()) {
			t.Errorf("%q is not in a group the client knows", c.Path)
		}
	}
	for _, p := range append(slices.Clone(acts), reads...) {
		if !slices.Contains(got, p) {
			t.Errorf("%q is not registered", p)
		}
	}
}

// An agent's (and a detached) caller is refused every command that acts,
// before it runs: approving a step and continuing past a failure above all.
func TestCLIRefusesAgentsEveryCommandThatActs(t *testing.T) {
	_, reg := cliApp(t)
	cmds := reg.Commands()
	for i, c := range cmds {
		path := c.Path
		cmds[i].Run = func(context.Context, *cli.Call) (cli.Result, error) {
			t.Errorf("%s ran for an agent", path)
			return cli.Result{}, nil
		}
	}
	guarded, err := cli.NewRegistry(cmds)
	if err != nil {
		t.Fatal(err)
	}
	agent := func() cli.Caller { return cli.Caller{Agent: true, What: "claude"} }
	for _, c := range cmds {
		if c.Kind != cli.Acts {
			continue
		}
		args := c.Words()
		for range c.Args {
			args = append(args, "x")
		}
		for _, fl := range c.Flags {
			if fl.Required {
				args = append(args, "--"+fl.Name, "x")
			}
		}
		res := cli.Dispatch(t.Context(), guarded, cli.Request{Args: args, Cwd: "/"}, agent)
		if res.Exit != cli.ExitFailed || !strings.Contains(res.Stderr, "this command was run by an agent (claude)") {
			t.Errorf("%q for an agent = %+v", args, res)
		}
	}
	for _, path := range []string{"run approve", "run continue", "task reviewed", "task reviewed --unmark", "task repair", "task repair-push"} {
		args := append(strings.Fields(path), "0123456789abcdef")
		if strings.HasPrefix(path, "task reviewed") {
			args = append(args, "a.txt")
		}
		res := cli.Dispatch(t.Context(), guarded, cli.Request{Args: args}, agent)
		if res.Stderr != "flint: this command was run by an agent (claude). Agents change things through Flint's tools, which ask you first.\n" {
			t.Errorf("%s for an agent: %q", path, res.Stderr)
		}
		detached := func() cli.Caller { return cli.Caller{Detached: true, What: "it has no terminal"} }
		res = cli.Dispatch(t.Context(), guarded, cli.Request{Args: args}, detached)
		if res.Exit != cli.ExitFailed || !strings.Contains(res.Stderr, "did not come from a terminal") {
			t.Errorf("%s for a detached process: %q", path, res.Stderr)
		}
		// A person, with no way to ask in Flint (Dispatch): not approved.
		person := func() cli.Caller { return cli.Caller{PID: 1} }
		res = cli.Dispatch(t.Context(), guarded, cli.Request{Args: args}, person)
		if res.Exit != cli.ExitFailed || res.Stdout != "" {
			t.Errorf("%s for a person without a dialog: %+v", path, res)
		}
	}
}

// An agent outside Flint is asked about only for the commands that let
// agents ask; the others, the user's decisions above all, are refused with
// no dialog, and an agent Flint started is refused every one. Nothing runs
// when the user says no.
func TestCLIAgentsOutsideFlintAreAskedOrRefused(t *testing.T) {
	_, reg := cliApp(t)
	cmds := reg.Commands()
	for i, c := range cmds {
		path := c.Path
		cmds[i].Run = func(context.Context, *cli.Call) (cli.Result, error) {
			t.Errorf("%s ran though the user said no", path)
			return cli.Result{}, nil
		}
	}
	guarded, err := cli.NewRegistry(cmds)
	if err != nil {
		t.Fatal(err)
	}
	for _, inFlint := range []bool{false, true} {
		for _, c := range cmds {
			if c.Kind != cli.Acts {
				continue
			}
			args := c.Words()
			for range c.Args {
				args = append(args, "0123456789abcdef")
			}
			for _, fl := range c.Flags {
				if fl.Required {
					args = append(args, "--"+fl.Name, "x")
				}
			}
			asked := 0
			env := cli.Env{
				Who: func() cli.Caller { return cli.Caller{Agent: true, What: "claude", InFlint: inFlint} },
				Confirm: func(context.Context, cli.Question) bool {
					t.Errorf("%s: a human decision was asked for an agent", c.Path)
					return true
				},
				ConfirmAgent: func(context.Context, cli.AgentRequest) error {
					asked++
					return errors.New(cli.NotApproved)
				},
			}
			res := cli.DispatchWith(t.Context(), guarded, cli.Request{Args: args, Cwd: "/"}, env)
			switch {
			case res.Exit != cli.ExitFailed:
				t.Errorf("%q (in Flint %v) = %+v", args, inFlint, res)
			case inFlint && (asked != 0 || !strings.Contains(res.Stderr, "this command was run by an agent (claude)")):
				t.Errorf("%q by an agent Flint started: asked %d, %q", args, asked, res.Stderr)
			case !inFlint && c.Agents != cli.AgentAsks && (asked != 0 || !strings.Contains(res.Stderr, "not even with your yes")):
				t.Errorf("%q, refused to agents: asked %d, %q", args, asked, res.Stderr)
			case asked > 1:
				t.Errorf("%q asked %d times", args, asked)
			}
		}
	}
}

// The agent tasks' commands through the socket and the flint client's code.
func TestCLITaskCommands(t *testing.T) {
	f, reg := cliApp(t)
	d, err := os.MkdirTemp("/tmp", "ftask")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	paths := clisock.PathsIn(filepath.Join(d, "run"))
	var mu sync.Mutex
	caller := cli.Caller{}
	srv, err := clisock.Start(clisock.Options{Paths: paths, Registry: reg, Classify: func(int) cli.Caller {
		mu.Lock()
		defer mu.Unlock()
		return caller
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	flint := func(stdin string, args ...string) (string, string, int) {
		t.Helper()
		var out, errb bytes.Buffer
		code := clisock.RunIn(t.Context(), paths, args, f.repo, strings.NewReader(stdin), &out, &errb)
		return out.String(), errb.String(), code
	}

	out, errs, code := flint("Add a Retry button\n\nRetry the last request.", "task", "new", "--description-file", "-", "--agent", "fake", "--json")
	var v TaskView
	if code != 0 || json.Unmarshal([]byte(out), &v) != nil || v.Title != "Add a Retry button" || v.Agent != "fake" {
		t.Fatalf("task new = %d %s\n%s", code, errs, out)
	}
	f.waitStarts() // Go started its chat, as for a task a feature makes
	if !slices.ContainsFunc(f.app.orch.All(), func(n orchestrate.Node) bool { return cleanFolder(n.Cwd) == cleanFolder(v.Worktree) }) {
		t.Error("no chat was started for the task")
	}
	if out, _, code := flint("", "task", "list"); code != 0 || !strings.Contains(out, v.ID) || !strings.HasPrefix(out, "TASK") {
		t.Fatalf("task list = %d\n%s", code, out)
	}
	if out, _, code := flint("", "task", "show", v.ID); code != 0 || !strings.Contains(out, "Branch:   "+v.Branch) {
		t.Fatalf("task show = %d\n%s", code, out)
	}
	f.app.settingsMu.Lock()
	f.app.settings.NoticeStuck = true
	f.app.settingsMu.Unlock()
	for _, n := range f.app.orch.All() {
		if cleanFolder(n.Cwd) == cleanFolder(v.Worktree) {
			f.app.watches.start(n.ID, &turnWatch{shown: progress.Signal{Text: "ran `make` 6 times with the same result"}})
		}
	}
	if out, _, _ := flint("", "task", "show", v.ID); !strings.Contains(out, "Notice:   the agent ran `make` 6 times with the same result\n") {
		t.Errorf("task show does not say that the agent may be stuck:\n%s", out)
	}
	if err := os.WriteFile(filepath.Join(v.Worktree, "b.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, _, code := flint("", "task", "diff", v.ID); code != 0 || !strings.Contains(out, "b.txt (new)") || !strings.Contains(out, "1 file(s) changed") {
		t.Fatalf("task diff = %d\n%s", code, out)
	}
	if _, errs, code := flint("", "task", "merge", v.ID); code != 1 || !strings.Contains(errs, "there is nothing to merge yet") {
		t.Fatalf("task merge = %d %q", code, errs)
	}
	if _, errs, code := flint("", "task", "compare", "nope"); code != 1 || errs == "" {
		t.Fatalf("task compare = %d %q", code, errs)
	}

	// An agent lists but does not remove.
	mu.Lock()
	caller = cli.Caller{Agent: true, What: "fake"}
	mu.Unlock()
	if _, errs, code := flint("", "task", "remove", v.ID); code != 1 || !strings.Contains(errs, "run by an agent (fake)") {
		t.Fatalf("an agent's remove = %d %q", code, errs)
	}
	if _, _, code := flint("", "task", "list", "--all"); code != 0 {
		t.Fatalf("an agent's list = %d", code)
	}
	mu.Lock()
	caller = cli.Caller{}
	mu.Unlock()

	// The new file would be lost: Flint asks in its own dialog first.
	var asked []string
	f.app.ask = func(title, msg, ok string) bool {
		asked = append(asked, title+": "+msg)
		return false
	}
	if _, errs, code := flint("", "task", "remove", v.ID); code != 1 || errs != "flint: not removed: cancelled\n" {
		t.Fatalf("task remove declined = %d %q", code, errs)
	}
	if len(asked) != 1 || !strings.Contains(asked[0], "1 uncommitted change(s) or new file(s)") {
		t.Fatalf("asked %q", asked)
	}
	f.app.ask = func(string, string, string) bool { return true }
	if out, errs, code := flint("", "task", "remove", v.ID); code != 0 || !strings.HasPrefix(out, "Removed task "+v.ID) {
		t.Fatalf("task remove = %d %q %q", code, out, errs)
	}
	if _, errs, code := flint("", "task", "show", v.ID); code != 1 || errs != "flint: no such task (it was removed)\n" {
		t.Fatalf("show after remove = %d %q", code, errs)
	}
	outside := t.TempDir()
	if _, errs, code := flint("", "task", "list", "--folder", outside); code != 1 || !strings.Contains(errs, "is not in a folder open in Flint") {
		t.Fatalf("outside = %d %q", code, errs)
	}

	// --expect: checked as a profile's scope, kept with the task, and task
	// diff words the marks after them.
	if _, errs, code := flint("", "task", "new", "--description", "x", "--agent", "fake", "--expect", "src, /abs"); code != 1 || !strings.Contains(errs, "expected paths") {
		t.Fatalf("task new --expect /abs = %d %q", code, errs)
	}
	out, errs, code = flint("", "task", "new", "--description", "Docs only", "--agent", "fake", "--expect", "docs/**, README.md", "--json")
	var e TaskView
	if code != 0 || json.Unmarshal([]byte(out), &e) != nil {
		t.Fatalf("task new --expect = %d %s\n%s", code, errs, out)
	}
	f.waitStarts()
	if got := f.savedTask(e.ID).ExpectedPaths; !slices.Equal(got, []string{"docs/**", "README.md"}) {
		t.Errorf("saved expected paths %q", got)
	}
	if err := os.WriteFile(filepath.Join(e.Worktree, "b.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, _, code := flint("", "task", "diff", e.ID); code != 0 || !strings.Contains(out, "b.txt (outside expected paths) (new)") ||
		!strings.Contains(out, "1 file(s) outside the task's expected paths (docs/**, README.md)") {
		t.Fatalf("task diff with expected paths = %d\n%s", code, out)
	}
}

// scripts/flint hands the same first words to the app's binary as the
// binary takes for commands.
func TestFlintScriptKnowsTheCommandGroups(t *testing.T) {
	data, err := os.ReadFile("scripts/flint")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join(append(slices.Clone(cli.Groups), "help"), " | ") + ")"
	if !strings.Contains(string(data), "\n"+want+"\n") {
		t.Errorf("scripts/flint has no case line %q", want)
	}
}

// scripts/flint tells a command line quoted as one argument, for every
// group, and still opens a folder of that name.
func TestFlintScriptTellsAQuotedCommandLine(t *testing.T) {
	script, err := filepath.Abs("scripts/flint")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, group := range append(slices.Clone(cli.Groups), "help") {
		arg := group + " list"
		cmd := exec.Command("sh", script, arg)
		cmd.Dir = dir
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		err := cmd.Run()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != cli.ExitUsage {
			t.Errorf("flint %q: %v", arg, err)
		}
		if want := cli.JoinedCommand([]string{arg}) + "\n"; stderr.String() != want {
			t.Errorf("flint %q said %q, want %q", arg, stderr.String(), want)
		}
	}
	// A folder of that name is opened: the script goes on past the check to
	// `open` (a fake on PATH, so no Flint starts) or, without Flint.app
	// installed, says so.
	if err := os.Mkdir(filepath.Join(dir, "task list"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "open"), []byte("#!/bin/sh\necho \"open $*\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", script, "task list")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "HOME="+dir, "PATH="+bin+":/usr/bin:/bin")
	out, _ := cmd.CombinedOutput()
	if s := string(out); strings.Contains(s, "is one argument") || !strings.Contains(s, "task list") && !strings.Contains(s, "is not installed") {
		t.Errorf("a folder named like a command was not opened: %s", out)
	}
}

// Every command a remote workspace may run is a registered command, and none
// of them lets an agent ask: a remote session is a person's, and these
// commands are the desktop's panels.
func TestRemoteCommandsAreRegistered(t *testing.T) {
	_, reg := cliApp(t)
	have := map[string]cli.Command{}
	for _, c := range reg.Commands() {
		have[c.Path] = c
	}
	for _, p := range remoteproto.Commands {
		c, ok := have[p]
		if !ok {
			t.Errorf("remoteproto lists %q, which is not a command", p)
			continue
		}
		if p != "workflow run" && p != "task new" && c.Agents == cli.AgentAsks && c.Kind == cli.Reads {
			t.Errorf("%q", p)
		}
	}
	for _, refused := range []string{"run continue", "run wait", "project list", "workflow new", "task remove", "task merge"} {
		if remoteproto.Allowed(strings.Fields(refused)) == nil {
			t.Errorf("%q is available to a remote workspace", refused)
		}
	}
}
