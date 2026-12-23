package main

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/agenttask"
	"flint/internal/cirepair"
	"flint/internal/git"
	"flint/internal/github"
	"flint/internal/orchestrate"
	"flint/internal/redact"
)

// Keep CI green (docs/design/ci-repair.md): while the user has it switched on
// for a task's pull request, one goroutine per task reads the checks, hands a
// failure to the task's agent, checks the commit the agent made and brings it
// to the user's push. The state is agenttask.Task.CIRepair in state.json;
// every change of it is made only to the value it was decided on, so the
// user's Stop always wins. What to do is internal/cirepair's to decide.

// ciOrigin labels the messages of the loop: Flint sent them.
var ciOrigin = as.Origin{Agent: "Flint", Role: "ci"}

// maxPushFiles bounds the files the question before a push names.
const maxPushFiles = 12

var (
	errRepairPush   = errors.New("not pushed: cancelled")
	errRepairStart  = errors.New("not switched on: cancelled")
	errRepairMoved  = errors.New("the task's CI repair changed meanwhile: look at it again")
	errRepairSignIn = errors.New("Flint is not signed in to GitHub")
)

// ciRepairs are the loops that run now.
type ciRepairs struct {
	mu      sync.Mutex
	running map[string]*ciRepairRun
	loops   sync.WaitGroup // tests wait for it
	// pause, in tests, shortens the wait between two reads.
	pause func(time.Duration) time.Duration
}

type ciRepairRun struct {
	cancel context.CancelFunc
	again  bool // asked for once more while it was ending
}

func (a *App) ciHub() *GitHubAPI { return &GitHubAPI{app: a, gh: a.github} }

// inWorktree runs fn on the task's worktree until timeout or the end of ctx.
func inWorktree[T any](ctx context.Context, a *App, task agenttask.Task, timeout time.Duration, fn func(context.Context, *git.Repo) (T, error)) (T, error) {
	return with(&GitAPI{app: a}, task.Worktree, timeout, func(run context.Context, r *git.Repo) (T, error) {
		run, cancel := context.WithCancel(run)
		defer cancel()
		defer context.AfterFunc(ctx, cancel)()
		return fn(run, r)
	})
}

// ciRepair is the task and its loop as they are now (nil: none).
func (a *App) ciRepair(id string) (agenttask.Task, *agenttask.CIRepair) {
	_, task, _ := a.taskStore().Find(id)
	return task, task.CIRepair
}

// moveCIRepair changes the task's loop from was to next; false when it is not
// was any more, could not be saved, or Flint is quitting.
func (a *App) moveCIRepair(id string, was, next *agenttask.CIRepair) bool {
	if a.shuttingDown.Load() {
		return false
	}
	err := a.saveTasks(func(s agenttask.Store) (agenttask.Store, error) {
		out, ok := s.SetCIRepair(id, was, next)
		if !ok {
			return nil, errUnchanged
		}
		return out, nil
	})
	if err != nil {
		if !errors.Is(err, errUnchanged) {
			a.logf("save CI repair of task %s: %v", id, err)
		}
		return false
	}
	a.tasksChanged()
	return true
}

// endCIRepair stops the loop l of task by itself and tells the user why.
func (a *App) endCIRepair(task agenttask.Task, l agenttask.CIRepair, reason string, green bool) {
	reason = oneLineMax(redact.String(reason), maxStartFailure)
	next := l.Stopped(reason)
	next.Green = green
	if !a.moveCIRepair(task.ID, &l, &next) {
		return
	}
	if green {
		a.emit(eventAlert, AlertEvent{Title: "CI is green", Body: task.Title, Tab: a.taskChatTab(task), Kind: "info"})
		return
	}
	a.alert("Flint stopped repairing CI", task.Title+": "+reason, a.taskChatTab(task))
}

// taskChat is the task's own open chat, "" for none.
func (a *App) taskChat(task agenttask.Task) string {
	if _, open := a.orch.Get(task.Session); open {
		return task.Session
	}
	return ""
}

func (a *App) taskChatTab(task agenttask.Task) string { return chatTab(a.taskChat(task)) }

