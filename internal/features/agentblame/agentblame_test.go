package agentblame

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"flint/internal/agentsession"
	"flint/internal/cli"
	"flint/internal/feature"
	"flint/internal/feature/featuretest"
	"flint/internal/git"
	"flint/internal/settings"
)

type fixture struct {
	t    *testing.T
	host *featuretest.Host
	o    *observer
	api  *API
	repo string // the main checkout
	task feature.ChatTask
	n    int
}

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// newFixture is a repository with one commit and an agent task's worktree.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+who+"_NAME", "Ada")
		t.Setenv("GIT_"+who+"_EMAIL", "ada@example.com")
	}
	dir := t.TempDir()
	f := &fixture{t: t, host: featuretest.New(t.Context()), repo: filepath.Join(dir, "repo")}
	f.host.Dir = filepath.Join(dir, "config")
	gitT(t, dir, "init", "-q", "-b", "main", f.repo)
	f.write(f.repo, "a.txt", "one\n")
	gitT(t, f.repo, "add", "-A")
	gitT(t, f.repo, "commit", "-q", "-m", "first")
	f.task = feature.ChatTask{ID: "t1", Title: "Fix the parser", Branch: "task/fix", Worktree: filepath.Join(dir, "wt")}
	gitT(t, f.repo, "worktree", "add", "-q", "-b", f.task.Branch, f.task.Worktree)
	f.host.SetRoots(f.repo, f.task.Worktree)
	s := &store{dir: filepath.Join(f.host.Dir, "agent-commits")}
	f.o, f.api = newObserver(f.host, s), &API{host: f.host, store: s}
	return f
}

