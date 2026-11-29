//go:build headless

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/cli"
	"flint/internal/cli/clisock"
	"flint/internal/features/workflows"
	"flint/internal/orchestrate"
	"flint/internal/proctree"
	"flint/internal/remote"
	"flint/internal/remoteproto"
	"flint/internal/settings"
)

// The remote workspace end to end (docs/design/remote-workspaces.md,
// "Tests"): the REAL daemon side (clisock.Start with the options
// App.remoteOptions makes, the command line's registry, remotesession), a fake
// ssh on PATH that runs this test binary as the bridge (TestMain), and the
// REAL desktop side (the Hub, the DaemonLink, RemoteWorkspaceAPI). The only
// fakes are ssh itself, the process table (an sshd above the bridge) and the
// agents.

// sshTree puts an sshd (root's) above every process but the ones it lists as
// under an agent.
type sshTree struct{ underAgent bool }

const (
	fakeSSHD  = 90001
	fakeAgent = 90002
)

func (t sshTree) Parent(pid int) (proctree.Proc, error) {
	uid := uint32(os.Getuid())
	switch pid {
	case fakeSSHD:
		return proctree.Proc{PID: pid, PPID: 1, UID: 0}, nil
	case fakeAgent:
		return proctree.Proc{PID: pid, PPID: fakeSSHD, UID: uid}, nil
	}
	if t.underAgent {
		return proctree.Proc{PID: pid, PPID: fakeAgent, UID: uid}, nil
	}
	return proctree.Proc{PID: pid, PPID: fakeSSHD, UID: uid}, nil
}

func (t sshTree) Args(pid int) ([]string, error) {
	switch pid {
	case fakeSSHD:
		return []string{"sshd: alice@notty"}, nil
	case fakeAgent:
		return []string{"claude"}, nil
	}
	return []string{"flint", "--remote-stdio"}, nil
}

type remoteRig struct {
	t      *testing.T
	desk   *App
	api    *RemoteWorkspaceAPI
	fake   string
	srv    *clisock.Server
	mu     sync.Mutex
	asked  []string
	titles []string
	answer bool
	status []remote.WorkspaceStatus
	events chan RemoteChanged
}

// newRemoteRig serves reg on a socket as App daemon does and puts a desktop
// App with a machine "box" in front of it. allow is --allow-desktop.
func newRemoteRig(t *testing.T, daemon *App, reg *cli.Registry, allow bool, tree clisock.Tree) *remoteRig {
	t.Helper()
	cfg, err := os.MkdirTemp("/tmp", "frm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(cfg) })
	t.Setenv("FLINT_CONFIG_DIR", cfg)
	t.Setenv("XDG_RUNTIME_DIR", cfg)
	withHeadless(t, nil, false)
	headless.allowDesktop = allow
	prevTree := remoteTree
	remoteTree = tree
	t.Cleanup(func() { remoteTree = prevTree })

	opts := clisock.Options{Paths: clisock.PathsFor(cfg), Registry: reg, Classify: func(int) cli.Caller { return cli.Caller{} }}
	daemon.remoteOptions(reg, &opts)
	srv, err := clisock.Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)

	r := &remoteRig{t: t, answer: true, events: make(chan RemoteChanged, 256), srv: srv}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r.fake = t.TempDir()
	bin := t.TempDir()
	script := "#!/bin/sh\necho $$ >> \"$FAKE_SSH_DIR/pids\"\nprintf '%s\\n' \"$@\" > \"$FAKE_SSH_DIR/argv.$$\"\nexec \"$FLINT_TEST_BIN\" --remote-stdio\n"
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_SSH_DIR", r.fake)
	t.Setenv("FLINT_TEST_BIN", exe)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	desk := &App{ctx: context.Background(), settings: settings.Default()}
	desk.emitHook = func(name string, data ...any) {
		switch name {
		case eventRemoteChanged:
			select {
			case r.events <- data[0].(RemoteChanged):
			default:
			}
		case eventMachineWorkspace:
			r.mu.Lock()
			r.status = append(r.status, data[0].(remote.WorkspaceStatus))
			r.mu.Unlock()
		}
	}
	desk.ask = func(title, message, _ string) bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.titles = append(r.titles, title)
		r.asked = append(r.asked, message)
		return r.answer
	}
	hcfg := remote.HubConfig{Version: "desk-test", Confirm: func(settings.Machine, string, []string) bool { return true }}
	desk.workspaceHubConfig(&hcfg)
	desk.remote = remote.NewHub(hcfg)
	desk.remote.SetMachines([]settings.Machine{{ID: "box", Name: "Build box", Target: "me@box.example", Command: "flint"}})
	t.Cleanup(desk.remote.Detach)
	r.desk = desk
	r.api = &RemoteWorkspaceAPI{app: desk}
	return r
}

