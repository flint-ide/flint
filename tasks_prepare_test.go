package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/agenttask"
	"flint/internal/cli"
	"flint/internal/feature"
)

// writePrepareJSON saves root's .flint/run.json with one configuration,
// "setup", that runs script in sh and prepares the worktrees of agent tasks.
func writePrepareJSON(t *testing.T, root, script string) {
	t.Helper()
	cfg := map[string]any{"id": "setup", "name": "setup", "type": "command", "command": "sh", "args": []string{"-c", script}, "preparesWorktree": true}
	data, err := json.Marshal(map[string]any{"version": 1, "configurations": []any{cfg}})
	if err != nil {
		t.Fatal(err)
	}
	writeT(t, filepath.Join(root, ".flint", "run.json"), string(data))
}

// answers makes the user answer every question with yes, and returns the
// questions asked so far.
func answers(a *App, yes bool) *[]string {
	var asked []string
	a.ask = func(title, msg, _ string) bool {
		asked = append(asked, title+"\n"+msg)
		return yes
	}
	return &asked
}

func contentT(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

func TestTaskPorts(t *testing.T) {
	f := newTaskFixture(t)
	old := portFree
	portFree = func(p int) bool { return p != 20005 } // someone else's server
	t.Cleanup(func() { portFree = old })
	a, b := f.create("first"), f.create("second")
	if a.Ports != "20010-20019" || b.Ports != "20020-20029" {
		t.Fatalf("ports %q and %q", a.Ports, b.Ports)
	}
	want := []string{"FLINT_TASK_ID=" + b.ID, "FLINT_PORT=20020", "FLINT_PORT_LAST=20029"}
	if got := f.app.taskEnv(filepath.Join(b.Worktree, "sub")); !slices.Equal(got, want) {
		t.Errorf("env in the worktree %v, want %v", got, want)
	}
	for _, dir := range []string{f.repo, "", t.TempDir()} {
		if got := f.app.taskEnv(dir); got != nil {
			t.Errorf("env in %q: %v", dir, got)
		}
	}
	f.restart()
	if got := f.view(b.ID).Ports; got != "20020-20029" {
		t.Errorf("after a restart: %q", got)
	}
	if _, err := f.api.Remove(a.ID, RemoveOptions{}); err != nil {
		t.Fatal(err)
	}
	if c := f.create("third"); c.Ports != "20010-20019" {
		t.Errorf("the ports of a removed task are not given out again: %q", c.Ports)
	}
}

func TestPortFree(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:0", ":0"} {
		l, err := net.Listen("tcp", addr)
		if err != nil {
			t.Skip(err)
		}
		port := l.Addr().(*net.TCPAddr).Port
		if portFree(port) {
			t.Errorf("a port listened on at %s counts as free", addr)
		}
		_ = l.Close()
		if !portFree(port) {
			t.Errorf("the port is free again after %s closed", addr)
		}
	}
}

func TestTaskEnvReachesChatsAndRuns(t *testing.T) {
	requirePTY(t)
	f := newStepFixture(t)
	drv := &envDriver{chatDriver: f.driver}
	f.app.agentMgr.Register("env", drv)
	info, err := f.app.openChat(context.Background(), ChatRequest{Agent: "env", Cwd: f.task.Worktree})
	if err != nil {
		t.Fatal(err)
	}
	if want := f.app.taskEnv(f.task.Worktree); len(want) != 3 || !slices.Equal(drv.env, want) {
		t.Errorf("the agent got %v, want %v", drv.env, want)
	}
	if _, err := f.app.openChat(context.Background(), ChatRequest{Agent: "env", Cwd: f.repo}); err != nil || drv.env != nil {
		t.Errorf("a chat outside a task got %v, %v", drv.env, err)
	}
	drv.env = nil
	if _, err := f.app.resumeChat(context.Background(), "env", f.task.Worktree, info.ID+"x", ""); err != nil || len(drv.env) != 3 {
		t.Errorf("a resumed chat got %v, %v", drv.env, err)
	}

	writeRunJSON(t, f.repo, "echo port $FLINT_PORT to $FLINT_PORT_LAST of $FLINT_TASK_ID")
	res, err := f.h.RunConfiguration(context.Background(), f.task.ID, "test", feature.RunOptions{})
	first, last, _ := strings.Cut(f.task.Ports, "-")
	if want := "port " + first + " to " + last + " of " + f.task.ID; err != nil || !strings.Contains(res.Output, want) {
		t.Errorf("no %q in the script's output %q, %v", want, res.Output, err)
	}
}

// envDriver records the variables of the chat it was last asked for.
type envDriver struct {
	*chatDriver
	env []string
}

func (d *envDriver) Start(ctx context.Context, cwd string, sink as.Sink) (as.SessionInfo, error) {
	d.env = as.Env(ctx)
	return d.chatDriver.Start(ctx, cwd, sink)
}