// wakeCIRepairs starts the loops that are on and whose repository is open: a
// folder was opened, or Flint started. A loop found working without a
// goroutine lost its turn with the Flint that ran it, and ends: the agent is
// never sent a failure twice.
func (a *App) wakeCIRepairs() {
	if a.ctx == nil || a.shuttingDown.Load() {
		return
	}
	on := map[string][]agenttask.Task{}
	for repo, tasks := range a.taskStore() {
		for _, t := range tasks {
			if t.CIRepair.On() && t.CIRepair.State != agenttask.RepairPush {
				on[repo] = append(on[repo], t)
			}
		}
	}
	if len(on) == 0 {
		return
	}
	a.ciRepairs.loops.Add(1)
	go func() {
		defer a.ciRepairs.loops.Done()
		ctx, cancel := context.WithTimeout(a.ctx, gitTimeout)
		defer cancel()
		open := a.openRepos(ctx)
		for repo, tasks := range on {
			for _, t := range tasks {
				switch {
				case t.CIRepair.State == agenttask.RepairWorking && !a.ciRepairRuns(t.ID):
					a.endCIRepair(t, *t.CIRepair, "Flint closed while the agent worked: look at its chat, then switch it on again", false)
				case t.CIRepair.State == agenttask.RepairWatching && open[repo]:
					a.runCIRepair(t.ID)
				}
			}
		}
	}()
}

func (a *App) ciRepairRuns(id string) bool {
	a.ciRepairs.mu.Lock()
	defer a.ciRepairs.mu.Unlock()
	return a.ciRepairs.running[id] != nil
}

