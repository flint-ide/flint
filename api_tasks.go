package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/agenttask"
	"flint/internal/git"
	"flint/internal/github"
	"flint/internal/redact"
)

// taskChangesLimit bounds the files listed for one task (the counts cover all).
const taskChangesLimit = 500

var errPRDeclined = errors.New("pull request not created: cancelled")

// prCreator opens pull requests (github.Client; a fake in tests).
type prCreator interface {
	CreatePullRequest(ctx context.Context, dir string, p github.NewPullRequest) (string, error)
}

// TaskAPI runs agent tasks: a description handed to an agent that works on
// its own branch in its own worktree, listed in the Tasks panel. Everything
// the web view sends is checked here: tasks are named by id only, and new
// ones start from a folder of the open workspace.
type TaskAPI struct {
	app *App
	git *GitAPI
	pr  prCreator
}

// NewTask is what the New Agent Task form sends.
type NewTask struct {
	Dir         string `json:"dir"` // a folder of the workspace inside the repository
	Description string `json:"description"`
	Agent       string `json:"agent"`
	Base        string `json:"base"` // local branch to start from; "" = Dir's current branch
	// ExpectedPaths: see NewTaskGroup.
	ExpectedPaths []string `json:"expectedPaths"`
}

// TaskView is a task as the panel shows it.
type TaskView struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Prompt      string `json:"prompt"`
	Agent       string `json:"agent"`
	Branch      string `json:"branch"`
	Base        string `json:"base"`
	Worktree    string `json:"worktree"`
	Checkout    string `json:"checkout"`
	CreatedAt   int64  `json:"createdAt"`
	PullRequest string `json:"pullRequest"`
	// State: queued, idle, working, waiting, finished or failed (agenttask).
	State string `json:"state"`
	Error string `json:"error"`
	// Stale: the worktree folder is gone; the task can only be removed.
	Stale bool `json:"stale"`
	// Ahead counts the branch's commits that base doesn't have.
	Ahead int `json:"ahead"`
	// Merged: the branch has commits and all of them are in base.
	Merged bool `json:"merged"`
	// Group links the tasks started together from one description ("" for
	// a task on its own).
	Group string `json:"group"`
	// Joint links the tasks, one per repository, that one agent works on in
	// one chat ("" for a task with a chat of its own); Lead marks the task
	// whose worktree that chat runs in (the others are its additional
	// folders). Every task of the group shows the chat's state.
	Joint string `json:"joint"`
	Lead  bool   `json:"lead"`
	// FlintStarts: Flint starts this task's chat itself when it leaves the
	// queue, also on Start now (a joint group's one chat, or a task a feature
	// made, whose first message Flint composes): the UI starts none for it.
	FlintStarts bool `json:"flintStarts"`
	// Session is the agent's id of the task's latest chat ("" before the
	// first), and Engine the program it ran on: Open resumes it when no chat
	// of the task is open.
	Session string `json:"session"`
	Engine  string `json:"engine"`
	// Blocked says why a queued task does not start by itself (its
	// repository is not open, its worktree is in Restricted Mode, a budget
	// pauses new turns); "" when it only waits for a free slot.
	Blocked string `json:"blocked"`
	// Tokens and CostUSD are what the task's chats used so far (input and
	// output tokens; reported cost plus estimates from settings prices).
	Tokens  int64   `json:"tokens"`
	CostUSD float64 `json:"costUsd"`
}

// MergeResult tells whether a task was merged or which files conflict.
type MergeResult struct {
	Merged    bool     `json:"merged"`
	Conflicts []string `json:"conflicts"`
	// Into is the checkout of the base branch the merge ran (or would run) in.
	Into string `json:"into"`
}

// RemoveOptions are the user's answers to the questions Remove may need.
type RemoveOptions struct {
	// DiscardChanges deletes a worktree with uncommitted changes or new files.
	DiscardChanges bool `json:"discardChanges"`
	// DeleteBranch deletes the branch although base lacks some of its commits.
	DeleteBranch bool `json:"deleteBranch"`
}