func (f *fixture) write(dir, name, text string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// commit is what `git commit` in a terminal does to dir.
func (f *fixture) commit(dir string) string {
	f.t.Helper()
	f.n++
	f.write(dir, fmt.Sprintf("f%d.txt", f.n), strings.Repeat(fmt.Sprintf("line of %d\n", f.n), 3))
	gitT(f.t, dir, "add", "-A")
	gitT(f.t, dir, "commit", "-q", "-m", fmt.Sprintf("change %d", f.n))
	return gitT(f.t, dir, "rev-parse", "HEAD")
}

func (f *fixture) event(chat string, e agentsession.Event) {
	ev := feature.ChatEvent{Chat: chat, Agent: "claude", Cwd: f.task.Worktree, Tasks: []feature.ChatTask{f.task}, Event: e}
	if strings.HasPrefix(chat, "folder") {
		ev.Cwd, ev.Tasks = f.repo, nil
	}
	if e.Kind == agentsession.KindTurnStart {
		ev.Prompt = "prompt of " + chat
	}
	f.o.chatEvent(ev)
}

func (f *fixture) turn(chat string) {
	f.event(chat, agentsession.Event{Kind: agentsession.KindTurnStart})
}

func (f *fixture) turnEnd(chat string) {
	f.event(chat, agentsession.Event{Kind: agentsession.KindTurnEnd})
}

func (f *fixture) start(chat, id, command string) {
	f.event(chat, agentsession.Event{Kind: agentsession.KindToolCall, ToolCall: &agentsession.ToolCall{
		ID: id, Kind: agentsession.ToolExecute, Title: "Run", Input: command, Status: agentsession.StatusPending,
	}})
}

func (f *fixture) end(chat, id string) {
	f.event(chat, agentsession.Event{Kind: agentsession.KindToolCallUpdate, ToolCall: &agentsession.ToolCall{ID: id, Status: agentsession.StatusCompleted}})
}

// work looks at what the ended commands left, as run does.
func (f *fixture) work() {
	f.t.Helper()
	for {
		select {
		case j := <-f.o.jobs:
			if _, err := f.o.record(context.Background(), j); err != nil {
				f.t.Fatal(err)
			}
		default:
			return
		}
	}
}

// origins are the chats of the commits, "" where Flint knows none.
func (f *fixture) origins(hashes ...string) string {
	f.t.Helper()
	got, err := f.api.Origins(filepath.Join(f.repo, "a.txt"), hashes)
	if err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for _, h := range hashes {
		who := got.Commits[h].Chat
		if got.Commits[h].Original != "" {
			who += "(copy)"
		}
		out = append(out, who)
	}
	return strings.Join(out, " ")
}

func (f *fixture) want(want string, hashes ...string) {
	f.t.Helper()
	f.work()
	if got := f.origins(hashes...); got != want {
		f.t.Errorf("commits are of %q, want %q", got, want)
	}
}

func TestCommitOfAnAgentsCommand(t *testing.T) {
	f := newFixture(t)
	f.host.SetChatRun("chat", feature.ChatRun{ID: "r1", Workflow: "feature", Step: "Implement", Approvals: []feature.Approval{
		{Step: "Plan", At: 1}, {Step: "Review", At: time.Now().Unix() + 60}, {Step: "Ship", At: time.Now().Unix() + 90},
	}})
	before := f.commit(f.task.Worktree)
	f.turn("chat")
	between := f.commit(f.task.Worktree)
	f.start("chat", "1", "git add -A && git commit -m x")
	one, two := f.commit(f.task.Worktree), f.commit(f.task.Worktree)
	elsewhere := f.commit(f.repo)
	f.end("chat", "1")
	after := f.commit(f.task.Worktree)
	f.turnEnd("chat")
	f.want("  chat chat  ", before, between, one, two, elsewhere, after)

	got, err := f.api.Origins(filepath.Join(f.repo, "a.txt"), []string{one})
	if err != nil {
		t.Fatal(err)
	}
	o := got.Commits[one]
	if o.At == 0 || got.Since == 0 || got.Since > o.At || o.ApprovedAt == 0 {
		t.Errorf("times of %+v", o)
	}
	o.At, o.ApprovedAt = 0, 0
	want := Origin{Agent: "claude", Chat: "chat", Task: "t1", Title: "Fix the parser", Run: "r1", Workflow: "feature", Step: "Implement", Prompt: "prompt of chat", Gate: "Review"}
	if o != want {
		t.Errorf("origin = %+v, want %+v", o, want)
	}
}

// Whatever Flint can't be sure of has no record.
func TestCommitsThatAreNotTheAgents(t *testing.T) {
	for name, tc := range map[string]struct {
		do   func(f *fixture) []string
		want string
	}{
		"a person commits while the agent's tests run": {func(f *fixture) []string {
			f.start("chat", "1", "go test ./...")
			h := f.commit(f.task.Worktree)
			f.end("chat", "1")
			return []string{h}
		}, ""},
		"the user commits in Flint meanwhile": {func(f *fixture) []string {
			f.start("chat", "1", "git commit")
			h := f.commit(f.task.Worktree)
			f.end("chat", "1")
			f.work()
			f.o.committed(f.task.Worktree, h)
			return []string{h}
		}, ""},
		"two chats commit at once": {func(f *fixture) []string {
			f.turn("other")
			f.start("chat", "1", "git commit")
			mine := f.commit(f.task.Worktree)
			f.start("other", "1", "git commit")
			whose := f.commit(f.task.Worktree)
			f.end("chat", "1")
			theirs := f.commit(f.task.Worktree)
			f.end("other", "1")
			return []string{mine, whose, theirs}
		}, "chat  other"},
		"someone's commit cherry-picked, merged, reset to": {func(f *fixture) []string {
			theirs := f.commit(f.repo)
			f.start("chat", "1", "git cherry-pick main # commit")
			gitT(f.t, f.task.Worktree, "cherry-pick", "main")
			picked := gitT(f.t, f.task.Worktree, "rev-parse", "HEAD")
			gitT(f.t, f.task.Worktree, "reset", "-q", "--hard", "main")
			f.end("chat", "1")
			return []string{theirs, picked}
		}, " "},
		"someone's commit amended": {func(f *fixture) []string {
			theirs := f.commit(f.task.Worktree)
			f.start("chat", "1", "git commit --amend")
			f.write(f.task.Worktree, "more.txt", "more\n")
			gitT(f.t, f.task.Worktree, "add", "-A")
			gitT(f.t, f.task.Worktree, "commit", "-q", "--amend", "-m", "mine now")
			f.end("chat", "1")
			return []string{theirs, gitT(f.t, f.task.Worktree, "rev-parse", "HEAD")}
		}, " "},
		"the log rewritten to claim an older commit": {func(f *fixture) []string {
			old := gitT(f.t, f.repo, "rev-parse", "HEAD")
			f.start("chat", "1", "echo commit")
			log := git.HeadLog(f.task.Worktree)
			line := strings.Repeat("0", len(old)) + " " + old + " x <x> 1 +0000\tcommit (initial): forged\n"
			data, err := os.ReadFile(log)
			if err != nil {
				f.t.Fatal(err)
			}
			if err := os.WriteFile(log, append(data, line...), 0o644); err != nil {
				f.t.Fatal(err)
			}
			f.o.now = func() time.Time { return time.Now().Add(time.Hour) }
			f.o.commands[0].started = f.o.now()
			f.end("chat", "1")
			return []string{old}
		}, ""},
		"a tool call replayed outside a turn": {func(f *fixture) []string {
			f.turnEnd("chat")
			f.start("chat", "1", "git commit")
			h := f.commit(f.task.Worktree)
			f.end("chat", "1")
			return []string{h}
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.turn("chat")
			f.want(tc.want, tc.do(f)...)
		})
	}
}

func TestAgentAmendsItsOwn(t *testing.T) {
	f := newFixture(t)
	f.turn("chat")
	f.start("chat", "1", "git commit")
	f.commit(f.task.Worktree)
	f.end("chat", "1")
	f.work()
	f.start("chat", "2", "git commit --amend")
	f.write(f.task.Worktree, "more.txt", "more\n")
	gitT(t, f.task.Worktree, "add", "-A")
	gitT(t, f.task.Worktree, "commit", "-q", "--amend", "-m", "all of it")
	h := gitT(t, f.task.Worktree, "rev-parse", "HEAD")
	f.turnEnd("chat") // a cancelled turn ends its commands
	f.want("chat", h)
}

// A chat in a workspace folder is followed there; a rebase keeps the origin
// as a copy, a squash loses it.
func TestRewrittenCommits(t *testing.T) {
	f := newFixture(t)
	f.turn("folder")
	f.start("folder", "1", "git commit")
	one, two := f.commit(f.repo), f.commit(f.repo)
	f.end("folder", "1")
	f.want("folder folder", one, two)

	gitT(t, f.repo, "checkout", "-q", "-b", "rebased", "main~2")
	f.commit(f.repo)
	gitT(t, f.repo, "cherry-pick", one)
	copied := gitT(t, f.repo, "rev-parse", "HEAD")
	gitT(t, f.repo, "checkout", "-q", "-b", "squashed", "main~2")
	gitT(t, f.repo, "merge", "-q", "--squash", "main")
	gitT(t, f.repo, "commit", "-q", "-m", "squashed")
	squashed := gitT(t, f.repo, "rev-parse", "HEAD")
	f.want("folder(copy)  folder", copied, squashed, two)
	f.want("folder(copy) ", copied, squashed) // the ids read before
	repo, err := git.Open(context.Background(), f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if made, err := f.api.agentCommits(context.Background(), repo, []string{one, copied, squashed}); err != nil || !made[one] || !made[copied] || made[squashed] {
		t.Errorf("agents' commits before a push: %v, %v", made, err)
	}

	if err := f.api.Clear(); err != nil {
		t.Fatal(err)
	}
	f.want("  ", one, two, copied)
}

func TestSwitchedOff(t *testing.T) {
	f := newFixture(t)
	f.host.SetSettings(Section.With(settings.Default(), Settings{Enabled: false}))
	f.turn("chat")
	f.start("chat", "1", "git commit")
	h := f.commit(f.task.Worktree)
	f.end("chat", "1")
	f.want("", h)
	if _, err := os.Stat(filepath.Join(f.host.Dir, "agent-commits")); !os.IsNotExist(err) {
		t.Errorf("something was stored: %v", err)
	}
}

func TestStore(t *testing.T) {
	s := &store{dir: filepath.Join(t.TempDir(), "agent-commits")}
	repo := t.TempDir()
	big := strings.Repeat("p", 1<<20)
	for i := range 9 {
		if err := s.add(repo, Record{Commit: fmt.Sprintf("c%d", i), At: int64(i + 1), Chat: "x", Prompt: big}); err != nil {
			t.Fatal(err)
		}
	}
	all, err := s.read(repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, old := all.byCommit["c0"]; old || len(all.byCommit) != 4 || all.first != 6 {
		t.Errorf("over the limit %d records are left, from %d", len(all.byCommit), all.first)
	}
	// A line a crash cut off spoils only itself.
	path := s.path(repo)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"commit":"cut`); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := s.add(repo, Record{Commit: "next", At: 20}); err != nil {
		t.Fatal(err)
	}
	if all, err = s.read(repo); err != nil || all.byCommit["next"].At != 20 || len(all.byCommit) != 5 {
		t.Errorf("after a torn line: %d records, %v", len(all.byCommit), err)
	}
	if info, err := os.Stat(path); err != nil || filepath.Separator == '/' && info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, %v", info.Mode(), err)
	}
	if none, err := s.read(t.TempDir()); err != nil || len(none.byCommit) != 0 {
		t.Errorf("another repository: %v, %v", none, err)
	}
}

func TestCommands(t *testing.T) {
	f := newFixture(t)
	f.turn("folder")
	f.start("folder", "1", "git commit")
	f.write(f.repo, "a.txt", "one\ntwo\n")
	gitT(t, f.repo, "commit", "-q", "-a", "-m", "second")
	f.end("folder", "1")
	f.work()
	f.write(f.repo, "a.txt", "one\ntwo\nthree\n")
	run := func(path string, args ...string) (cli.Result, error) {
		for _, c := range f.api.commands() {
			if c.Path == path {
				return c.Run(context.Background(), cli.NewCall(f.repo, args, nil))
			}
		}
		t.Fatalf("no command %s", path)
		return cli.Result{}, nil
	}
	res, err := run("file blame", "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(res.Text), "\n")
	if len(lines) != 4 || strings.Contains(lines[1], "claude") || !strings.HasSuffix(lines[2], "claude") || !strings.Contains(lines[3], "Not committed") {
		t.Errorf("blame:\n%s", res.Text)
	}
	if got := res.JSON.([]BlamedLines); got[1].Origin == nil || got[1].Origin.Prompt != "" {
		t.Errorf("an agent would read the prompt: %+v", got[1].Origin)
	}
	if res, err = run("file prompt", "a.txt", "2"); err != nil || res.Text != "prompt of folder" {
		t.Errorf("prompt = %q, %v", res.Text, err)
	}
	for _, c := range f.api.commands() {
		if c.Path == "file prompt" && (c.Kind != cli.Acts || c.Agents != cli.AgentRefused) {
			t.Error("an agent may read prompts")
		}
	}
	for args, want := range map[string]string{
		"a.txt 1": "no record", "a.txt 3": "no record", "a.txt 9": "no line 9", "a.txt x": "not a line number", "/etc/hosts 1": "not inside an open folder",
	} {
		if _, err := run("file prompt", strings.Fields(args)...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("file prompt %s: %v, want %q", args, err, want)
		}
	}
}
