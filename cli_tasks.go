package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"flint/internal/agenttask"
	"flint/internal/cli"
	"flint/internal/git"
	"flint/internal/risk"
)

// The agent tasks' commands of the flint command line (`flint task …`):
// what the Agent Tasks panel does, through TaskAPI's own methods. Where the
// panel's next step is the UI's (starting a new task's chat), Go takes it,
// as it does for the tasks features make.

func (t *TaskAPI) cliCommands() []cli.Command {
	idArg := []cli.Arg{{Name: "task", Max: 128}}
	return []cli.Command{
		{
			Path: "task list", Summary: "List the agent tasks of the folder's repository", Kind: cli.Reads, Folder: true,
			Flags: []cli.Flag{{Name: "all", Usage: "the tasks of every folder open in Flint"}},
			Run:   t.cliList,
		},
		{
			Path: "task show", Summary: "Show a task: state, branch, worktree, pull request", Kind: cli.Reads, Args: idArg,
			Run: func(_ context.Context, c *cli.Call) (cli.Result, error) {
				v, err := t.cliView(c.Arg(0))
				if err != nil {
					return cli.Result{}, err
				}
				return cli.Result{Text: taskText(v) + t.stuckLines(v.ID), JSON: v}, nil
			},
		},
		{
			Path: "task new", Summary: "Hand a description to an agent in a new branch and worktree", Kind: cli.Acts, Folder: true,
			Flags: []cli.Flag{
				{Name: "description", Value: "<text>", Usage: "what the agent should do", Required: true, File: true, Max: agenttask.MaxPrompt},
				{Name: "agent", Value: "<agent>", Usage: "who works on it (default: the default agent)", Max: 200},
				{Name: "base", Value: "<branch>", Usage: "the local branch to start from (default: the folder's current one)", Max: 256},
				{Name: "expect", Value: "<glob>,<glob>", Usage: "where you expect the agent to work (src/**, *.go): task diff marks the files outside", Max: agenttask.MaxExpectedText},
			},
			Help: "Like New Agent Task…: the folder must be open in Flint. Flint starts the chat, or queues the task\n" +
				"when agentTasks.maxParallel tasks work already.\n" +
				"--expect takes globs relative to the worktree, as a defined agent's scope: a folder (src), a folder's\n" +
				"files (src/**) or a name at any depth (*.go). A review aid only: the agent is not stopped from editing\n" +
				"elsewhere. Without it, a defined agent's scope marks the changes, if it declares one.",
			Agents: cli.AgentAsks,
			Run:    t.cliNew,
		},
		{
			Path: "task stop", Summary: "Stop the task's running chats and keep its worktree", Kind: cli.Acts, Args: idArg,
			Help: "Like the Stop button of the Agent Tasks panel. The task, its branch and its worktree stay.",
			Run:  t.cliStop,
		},
		{
			Path: "task start", Summary: "Start a queued task now", Kind: cli.Acts, Args: idArg,
			Agents: cli.AgentAsks, AgentCheck: t.agentTaskCheck,
			Run: t.cliStart,
		},
		{
			Path: "task prepare", Summary: "Run the repository's command that prepares the task's worktree", Kind: cli.Acts, Args: idArg, Waits: true,
			Help: "The run configuration of .flint/run.json with preparesWorktree. Flint runs it by itself before the task's\n" +
				"agent starts; this runs it again, or for the first time when you had not allowed it. Flint shows a command\n" +
				"you have not allowed yet in its own dialog first; the command waits for your answer and for the run.",
			Run: t.cliPrepare,
		},
		{
			Path: "task diff", Summary: "List the files a task changed since its base, with line counts", Kind: cli.Reads, Args: idArg,
			Flags: []cli.Flag{{Name: "plain", Usage: "in file order, without the reasons"}},
			Help: "The files come in the order of the Agent Tasks panel: first those a person should look at (changed lines\n" +
				"no test ran, a changed API, sensitive paths, large changes), then the rest, last what is mechanical\n" +
				"(renames, formatting, generated code). Each says why it is where it is. Test coverage counts only when\n" +
				"it was measured on exactly this code: flint task coverage measures it.\n" +
				"With --json, files stay in file order and risk has the order, the reasons and the changed blocks.",
			Run: t.cliDiff,
		},
		{
			Path: "task coverage", Summary: "Run the tests of what a task changed, with coverage", Kind: cli.Acts, Args: idArg, Waits: true,
			Help: "Like “Tests not measured” in the Agent Tasks panel: the tests run in Flint's Tests tab, one project after\n" +
				"the other, and the command waits for them. Needs a trusted folder; the worktree of a confined agent is\n" +
				"tested in a sandbox. The task's files are then ordered by what the tests ran (flint task diff).",
			Run: t.cliCoverage,
		},
		{
			Path: "task testcheck", Summary: "Check whether a task's changed tests fail without its change", Kind: cli.Acts, Waits: true,
			Args: []cli.Arg{{Name: "task", Max: 128}, {Name: "test", Optional: true, Max: 1024}},
			Help: "Copies the task's worktree to a private folder, runs the tests the task added or changed (or the one named)\n" +
				"there, puts the changed code back as it was before the task and runs them again. A test that still passes\n" +
				"does not notice the change. Needs a trusted folder; the worktree of a confined agent is tested in a sandbox.",
			Run: t.cliTestCheck,
		},
		{
			Path: "task compare", Summary: "Compare the tasks of a group, file by file", Kind: cli.Reads,
			Args: []cli.Arg{{Name: "group", Max: 128}},
			Run:  t.cliCompare,
		},
		{
			Path: "task overlaps", Summary: "List live tasks that also changed the same files", Kind: cli.Reads, Folder: true,
			Help: "File level only: two tasks of the folder's repository that changed the same file may conflict when\n" +
				"the second is merged. Tasks of one group overlap by design and are not listed. Not a merge preview.",
			Run: t.cliOverlaps,
		},
		{
			Path: "task update", Summary: "Merge the task's base into its branch (Update from base)", Kind: cli.Acts, Args: idArg,
			Agents: cli.AgentAsks, AgentCheck: t.agentTaskCheck,
			Run: func(_ context.Context, c *cli.Call) (cli.Result, error) {
				files, err := t.UpdateFromBase(c.Arg(0))
				if err != nil {
					return cli.Result{}, err
				}
				if files == nil {
					files = []string{}
				}
				res := cli.Result{Text: "Updated from base.", JSON: map[string]any{"conflicts": files}}
				if len(files) > 0 {
					res.Text = "Conflicts to resolve in the task's worktree:\n  " + strings.Join(files, "\n  ")
					res.Exit = cli.ExitFailed
				}
				return res, nil
			},
		},
		{
			Path: "task merge", Summary: "Merge the task's branch into its base", Kind: cli.Acts, Args: idArg,
			Agents: cli.AgentAsks, AgentCheck: t.agentTaskCheck,
			Run: func(_ context.Context, c *cli.Call) (cli.Result, error) {
				r, err := t.Merge(c.Arg(0))
				if err != nil {
					return cli.Result{}, err
				}
				if r.Conflicts == nil {
					r.Conflicts = []string{}
				}
				res := cli.Result{Text: "Merged into " + r.Into, JSON: r}
				if !r.Merged {
					res.Text = fmt.Sprintf("Not merged: these files conflict in %s:\n  %s", r.Into, strings.Join(r.Conflicts, "\n  "))
					res.Exit = cli.ExitFailed
				}
				return res, nil
			},
		},
		{
			Path: "task pr", Summary: "Push the branch and open a pull request", Kind: cli.Acts, Args: idArg,
			Agents: cli.AgentAsks, AgentCheck: t.agentTaskCheck,
			Flags: []cli.Flag{{Name: "preview", Usage: "print the title and the description instead, and publish nothing"}},
			Help: "Flint shows what it will push in its own dialog first; the command waits for your answer.\n" +
				"The description is the task's text and what Flint recorded: the acceptance criteria with the state of each,\n" +
				"the workflow's script steps and checks, which changed lines the tests ran, and the files to look at first\n" +
				"(agentTasks.pullRequestEvidence leaves that out).",
			Run: func(ctx context.Context, c *cli.Call) (cli.Result, error) {
				if c.Bool("preview") {
					p, err := t.PullRequestText(ctx, c.Arg(0))
					if err != nil {
						return cli.Result{}, err
					}
					return cli.Result{Text: p.Title + "\n\n" + p.Body, JSON: p}, nil
				}
				url, err := t.CreatePullRequest(c.Arg(0))
				if err != nil {
					return cli.Result{}, err
				}
				return cli.Result{Text: url, JSON: map[string]string{"url": url}}, nil
			},
		},
		{
			Path: "task repair", Summary: "Keep CI green: let the task's agent repair its pull request's CI", Kind: cli.Acts, Args: idArg,
			Flags: []cli.Flag{{Name: "push-without-asking", Usage: "let Flint push the agent's commits to this pull request without asking you each time"}},
			Human: true,
			Help: "When the checks of the task's pull request fail, Flint sends the failed step's log to the task's agent,\n" +
				"which fixes and commits, at most ci.repairAttempts times. Then Flint waits for your yes to push the commit\n" +
				"(flint task repair-push). It stops by itself when CI is green or when something needs you, and says why in\n" +
				"flint task show. --push-without-asking needs the sandbox for agent tasks.\n" +
				"Flint asks you first in its own dialog; agents, and processes that did not come from a terminal, are refused.",
			Ask: t.cliRepairQuestion,
			Run: t.cliRepair,
		},
		{
			Path: "task repair-push", Summary: "Push the CI fix that waits for you", Kind: cli.Acts, Args: idArg, Human: true,
			Help: "Flint names the commit and its files in its own dialog first. It pushes to the task's branch, never with\n" +
				"force, and goes on watching CI.",
			Ask: t.cliRepairPushQuestion,
			Run: t.cliRepairPush,
		},
		{
			Path: "task repair-stop", Summary: "Stop repairing CI, with the agent's turn Flint started for it", Kind: cli.Acts, Args: idArg,
			Help: "What the agent committed stays on the branch, not pushed.",
			Run: func(_ context.Context, c *cli.Call) (cli.Result, error) {
				if err := t.StopCIRepair(c.Arg(0)); err != nil {
					return cli.Result{}, err
				}
				return cli.Result{Text: "Flint does not repair this task's CI.", JSON: map[string]any{"ciRepair": nil}}, nil
			},
		},
		{
			Path: "task reviewed", Summary: "Mark a file of the task's changes as reviewed by you (or --unmark it)", Kind: cli.Acts,
			Args:  []cli.Arg{{Name: "task", Max: 128}, {Name: "path", Max: compareMaxPath}},
			Flags: []cli.Flag{{Name: "unmark", Usage: "remove your mark instead"}},
			Human: true,
			Help: "PATH is relative to the task's worktree, as task diff lists it. A mark says that you read the file's\n" +
				"change as it is now: it clears by itself when the file changes again. Only you can mark: Flint asks you\n" +
				"first in its own dialog, and agents, and processes that did not come from a terminal, are refused.",
			Ask: t.cliReviewedQuestion,
			Run: t.cliReviewed,
		},
		{
			Path: "task revert", Summary: "Undo the task's change to one file it changed", Kind: cli.Acts,
			Args:   []cli.Arg{{Name: "task", Max: 128}, {Name: "path", Max: compareMaxPath}},
			Agents: cli.AgentAsks, AgentCheck: t.agentTaskCheck,
			Help: "PATH is relative to the task's worktree, as task diff lists it. The file goes back to its content where\n" +
				"the task's branch left its base: a file the task added is deleted, one it deleted is restored, a rename\n" +
				"is undone. A change already committed on the task's branch is undone by a new commit there, so a merge\n" +
				"carries it. Flint shows what will be lost in its own dialog first; the command waits for your answer.\n" +
				"Refused while the task's agent is working.",
			Run: t.cliRevert,
		},
		{
			Path: "task remove", Summary: "Stop the task's chats, delete its worktree and forget it", Kind: cli.Acts, Args: idArg,
			Agents: cli.AgentAsks, AgentCheck: t.agentTaskCheck,
			Help: "When the worktree has uncommitted or ignored files, or the branch has commits its base lacks,\n" +
				"Flint asks in its own dialog first; the command waits for your answer.",
			Run: t.cliRemove,
		},
	}
}