// RemoveInfo is what removing a task would lose, for the confirmation.
type RemoveInfo struct {
	Stale bool `json:"stale"`
	// Changes counts uncommitted changes and new files in the worktree.
	Changes int `json:"changes"`
	// Ignored counts ignored files and folders (.env, build output), which
	// deleting the worktree deletes too.
	Ignored int `json:"ignored"`
	// Unmerged counts the branch's commits base doesn't have.
	Unmerged int `json:"unmerged"`
	// JointTasks counts the other tasks of the task's joint group (0 for a
	// task with a chat of its own).
	JointTasks int `json:"jointTasks"`
	// StopsJointChat: a chat the task shares with the other tasks of its
	// joint group is open; removing the task stops it for all of them.
	StopsJointChat bool `json:"stopsJointChat"`
}

// RemoveResult reports what Remove kept.
type RemoveResult struct {
	BranchKept bool `json:"branchKept"`
}

// task looks a task up by an id from the web view.
func (t *TaskAPI) task(id string) (agenttask.Task, error) {
	if !agenttask.ValidID(id) {
		return agenttask.Task{}, errors.New("invalid task id")
	}
	_, task, ok := t.app.taskStore().Find(id)
	if !ok {
		return agenttask.Task{}, errors.New("no such task (it was removed)")
	}
	return task, nil
}

// liveTask is a task whose worktree still exists.
func (t *TaskAPI) liveTask(id string) (agenttask.Task, error) {
	task, err := t.task(id)
	if err == nil && !isDir(task.Worktree) {
		err = fmt.Errorf("the worktree of %q is gone (%s): remove the task", task.Title, task.Worktree)
	}
	return task, err
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func (t *TaskAPI) ctx(timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(t.app.ctx, timeout)
}

// maxListDirs bounds the folders one ListAll call accepts (the workspace roots).
const maxListDirs = 64

// List returns the tasks of the repository containing dir (none outside one).
func (t *TaskAPI) List(dir string) ([]TaskView, error) { return t.ListAll([]string{dir}) }

// ListAll returns the tasks of the repositories containing dirs (the
// workspace folders), each repository once however many of its worktrees
// are open. A task whose worktree vanished loses the trust Flint gave it.
func (t *TaskAPI) ListAll(dirs []string) ([]TaskView, error) {
	if len(dirs) > maxListDirs {
		return nil, fmt.Errorf("too many folders (max %d)", maxListDirs)
	}
	ctx, cancel := t.ctx(gitTimeout)
	defer cancel()
	out := []TaskView{}
	seen := map[string]bool{}
	var open map[string]bool // openRepos, read once when a task is queued
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		r, err := t.git.repo(ctx, dir)
		if errors.Is(err, git.ErrNotRepository) {
			continue
		}
		if err != nil {
			return nil, err
		}
		key := cleanFolder(r.CommonDir)
		if seen[key] {
			continue
		}
		seen[key] = true
		for _, task := range t.app.taskStore().List(key) {
			v := t.view(ctx, r, task)
			if v.Stale {
				t.app.untrustTask(task)
			}
			if v.State == agenttask.Queued {
				if open == nil {
					open = t.app.openRepos(ctx)
				}
				v.Blocked = t.app.queueBlocked(key, task, open)
			}
			out = append(out, v)
		}
	}
	t.addUsage(out)
	return out, nil
}

// addUsage fills in what each task's chats used (one pass over usage.json's rows).
func (t *TaskAPI) addUsage(views []TaskView) {
	if len(views) == 0 || t.app.usage == nil {
		return
	}
	ids := make([]string, len(views))
	for i, v := range views {
		ids[i] = v.ID
	}
	totals := t.app.usage.TaskTotals(ids, t.app.currentSettings().Usage.Prices)
	for i, v := range views {
		if tot, ok := totals[v.ID]; ok {
			views[i].Tokens, views[i].CostUSD = tot.Tokens(), tot.Spent()
		}
	}
}

// untrustTask removes the trust Flint gave a task's worktree, if any.
func (a *App) untrustTask(task agenttask.Task) error {
	if !slices.Contains(a.trustedFolders(), task.Worktree) {
		return nil
	}
	err := a.setTrust(task.Worktree, false)
	if err != nil {
		a.logf("untrust task worktree: %v", err)
	}
	return err
}

