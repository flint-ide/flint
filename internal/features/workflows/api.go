package workflows

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"flint/internal/agenttask"
	"flint/internal/cli"
	"flint/internal/feature"
	"flint/internal/preview"
	"flint/internal/textsafe"
)

// Timeouts of the requests that call git.
const (
	requestTimeout = 30 * time.Second
	// createTimeout bounds making a run's agent task (a worktree, hooks).
	createTimeout = 5 * time.Minute
)

// maxArg bounds a short argument from the UI (an agent's name, a step).
const maxArg = 200

// API is the Workflows service. Every argument comes from the web view:
// run ids are checked against the known runs, folders against the open
// workspace folders, names against ValidName, and text is bounded.
type API struct {
	host   feature.Host
	engine *engine
	// sched starts the runs of workflows.schedules (schedule_timer.go).
	sched *scheduler
	// away are the runs the user left (away.go).
	away awayRuns

	// askMu asks one question about script steps without a sandbox at a
	// time; consentMu guards the accepted checkouts (unsandboxed.go).
	askMu, consentMu sync.Mutex

	mu sync.Mutex
	// started counts the runs each chat started with start_workflow
	// (maxStartsPerChat), by mcpserver.CallerFrom.
	started map[string]int
}

func newAPI(h feature.Host) *API {
	a := &API{host: h, engine: newEngine(h), started: map[string]int{}}
	a.sched = newScheduler(a)
	return a
}

func (a *API) ctx(timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(a.engine.baseCtx(), timeout)
}

// StartRequest is what Run Workflow… asks for.
type StartRequest struct {
	// Dir is a folder inside an open workspace folder: the run's agent task
	// branches from its checkout.
	Dir string `json:"dir"`
	// Repos are the folders of the run's other repositories, for a run
	// across several (Dir is the first); empty for a run in one.
	Repos []string `json:"repos"`
	// Workflow is the workflow's name (WorkflowView.Name).
	Workflow string `json:"workflow"`
	// Description is the task: what the workflow should deliver.
	Description string `json:"description"`
	// Agent takes the steps that name none; "" is the default agent.
	Agent string `json:"agent"`
	// ExpectedPaths are globs of where the run's work is expected (the
	// agent task's expected paths): a review aid, not enforced.
	ExpectedPaths []string `json:"expectedPaths"`
}

// Start starts a workflow run: its agent task is made and its first step
// is taken by the task's first chat (or queued with it).
func (a *API) Start(req StartRequest) (RunView, error) {
	return a.startRun(runRequest{dir: req.Dir, repos: req.Repos, workflow: req.Workflow, description: req.Description, agent: req.Agent, expected: req.ExpectedPaths})
}

// checkDescription trims the task's text and checks it.
func checkDescription(s string) (string, error) {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return "", errors.New("describe the task: what should the workflow deliver?")
	case len(s) > agenttask.MaxPrompt:
		return "", fmt.Errorf("the task is longer than %d bytes", agenttask.MaxPrompt)
	}
	if r, bad := textsafe.HiddenRune(s); bad {
		return "", fmt.Errorf("the task contains %s", textsafe.RuneKind(r))
	}
	return s, nil
}

// checkAgents picks the run's agent ("" = the default one) and checks that
// it and every agent a step names can start.
func checkAgents(agent string, steps []Step, agents feature.Agents) (string, error) {
	if len(agent) > maxArg {
		return "", errors.New("that agent is not available")
	}
	agent = cmp.Or(agent, agents.Default)
	if agent == "" {
		return "", errors.New("no agent can start: install Claude Code or Codex, or define an agent in Settings")
	}
	if !slices.Contains(agents.Available, agent) {
		return "", fmt.Errorf("the agent %q is not available", agent)
	}
	for _, s := range steps {
		if s.Agent != "" && !slices.Contains(agents.Available, s.Agent) {
			return "", fmt.Errorf("the step %q names the agent %q, which is not available", s.Title, s.Agent)
		}
	}
	return agent, nil
}