func (r *remoteRig) setAnswer(yes bool) {
	r.mu.Lock()
	r.answer = yes
	r.mu.Unlock()
}

func (r *remoteRig) dialogs() (titles, messages []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.titles), slices.Clone(r.asked)
}

func (r *remoteRig) pids() []int {
	data, _ := os.ReadFile(filepath.Join(r.fake, "pids"))
	var out []int
	for _, f := range strings.Fields(string(data)) {
		if n, err := strconv.Atoi(f); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// until polls cond.
func untilT(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitChanged waits for a remote:changed for which want is true.
func (r *remoteRig) waitChanged(what string, want func(RemoteChanged) bool) {
	r.t.Helper()
	timeout := time.After(30 * time.Second)
	for {
		select {
		case c := <-r.events:
			if want(c) {
				return
			}
		case <-timeout:
			r.t.Fatalf("no remote:changed for %s", what)
		}
	}
}

func (r *remoteRig) state() remote.State { return r.api.Status("box").State }

// A run is started, listed and approved from the desktop, against a daemon
// that is the real command line over the real fixture; the remote's refusals
// come back as the remote said them.
func TestRemoteWorkspaceRunListedAndApproved(t *testing.T) {
	f := newDlgFixture(t, 0, dlgItems())
	reg, err := cli.NewRegistry(f.app.cliCommands())
	if err != nil {
		t.Fatal(err)
	}
	rig := newRemoteRig(t, f.app, reg, true, sshTree{})
	api := rig.api

	info, err := api.Open("box")
	if err != nil {
		t.Fatal(err)
	}
	if info.Machine != "box" || info.Name != "Build box" || info.Status.State != remote.StateConnected || info.Version == "" ||
		len(info.Folders) == 0 || info.Folders[0].Path != f.repo || !info.Folders[0].Trusted {
		t.Fatalf("info = %+v", info)
	}
	argv, _ := os.ReadFile(filepath.Join(rig.fake, "argv."+strconv.Itoa(rig.pids()[0])))
	if !strings.HasSuffix(strings.TrimSpace(string(argv)), "--\nme@box.example\nflint\n--remote-stdio") {
		t.Errorf("ssh was run with %q", argv)
	}

	wfs, err := api.Workflows("box", f.repo)
	if err != nil || !slices.ContainsFunc(wfs.Workflows, func(w remoteproto.Workflow) bool { return w.Name == "ship" }) {
		t.Fatalf("workflows = %+v, %v", wfs, err)
	}
	run, err := api.StartRun("box", f.repo, "ship", "Add a thing", "fake")
	if err != nil || run.Workflow != "ship" || run.State != "running" {
		t.Fatalf("StartRun = %+v, %v", run, err)
	}
	rig.waitChanged("the run", func(c RemoteChanged) bool { return c.Machine == "box" && c.Runs })
	runs, err := api.Runs("box", f.repo)
	if err != nil || len(runs) != 1 || runs[0].ID != run.ID {
		t.Fatalf("Runs = %+v, %v", runs, err)
	}
	// The run's log says who started it.
	shown, err := api.Run("box", f.repo, run.ID)
	if err != nil || len(shown.Log) == 0 || !strings.Contains(shown.Log[0].Text, cli.RemoteBy) {
		t.Errorf("run log = %+v, %v", shown.Log, err)
	}

	f.waitStarts()
	chat := f.firstChat(t, f.taskOf(t, f.repo))
	f.finish(chat, "RESULT: DONE")
	untilT(t, "the run at its gate", func() bool {
		rs, err := api.Runs("box", f.repo)
		return err == nil && len(rs) == 1 && rs[0].State == "waiting" && slices.Contains(rs[0].Actions, "approve")
	})

	// The user says no in the native dialog: nothing changes on the remote.
	rig.setAnswer(false)
	if _, err := api.Approve("box", f.repo, run.ID); err == nil || !strings.Contains(err.Error(), "not approved in Flint") {
		t.Fatalf("Approve answered no = %v", err)
	}
	if got := f.runState(f.repo); got != workflows.StateWaiting {
		t.Fatalf("the run is %s after a refused approval", got)
	}
	titles, messages := rig.dialogs()
	// The first dialog is the first-use one only for the Hub's own Confirm (not a.ask).
	if len(titles) != 1 || !strings.HasPrefix(titles[0], "On Build box: ") || !strings.Contains(messages[0], "Flint on Build box asks:") ||
		!strings.Contains(messages[0], "Asked by Flint's desktop app on another computer, over ssh.") {
		t.Fatalf("dialog = %q %q", titles, messages)
	}
	// Yes: the run passes the gate and finishes.
	rig.setAnswer(true)
	if _, err := api.Approve("box", f.repo, run.ID); err != nil {
		t.Fatal(err)
	}
	untilT(t, "the run done", func() bool { return f.runState(f.repo) == workflows.StateDone })
	rs, _ := api.Runs("box", f.repo)
	if len(rs) != 1 || rs[0].State != "done" {
		t.Errorf("Runs after the approval = %+v", rs)
	}
}

// What the remote denies stays denied: a folder in Restricted Mode on the
// remote refuses the run with the remote's own message and nothing is
// started; nothing of the desktop's own trust is consulted.
func TestRemoteWorkspaceRestrictedFolderRefusesRuns(t *testing.T) {
	f := newDlgFixture(t, 0, dlgItems())
	reg, _ := cli.NewRegistry(f.app.cliCommands())
	rig := newRemoteRig(t, f.app, reg, true, sshTree{})
	if err := f.app.setTrust(f.repo, false); err != nil {
		t.Fatal(err)
	}
	// The desktop trusts the same path locally: it must not matter.
	rig.desk.state.TrustedFolders = []string{f.repo}
	info, err := rig.api.Open("box")
	if err != nil || info.Folders[0].Trusted {
		t.Fatalf("Open = %+v, %v (the folder is in Restricted Mode on the remote)", info, err)
	}
	before := len(f.wf.Runs())
	_, err = rig.api.StartRun("box", f.repo, "ship", "Add a thing", "fake")
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "restricted") {
		t.Fatalf("StartRun = %v, want the remote's Restricted Mode message", err)
	}
	if len(f.wf.Runs()) != before {
		t.Error("a run was made in a folder in Restricted Mode")
	}
}

// Tasks and chats: a task is created on the remote, listed with its chat,
// refuses a message while the agent works, and Stop ends the chat and keeps
// the worktree.
func TestRemoteWorkspaceTasksAndChats(t *testing.T) {
	f := newDlgFixture(t, 0, dlgItems())
	reg, _ := cli.NewRegistry(f.app.cliCommands())
	rig := newRemoteRig(t, f.app, reg, true, sshTree{})
	api := rig.api
	if _, err := api.Open("box"); err != nil {
		t.Fatal(err)
	}
	task, err := api.NewTask("box", f.repo, "Fix the flaky test", "fake")
	if err != nil || task.ID == "" {
		t.Fatalf("NewTask = %+v, %v", task, err)
	}
	f.waitStarts()
	chat := f.firstChat(t, task.ID)
	f.driver.waitPrompts(t, chat, 1)
	tasks, err := api.Tasks("box", f.repo)
	if err != nil || len(tasks) != 1 || tasks[0].ID != task.ID || tasks[0].Worktree == "" {
		t.Fatalf("Tasks = %+v, %v", tasks, err)
	}
	chats, err := api.Chats("box", f.repo)
	if err != nil || len(chats) != 1 || chats[0].ID != chat || chats[0].Task != task.ID || !chats[0].Live {
		t.Fatalf("Chats = %+v, %v", chats, err)
	}
	// The chat's turn runs: a message is refused with the machine's reason.
	if err := api.SendMessage("box", f.repo, chat, "also the other one"); err == nil || !strings.Contains(err.Error(), "still working") {
		t.Errorf("SendMessage to a working chat = %v", err)
	}
	// Transcript events come with their numbers; later calls get only the new ones.
	tr := f.app.transcript.Load()
	tr.observe(as.Event{SessionID: chat, Seq: 1, Kind: as.KindUserMessage, Text: "Fix the flaky test"})
	tr.observe(as.Event{SessionID: chat, Seq: 2, Kind: as.KindMessageChunk, Text: "Looking\x1b[31m at it"})
	got, err := api.ChatEvents("box", f.repo, chat, 0)
	if err != nil || len(got.Events) != 2 || got.Last != 2 || got.Reset || got.Events[1].Text != "Looking[31m at it" {
		t.Fatalf("ChatEvents = %+v, %v", got, err)
	}
	tr.observe(as.Event{SessionID: chat, Seq: 3, Kind: as.KindTurnEnd, StopReason: as.StopEndTurn})
	got, err = api.ChatEvents("box", f.repo, chat, got.Last)
	if err != nil || len(got.Events) != 1 || got.Events[0].Seq != 3 || got.Reset {
		t.Fatalf("ChatEvents after = %+v, %v", got, err)
	}
	if got, err = api.ChatEvents("box", f.repo, chat, 99); err != nil || !got.Reset {
		t.Errorf("a number ahead of the transcript must reset: %+v, %v", got, err)
	}
	// Stop keeps the worktree.
	if err := api.StopTask("box", f.repo, task.ID); err != nil {
		t.Fatal(err)
	}
	f.driver.mu.Lock()
	stopped := slices.Clone(f.driver.stopped)
	f.driver.mu.Unlock()
	if !slices.Contains(stopped, chat) {
		t.Errorf("the chat was not stopped: %v", stopped)
	}
	if st, err := os.Stat(tasks[0].Worktree); err != nil || !st.IsDir() {
		t.Errorf("the worktree is gone: %v", err)
	}
}

// Permission questions: the desktop lists the open one, Allow is asked in the
// native dialog and answers once; Deny refuses on the remote.
func TestRemoteWorkspaceQuestions(t *testing.T) {
	for _, tc := range []struct {
		name  string
		allow bool
		yes   bool
		want  string // the option the driver was answered with
	}{
		{"allow once after a yes", true, true, "toolu_0123456789abcdef/allow"},
		{"deny", false, true, "toolu_0123456789abcdef/reject"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, d, chat := askingApp(t)
			folder := a.agentMgr.Questions()[0].Cwd
			a.orch = orchestrate.New()
			if err := a.orch.Register(orchestrate.Node{ID: chat, Agent: "fake", Cwd: folder}); err != nil {
				t.Fatal(err)
			}
			a.roots = []string{folder}
			cmds := (&AgentChatAPI{app: a})
			reg, err := cli.NewRegistry(append(cmds.cliCommands(), cmds.viewCommands()...))
			if err != nil {
				t.Fatal(err)
			}
			rig := newRemoteRig(t, a, reg, true, sshTree{})
			if _, err := rig.api.Open("box"); err != nil {
				t.Fatal(err)
			}
			qs, err := rig.api.Questions("box", folder)
			if err != nil || len(qs) != 1 || qs[0].Chat != chat || qs[0].Request != "toolu_0123456789abcdef" || strings.Contains(qs[0].Input, "ghp_") {
				t.Fatalf("Questions = %+v, %v", qs, err)
			}
			if tc.allow {
				rig.setAnswer(tc.yes)
				if err := rig.api.Allow("box", folder, chat, qs[0].Request); err != nil {
					t.Fatal(err)
				}
				titles, _ := rig.dialogs()
				if len(titles) != 1 || !strings.HasPrefix(titles[0], "On Build box: Allow ") {
					t.Errorf("dialogs = %q", titles)
				}
			} else if err := rig.api.Deny("box", folder, chat, qs[0].Request); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-d.answered:
				if got != tc.want {
					t.Errorf("answered %q, want %q", got, tc.want)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the agent was not answered")
			}
			if qs, _ := rig.api.Questions("box", folder); len(qs) != 0 {
				t.Errorf("the question is still open: %+v", qs)
			}
			if _, messages := rig.dialogs(); tc.allow && len(messages) == 1 && !strings.Contains(messages[0], "This allows this one call.") {
				t.Errorf("the dialog does not say it allows one call: %q", messages[0])
			}
		})
	}
}

// A question the user declines in the dialog is not answered on the remote.
func TestRemoteWorkspaceAllowDeclinedAnswersNothing(t *testing.T) {
	a, d, chat := askingApp(t)
	folder := a.agentMgr.Questions()[0].Cwd
	// The chat is the folder's, as in the app: the remote session lets a
	// command touch only a chat its folder's chat list names.
	a.orch = orchestrate.New()
	if err := a.orch.Register(orchestrate.Node{ID: chat, Agent: "fake", Cwd: folder}); err != nil {
		t.Fatal(err)
	}
	a.roots = []string{folder}
	cmds := &AgentChatAPI{app: a}
	reg, _ := cli.NewRegistry(append(cmds.cliCommands(), cmds.viewCommands()...))
	rig := newRemoteRig(t, a, reg, true, sshTree{})
	if _, err := rig.api.Open("box"); err != nil {
		t.Fatal(err)
	}
	rig.setAnswer(false)
	err := rig.api.Allow("box", folder, chat, "toolu_0123456789abcdef")
	if err == nil || !strings.Contains(err.Error(), "not approved in Flint") {
		t.Fatalf("Allow answered no = %v", err)
	}
	select {
	case got := <-d.answered:
		t.Fatalf("the agent was answered %q", got)
	case <-time.After(200 * time.Millisecond):
	}
	if len(a.agentMgr.Questions()) != 1 {
		t.Error("the question was closed")
	}
}

// The remote refuses the desktop in the ways the design lists, with its own
// sentences: a daemon without the flag, a bridge under an agent.
func TestRemoteWorkspaceRefusals(t *testing.T) {
	for _, tc := range []struct {
		name  string
		allow bool
		tree  sshTree
		want  []string
		kind  string
	}{
		{"a daemon without --allow-desktop", false, sshTree{}, []string{"--allow-desktop"}, remote.KindRefused},
		{"a bridge that an agent runs", true, sshTree{underAgent: true}, []string{"agent", "claude"}, remote.KindRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDlgFixture(t, 0, dlgItems())
			reg, _ := cli.NewRegistry(f.app.cliCommands())
			rig := newRemoteRig(t, f.app, reg, tc.allow, tc.tree)
			_, err := rig.api.Open("box")
			if err == nil {
				t.Fatal("Open was accepted")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err, w)
				}
			}
			if st := rig.api.Status("box"); st.State != remote.StateFailed || st.Kind != tc.kind {
				t.Errorf("status = %+v", st)
			}
			if _, err := rig.api.Runs("box", f.repo); err == nil {
				t.Error("a read worked on a refused link")
			}
		})
	}
}