func (t *TaskAPI) view(ctx context.Context, r *git.Repo, task agenttask.Task) TaskView {
	live := t.app.tasks.State(task.ID, task.State)
	if live.State == agenttask.Failed && live.Error == "" {
		live.Error = task.Error
	}
	v := TaskView{
		ID: task.ID, Title: task.Title, Prompt: task.Prompt, Agent: task.Agent, Branch: task.Branch, Base: task.Base,
		Worktree: task.Worktree, Checkout: task.Checkout, CreatedAt: task.CreatedAt, PullRequest: task.PullRequest,
		State: live.State, Error: live.Error, Stale: !isDir(task.Worktree), Group: task.Group,
		Joint: task.Joint, Lead: task.Lead, FlintStarts: flintStarts(task),
		Session: task.Session, Engine: task.Engine,
	}
	if task.Queued && !agenttask.Busy(live.State) {
		v.State, v.Error = agenttask.Queued, ""
	}
	v.Ahead, _ = r.Ahead(ctx, task.Base, task.Branch)
	if v.Ahead == 0 {
		// Base has every commit of the branch, and the branch has some of its
		// own (Update from base always adds a merge commit, so a task without
		// work never fast-forwards past where it started).
		tip, err := r.Resolve(ctx, git.HeadRef(task.Branch))
		v.Merged = err == nil && tip != task.BaseCommit && r.IsAncestor(ctx, git.HeadRef(task.Branch), git.HeadRef(task.Base))
	}
	return v
}

// Changes lists what a task changed since it left its base (committed or
// not, new files included) with line counts, which files lie outside the
// task's expected paths, else its defined agent's scope (tasks_scope.go),
// and which the user marked reviewed with their content unchanged since
// (tasks_reviewed.go; stale marks are dropped here).
func (t *TaskAPI) Changes(id string) (TaskChanges, error) {
	task, err := t.liveTask(id)
	if err != nil {
		return TaskChanges{}, err
	}
	var reviewed []string
	var stale map[string]string
	st, err := with(t.git, task.Worktree, gitTimeout, func(ctx context.Context, r *git.Repo) (git.DiffStat, error) {
		st, err := r.DiffStat(ctx, task.Base, taskChangesLimit)
		if err != nil {
			return st, err
		}
		// The marks cannot be read (git failed): none counts, none is dropped.
		reviewed, stale, _ = reviewedState(ctx, r, task, st)
		return st, nil
	})
	if err != nil {
		return TaskChanges{}, err
	}
	t.app.dropStaleMarks(id, stale)
	c := t.app.scopeChanges(task, st)
	if reviewed != nil {
		c.Reviewed = reviewed
	}
	return c, nil
}

// Create makes the task's branch and worktree and remembers the task. The UI
// then opens the folder and starts the chat with the description, unless the
// task came back queued (see CreateGroup).
func (t *TaskAPI) Create(req NewTask) (TaskView, error) {
	views, err := t.CreateGroup(NewTaskGroup{Dir: req.Dir, Description: req.Description, Base: req.Base, Agents: []string{req.Agent}, ExpectedPaths: req.ExpectedPaths})
	if err != nil {
		return TaskView{}, err
	}
	return views[0], nil
}

// NewTaskGroup is what the New Agent Task form sends: one description for
// one or more agents. An agent named twice gets two attempts.
type NewTaskGroup struct {
	Dir         string   `json:"dir"` // a folder of the workspace inside the repository
	Description string   `json:"description"`
	Base        string   `json:"base"` // local branch to start from; "" = Dir's current branch
	Agents      []string `json:"agents"`
	// ExpectedPaths are globs of where the user expects the work (every
	// task of the group gets the same; agenttask.Task.ExpectedPaths): a
	// review aid, not enforced. Empty: the defined agent's scope, if any,
	// marks the changes as before.
	ExpectedPaths []string `json:"expectedPaths"`
}

// CreateGroup makes one task per entry of req.Agents from the same
// description and the same base commit, each with its own branch and
// worktree. Several are linked as a group, to be compared. A task that would
// exceed agentTasks.maxParallel comes back queued: the UI starts the chats
// of the others only, and the queue starts that one later (tasks_queue.go).
// When one cannot be created, none is kept.
func (t *TaskAPI) CreateGroup(req NewTaskGroup) ([]TaskView, error) {
	ctx, cancel := t.ctx(gitRemoteTimeout) // checkout hooks may run
	defer cancel()
	made, r, err := t.app.createTasks(ctx, req, true, false)
	if err != nil {
		return nil, err
	}
	views := make([]TaskView, len(made))
	for i, task := range made {
		views[i] = t.view(ctx, r, task)
	}
	return views, nil
}