func (d *envDriver) Resume(ctx context.Context, cwd, id string, sink as.Sink) (as.SessionInfo, error) {
	d.env = as.Env(ctx)
	return as.SessionInfo{ID: id, Agent: "env", Cwd: cwd}, nil
}

func TestPrepareWorktreeRunsOnceAfterAYes(t *testing.T) {
	requirePTY(t)
	f := newStepFixture(t)
	writePrepareJSON(t, f.repo, "echo $FLINT_PORT >> prepared.txt")
	asked := answers(f.app, true)
	v := f.create("Add a page")
	if len(*asked) != 1 || !strings.Contains((*asked)[0], "echo $FLINT_PORT >> prepared.txt") || !strings.Contains((*asked)[0], "with your access to this computer") {
		t.Fatalf("questions %q", *asked)
	}
	if v.Preparation != agenttask.PreparePending {
		t.Fatalf("a new task is %q", v.Preparation)
	}
	file := filepath.Join(v.Worktree, "prepared.txt")
	if _, err := os.Stat(file); err == nil {
		t.Fatal("the command ran before the task's chat was started")
	}
	chat := &AgentChatAPI{app: f.app}
	for range 2 {
		if _, err := chat.Start("fake", v.Worktree); err != nil {
			t.Fatal(err)
		}
	}
	first, _, _ := strings.Cut(v.Ports, "-")
	if got := contentT(t, file); got != first {
		t.Errorf("the command left %q, want one line %s", got, first)
	}
	if got := f.view(v.ID).Preparation; got != agenttask.PrepareDone {
		t.Errorf("afterwards the task is %q", got)
	}

	// The yes holds for this command, not for another one.
	if f.create("Second"); len(*asked) != 1 {
		t.Errorf("asked again for the same command: %q", *asked)
	}
	writePrepareJSON(t, f.repo, "echo other")
	if f.create("Third"); len(*asked) != 2 {
		t.Errorf("not asked about a changed command: %q", *asked)
	}
}

func TestPrepareWorktreeNeedsAYes(t *testing.T) {
	requirePTY(t)
	f := newStepFixture(t)
	writePrepareJSON(t, f.repo, "touch prepared.txt")
	answers(f.app, false)
	v := f.create("Add a page")
	if v.Preparation != agenttask.PrepareAsks {
		t.Fatalf("after a no the task is %q", v.Preparation)
	}
	if _, err := (&AgentChatAPI{app: f.app}).Start("fake", v.Worktree); err != nil {
		t.Fatalf("the task does not start without it: %v", err)
	}
	if _, err := f.api.Prepare(context.Background(), v.ID); err == nil {
		t.Fatal("prepared after a no")
	}
	if _, err := os.Stat(filepath.Join(v.Worktree, "prepared.txt")); err == nil {
		t.Fatal("the command ran without a yes")
	}
	// A feature's task (a schedule, an agent) never asks.
	asked := answers(f.app, true)
	made, err := f.h.CreateAgentTasks(context.Background(), []feature.NewAgentTask{{Dir: f.repo, Description: "x", Agent: "fake"}})
	if err != nil || len(*asked) != 0 {
		t.Fatalf("asked %q, %v", *asked, err)
	}
	f.waitStarts()
	if got := f.view(made[0].ID).Preparation; got != agenttask.PrepareAsks {
		t.Errorf("a feature's task is %q", got)
	}
	// Prepare in the panel asks and runs.
	if v, err = f.api.Prepare(context.Background(), v.ID); err != nil || v.Preparation != agenttask.PrepareDone || len(*asked) != 1 {
		t.Fatalf("Prepare = %q, %v, asked %d", v.Preparation, err, len(*asked))
	}
}

func TestPrepareWorktreeRestrictedMode(t *testing.T) {
	f := newTaskFixture(t) // not trusted
	writePrepareJSON(t, f.repo, "touch prepared.txt")
	asked := answers(f.app, true)
	v := f.create("Add a page")
	if v.Preparation != "" || len(*asked) != 0 {
		t.Errorf("an untrusted repository's command: %q, asked %q", v.Preparation, *asked)
	}
	if _, err := f.api.Prepare(context.Background(), v.ID); err == nil || !strings.Contains(err.Error(), "Restricted Mode") {
		t.Errorf("Prepare = %v", err)
	}
}