// The desktop app's own socket refuses the bridge with its own sentence.
func TestRemoteWorkspaceTheDesktopAppRefusesTheBridge(t *testing.T) {
	f := newDlgFixture(t, 0, dlgItems())
	reg, _ := cli.NewRegistry(f.app.cliCommands())
	// Not headless: no remote options at all.
	cfg, _ := os.MkdirTemp("/tmp", "frm")
	t.Cleanup(func() { _ = os.RemoveAll(cfg) })
	t.Setenv("FLINT_CONFIG_DIR", cfg)
	t.Setenv("XDG_RUNTIME_DIR", cfg)
	srv, err := clisock.Start(clisock.Options{Paths: clisock.PathsFor(cfg), Registry: reg, Classify: func(int) cli.Caller { return cli.Caller{} }})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	var out, errb strings.Builder
	_ = out
	_ = errb
	p := clisock.PathsFor(cfg)
	r, w := pipeT(t)
	done := make(chan int, 1)
	go func() { done <- clisock.Bridge(t.Context(), p, r, w.w, &errb) }()
	line := make([]byte, 4096)
	n, _ := w.r.Read(line)
	if !strings.Contains(string(line[:n]), clisock.RefusedDesktop) {
		t.Errorf("the bridge relayed %q", line[:n])
	}
	<-done
}