// createTasks is the core of CreateGroup, for Go code that makes tasks
// without the UI (an agent's start_agent with a worktree). It validates req,
// makes the branches and worktrees and remembers the tasks; when one cannot
// be created none is kept. A task that would exceed agentTasks.maxParallel is
// remembered as queued when queueOK, otherwise nothing is created and the
// error says so. A task that is not queued holds a slot (reserveStart) until
// its chat's start is reported done (releaseStart): whoever calls this starts
// that chat, or releases the slot. With hold, the tasks are held (hold) before
// the queue can see them: the caller unholds them once it keeps or discards
// them.
func (a *App) createTasks(ctx context.Context, req NewTaskGroup, queueOK, hold bool) ([]agenttask.Task, *git.Repo, error) {
	return a.createTasksWith(ctx, req, createOptions{queueOK: queueOK, hold: hold})
}

// createOptions are createTasks' choices; joint is for createJointTasks.
type createOptions struct {
	queueOK, hold bool
	// joint, when set, makes the (single) task a member of that joint group.
	joint *jointMember
	// origin is the tasks' agenttask.Task.Origin: a feature's note of what
	// they are for (feature.NewAgentTask.Origin), never the UI's.
	origin string
}

// jointMember says which task of a joint group createTasksWith makes.
type jointMember struct {
	id string
	// lead: the task is the group's lead, and decides whether the group is
	// queued (a free slot, which it holds for the group, or none).
	lead bool
	// queued is the lead's decision, for the other tasks: they hold no slot.
	queued bool
}

func (a *App) createTasksWith(ctx context.Context, req NewTaskGroup, opts createOptions) ([]agenttask.Task, *git.Repo, error) {
	queueOK, hold := opts.queueOK, opts.hold
	desc := strings.TrimSpace(req.Description)
	switch {
	case desc == "":
		return nil, nil, errors.New("describe the task first")
	case len(desc) > agenttask.MaxPrompt:
		return nil, nil, fmt.Errorf("the description is longer than %d bytes", agenttask.MaxPrompt)
	case strings.ContainsRune(desc, 0):
		return nil, nil, errors.New("the description contains a NUL character")
	case len(req.Agents) == 0:
		return nil, nil, errors.New("choose an agent first")
	case len(req.Agents) > agenttask.MaxGroup:
		return nil, nil, fmt.Errorf("one description starts at most %d tasks: choose fewer agents or attempts", agenttask.MaxGroup)
	case len(opts.origin) > agenttask.MaxOrigin:
		return nil, nil, fmt.Errorf("the task's origin is longer than %d bytes", agenttask.MaxOrigin)
	}
	expected, err := agenttask.CheckExpected(req.ExpectedPaths)
	if err != nil {
		return nil, nil, err
	}
	if _, err := a.rootOf(req.Dir); err != nil {
		return nil, nil, err
	}
	s := a.currentSettings()
	installed := a.availableAgents()
	for _, agent := range req.Agents {
		if !slices.Contains(installed, agent) {
			return nil, nil, fmt.Errorf("the agent %q is not installed", agent)
		}
	}
	r, err := git.Open(ctx, req.Dir)
	if err != nil {
		return nil, nil, err
	}
	base, err := taskBase(ctx, r, req.Base)
	if err != nil {
		return nil, nil, err
	}
	baseCommit, err := r.Resolve(ctx, git.HeadRef(base))
	if err != nil {
		return nil, nil, err
	}
	wts, err := r.Worktrees(ctx)
	if err != nil || len(wts) == 0 {
		return nil, nil, fmt.Errorf("list worktrees: %v", err)
	}
	checkout := wts[0].Path
	home, _ := os.UserHomeDir()
	pathOf := func(branch string) string {
		return agenttask.WorktreePath(s.AgentTasks.WorktreeDir, home, checkout, branch)
	}
	group := ""
	if len(req.Agents) > 1 {
		group = agenttask.NewID()
	}
	// One decision at a time about who gets a free slot (tasks_queue.go).
	a.queue.mu.Lock()
	defer a.queue.mu.Unlock()
	if !queueOK && agenttask.Slots(s.AgentTasks.MaxParallel, a.activeTasks()) < len(req.Agents) {
		return nil, nil, fmt.Errorf("the limit of %d tasks working at once is reached: wait for one to finish", s.AgentTasks.MaxParallel)
	}
	var made []agenttask.Task
	for _, agent := range req.Agents {
		task := agenttask.Task{
			ID: agenttask.NewID(), Title: agenttask.Title(desc), Prompt: redact.Secrets(desc), Agent: agent,
			Branch: agenttask.BranchName(s.AgentTasks.BranchPrefix, desc, agent, group != ""),
			Base:   base, BaseCommit: baseCommit, Checkout: cleanFolder(checkout),
			CreatedAt: time.Now().Unix(), Group: group, Origin: opts.origin, ExpectedPaths: expected,
			Queued: agenttask.Slots(s.AgentTasks.MaxParallel, a.activeTasks()) == 0,
		}
		slot := !task.Queued // its chat starts next: it holds a slot
		if j := opts.joint; j != nil {
			task.Joint, task.Lead = j.id, j.lead
			if !j.lead {
				task.Queued, slot = j.queued, false // the lead holds the group's slot
			}
		}
		task, err := a.createOne(ctx, r, task, pathOf, &made)
		if err != nil {
			a.discardTasks(ctx, r, made)
			return nil, nil, err
		}
		if slot {
			a.reserveStart(task.ID)
		}
	}
	if hold {
		a.hold(made) // under queue.mu: the queue never sees them unheld
	}
	a.tasksChanged()
	return made, r, nil
}

