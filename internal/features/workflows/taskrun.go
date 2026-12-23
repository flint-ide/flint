package workflows

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"flint/internal/agenttask"
	"flint/internal/extensions/sandbox"
	"flint/internal/feature"
)

// Who started a run (Run.Origin).
const (
	// OriginItem: a project item's Delegate (feature.NewAgentTask.Workflow).
	OriginItem = "item"
	// OriginAgent: an agent's start_workflow call the user approved.
	OriginAgent = "agent"
)

// runRequest is a run to start for an agent task: what Run Workflow…,
// a project item's Delegate and start_workflow ask for. Every start takes
// the same checks (checkRun).
type runRequest struct {
	dir, workflow, description, agent string
	// repos are the folders of the other repositories of a run across
	// several (dir is the first); names, when set, are the repositories'
	// names (a project's), dir's first. See taskrepos.go.
	repos, names []string
	// origin is Run.Origin ("" for the user); by replaces the log's
	// "Run started" with who started it ("" keeps it).
	origin, by string
	// consent is how the start gets the user's OK for script steps without
	// a sandbox (scriptConsent): asked by default.
	consent consentMode
	// expected are the run's task's expected paths (globs; nil for none):
	// a review aid on its changes, the same for every repository of a run
	// across several. Never enforced on the steps' agents.
	expected []string
}

// checkedRun is a runRequest that passed every check.
type checkedRun struct {
	req                    runRequest
	root, dir, desc, agent string
	workflow               Workflow
	steps                  []Step
	// left says which steps of a built-in the run goes without
	// (fitBuiltins).
	left string
	// checkout is the repository the run's task branches from (Run.Dir).
	checkout string
	// repos are the run's repositories, the first being dir's; empty for a
	// run in one repository.
	repos []checkedRepo
}

// stepCheckout is the checkout whose run configuration step s runs: its
// repository's in a run across several, else the run's.
func (c checkedRun) stepCheckout(s Step) string {
	for _, r := range c.repos {
		if s.Repo != "" && r.name == s.Repo {
			return r.checkout
		}
	}
	return c.checkout
}

// scriptCheckouts are the checkouts whose script steps c runs, each once.
func (c checkedRun) scriptCheckouts() []string {
	var out []string
	for _, s := range c.steps {
		if s.runs() == "" {
			continue
		}
		if co := c.stepCheckout(s); !slices.Contains(out, co) {
			out = append(out, co)
		}
	}
	return out
}

// firstAgent takes the task's first chat: the first step's agent, else the
// run's.
func (c checkedRun) firstAgent() string { return cmp.Or(c.steps[0].Agent, c.agent) }

// checkRun checks a start: a folder inside an open, trusted workspace
// folder that is in a git repository; a workflow offered there (a
// repository's own only when its workspace folder is trusted) that
// resolves; a task text; agents that can start. It changes nothing.
func (a *API) checkRun(req runRequest) (checkedRun, error) {
	if err := checkUnconfined(); err != nil {
		return checkedRun{}, err
	}
	root, dir, err := a.workspaceDir(req.dir)
	if err != nil {
		return checkedRun{}, err
	}
	if !a.host.Trusted(dir) {
		return checkedRun{}, fmt.Errorf("%s is in Restricted Mode: trust the folder to run workflows there", dir)
	}
	w, steps, err := a.startable(root, req.workflow)
	if err != nil {
		return checkedRun{}, err
	}
	rctx, rcancel := a.ctx(requestTimeout)
	repo, err := a.host.Repository(rctx, dir)
	rcancel()
	if err != nil {
		return checkedRun{}, fmt.Errorf("%s is not in a git repository: %w", dir, err)
	}
	steps, left := a.fitBuiltins(repo.Root, steps)
	// Script steps that would be sandboxed where there is no sandbox to ask
	// for, and the user has not allowed them without one: refused as a
	// whole, before a run exists, with the way to allow them (Windows).
	if slices.ContainsFunc(steps, func(s Step) bool { return s.runs() != "" }) {
		if state, why := a.sandboxStateWhy(); state == SandboxUnavailable && why != "" {
			return checkedRun{}, errors.New(why)
		}
	}
	extra, err := a.checkOtherRepos(req)
	if err != nil {
		return checkedRun{}, err
	}
	desc, err := checkDescription(req.description)
	if err != nil {
		return checkedRun{}, err
	}
	// Checked here too, before the run is planned, though the host checks
	// them again when it makes the task.
	if req.expected, err = agenttask.CheckExpected(req.expected); err != nil {
		return checkedRun{}, err
	}
	agent, err := checkAgents(req.agent, steps, a.host.Agents())
	if err != nil {
		return checkedRun{}, err
	}
	if err := a.checkModels(steps, agent); err != nil {
		return checkedRun{}, err
	}
	c := checkedRun{req: req, root: root, dir: dir, desc: desc, agent: agent, workflow: w, steps: steps, left: left, checkout: repo.Root}
	if len(req.names) > 0 && len(req.names) != len(extra)+1 {
		return checkedRun{}, errors.New("a repository name for every folder, or none")
	}
	repos := []checkedRepo{newCheckedRepo(first(req.names), dir, repo)}
	for i, o := range extra {
		name := ""
		if len(req.names) > 0 {
			name = req.names[i+1]
		}
		repos = append(repos, newCheckedRepo(name, o.dir, o.repo))
	}
	for i, r := range repos {
		if slices.ContainsFunc(repos[:i], func(o checkedRepo) bool { return o.checkout == r.checkout }) {
			return checkedRun{}, fmt.Errorf("%s is the same repository as another folder of this run", r.dir)
		}
	}
	if c.steps, err = resolveRepos(steps, repos); err != nil {
		return checkedRun{}, err
	}
	if err := a.checkRepoSteps(c.steps, repos, agent); err != nil {
		return checkedRun{}, err
	}
	if len(repos) > 1 {
		c.repos = repos
	}
	return c, nil
}