// After a dropped connection the link reconnects, lists the same run, and a
// chat continues from the last event it showed without duplicates.
func TestRemoteWorkspaceReconnects(t *testing.T) {
	f := newDlgFixture(t, 0, dlgItems())
	reg, _ := cli.NewRegistry(f.app.cliCommands())
	rig := newRemoteRig(t, f.app, reg, true, sshTree{})
	api := rig.api
	if _, err := api.Open("box"); err != nil {
		t.Fatal(err)
	}
	run, err := api.StartRun("box", f.repo, "ship", "Add a thing", "fake")
	if err != nil {
		t.Fatal(err)
	}
	f.waitStarts()
	chat := f.firstChat(t, f.taskOf(t, f.repo))
	tr := f.app.transcript.Load()
	tr.observe(as.Event{SessionID: chat, Seq: 1, Kind: as.KindMessageChunk, Text: "one"})
	tr.observe(as.Event{SessionID: chat, Seq: 2, Kind: as.KindMessageChunk, Text: "two"})
	first, err := api.ChatEvents("box", f.repo, chat, 0)
	if err != nil || first.Last != 2 {
		t.Fatalf("ChatEvents = %+v, %v", first, err)
	}

	pids := rig.pids()
	if err := syscall.Kill(pids[len(pids)-1], syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	untilT(t, "the connection to show as lost", func() bool {
		s := rig.state()
		return s == remote.StateReconnecting || s == remote.StateConnected && len(rig.pids()) > len(pids)
	})
	if _, err := api.Runs("box", f.repo); rig.state() == remote.StateReconnecting && (err == nil || !errors.Is(err, remote.ErrNotConnected)) {
		t.Errorf("a read while down = %v", err)
	}
	untilT(t, "the connection back", func() bool { return rig.state() == remote.StateConnected && len(rig.pids()) > len(pids) })

	runs, err := api.Runs("box", f.repo)
	if err != nil || len(runs) != 1 || runs[0].ID != run.ID {
		t.Fatalf("Runs after the reconnect = %+v, %v", runs, err)
	}
	tr.observe(as.Event{SessionID: chat, Seq: 3, Kind: as.KindMessageChunk, Text: "three"})
	again, err := api.ChatEvents("box", f.repo, chat, first.Last)
	if err != nil || len(again.Events) != 1 || again.Events[0].Seq != 3 || again.Reset {
		t.Errorf("ChatEvents after the reconnect = %+v, %v", again, err)
	}
	// A daemon that restarted has no transcript for the old numbers: reset.
	f.app.transcript.Store(newTranscripts(nil))
	f.app.transcript.Load().observe(as.Event{SessionID: chat, Seq: 1, Kind: as.KindMessageChunk, Text: "after the restart"})
	if got, err := api.ChatEvents("box", f.repo, chat, 3); err != nil || !got.Reset || len(got.Events) != 1 {
		t.Errorf("after a daemon restart = %+v, %v", got, err)
	}
	// Every ssh process this test made ends with the Hub.
	rig.desk.remote.Detach()
	for _, pid := range rig.pids() {
		untilT(t, "ssh "+strconv.Itoa(pid)+" gone", func() bool { return syscall.Kill(pid, 0) == syscall.ESRCH })
	}
}

// pipeT is a pair of in-memory streams for the bridge's stdin and stdout.
type pipePair struct {
	r *os.File
	w *os.File
}

func pipeT(t *testing.T) (in *os.File, out pipePair) {
	t.Helper()
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { inR.Close(); inW.Close(); outR.Close(); outW.Close() })
	return inR, pipePair{r: outR, w: outW}
}