// discardTasks undoes tasks of r that were just created and whose chats have
// not started: their slots, worktrees, branches, trust and entries go.
func (a *App) discardTasks(ctx context.Context, r *git.Repo, made []agenttask.Task) {
	for _, task := range made {
		a.releaseStart(task.ID)
		_ = r.RemoveWorktree(ctx, task.Worktree, true)
		_ = r.DeleteBranch(ctx, task.Branch, true)
		_ = a.untrustTask(task)
		_ = a.saveTasks(func(st agenttask.Store) (agenttask.Store, error) { return st.Remove(task.ID), nil })
	}
}

// createOne gives task (whose Branch is the wanted name) a free branch and a
// worktree at its base commit, remembers it and trusts its folder when the
// repository is trusted. What it made is appended to made as soon as it
// exists, for the caller to undo.
func (a *App) createOne(ctx context.Context, r *git.Repo, task agenttask.Task, pathOf func(string) string, made *[]agenttask.Task) (agenttask.Task, error) {
	branch, err := agenttask.Unique(task.Branch, func(b string) bool {
		_, statErr := os.Lstat(pathOf(b))
		return r.BranchExists(ctx, b) || statErr == nil
	})
	if err != nil {
		return task, err
	}
	path := pathOf(branch)
	if err := a.checkTaskLocation(r.Root, task.Checkout, path); err != nil {
		return task, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return task, fmt.Errorf("create the worktree folder: %w", err)
	}
	// From the commit, not the branch name: every task of a group starts
	// from the same commit even when base moves meanwhile.
	if err := r.AddWorktree(ctx, path, branch, true, task.BaseCommit); err != nil {
		return task, err
	}
	task.Branch, task.Worktree = branch, cleanFolder(path)
	*made = append(*made, task)
	err = a.saveTasks(func(st agenttask.Store) (agenttask.Store, error) { return st.Add(cleanFolder(r.CommonDir), task) })
	if err == nil && a.isTrusted(r.Root) {
		// The worktree holds the repository's own commits, which the user
		// trusts in the checkout the task started from.
		err = a.setTrust(task.Worktree, true)
	}
	return task, err
}

// checkTaskLocation refuses a worktree path inside the checkout the task
// starts from (or the main checkout), and, when that checkout is untrusted,
// one inside a trusted folder: trust is by path, so the worktree would be
// trusted by where it lies although its repository is not.
func (a *App) checkTaskLocation(source, checkout, path string) error {
	p := as.Resolve(path) // symlinks of the existing part, as trust compares them
	for _, root := range []string{source, checkout} {
		if r := cleanFolder(root); within(p, r) {
			return fmt.Errorf("the worktree folder %s would be inside %s: choose a folder outside the repository in Settings ▸ Agents ▸ Agent tasks", path, r)
		}
	}
	if !a.isTrusted(source) && a.isTrusted(p) {
		return fmt.Errorf("the worktree folder %s is inside a trusted folder, but this repository is not trusted: trust the repository first, or choose a worktree folder outside trusted folders", path)
	}
	return nil
}