func TestPrepareWorktreeFailures(t *testing.T) {
	requirePTY(t)
	f := newStepFixture(t)
	answers(f.app, true)
	alerts := alertRecorder(f.app)
	start := func(script string) TaskView {
		t.Helper()
		writePrepareJSON(t, f.repo, script)
		v := f.create("Add a page")
		if _, err := (&AgentChatAPI{app: f.app}).Start("fake", v.Worktree); err != nil {
			t.Fatalf("the failure keeps the task from starting: %v", err)
		}
		return f.view(v.ID)
	}
	v := start("echo no registry ghp_0123456789abcdefghijklmnopqrstuvwxyzAB; exit 4")
	if v.Preparation != agenttask.PrepareFailed || v.PreparationError != "setup ended with exit code 4" {
		t.Errorf("failed: %q, %q", v.Preparation, v.PreparationError)
	}
	if !strings.Contains(v.PreparationOutput, "no registry") || strings.Contains(v.PreparationOutput, "ghp_0") {
		t.Errorf("output %q", v.PreparationOutput)
	}
	if got := alerts(); len(got) != 1 || !strings.Contains(got[0].Body, "exit code 4") {
		t.Errorf("alerts %+v", got)
	}

	unit := prepareUnit
	prepareUnit = 20 * time.Millisecond
	t.Cleanup(func() { prepareUnit = unit })
	if v = start("echo waiting; sleep 30"); v.Preparation != agenttask.PrepareFailed || !strings.Contains(v.PreparationError, "took longer than 10 minutes") {
		t.Errorf("too long: %q, %q", v.Preparation, v.PreparationError)
	}
	prepareUnit = unit
	call := cli.NewCall(f.repo, []string{v.ID}, nil)
	writePrepareJSON(t, f.repo, "echo still broken; exit 3")
	if res, err := f.api.cliPrepare(context.Background(), call); err != nil || res.Exit != cli.ExitFailed || !strings.Contains(res.Text, "exit code 3") || !strings.Contains(res.Text, "still broken") {
		t.Errorf("task prepare = %+v, %v", res, err)
	}
	writePrepareJSON(t, f.repo, "true")
	if res, err := f.api.cliPrepare(context.Background(), call); err != nil || res.Exit != 0 {
		t.Errorf("task prepare after the repair = %+v, %v", res, err)
	}
	if text := taskText(f.view(v.ID)); !strings.Contains(text, "Prepared: yes") || !strings.Contains(text, "Ports:    "+v.Ports) {
		t.Errorf("task show:\n%s", text)
	}
	if !isDir(v.Worktree) {
		t.Error("the failure destroyed the worktree")
	}
}

func TestRemoveTaskStopsItsPreparation(t *testing.T) {
	requirePTY(t)
	f := newStepFixture(t)
	answers(f.app, true)
	writePrepareJSON(t, f.repo, "touch started; sleep 30")
	v := f.create("Add a page")
	started := make(chan error, 1)
	go func() {
		_, err := (&AgentChatAPI{app: f.app}).Start("fake", v.Worktree)
		started <- err
	}()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(v.Worktree, "started")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the command did not start")
		}
	}
	if got := f.view(v.ID).Preparation; got != PrepareRunning {
		t.Errorf("while it runs the task is %q", got)
	}
	if _, err := f.api.Remove(v.ID, RemoveOptions{DiscardChanges: true}); err != nil {
		t.Fatal(err)
	}
	if err := <-started; err == nil || isDir(v.Worktree) {
		t.Errorf("the chat of a removed task: %v, worktree left: %v", err, isDir(v.Worktree))
	}
}

// A preparation that runs longer than a start may take keeps the task's slot.
func TestPreparingTaskKeepsItsSlot(t *testing.T) {
	f := queueFixture(t, 1)
	v := f.create("first")
	f.app.queue.starting[v.ID] = time.Now().Add(-2 * startGrace)
	f.app.prepares.runs = map[string]*prepareRun{v.ID: {}}
	if got := f.app.activeTasks(); got != 1 {
		t.Errorf("%d active while it is prepared", got)
	}
	f.app.restartGrace([]string{v.ID, "unknown"})
	f.app.prepares.runs = nil
	if got := f.app.activeTasks(); got != 1 || len(f.app.queue.starting) != 1 {
		t.Errorf("%d active while its chat starts", got)
	}
}

// With confined agents the command runs in the agent's sandbox: it writes the
// worktree and nothing outside.
func TestPrepareWorktreeInTheSandbox(t *testing.T) {
	requirePTY(t)
	needSandbox(t)
	f := newStepFixture(t)
	f.app.settings.AgentTasks.Sandbox = "on"
	outside := filepath.Join(f.repo, "outside.txt")
	writePrepareJSON(t, f.repo, "echo $FLINT_PORT > prepared.txt; echo x > "+outside+" || echo refused")
	asked := answers(f.app, true)
	v := f.create("Add a page")
	if len(*asked) != 1 || !strings.Contains((*asked)[0], "in the sandbox of the task's agent") {
		t.Fatalf("questions %q", *asked)
	}
	v, err := f.api.Prepare(context.Background(), v.ID)
	if err != nil || v.Preparation != agenttask.PrepareDone {
		t.Fatalf("Prepare = %+v, %v", v, err)
	}
	first, _, _ := strings.Cut(v.Ports, "-")
	if got := contentT(t, filepath.Join(v.Worktree, "prepared.txt")); got != first {
		t.Errorf("prepared.txt = %q", got)
	}
	if _, err := os.Stat(outside); err == nil {
		t.Error("the command wrote outside the worktree")
	}
	if task := f.savedTask(v.ID); !task.Sandboxed {
		t.Error("the task is not marked as worked in by a confined process")
	}
}