// agentTaskCheck refuses an agent's command on a task of a repository in
// Restricted Mode (cli.Command.AgentCheck).
func (t *TaskAPI) agentTaskCheck(_ context.Context, c *cli.Call) error {
	if !agenttask.ValidID(c.Arg(0)) {
		return errors.New("invalid task id")
	}
	repo, _, ok := t.app.taskStore().Find(c.Arg(0))
	if !ok {
		return errors.New("no such task (it was removed)")
	}
	if filepath.Base(repo) == ".git" {
		repo = filepath.Dir(repo) // tasks are kept by the repository's git directory
	}
	if !t.app.isTrusted(repo) {
		return fmt.Errorf("the task's repository %s is in Restricted Mode in Flint: agents cannot act on its tasks", repo)
	}
	return nil
}

// cliFolder checks a folder from the command line like the panel's: inside a
// folder open in Flint.
func (t *TaskAPI) cliFolder(folder string) error {
	if folder == "" {
		return errors.New("choose a folder")
	}
	_, err := t.app.rootOf(folder)
	if err != nil {
		return fmt.Errorf("%s is not in a folder open in Flint", folder)
	}
	return nil
}

func (t *TaskAPI) cliList(_ context.Context, c *cli.Call) (cli.Result, error) {
	var views []TaskView
	var err error
	if c.Bool("all") {
		views, err = t.ListAll(t.app.projectRoots())
	} else if err = t.cliFolder(c.Folder); err == nil {
		views, err = t.List(c.Folder)
	}
	if err != nil {
		return cli.Result{}, err
	}
	rows := make([][]string, len(views))
	for i, v := range views {
		state := v.State
		if v.Stale {
			state += " (folder gone)"
		}
		if v.Blocked != "" {
			state += " (" + v.Blocked + ")"
		}
		rows[i] = []string{v.ID, state, v.Agent, v.Branch, cli.Cut(v.Title, 60)}
	}
	text := cli.Table([]string{"TASK", "STATE", "AGENT", "BRANCH", "TITLE"}, rows)
	if len(views) == 0 {
		text = "No agent tasks.\n"
	}
	return cli.Result{Text: text, JSON: views}, nil
}