// taskBase checks the requested base branch, or picks the current one.
// errDetachedHead: a task needs a base branch and the checkout has none
// checked out (the feature host turns it into feature.DetachedHeadError).
var errDetachedHead = errors.New("the checkout is on a detached HEAD: pick a base branch")

func taskBase(ctx context.Context, r *git.Repo, base string) (string, error) {
	if base == "" {
		st, err := r.Status(ctx)
		if err != nil {
			return "", err
		}
		if st.Branch == "" {
			return "", errDetachedHead
		}
		return st.Branch, nil
	}
	if !r.BranchExists(ctx, base) {
		return "", fmt.Errorf("%q is not a local branch: a task merges back into the branch it started from", base)
	}
	return base, nil
}

// Merge merges a task's branch into its base, in the checkout where base is
// checked out. It refuses while the task or that checkout has uncommitted
// changes, and reports conflicts without touching anything.
func (t *TaskAPI) Merge(id string) (MergeResult, error) {
	task, err := t.liveTask(id)
	if err != nil {
		return MergeResult{}, err
	}
	ctx, cancel := t.ctx(gitRemoteTimeout) // merge hooks may run
	defer cancel()
	wr, err := t.git.repo(ctx, task.Worktree)
	if err != nil {
		return MergeResult{}, err
	}
	if err := checkMergeable(ctx, wr, task); err != nil {
		return MergeResult{}, err
	}
	into, err := baseCheckout(ctx, wr, task)
	if err != nil {
		return MergeResult{}, err
	}
	ir, err := t.git.repo(ctx, into)
	if err != nil {
		return MergeResult{}, err
	}
	if dirty, err := ir.Dirty(ctx); err != nil || dirty {
		return MergeResult{}, errors.Join(err, fmt.Errorf("%s (where %s is checked out) has uncommitted changes or an unfinished merge: commit or stash them first", into, task.Base))
	}
	res := MergeResult{Into: into, Conflicts: []string{}}
	files, err := ir.MergeConflicts(ctx, task.Base, task.Branch)
	if err != nil {
		return MergeResult{}, err
	}
	if len(files) > 0 {
		res.Conflicts = files
		return res, nil
	}
	var conflict *git.MergeConflictError
	if err := ir.Merge(ctx, task.Branch); errors.As(err, &conflict) {
		res.Conflicts = conflict.Files
		return res, nil
	} else if err != nil {
		return MergeResult{}, err
	}
	res.Merged = true
	t.app.tasksChanged()
	return res, nil
}

func checkMergeable(ctx context.Context, wr *git.Repo, task agenttask.Task) error {
	ahead, err := wr.Ahead(ctx, task.Base, task.Branch)
	if err != nil {
		return err
	}
	if ahead == 0 {
		return fmt.Errorf("%s has no commits beyond %s: there is nothing to merge yet (commit the agent's work first)", task.Branch, task.Base)
	}
	if dirty, err := wr.Dirty(ctx); err != nil || dirty {
		return errors.Join(err, fmt.Errorf("the task has uncommitted changes in %s: commit them first (or ask the agent to), then merge", task.Worktree))
	}
	return nil
}

// baseCheckout is the worktree where the task's base branch is checked out.
func baseCheckout(ctx context.Context, r *git.Repo, task agenttask.Task) (string, error) {
	wts, err := r.Worktrees(ctx)
	if err != nil {
		return "", err
	}
	for _, wt := range wts {
		if wt.Branch == task.Base && !wt.Prunable {
			return wt.Path, nil
		}
	}
	return "", fmt.Errorf("%s is not checked out anywhere: check it out (for example in %s) to merge into it", task.Base, task.Checkout)
}

// UpdateFromBase merges the base branch into the task's branch, in the task's
// worktree, and leaves conflicts there for an agent to resolve. It returns
// the conflicted files (none: the base merged cleanly).
func (t *TaskAPI) UpdateFromBase(id string) ([]string, error) {
	task, err := t.liveTask(id)
	if err != nil {
		return nil, err
	}
	files, err := with(t.git, task.Worktree, gitRemoteTimeout, func(ctx context.Context, r *git.Repo) ([]string, error) {
		if dirty, err := r.Dirty(ctx); err != nil || dirty {
			return nil, errors.Join(err, fmt.Errorf("the task has uncommitted changes in %s: commit them first", task.Worktree))
		}
		return r.MergeInto(ctx, task.Base)
	})
	if err != nil {
		return nil, err
	}
	t.app.tasksChanged()
	return append([]string{}, files...), nil
}