func first(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

// otherRepo is a checked folder of a run's other repositories.
type otherRepo struct {
	dir  string
	repo feature.Repository
}

// checkOtherRepos checks the other folders of a run across several as the
// first is checked: inside an open, trusted workspace folder and in a git
// repository.
func (a *API) checkOtherRepos(req runRequest) ([]otherRepo, error) {
	if len(req.repos)+1 > MaxRepos {
		return nil, fmt.Errorf("a run works in at most %d repositories", MaxRepos)
	}
	var out []otherRepo
	for _, f := range req.repos {
		_, dir, err := a.workspaceDir(f)
		if err != nil {
			return nil, err
		}
		if !a.host.Trusted(dir) {
			return nil, fmt.Errorf("%s is in Restricted Mode: trust the folder to run workflows there", dir)
		}
		ctx, cancel := a.ctx(requestTimeout)
		repo, err := a.host.Repository(ctx, dir)
		cancel()
		if err != nil {
			return nil, fmt.Errorf("%s is not in a git repository: %w", dir, err)
		}
		out = append(out, otherRepo{dir, repo})
	}
	return out, nil
}

// planRun checks req and stores its run, the first step started, without
// a task: nobody sees it (list, persist) until bindRun gives it one. Flint
// may start the task's chat, and ask taskContext for the step's prompt,
// before CreateAgentTasks returns, so the run must exist by then.
func (a *API) planRun(req runRequest) (checkedRun, string, error) {
	c, err := a.checkRun(req)
	if err != nil {
		return checkedRun{}, "", err
	}
	// Before the run exists: a question may stay open for long.
	if err := a.scriptConsent(c); err != nil {
		return checkedRun{}, "", err
	}
	e := a.engine
	id := e.newID()
	for _, ok := e.get(id); ok; _, ok = e.get(id) {
		id = e.newID()
	}
	now := e.now()
	r := NewRun(id, c.workflow.Name, a.withSums(c), c.desc, c.agent, c.checkout, now)
	for _, cr := range c.repos {
		r.Repos = append(r.Repos, RunRepo{Name: cr.name, Dir: cr.checkout})
	}
	r.Origin = req.origin
	if req.by != "" {
		r.Log[len(r.Log)-1].Text = req.by // NewRun's own, fresh slice
	}
	r = r.Started(now)
	if c.left != "" {
		r = r.clone().logged(now, 0, c.left)
	}
	e.add(r)
	return c, id, nil
}

// bindRun gives the planned run id its agent task: one for a run in one
// repository, one per repository (the lead's first) for a run in several.
func (a *API) bindRun(id string, taskIDs ...string) (Run, error) {
	r, err := a.engine.change(id, func(r Run) (Run, error) {
		switch {
		case r.Task != "":
			return r, errors.New("the workflow run has its agent task already")
		case len(taskIDs) == 0 || len(r.Repos) > 0 && len(taskIDs) != len(r.Repos) || len(r.Repos) == 0 && len(taskIDs) != 1:
			return r, errors.New("the workflow run was given the wrong number of agent tasks")
		}
		r.Task = taskIDs[0]
		if len(r.Repos) > 0 {
			r.Repos = slices.Clone(r.Repos)
			for i := range r.Repos {
				r.Repos[i].Task = taskIDs[i]
			}
		}
		return r, nil
	})
	if err != nil {
		return Run{}, err
	}
	a.engine.kickTasks() // the task may have moved on while it was made
	return r, nil
}

// startRun starts a run with its own agent task (Run Workflow…,
// start_workflow): planRun, then the task, then bindRun.
func (a *API) startRun(req runRequest) (RunView, error) {
	c, id, err := a.planRun(req)
	if err != nil {
		return RunView{}, err
	}
	e := a.engine
	ctx, cancel := a.ctx(createTimeout)
	defer cancel()
	tasks, err := a.createTasks(ctx, c, id)
	if err != nil {
		e.drop(id)
		if dh := (*feature.DetachedHeadError)(nil); errors.As(err, &dh) {
			return RunView{}, fmt.Errorf("%s is on a detached HEAD: check out a branch there, then run the workflow again", dh.Dir)
		}
		return RunView{}, err
	}
	taskIDs := make([]string, len(tasks))
	for i, t := range tasks {
		taskIDs[i] = t.ID
	}
	r, err := a.bindRun(id, taskIDs...)
	if err != nil {
		return RunView{}, err
	}
	byID := map[string]feature.AgentTask{}
	for _, t := range tasks {
		byID[t.ID] = t
	}
	return withRepos(runView(r, tasks[0].State), r, byID), nil
}

// createTasks makes the agent tasks of the planned run id: one, or a joint
// group with one per repository, the lead's first.
func (a *API) createTasks(ctx context.Context, c checkedRun, id string) ([]feature.AgentTask, error) {
	if len(c.repos) == 0 {
		tasks, err := a.host.CreateAgentTasks(ctx, []feature.NewAgentTask{{
			Dir: c.dir, Description: c.desc, Agent: c.firstAgent(), Origin: originPrefix + id, ExpectedPaths: c.req.expected,
		}})
		if err == nil && len(tasks) != 1 {
			err = errors.New("no agent task was made")
		}
		return tasks, err
	}
	reqs := make([]feature.NewAgentTask, len(c.repos))
	for i, cr := range c.repos {
		reqs[i] = feature.NewAgentTask{Dir: cr.dir, Description: c.desc, Origin: originPrefix + id, ExpectedPaths: c.req.expected}
	}
	tasks, err := a.host.CreateJointAgentTasks(ctx, reqs, c.firstAgent())
	if err == nil && len(tasks) != len(c.repos) {
		err = errors.New("not every repository got an agent task")
	}
	return tasks, err
}

// taskWorkflow is the Instance.TaskWorkflow hook: another feature's agent
// task (a project item's) is taken by a run of req.Workflow, with every
// check of Run Workflow… for req.Dir. The run's agent is req.Agent; the
// task's is the first step's.
func (a *API) taskWorkflow(_ context.Context, req feature.NewAgentTask) (feature.PlannedWorkflow, error) {
	c, id, err := a.planRun(itemRequest(req))
	if err != nil {
		return feature.PlannedWorkflow{}, err
	}
	return feature.PlannedWorkflow{
		Agent: c.firstAgent(),
		Bind: func(taskID string) error {
			_, err := a.bindRun(id, taskID)
			return err
		},
		Drop: func() { a.engine.drop(id) },
	}, nil
}

// jointItemRequest is the run of a project item with together and a
// workflow: one run across the requests' repositories, the first the lead.
func jointItemRequest(reqs []feature.NewAgentTask) runRequest {
	r := itemRequest(reqs[0])
	named := false
	for _, q := range reqs {
		named = named || q.Repo != ""
	}
	for i, q := range reqs {
		if i > 0 {
			r.repos = append(r.repos, q.Dir)
		}
		if named {
			r.names = append(r.names, q.Repo)
		}
	}
	return r
}

// jointTaskWorkflow is the Instance.JointTaskWorkflow hook: taskWorkflow for
// the requests of one joint group, with every check of Run Workflow… for
// each of their folders.
func (a *API) jointTaskWorkflow(_ context.Context, reqs []feature.NewAgentTask) (feature.PlannedJointWorkflow, error) {
	if len(reqs) < 2 {
		return feature.PlannedJointWorkflow{}, errors.New("a run across several repositories needs two or more")
	}
	c, id, err := a.planRun(jointItemRequest(reqs))
	if err != nil {
		return feature.PlannedJointWorkflow{}, err
	}
	return feature.PlannedJointWorkflow{
		Agent: c.firstAgent(),
		Bind: func(taskIDs []string) error {
			_, err := a.bindRun(id, taskIDs...)
			return err
		},
		Drop: func() { a.engine.drop(id) },
	}, nil
}

// jointTaskWorkflowCheck is taskWorkflowCheck for a joint group.
func (a *API) jointTaskWorkflowCheck(_ context.Context, reqs []feature.NewAgentTask) error {
	if len(reqs) < 2 {
		return errors.New("a run across several repositories needs two or more")
	}
	c, err := a.checkRun(jointItemRequest(reqs))
	if err != nil || c.req.consent == consentAsk {
		return err
	}
	return a.scriptConsent(c)
}

// maxDelegatedBy bounds who delegated an item in a run's log (bytes).
const maxDelegatedBy = 300

// itemRequest is the run of a project item's task. An item an agent
// delegated with the user's yes to that call (NewAgentTask.DelegatedBy) is
// the agent's run: its origin is OriginAgent, its log says who delegated it,
// and script steps without a sandbox are refused, never asked, until the
// user allowed them in the checkout (consentAgent), as for start_workflow.
func itemRequest(req feature.NewAgentTask) runRequest {
	r := runRequest{
		dir: req.Dir, workflow: req.Workflow, description: req.Description, agent: req.Agent,
		origin: OriginItem, by: "Run started for a project item",
	}
	if by := oneLine(req.DelegatedBy); by != "" {
		r.origin, r.consent = OriginAgent, consentAgent
		r.by = "Run started for a project item, delegated by " + cut(by, maxDelegatedBy) + ", approved by you"
	}
	return r
}

// taskWorkflowCheck is the Instance.TaskWorkflowCheck hook: taskWorkflow's
// checks (checkRun, and for an agent's delegation the script consent,
// which then refuses rather than asks), planning nothing. A request the
// user made is not asked about scripts here: its start asks.
func (a *API) taskWorkflowCheck(_ context.Context, req feature.NewAgentTask) error {
	c, err := a.checkRun(itemRequest(req))
	if err != nil || c.req.consent == consentAsk {
		return err
	}
	return a.scriptConsent(c)
}

// taskRun is the Instance.TaskRun hook: the newest run whose task is
// taskID.
func (e *engine) taskRun(taskID string) (feature.TaskRun, bool) {
	if taskID == "" {
		return feature.TaskRun{}, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := len(e.runs) - 1; i >= 0; i-- {
		if r := e.runs[i]; slices.Contains(r.tasks(), taskID) {
			_, end := r.group(r.Current) // the end of the current group
			return feature.TaskRun{ID: r.ID, Workflow: r.Workflow, State: r.State, AtLastStep: end >= len(r.Steps)}, true
		}
	}
	return feature.TaskRun{}, false
}

// chatRun is the run one of whose steps opened the chat, with the gates the
// user approved in it.
func (e *engine) chatRun(chat string) (feature.ChatRun, bool) {
	if chat == "" {
		return feature.ChatRun{}, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := len(e.runs) - 1; i >= 0; i-- {
		r := e.runs[i]
		at := slices.IndexFunc(r.Chats, func(c StepChat) bool { return c.Chat == chat })
		if at < 0 {
			continue
		}
		run := feature.ChatRun{ID: r.ID, Workflow: r.Workflow, Step: r.stepTitle(r.Chats[at].Step)}
		for _, l := range r.Log {
			if strings.HasPrefix(l.Text, approvedLog) {
				run.Approvals = append(run.Approvals, feature.Approval{Step: r.stepTitle(l.Step), At: l.At})
			}
		}
		return run, true
	}
	return feature.ChatRun{}, false
}

// checkUnconfined is a variable so a test can make the system refuse.
var checkUnconfined = func() error { return sandbox.CheckUnconfined(sandbox.KindAgents) }