func (t *TaskAPI) cliOverlaps(_ context.Context, c *cli.Call) (cli.Result, error) {
	if err := t.cliFolder(c.Folder); err != nil {
		return cli.Result{}, err
	}
	overlaps, err := t.Overlaps(c.Folder)
	if err != nil {
		return cli.Result{}, err
	}
	if len(overlaps) == 0 {
		return cli.Result{Text: "No live tasks changed the same files.\n", JSON: overlaps}, nil
	}
	views, err := t.List(c.Folder)
	if err != nil {
		return cli.Result{}, err
	}
	titles := map[string]string{}
	for _, v := range views {
		titles[v.ID] = v.Title
	}
	var b strings.Builder
	for _, o := range overlaps {
		fmt.Fprintf(&b, "%s %s\n", o.Task, cli.Cut(titles[o.Task], 60))
		for _, w := range o.With {
			files := strings.Join(w.Files, ", ")
			if w.More > 0 {
				files += fmt.Sprintf(" and %d more", w.More)
			}
			fmt.Fprintf(&b, "  also changed by %s %s: %s\n", w.Task, cli.Cut(titles[w.Task], 40), files)
		}
	}
	return cli.Result{Text: b.String(), JSON: overlaps}, nil
}

// cliView is one task as the panel shows it.
func (t *TaskAPI) cliView(id string) (TaskView, error) {
	task, err := t.task(id)
	if err != nil {
		return TaskView{}, err
	}
	ctx, cancel := t.ctx(gitTimeout)
	defer cancel()
	dir := task.Worktree
	if !isDir(dir) {
		dir = task.Checkout
	}
	r, err := t.git.repo(ctx, dir)
	if err != nil {
		return TaskView{}, err
	}
	views := []TaskView{t.view(ctx, r, task)}
	t.addUsage(views)
	return views[0], nil
}