// CreatePullRequest pushes the task's branch and opens a pull request into
// its base through the GitHub API, after the user confirmed in a native dialog (it
// publishes the branch and the description). It returns the URL.
func (t *TaskAPI) CreatePullRequest(id string) (string, error) {
	task, err := t.liveTask(id)
	if err != nil {
		return "", err
	}
	ctx, cancel := t.ctx(gitRemoteTimeout)
	defer cancel()
	wr, err := t.git.repo(ctx, task.Worktree)
	if err != nil {
		return "", err
	}
	ahead, err := wr.Ahead(ctx, task.Base, task.Branch)
	if err != nil {
		return "", err
	}
	if ahead == 0 {
		return "", fmt.Errorf("%s has no commits beyond %s yet: commit the agent's work first", task.Branch, task.Base)
	}
	note := ""
	if dirty, _ := wr.Dirty(ctx); dirty {
		note = "\n\nUncommitted changes in the worktree are not included."
	}
	msg := fmt.Sprintf("Flint will push the branch %s (%d commit(s)) and open a pull request into %s on GitHub titled:\n\n%s\n\nIts description is the task's text.%s",
		task.Branch, ahead, task.Base, task.Title, note)
	if !t.app.askUser("Create a pull request?", msg, "Push and Create") {
		return "", errPRDeclined
	}
	remote, err := wr.PushRemote(ctx)
	if err != nil {
		return "", err
	}
	if err := wr.PushBranch(ctx, task.Branch); err != nil {
		return "", err
	}
	url, err := t.pr.CreatePullRequest(ctx, task.Worktree, github.NewPullRequest{
		Base: task.Base, Head: task.Branch, Title: task.Title, Body: task.Prompt, HeadRemote: remote,
	})
	if err != nil {
		return "", err
	}
	err = t.app.saveTasks(func(s agenttask.Store) (agenttask.Store, error) {
		return s.Update(id, func(x agenttask.Task) agenttask.Task { x.PullRequest = url; return x }), nil
	})
	if err != nil {
		t.app.logf("save pull request of task: %v", err)
	}
	t.app.tasksChanged()
	return url, nil
}

// askUser asks in a native dialog (a.ask in tests), one dialog at a time.
// It waits until the user answers, however long that takes (or Flint quits:
// false); the question is announced while it is on screen
// (attention.shown).
func (a *App) askUser(title, message, ok string) bool {
	yes, _ := a.askUserCtx(context.Background(), title, message, ok)
	return yes
}

// askUserCtx is askUser for an asker that gives up when ctx ends (an MCP
// tool call has a deadline). A question still waiting behind another one
// when ctx ends is never shown (shown is false). One already on screen
// can't be taken back: it stays until answered, and the asker, which no
// longer listens, ignores the answer.
func (a *App) askUserCtx(ctx context.Context, title, message, ok string) (yes, shown bool) {
	a.confirmMu.Lock()
	defer a.confirmMu.Unlock()
	if ctx.Err() != nil {
		return false, false
	}
	return a.askNow(title, message, ok), true
}

// askNow shows the question now, for callers that serialize it themselves.
func (a *App) askNow(title, message, ok string) bool {
	defer a.attn.shown(title)()
	if a.ask != nil {
		return a.ask(title, message, ok)
	}
	return a.askNative(title, message, ok)
}

// chooseUser asks a native question with buttons, one dialog at a time;
// "" when dismissed (or in tests, which have a.ask only).
func (a *App) chooseUser(title, message string, buttons []string) string {
	a.confirmMu.Lock()
	defer a.confirmMu.Unlock()
	defer a.attn.shown(title)()
	if a.ask != nil {
		return ""
	}
	return a.chooseNative(title, message, buttons)
}