// Runs lists the runs, newest first. Only a run that is not over asks the
// host about its agent task (several git commands each): the task's state
// and whether it is queued matter while the run goes on. A run that is over
// shows no task state ("").
func (a *API) Runs() []RunView {
	runs := a.engine.list()
	var ids []string
	for _, r := range runs {
		// A finished run across several repositories is asked too: its
		// pull requests are offered once it is over, however it ended.
		if !r.Over() || r.multi() {
			ids = append(ids, r.tasks()...)
		}
	}
	var tasks map[string]feature.AgentTask
	if len(ids) > 0 {
		ctx, cancel := a.ctx(requestTimeout)
		tasks = a.host.AgentTasks(ctx, ids)
		cancel()
	}
	out := make([]RunView, 0, len(runs))
	for _, r := range slices.Backward(runs) {
		state := tasks[r.Task].State
		if r.Over() {
			state = ""
		}
		out = append(out, withChats(withRepos(runView(r, state), r, tasks), a.host))
	}
	slices.SortStableFunc(out, func(x, y RunView) int { return cmp.Compare(y.Created, x.Created) })
	return out
}

// run checks a run id from the UI.
func (a *API) run(id string) (Run, error) {
	if !runID.MatchString(id) {
		return Run{}, errNoRun
	}
	r, ok := a.engine.get(id)
	if !ok || r.Task == "" {
		return Run{}, errNoRun
	}
	return r, nil
}

// act applies a transition the user asked for to the run id.
func (a *API) act(id string, fn func(r Run, now int64) (Run, error)) error {
	if _, err := a.run(id); err != nil {
		return err
	}
	now := a.engine.now()
	_, err := a.engine.change(id, func(r Run) (Run, error) { return fn(r, now) })
	return err
}

// Approve passes the gate the run waits at.
func (a *API) Approve(id string) error { return a.act(id, Run.Approve) }

// SendBack takes the steps from step (an id or a title) on again, with note
// for its agent.
func (a *API) SendBack(id, step, note string) error {
	if len(step) > maxArg {
		return errors.New("choose a step of the run")
	}
	return a.act(id, func(r Run, now int64) (Run, error) { return r.SendBack(step, note, now) })
}

// Retry takes the failed step again.
func (a *API) Retry(id string) error { return a.act(id, Run.Retry) }

// Recheck reads the end of the failed step's chat again ("Check again"): the
// user answered the agent there, so a result line may be there now. DONE or
// PASS passes the step and the run goes on; otherwise the run stays failed.
func (a *API) Recheck(id string) error {
	if _, err := a.run(id); err != nil {
		return err
	}
	return a.engine.recheck(id)
}

// Skip passes the failed step ("Continue anyway").
func (a *API) Skip(id string) error { return a.act(id, Run.Skip) }

// Pause holds the run before its next step.
func (a *API) Pause(id string) error { return a.act(id, Run.Pause) }

// Resume lets a paused run go on.
func (a *API) Resume(id string) error { return a.act(id, Run.Resume) }

// Stop ends the run and the chat or script of its running step. The agent
// task stays.
func (a *API) Stop(id string) error {
	if _, err := a.run(id); err != nil {
		return err
	}
	return a.engine.stop(id, "")
}

// Artifact returns the copy Flint keeps of a file the step of run id left
// (an id of one of its steps, a path its record lists): text up to 1 MiB,
// or that it is binary. Nothing else is read.
func (a *API) Artifact(id, step, path string) (ArtifactContent, error) {
	r, err := a.runWithFile(id, step, path)
	if err != nil {
		return ArtifactContent{}, err
	}
	return a.engine.artifact(r, step, path)
}

// ArtifactImage returns the kept copy of an image the step of run id left,
// for an <img> (preview.GivenImage).
func (a *API) ArtifactImage(id, step, path string) (preview.Image, error) {
	r, err := a.runWithFile(id, step, path)
	if err != nil {
		return preview.Image{}, err
	}
	data, _, err := a.engine.readKept(r, step, path)
	if err != nil {
		return preview.Image{}, err
	}
	return preview.GivenImage(path, data)
}

func (a *API) runWithFile(id, step, path string) (Run, error) {
	if len(step) > maxStoredID || len(path) > MaxArtifactPath {
		return Run{}, errors.New("Flint keeps no copy of that file for this step")
	}
	return a.run(id)
}