// stuckLines says what may mean that an agent of the task is stuck.
func (t *TaskAPI) stuckLines(id string) string {
	text := ""
	for _, s := range (&AgentChatAPI{app: t.app}).Stuck() {
		if slices.Contains(s.Tasks, id) {
			text += "Notice:   the agent " + s.Text + "\n"
		}
	}
	return text
}

func taskText(v TaskView) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s\n", v.ID, v.Title)
	fmt.Fprintf(&b, "State:    %s\n", v.State)
	if v.Error != "" {
		fmt.Fprintf(&b, "Error:    %s\n", v.Error)
	}
	if v.Blocked != "" {
		fmt.Fprintf(&b, "Waits:    %s\n", v.Blocked)
	}
	fmt.Fprintf(&b, "Agent:    %s\n", v.Agent)
	fmt.Fprintf(&b, "Branch:   %s (from %s, %d commit(s) ahead", v.Branch, v.Base, v.Ahead)
	if v.Merged {
		b.WriteString(", merged")
	}
	b.WriteString(")\n")
	fmt.Fprintf(&b, "Worktree: %s", v.Worktree)
	if v.Stale {
		b.WriteString(" (gone)")
	}
	b.WriteString("\n")
	if v.Ports != "" {
		fmt.Fprintf(&b, "Ports:    %s (FLINT_PORT is the first)\n", v.Ports)
	}
	if text := preparationText(v); text != "" {
		fmt.Fprintf(&b, "Prepared: %s\n", text)
	}
	if v.PullRequest != "" {
		fmt.Fprintf(&b, "PR:       %s\n", v.PullRequest)
	}
	if v.CIRepair != nil {
		fmt.Fprintf(&b, "CI:       %s\n", ciRepairText(*v.CIRepair, v.ID))
	}
	if v.Group != "" {
		fmt.Fprintf(&b, "Group:    %s (flint task compare %s)\n", v.Group, v.Group)
	}
	if v.Tokens > 0 {
		fmt.Fprintf(&b, "Usage:    %d tokens, $%.2f\n", v.Tokens, v.CostUSD)
	}
	fmt.Fprintf(&b, "Created:  %s\n", time.Unix(v.CreatedAt, 0).Format("2006-01-02 15:04"))
	return b.String()
}