// RemoveCheck tells what removing a task would lose, for the confirmation.
func (t *TaskAPI) RemoveCheck(id string) (RemoveInfo, error) {
	task, err := t.task(id)
	if err != nil {
		return RemoveInfo{}, err
	}
	jointTasks, shared := t.app.jointRemoval(task)
	if !isDir(task.Worktree) {
		return RemoveInfo{Stale: true, Unmerged: t.unmerged(task), JointTasks: jointTasks, StopsJointChat: len(shared) > 0}, nil
	}
	info, err := with(t.git, task.Worktree, gitTimeout, func(ctx context.Context, r *git.Repo) (RemoveInfo, error) {
		st, err := r.Status(ctx)
		if err != nil {
			return RemoveInfo{}, err
		}
		ignored, err := r.IgnoredFiles(ctx)
		return RemoveInfo{Changes: len(st.Files), Ignored: ignored}, err
	})
	if err != nil {
		return RemoveInfo{}, err
	}
	info.Unmerged = t.unmerged(task)
	info.JointTasks, info.StopsJointChat = jointTasks, len(shared) > 0
	return info, nil
}

// unmerged counts the branch's own commits (-1 when unknown: base is gone).
func (t *TaskAPI) unmerged(task agenttask.Task) int {
	n, err := with(t.git, task.Checkout, gitTimeout, func(ctx context.Context, r *git.Repo) (int, error) {
		if !r.BranchExists(ctx, task.Branch) {
			return 0, nil
		}
		return r.Ahead(ctx, task.Base, task.Branch)
	})
	if err != nil {
		return -1
	}
	return n
}

// Remove stops the task's chats, deletes its worktree and forgets it. The
// branch goes too when base has all of its commits, or when the user said
// so; uncommitted work is only deleted when the user said so.
func (t *TaskAPI) Remove(id string, opts RemoveOptions) (RemoveResult, error) {
	task, err := t.task(id)
	if err != nil {
		return RemoveResult{}, err
	}
	a := t.app
	if roots := a.projectRoots(); len(roots) > 0 && roots[0] == task.Worktree {
		return RemoveResult{}, errors.New("the task's folder is the main folder of this window: open another folder first")
	}
	info, err := t.RemoveCheck(id)
	if err != nil {
		return RemoveResult{}, err
	}
	if info.Changes+info.Ignored > 0 && !opts.DiscardChanges {
		return RemoveResult{}, fmt.Errorf("%s has %d uncommitted change(s) or new file(s) and %d ignored file(s) or folder(s)",
			task.Worktree, info.Changes, info.Ignored)
	}
	// A chat shared with the other tasks of a joint group works in this
	// worktree too: it stops once, for all of them, and is forgotten, so the
	// others are left without a chat (their worktrees stay).
	_, shared := a.jointRemoval(task)
	for _, s := range shared {
		if a.agents != nil {
			_ = a.stopChatTree(s)
		}
	}
	for _, s := range a.tasks.Sessions(id) {
		if a.agents != nil {
			_ = a.agents.Stop(s)
		}
	}
	a.tasks.Forget(id)
	a.releaseStart(id)
	res := RemoveResult{}
	err = do(t.git, task.Checkout, gitTimeout, func(ctx context.Context, r *git.Repo) error {
		if info.Stale {
			// Only this task's entry: other worktrees may just be unmounted.
			if err := r.RemoveWorktreeEntry(ctx, task.Worktree); err != nil && !errors.Is(err, git.ErrNoWorktree) {
				return err
			}
		} else if err := r.RemoveWorktree(ctx, task.Worktree, opts.DiscardChanges); err != nil {
			return err
		}
		if !r.BranchExists(ctx, task.Branch) {
			return nil
		}
		// Checked again right before deleting: commits made since RemoveCheck count.
		if ahead, err := r.Ahead(ctx, task.Base, task.Branch); (err != nil || ahead > 0) && !opts.DeleteBranch {
			res.BranchKept = true
			return nil
		}
		return r.DeleteBranch(ctx, task.Branch, true)
	})
	if err != nil {
		return RemoveResult{}, err
	}
	// Trust goes before the task: a task that is forgotten can't be untrusted later.
	if err := a.untrustTask(task); err != nil {
		return RemoveResult{}, err
	}
	// The rest of a joint group keeps a lead (or, alone, is a task on its own).
	err = a.saveTasks(func(s agenttask.Store) (agenttask.Store, error) { return s.Remove(id).NormalizeJoint(task.Joint), nil })
	a.tasksChanged()
	a.startQueuedTasks() // a working task that was removed frees its slot
	return res, err
}