// runCIRepair runs the task's loop in its own goroutine, one at a time.
func (a *App) runCIRepair(id string) {
	m := &a.ciRepairs
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.running[id]; r != nil {
		r.again = true
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	run := &ciRepairRun{cancel: cancel}
	if m.running == nil {
		m.running = map[string]*ciRepairRun{}
	}
	m.running[id] = run
	m.loops.Add(1)
	go func() {
		defer m.loops.Done()
		defer cancel()
		a.repairCI(ctx, id)
		m.mu.Lock()
		if m.running[id] == run {
			delete(m.running, id)
		}
		again := run.again && ctx.Err() == nil
		m.mu.Unlock()
		if again {
			a.runCIRepair(id)
		}
	}()
}

// repairCI follows the task's checks until its loop is not watching any more
// or its repository is not open.
func (a *App) repairCI(ctx context.Context, id string) {
	var (
		last              github.BranchChecks
		head              string
		unchanged, greens int
	)
	for {
		task, l := a.ciRepair(id)
		if l == nil || l.State != agenttask.RepairWatching {
			return
		}
		if repo, _, _ := a.taskStore().Find(id); !a.openRepos(ctx)[repo] {
			return // wakeCIRepairs goes on when it is opened again
		}
		if why := a.ciRepairBlocked(task); why != "" {
			a.endCIRepair(task, *l, why, false)
			return
		}
		if head != l.Head {
			head, last, unchanged, greens = l.Head, github.BranchChecks{}, 0, 0
		}
		bc, err := a.ciHub().ci().BranchChecks(ctx, task.Worktree, task.Branch)
		switch {
		case ctx.Err() != nil:
			return
		case errors.Is(err, github.ErrNotAuthenticated):
			a.endCIRepair(task, *l, errRepairSignIn.Error(), false)
			return
		case err != nil:
			a.logf("read the checks of task %s: %v", id, err)
			unchanged++
		default:
			if reflect.DeepEqual(bc, last) {
				unchanged++
			} else {
				unchanged = 0
			}
			last = bc
			if greens++; !cirepair.Green(bc) {
				greens = 0
			}
			switch d := cirepair.Next(*l, bc, greens, time.Now()); d.Do {
			case cirepair.Stop:
				a.endCIRepair(task, *l, d.Reason, d.Green)
				return
			case cirepair.Repair:
				if !a.tryCIRepair(ctx, task, *l, bc.PR, d.Runs) {
					continue // the state says what is next
				}
			}
		}
		wait := cirepair.Delay(a.currentSettings().CI.PollSeconds, unchanged)
		if a.ciRepairs.pause != nil {
			wait = a.ciRepairs.pause(wait)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// ciRepairBlocked says why the task cannot have a loop now, "" when it can.
func (a *App) ciRepairBlocked(task agenttask.Task) string {
	run := a.features.TaskRun(task.ID)
	switch {
	case task.Joint != "":
		return "one agent works on this task and others in one chat"
	case !isDir(task.Worktree):
		return "the task's worktree is gone"
	case !a.isTrusted(task.Worktree):
		return "the task's worktree is in Restricted Mode"
	case slices.Contains([]string{"running", "waiting", "paused"}, run.State):
		return "the workflow run " + run.Workflow + " has the task"
	}
	return ""
}

// tryCIRepair is one try: the logs, the message, the agent's turn, the check
// of its commit, and the push or the question for it. wait: nothing happened
// (the agent is busy, the logs could not be read), look again later.
func (a *App) tryCIRepair(ctx context.Context, task agenttask.Task, l agenttask.CIRepair, pr *github.PullRequestRef, runs []cirepair.Run) (wait bool) {
	if chat := a.taskChat(task); agenttask.Busy(a.tasks.State(task.ID, "").State) || chat != "" && a.agents.Busy(chat) {
		return true
	}
	reports, jobs, why, err := a.ciFailures(ctx, task, runs)
	if err != nil {
		a.logf("read the failed CI of task %s: %v", task.ID, err)
		return true
	}
	failure := cirepair.Signature(jobs)
	if why == "" && failure == l.Failure {
		why = "the same failure came back after the agent's fix"
	}
	if why == "" {
		if err := a.budgetPause(task.ID, task.Agent); err != nil {
			why = err.Error()
		}
	}
	if why == "" {
		if why, err = a.checkRepairStart(ctx, task, l.Head); err != nil {
			why = err.Error()
		}
	}
	if ctx.Err() != nil {
		return false
	}
	if why != "" {
		a.endCIRepair(task, l, why, false)
		return false
	}

	// On disk before the agent hears of it: never the same failure twice.
	work := l
	work.State, work.Failure = agenttask.RepairWorking, failure
	work.Tries++
	if !a.moveCIRepair(task.ID, &l, &work) {
		return false
	}
	chat, err := a.promptCIRepair(ctx, task, ciRepairPrompt(reports, pr, task.Branch, work))
	if err != nil {
		if ctx.Err() == nil {
			a.endCIRepair(task, work, "the agent did not get the failure: "+err.Error(), false)
		}
		return false
	}
	began := work
	began.Chat = chat
	if !a.moveCIRepair(task.ID, &work, &began) {
		_ = a.agents.Cancel(chat) // stopped while the message was on its way
		return false
	}
	live, err := a.orch.WaitFor(ctx, chat, orchestrate.TurnOver)
	switch {
	case ctx.Err() != nil:
		return false
	case err != nil:
		a.endCIRepair(task, began, "the agent's chat was closed", false)
		return false
	case live.State == agenttask.Failed:
		a.endCIRepair(task, began, "the agent stopped with an error: "+live.Error, false)
		return false
	case live.State != agenttask.Finished:
		a.endCIRepair(task, began, "the agent's turn was cancelled", false)
		return false
	}
	a.offerCIRepair(ctx, task, began)
	return false
}

// ciFailures reads the logs of runs: the reports and the jobs in them that
// are the agent's to fix, or why none is.
func (a *App) ciFailures(ctx context.Context, task agenttask.Task, runs []cirepair.Run) (reports []CIReport, jobs []cirepair.Job, why string, err error) {
	for _, run := range runs {
		r, err := a.ciHub().ciFailure(ctx, task.Worktree, run.ID, run.Jobs[:min(len(run.Jobs), maxCIJobIDs)])
		if err != nil {
			return nil, nil, "", err
		}
		r.Jobs = slices.DeleteFunc(r.Jobs, func(j CIJob) bool {
			job := cirepair.Job{Workflow: r.Workflow, Name: j.Name, Step: j.Step, Lines: j.Lines}
			reason := cirepair.Repairable(job)
			if reason == "" {
				jobs = append(jobs, job)
			} else if why == "" {
				why = reason + ": that is not for the agent to fix"
			}
			return reason != ""
		})
		if len(r.Jobs) > 0 {
			reports = append(reports, r)
		}
	}
	switch {
	case len(jobs) > 0:
		return reports, jobs, "", nil
	case why == "":
		why = "GitHub says CI failed, but no job of it did"
	}
	return nil, nil, why, nil
}

// checkRepairStart says why the agent cannot start from the pull request's
// head in the worktree, "" when it can.
func (a *App) checkRepairStart(ctx context.Context, task agenttask.Task, head string) (string, error) {
	return inWorktree(ctx, a, task, gitTimeout, func(ctx context.Context, r *git.Repo) (string, error) {
		tip, why, err := branchState(ctx, r, task)
		if err == nil && why == "" && tip != head {
			why = "the branch here is not what is on GitHub: push or pull it first"
		}
		return why, err
	})
}

// branchState is the newest commit of the task's branch, and why its worktree
// is not at rest on it ("" when it is).
func branchState(ctx context.Context, r *git.Repo, task agenttask.Task) (tip, why string, err error) {
	st, err := r.Status(ctx)
	if err != nil {
		return "", "", err
	}
	switch {
	case st.Operation != "":
		why = "the worktree is in the middle of " + st.Operation
	case st.Branch != task.Branch:
		why = "the worktree is not on " + task.Branch
	case len(st.Files) > 0:
		why = fmt.Sprintf("the worktree has uncommitted changes (%s)", st.Files[0].Path)
	}
	tip, err = r.Resolve(ctx, git.HeadRef(task.Branch))
	return tip, why, err
}

// ciRepairPrompt is the message of one try: Fix CI's, with the loop's rules.
func ciRepairPrompt(reports []CIReport, pr *github.PullRequestRef, branch string, l agenttask.CIRepair) string {
	ref := &CIFixPullRequest{Number: pr.Number, Title: pr.Title, URL: pr.URL, CrossRepository: pr.CrossRepository}
	return ciFixPrompt(reports, ref, branch) + fmt.Sprintf(`

Flint sent this message by itself: I switched on that you repair this pull request's CI (try %d of %d).
- Fix the cause in the code. Don't skip, weaken or delete a check or a test to make it pass. If the cause is not in this change, or you can't tell, change nothing and say so.
- Don't change workflow files or other CI configuration, and nothing that tools or agents run or read by themselves.
- Commit the fix on %s and leave nothing uncommitted. Don't rewrite commits, and don't push: Flint checks the commit first.`,
		l.Tries, l.Limit, branch)
}

// promptCIRepair sends text to the task's agent: in its open chat, else in
// its last conversation, else in a new chat in the worktree.
func (a *App) promptCIRepair(ctx context.Context, task agenttask.Task, text string) (chat string, err error) {
	origin := ciOrigin
	if chat = a.taskChat(task); chat != "" {
		return chat, a.promptChat(chat, text, nil, false, &origin)
	}
	ctx, cancel := context.WithTimeout(ctx, agentStartTimeout)
	defer cancel()
	if task.Session != "" {
		info, err := a.resumeChat(ctx, task.Agent, task.Worktree, task.Session, task.Engine)
		if err == nil {
			a.emit(eventChatOpened, ChatOpened{Info: info, TaskID: task.ID, Background: true})
			return info.ID, a.promptChat(info.ID, text, nil, false, &origin)
		}
		a.logf("reopen the chat of task %s: %v", task.ID, redact.Secrets(err.Error()))
	}
	info, err := a.openChat(ctx, ChatRequest{Agent: task.Agent, Cwd: task.Worktree, Prompt: text, TaskID: task.ID, Origin: &origin})
	return info.ID, err
}

// offerCIRepair checks what the agent of the finished try l committed, and
// pushes it if the user allowed that and nothing in it needs them; else it
// waits for their push.
func (a *App) offerCIRepair(ctx context.Context, task agenttask.Task, l agenttask.CIRepair) {
	var why, look string
	commit, err := inWorktree(ctx, a, task, gitTimeout, func(ctx context.Context, r *git.Repo) (string, error) {
		tip, reason, err := branchState(ctx, r, task)
		why = reason
		switch {
		case err != nil:
			return "", err
		case why != "":
			why += " after the agent's turn"
			return "", nil
		case tip == l.Head:
			why = "the agent changed nothing: read what it says in the chat"
			return "", nil
		case !r.IsAncestor(ctx, l.Head, tip):
			why = "the agent rewrote commits that are already on GitHub"
			return "", nil
		}
		files, err := r.StatBetween(ctx, l.Head, tip)
		if err != nil {
			return "", err
		}
		if len(files) == 0 {
			why = "the agent's commit changes no file"
			return "", nil
		}
		why = cirepair.NeedsUser(files, a.scopeChanges(task, git.DiffStat{Files: files}).Outside)
		if why == "" {
			look, err = a.lookBeforePush(ctx, r, task, l, tip, files)
		}
		return tip, err
	})
	switch {
	case ctx.Err() != nil:
		return
	case err != nil:
		why = "the agent's commit could not be checked: " + err.Error()
	}
	if why != "" {
		a.endCIRepair(task, l, why, false)
		return
	}
	ready := l
	ready.State, ready.Commit, ready.Chat, ready.Reason = agenttask.RepairPush, commit, "", look
	if l.AutoPush && look == "" {
		err := a.pushCIRepair(ctx, task, l, commit)
		if err == nil || ctx.Err() != nil {
			return
		}
		ready.Reason = "the push failed: " + startFailureLine(err)
	}
	if a.moveCIRepair(task.ID, &l, &ready) {
		a.emit(eventAlert, AlertEvent{Title: "A CI fix is ready to push", Body: task.Title, Tab: a.taskChatTab(task), Kind: "info"})
	}
}

// lookBeforePush says what the user should know before the commit is pushed;
// one they allowed to be pushed unseen then waits for them after all.
func (a *App) lookBeforePush(ctx context.Context, r *git.Repo, task agenttask.Task, l agenttask.CIRepair, commit string, files []git.FileStat) (string, error) {
	if on, _ := a.tasksConfined(); l.AutoPush && (!on || a.chatSandboxes.sandbox(l.Chat) == nil) {
		return "the agent did not run in the sandbox", nil
	}
	texts, err := r.CommitTexts(ctx, l.Head, commit, files)
	if err != nil {
		return "", err
	}
	// Every commit by itself: one that a later commit takes a secret out of is
	// published too. Then what the files hold now, by the wider rules.
	switch c := checkTaskPush(ctx, r, task); {
	case len(c.found) > 0:
		return "a commit seems to hold a secret: " + c.found[0].String(), nil
	case c.err != nil:
		return "the commits could not be checked for secrets: " + c.err.Error(), nil
	case c.partial:
		return "the commits are too large to check for secrets", nil
	}
	for _, f := range files {
		t := texts[f.Path]
		switch {
		case t.Deleted:
		case redact.SecretFile(f.Path), redact.HasSecretValue(t.After) && !redact.HasSecretValue(t.Before):
			return f.Path + " seems to hold a credential", nil
		case t.Unread != "" && !f.Binary:
			return f.Path + " could not be checked for credentials", nil
		}
	}
	return "", nil
}

// startFailureLine is the first line of an error for the task's row.
func startFailureLine(err error) string {
	first, _, _ := strings.Cut(err.Error(), "\n")
	return oneLineMax(redact.String(first), maxStartFailure)
}

// pushCIRepair pushes commit on top of the pull request's head as the loop l
// knows it, and lets the loop watch it. A pull request that is not that any
// more ends the loop, with no error. An error means nothing was pushed.
func (a *App) pushCIRepair(ctx context.Context, task agenttask.Task, l agenttask.CIRepair, commit string) error {
	bc, err := a.ciHub().ci().BranchChecks(ctx, task.Worktree, task.Branch)
	switch {
	case err != nil:
		return err
	case bc.PR == nil || bc.PR.State != "OPEN":
		a.endCIRepair(task, l, "the pull request is not open any more: nothing was pushed", false)
		return nil
	case bc.PR.HeadSHA == commit: // pushed by hand, or by a Flint that quit right after
	case bc.PR.HeadSHA != l.Head:
		a.endCIRepair(task, l, "someone pushed to the branch meanwhile: nothing was pushed", false)
		return nil
	default:
		_, err := inWorktree(ctx, a, task, gitRemoteTimeout, func(ctx context.Context, r *git.Repo) (struct{}, error) {
			return struct{}{}, r.PushCommit(ctx, commit, task.Branch)
		})
		if errors.Is(err, git.ErrNotFastForward) {
			a.endCIRepair(task, l, "someone pushed to the branch meanwhile: nothing was pushed", false)
			return nil
		}
		if err != nil {
			return err
		}
	}
	next := l
	next.State, next.Reason, next.Commit, next.Chat = agenttask.RepairWatching, "", "", ""
	next.Previous, next.Head, next.Since = l.Head, commit, time.Now().Unix()
	a.moveCIRepair(task.ID, &l, &next)
	return nil
}

// ---- the user's side: the panel and the command line

// CIRepairView is a task's repair loop as the panel shows it.
type CIRepairView struct {
	// State: watching, working, push (a checked commit waits for your yes)
	// or stopped.
	State string `json:"state"`
	// Reason says why it stopped, or what to know before the push.
	Reason string `json:"reason"`
	Green  bool   `json:"green"`
	Tries  int    `json:"tries"`
	Limit  int    `json:"limit"`
	// AutoPush: Flint pushes the agent's commits without asking.
	AutoPush bool `json:"autoPush"`
}

func ciRepairView(l *agenttask.CIRepair) *CIRepairView {
	if l == nil {
		return nil
	}
	return &CIRepairView{State: l.State, Reason: l.Reason, Green: l.Green, Tries: l.Tries, Limit: l.Limit, AutoPush: l.AutoPush}
}

// ciRepairOffer is a loop the user is asked about.
type ciRepairOffer struct {
	task           agenttask.Task
	head           string
	limit          int
	title, message string
	// pushProblem says why Flint may not push without asking ("" when it may).
	pushProblem string
}

// The answers to the question that switches a loop on.
const (
	repairAsks   = "Ask Before Each Push"
	repairPushes = "Push Without Asking"
)

// ciRepairOffer checks that a loop makes sense now, and says in the question
// exactly what the user agrees to.
func (t *TaskAPI) ciRepairOffer(id string) (ciRepairOffer, error) {
	a := t.app
	task, err := t.liveTask(id)
	if err != nil {
		return ciRepairOffer{}, err
	}
	why := a.ciRepairBlocked(task)
	switch {
	case serverBuild:
		why = "it needs Flint's own dialog, which the browser build does not have"
	case task.PullRequest == "":
		why = "the task has no pull request yet"
	case task.CIRepair.On():
		why = "it is on already"
	case agenttask.Busy(a.tasks.State(id, "").State):
		why = "the agent is working: wait until it has finished"
	}
	if why != "" {
		return ciRepairOffer{}, errors.New("Flint cannot keep CI green here: " + why)
	}
	ctx, cancel := t.ctx(gitTimeout)
	defer cancel()
	bc, err := a.ciHub().ci().BranchChecks(ctx, task.Worktree, task.Branch)
	if err != nil {
		return ciRepairOffer{}, err
	}
	switch {
	case bc.PR == nil || bc.PR.State != "OPEN":
		why = "the pull request is not open"
	case cirepair.Green(bc):
		why = "CI is green already"
	default:
		if why, err = a.checkRepairStart(ctx, task, bc.PR.HeadSHA); err != nil {
			return ciRepairOffer{}, err
		}
	}
	if why != "" {
		return ciRepairOffer{}, errors.New("Flint cannot keep CI green here: " + why)
	}
	o := ciRepairOffer{task: task, head: bc.PR.HeadSHA, limit: a.currentSettings().CI.RepairAttempts}
	o.title = fmt.Sprintf("Keep CI green on pull request #%d?", bc.PR.Number)
	agent := "The agent works in the task's sandbox."
	if on, reason := a.tasksConfined(); !on {
		agent = "The agent is not sandboxed: it can do what you can do on this computer."
		o.pushProblem = "Pushing without asking needs the sandbox for agent tasks (Settings ▸ Agents)."
		if reason != "" {
			o.pushProblem += " " + reason + "."
		}
	}
	o.message = fmt.Sprintf(`When a check of %s fails, Flint sends the failed step's log to the task's agent (%s), which fixes the cause and commits: at most %d time(s), within your budgets. You do not see these messages before they are sent.

The log is text from GitHub: whoever can change what CI prints can try to mislead the agent. %s

Flint never merges, approves or force-pushes, and stops when something needs you.`, task.Branch, agentLabel(task.Agent), o.limit, agent)
	return o, nil
}

// pushTerms says what Push Without Asking means.
func (o ciRepairOffer) pushTerms() string {
	if o.pushProblem != "" {
		return o.pushProblem
	}
	return fmt.Sprintf(`%s: the agent's commits go to %s on GitHub at once, for others to see, without you or anyone reading them, and CI runs them with the secrets its workflows have. Only for this pull request. Changes to CI files, or outside where the task was meant to work, still wait for you.`,
		repairPushes, o.task.Branch)
}

// startCIRepair switches the loop of an offer on, after the user's yes.
func (t *TaskAPI) startCIRepair(o ciRepairOffer, autoPush bool) error {
	if autoPush && o.pushProblem != "" {
		return errors.New(o.pushProblem)
	}
	next := &agenttask.CIRepair{State: agenttask.RepairWatching, Limit: o.limit, AutoPush: autoPush, Head: o.head, Since: time.Now().Unix()}
	if !t.app.moveCIRepair(o.task.ID, o.task.CIRepair, next) {
		return errRepairMoved
	}
	t.app.runCIRepair(o.task.ID)
	return nil
}

// StartCIRepair switches Keep CI green on for a task's pull request after the
// user chose in a native question whether Flint asks before each push.
func (t *TaskAPI) StartCIRepair(id string) error {
	o, err := t.ciRepairOffer(id)
	if err != nil {
		return err
	}
	answers := []string{repairAsks}
	if o.pushProblem == "" {
		answers = append(answers, repairPushes)
	}
	answer := t.app.chooseUser(o.title, o.message+"\n\n"+o.pushTerms(), answers)
	if !slices.Contains(answers, answer) {
		return errRepairStart
	}
	return t.startCIRepair(o, answer == repairPushes)
}

// StopCIRepair ends a task's loop now, with the agent's turn if Flint started
// one, or clears the line of a loop that has stopped. A commit that was ready
// stays on the branch, not pushed.
func (t *TaskAPI) StopCIRepair(id string) error {
	if _, err := t.task(id); err != nil {
		return err
	}
	a := t.app
	for {
		_, l := a.ciRepair(id)
		if l == nil {
			return nil
		}
		if !a.moveCIRepair(id, l, nil) {
			if _, now := a.ciRepair(id); now != nil && *now == *l {
				return errors.New("the change could not be saved")
			}
			continue // the loop moved on: stop what it is now
		}
		a.ciRepairs.mu.Lock()
		if r := a.ciRepairs.running[id]; r != nil {
			r.cancel()
			delete(a.ciRepairs.running, id)
		}
		a.ciRepairs.mu.Unlock()
		if l.State == agenttask.RepairWorking && l.Chat != "" {
			_ = a.agents.Cancel(l.Chat)
		}
		return nil
	}
}

// ciPushOffer is the checked commit of a loop that waits for the user's push.
type ciPushOffer struct {
	task    agenttask.Task
	message string
}

const ciPushTitle = "Push the CI fix?"

func (t *TaskAPI) ciPushOffer(id string) (ciPushOffer, error) {
	task, err := t.liveTask(id)
	if err != nil {
		return ciPushOffer{}, err
	}
	l := task.CIRepair
	if l == nil || l.State != agenttask.RepairPush {
		return ciPushOffer{}, errors.New("there is no CI fix ready to push")
	}
	files, err := with(t.git, task.Worktree, gitTimeout, func(ctx context.Context, r *git.Repo) ([]git.FileStat, error) {
		return r.StatBetween(ctx, l.Head, l.Commit)
	})
	if err != nil {
		return ciPushOffer{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Flint will push the agent's fix (commit %s) to %s on GitHub, where CI runs it:\n", shortHash(l.Commit), task.Branch)
	for i, f := range files {
		if i == maxPushFiles {
			fmt.Fprintf(&b, "\n…and %d more file(s)", len(files)-i)
			break
		}
		fmt.Fprintf(&b, "\n%s  +%d −%d", f.Path, f.Added, f.Deleted)
	}
	if l.Reason != "" {
		b.WriteString("\n\nLook first: " + l.Reason + ".")
	}
	return ciPushOffer{task: task, message: b.String()}, nil
}

// PushCIRepair pushes the commit that waits, after the user's yes in a native
// question that names it and its files; the loop then watches it.
func (t *TaskAPI) PushCIRepair(id string) error {
	o, err := t.ciPushOffer(id)
	if err != nil {
		return err
	}
	if !t.app.askUser(ciPushTitle, o.message, "Push") {
		return errRepairPush
	}
	return t.pushCIRepair(o)
}

// pushCIRepair pushes the offered commit, if the loop still waits with it.
func (t *TaskAPI) pushCIRepair(o ciPushOffer) error {
	a, was := t.app, *o.task.CIRepair
	if _, now := a.ciRepair(o.task.ID); now == nil || *now != was {
		return errRepairMoved
	}
	if err := a.pushCIRepair(a.ctx, o.task, was, was.Commit); err != nil {
		return err
	}
	_, now := a.ciRepair(o.task.ID)
	if now != nil && now.State == agenttask.RepairStopped {
		return errors.New(now.Reason)
	}
	a.runCIRepair(o.task.ID)
	return nil
}