func (t *TaskAPI) cliNew(_ context.Context, c *cli.Call) (cli.Result, error) {
	if err := t.cliFolder(c.Folder); err != nil {
		return cli.Result{}, err
	}
	views, err := t.CreateGroup(NewTaskGroup{
		Dir: c.Folder, Description: c.String("description"), Base: c.String("base"), Agents: []string{c.String("agent")},
		ExpectedPaths: agenttask.SplitExpected(c.String("expect")),
	})
	if err != nil {
		return cli.Result{}, err
	}
	v := views[0]
	text := fmt.Sprintf("Created task %s on %s in %s", v.ID, v.Branch, v.Worktree)
	if v.State == agenttask.Queued {
		text += "\nIt waits in the queue (flint task start " + v.ID + " starts it now)."
	} else {
		t.startChat(v.ID)
	}
	t.app.tasksChanged()
	if note := t.app.lowPlanNote(v.Agent); note != "" {
		text += "\n" + note
	}
	return cli.Result{Text: text, JSON: v}, nil
}

func (t *TaskAPI) cliPrepare(ctx context.Context, c *cli.Call) (cli.Result, error) {
	v, err := t.Prepare(ctx, c.Arg(0))
	if err != nil {
		return cli.Result{}, err
	}
	res := cli.Result{Text: "Prepared the worktree of task " + v.ID, JSON: v}
	if v.Preparation != agenttask.PrepareDone {
		res.Text = "Preparing the worktree " + preparationText(v)
		if v.PreparationOutput != "" {
			res.Text += "\n\n" + v.PreparationOutput
		}
		res.Exit = cli.ExitFailed
	}
	return res, nil
}