// StepOutput returns the whole output Flint keeps of attempt n (0: the
// latest kept) of the script step of run id ("" for the step that failed
// last). Only a file the step's record lists as kept is read.
func (a *API) StepOutput(id, step string, n int) (OutputContent, error) {
	r, err := a.run(id)
	if err != nil {
		return OutputContent{}, err
	}
	if len(step) > maxArg || n < 0 {
		return OutputContent{}, errors.New("Flint keeps no such output")
	}
	return a.engine.output(r, step, n)
}

// Remove forgets a run that is over; its agent task stays.
func (a *API) Remove(id string) error {
	if _, err := a.run(id); err != nil {
		return err
	}
	return a.engine.forget(id)
}

// PullRequestResult is what Create pull requests… did for one repository of
// a run: its pull request's URL (made now or kept), whether it was left out,
// or the error it failed with.
type PullRequestResult struct {
	Repo    string `json:"repo"`
	URL     string `json:"url"`
	Skipped bool   `json:"skipped"`
	Error   string `json:"error"`
}

// CreatePullRequests opens one pull request for each repository of the run
// whose branch has commits beyond its base and none yet, after one native
// question, each linking the others (feature.Host.CreatePullRequests). The
// run must be across several repositories and not taking a step.
func (a *API) CreatePullRequests(id string) ([]PullRequestResult, error) {
	r, err := a.multiRun(id)
	if err != nil {
		return nil, err
	}
	if r.State == StateRunning {
		return nil, errors.New("the run is taking a step: stop or pause it first, or wait until it is done")
	}
	ctx, cancel := a.ctx(prTimeout)
	defer cancel()
	res, err := a.host.CreatePullRequests(ctx, r.tasks(), r.Title)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, rr := range r.Repos {
		names[rr.Task] = rr.Name
	}
	out := make([]PullRequestResult, len(res))
	for i, p := range res {
		out[i] = PullRequestResult{Repo: names[p.Task], URL: p.URL, Skipped: p.Skipped, Error: p.Error}
	}
	a.host.Emit(EventChanged, "")
	return out, nil
}

// multiRun is run id, which must be across several repositories.
func (a *API) multiRun(id string) (Run, error) {
	r, err := a.run(id)
	if err == nil && !r.multi() {
		err = errors.New("this run works in one repository: create its pull request from the Agent Tasks panel, or with flint task pr " + r.Task)
	}
	return r, err
}

// pullRequestText is one description of run pr --preview.
type pullRequestText struct {
	Repo  string `json:"repo"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

// cliPullRequestTexts is run pr --preview: what CreatePullRequests would
// publish now.
func (a *API) cliPullRequestTexts(ctx context.Context, id string) (cli.Result, error) {
	r, err := a.multiRun(id)
	if err != nil {
		return cli.Result{}, err
	}
	texts, err := a.host.PullRequestTexts(ctx, r.tasks())
	if err != nil {
		return cli.Result{}, err
	}
	out := make([]pullRequestText, len(texts))
	var b strings.Builder
	for i, t := range texts {
		k := slices.IndexFunc(r.Repos, func(rr RunRepo) bool { return rr.Task == t.Task })
		out[i] = pullRequestText{Repo: r.Repos[k].Name, Title: r.Title, Body: t.Body}
		fmt.Fprintf(&b, "==> %s <==\n%s\n\n%s\n\n", out[i].Repo, r.Title, t.Body)
	}
	if len(texts) == 0 {
		b.WriteString("No repository has commits beyond its base without a pull request.\n")
	}
	return cli.Result{Text: b.String(), JSON: out}, nil
}

// prTimeout bounds creating the pull requests of a run: pushes and GitHub
// calls for up to MaxRepos repositories. The deadline starts before the
// confirmation dialog, so a question left open that long makes the pushes
// fail with a deadline error; ask again then.
const prTimeout = 10 * time.Minute

// pullRequestsText is run pr's text.
func pullRequestsText(res []PullRequestResult) string {
	var b strings.Builder
	for _, p := range res {
		switch {
		case p.URL != "":
			fmt.Fprintf(&b, "%s: %s\n", p.Repo, p.URL)
		case p.Skipped:
			fmt.Fprintf(&b, "%s: left out (%s)\n", p.Repo, p.Error)
		default:
			fmt.Fprintf(&b, "%s: failed: %s\n", p.Repo, p.Error)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