// startChat starts the chat of a task that holds a start slot, as the
// queue and the features' tasks do; startTaskChat releases the slot.
func (t *TaskAPI) startChat(id string) {
	task, err := t.task(id)
	if err != nil {
		t.app.releaseStart(id)
		return
	}
	a := t.app
	a.queue.starts.Add(1)
	go func() {
		defer a.queue.starts.Done()
		a.startTaskChat(task)
	}()
}

func (t *TaskAPI) cliStart(_ context.Context, c *cli.Call) (cli.Result, error) {
	v, err := t.StartNow(c.Arg(0))
	if err != nil {
		return cli.Result{}, err
	}
	if !v.FlintStarts {
		t.startChat(v.ID) // the panel starts this one's chat itself
	}
	return cli.Result{Text: "Started task " + v.ID, JSON: v}, nil
}

func (t *TaskAPI) cliDiff(ctx context.Context, c *cli.Call) (cli.Result, error) {
	st, err := t.Changes(c.Arg(0))
	if err != nil {
		return cli.Result{}, err
	}
	if c.Bool("plain") {
		return cli.Result{Text: taskDiffText(st, nil), JSON: st}, nil
	}
	order, err := t.ReviewOrder(ctx, c.Arg(0))
	if err != nil {
		text := taskDiffText(st, nil) + fmt.Sprintf("In file order, because the changes could not be read: %v\n", err)
		return cli.Result{Text: text, JSON: st}, nil
	}
	return cli.Result{Text: taskDiffText(st, order), JSON: struct {
		TaskChanges
		Risk []risk.File `json:"risk"`
	}{st, order}}, nil
}

// taskDiffText is task diff's table: one row per file, those outside the
// task's expected paths (or its agent's scope) marked as in the panel. With an
// order (ReviewOrder) the files follow it, in its sections, with the reasons.
func taskDiffText(st TaskChanges, order []risk.File) string {
	marker, what := " (outside scope)", "the agent's scope"
	if st.ScopeFrom == scopeFromTask {
		marker, what = " (outside expected paths)", "the task's expected paths"
	}
	outside := make(map[string]bool, len(st.Outside))
	for _, p := range st.Outside {
		outside[p] = true
	}
	reviewed := make(map[string]bool, len(st.Reviewed))
	for _, p := range st.Reviewed {
		reviewed[p] = true
	}
	files, reasons := inRiskOrder(st.Files, order)
	rows := make([][]string, len(files))
	for i, f := range files {
		path := f.Path
		if f.OrigPath != "" {
			path = f.OrigPath + " → " + f.Path
		}
		if outside[f.Path] {
			path += marker
		}
		add, del := fmt.Sprintf("+%d", f.Added), fmt.Sprintf("-%d", f.Deleted)
		if f.Binary {
			add, del = "binary", ""
		}
		if f.Untracked {
			path += " (new)"
		}
		if reviewed[f.Path] {
			path += " (reviewed)"
		}
		rows[i] = []string{add, del, path}
		if len(order) > 0 {
			rows[i] = append(rows[i], reasons[f.Path].Why)
		}
	}
	text := inSections(cli.Table(nil, rows), files, reasons) + fmt.Sprintf("%d file(s) changed, +%d -%d\n", st.Count, st.Added, st.Deleted)
	if len(st.Outside) > 0 {
		text += fmt.Sprintf("%d file(s) outside %s (%s): a review aid, not enforced\n", len(st.Outside), what, strings.Join(st.Scope, ", "))
	}
	if len(st.Reviewed) > 0 {
		text += fmt.Sprintf("%d of %d file(s) reviewed by you\n", len(st.Reviewed), st.Count)
	}
	if st.Count == 0 {
		text = "No changes.\n"
	}
	return text
}

// inRiskOrder sorts files like order and maps their paths to it. A file order
// lacks (it changed in between) comes last.
func inRiskOrder(files []git.FileStat, order []risk.File) ([]git.FileStat, map[string]risk.File) {
	byPath, rank := map[string]risk.File{}, map[string]int{}
	for i, f := range order {
		byPath[f.Path], rank[f.Path] = f, i-len(order)
	}
	files = slices.Clone(files)
	slices.SortStableFunc(files, func(a, b git.FileStat) int { return rank[a.Path] - rank[b.Path] })
	return files, byPath
}

// inSections puts the sections' titles between the lines of table, which has
// one per file.
func inSections(table string, files []git.FileStat, order map[string]risk.File) string {
	if len(order) == 0 {
		return table
	}
	counts := map[string]int{}
	for _, f := range files {
		counts[order[f.Path].Section]++
	}
	var b strings.Builder
	section := ""
	for i, line := range strings.SplitAfter(table, "\n") {
		if i < len(files) {
			if s := order[files[i].Path].Section; s != "" && s != section {
				fmt.Fprintf(&b, "%s (%d)\n", s, counts[s])
				section = s
			}
			b.WriteString("  ")
		}
		b.WriteString(line)
	}
	return b.String()
}

func (t *TaskAPI) cliCompare(_ context.Context, c *cli.Call) (cli.Result, error) {
	cmp, err := t.Compare(c.Arg(0))
	if err != nil {
		return cli.Result{}, err
	}
	header := []string{"FILE"}
	var totals []string
	for _, ct := range cmp.Tasks {
		header = append(header, ct.Task.ID+" ("+ct.Task.Agent+")")
		tot := fmt.Sprintf("%d file(s) +%d -%d", ct.Count, ct.Added, ct.Deleted)
		if ct.Error != "" {
			tot = "error: " + ct.Error
		}
		totals = append(totals, tot)
	}
	rows := make([][]string, 0, len(cmp.Files)+1)
	for _, f := range cmp.Files {
		r := []string{f.Path}
		for _, ch := range f.Changes {
			switch {
			case ch == nil:
				r = append(r, "-")
			case ch.Binary:
				r = append(r, "binary")
			default:
				r = append(r, fmt.Sprintf("+%d -%d", ch.Added, ch.Deleted))
			}
		}
		rows = append(rows, r)
	}
	rows = append(rows, append([]string{"(total)"}, totals...))
	text := cli.Table(header, rows)
	if cmp.Truncated {
		text += "More files changed than are listed.\n"
	}
	return cli.Result{Text: text, JSON: cmp}, nil
}

// cliRemove removes a task. What the panel asks in the web view before it
// deletes work (uncommitted or ignored files, a branch with commits its base
// lacks) Flint asks here in a native dialog, which no program can answer.
func (t *TaskAPI) cliRemove(_ context.Context, c *cli.Call) (cli.Result, error) {
	id := c.Arg(0)
	task, err := t.task(id)
	if err != nil {
		return cli.Result{}, err
	}
	info, err := t.RemoveCheck(id)
	if err != nil {
		return cli.Result{}, err
	}
	var opts RemoveOptions
	if q := removeDiscardQuestion(info); q != "" {
		if !t.app.askUser("Remove the agent task?", fmt.Sprintf("%q (%s): %s", task.Title, task.Branch, q), "Delete them") {
			return cli.Result{}, errors.New("not removed: cancelled")
		}
		opts.DiscardChanges = true
	}
	if q := removeBranchQuestion(info); q != "" {
		opts.DeleteBranch = t.app.askUser("Delete the branch?", fmt.Sprintf("%q (%s): %s", task.Title, task.Branch, q), "Delete Branch")
	}
	res, err := t.Remove(id, opts)
	if err != nil {
		return cli.Result{}, err
	}
	text := "Removed task " + id
	if res.BranchKept {
		text += "; the branch " + task.Branch + " was kept"
	}
	return cli.Result{Text: text, JSON: res}, nil
}

// cliReviewedQuestion is the dialog of task reviewed. Its key holds the
// file's content identity: if the file changes while the dialog is open,
// the yes is for content that is gone and nothing is marked.
func (t *TaskAPI) cliReviewedQuestion(_ context.Context, c *cli.Call) (cli.Question, error) {
	id, path, unmark := c.Arg(0), c.Arg(1), c.Bool("unmark")
	task, err := t.liveTask(id)
	if err != nil {
		return cli.Question{}, err
	}
	if unmark {
		if err := checkComparePath(path); err != nil {
			return cli.Question{}, err
		}
		return cli.Question{
			Title: "Remove your reviewed mark?", OK: "Unmark",
			Message: fmt.Sprintf("Task: %s\nFile: %s", task.Title, path),
			Key:     id + "/unmark/" + path,
		}, nil
	}
	ids, err := with(t.git, task.Worktree, gitTimeout, func(ctx context.Context, r *git.Repo) (map[string]string, error) {
		return t.reviewableIDs(ctx, r, task, []string{path})
	})
	if err != nil {
		return cli.Question{}, err
	}
	return cli.Question{
		Title: "Mark as reviewed by you?", OK: "Mark Reviewed",
		Message: fmt.Sprintf("Task: %s\nFile: %s\n\nThis records that you read this file's change as it is now. The mark clears by itself when the file changes again.", task.Title, path),
		Key:     id + "/mark/" + path + "/" + ids[path],
	}, nil
}

func (t *TaskAPI) cliReviewed(_ context.Context, c *cli.Call) (cli.Result, error) {
	path, mark := c.Arg(1), !c.Bool("unmark")
	st, err := t.SetReviewed(c.Arg(0), []string{path}, mark)
	if err != nil {
		return cli.Result{}, err
	}
	text := "Unmarked " + path
	if mark {
		text = "Marked " + path + " reviewed"
	}
	text += fmt.Sprintf(" (%d of %d file(s) reviewed by you)", len(st.Reviewed), st.Count)
	return cli.Result{Text: text, JSON: st}, nil
}

// cliRevert reverts one file of a task. It always loses work (the task's
// change, and any uncommitted edit of the file), so Flint asks first in its
// own dialog, which no program can answer, as task remove does for the work
// it would delete.
func (t *TaskAPI) cliRevert(_ context.Context, c *cli.Call) (cli.Result, error) {
	id, path := c.Arg(0), c.Arg(1)
	task, err := t.liveTask(id)
	if err != nil {
		return cli.Result{}, err
	}
	if err := checkComparePath(path); err != nil {
		return cli.Result{}, err
	}
	msg := fmt.Sprintf("%q (%s): %s goes back to how it was where the branch left %s. The task's change to it, and any uncommitted edit, is lost; a committed change is undone by a new commit on the branch.",
		task.Title, task.Branch, path, task.Base)
	if !t.app.askUser("Revert the file?", msg, "Revert") {
		return cli.Result{}, errors.New("not reverted: cancelled")
	}
	res, err := t.RevertFile(id, path)
	if err != nil {
		return cli.Result{}, err
	}
	text := "Reverted " + strings.Join(res.Paths, ", ") + " in the worktree"
	if res.Commit != "" {
		text += "; committed the undo as " + res.Commit
	}
	return cli.Result{Text: text, JSON: res}, nil
}

// removeDiscardQuestion and removeBranchQuestion are the panel's questions
// (frontend/src/lib/agentTasks.ts, removeQuestions); "" when none is needed.
func removeDiscardQuestion(info RemoveInfo) string {
	var lost []string
	if info.Changes > 0 {
		lost = append(lost, fmt.Sprintf("%d uncommitted change(s) or new file(s)", info.Changes))
	}
	if info.Ignored > 0 {
		lost = append(lost, fmt.Sprintf("%d ignored file(s) or folder(s), such as .env or build output", info.Ignored))
	}
	if len(lost) == 0 {
		return ""
	}
	return "Its worktree has " + strings.Join(lost, " and ") + ". Delete them with it?"
}

func removeBranchQuestion(info RemoveInfo) string {
	switch {
	case info.Unmerged > 0:
		return fmt.Sprintf("The branch has %d commit(s) that are not in its base. Delete the branch too?", info.Unmerged)
	case info.Unmerged < 0:
		return "Flint could not tell whether the branch was merged (its base is gone). Delete the branch too?"
	}
	return ""
}
