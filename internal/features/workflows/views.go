package workflows

import (
	"slices"

	"flint/internal/agenttask"
	"flint/internal/feature"
)

// The actions a run view offers (RunView.Actions), as the UI names its
// buttons.
const (
	ActionApprove  = "approve"
	ActionSendBack = "sendBack"
	ActionRecheck  = "recheck"
	ActionRetry    = "retry"
	ActionSkip     = "skip"
	ActionPause    = "pause"
	ActionResume   = "resume"
	ActionStop     = "stop"
	ActionRemove   = "remove"
	// ActionPullRequests: Create pull requests… for a run across several
	// repositories.
	ActionPullRequests = "pullRequests"
)

// Listing is what List offers for a workspace folder.
type Listing struct {
	// Workflows are sorted by name; one with a Problem is shown, not offered.
	Workflows []WorkflowView `json:"workflows"`
	// Problems are files that could not be read ("name.md: reason").
	Problems []string `json:"problems"`
	// Restricted: the folder is in Restricted Mode, so its repository's
	// workflows are left out; Hidden counts their files.
	Restricted bool `json:"restricted"`
	Hidden     int  `json:"hidden"`
	// Sandbox is how script steps run here (scripts.go): SandboxOn,
	// SandboxOff, SandboxUnconfined (on, but there is none and the user
	// allowed running without it: Windows) or SandboxUnavailable (on, but
	// this system has none: a script step fails).
	Sandbox string `json:"sandbox"`
	// UnsandboxedOK: the user allowed script steps without a sandbox in
	// this folder's checkout (unsandboxed.go); ForgetUnsandboxed takes it
	// back.
	UnsandboxedOK bool `json:"unsandboxedOK"`
}

// WorkflowView is a workflow as Run Workflow… shows it.
type WorkflowView struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Source is "builtin", "personal" or "project"; Path the file ("" for a
	// built-in one).
	Source string `json:"source"`
	Path   string `json:"path"`
	// Steps are the steps a run would take, with the workflows it names put
	// in (empty when Problem is set).
	Steps []StepView `json:"steps"`
	// LeftOut says which steps of a built-in workflow a run here would not
	// have, and why ("" when it has them all; fitBuiltins).
	LeftOut string `json:"leftOut"`
	// Problem says why the workflow cannot run ("" when it can).
	Problem string `json:"problem"`
}

// StepView is a step, and in a run what happened to it.
type StepView struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Kind is agent, script, review or gate.
	Kind   string `json:"kind"`
	Agent  string `json:"agent"`
	Run    string `json:"run"`
	OnFail string `json:"onFail"`
	Text   string `json:"text"`
	// Model is the step's model: key ("" = none). In a run, ModelUsed is
	// the model its latest attempt was asked to run on ("" = its agent's
	// own) and ModelFrom the layer that chose it ("step", "agent",
	// "settings" or "cli").
	Model string `json:"model"`
	// Repos are the repositories the step works in ("repos" or "repo"; empty:
	// all of the run's, or the run's only one).
	Repos     []string `json:"repos"`
	ModelUsed string   `json:"modelUsed"`
	ModelFrom string   `json:"modelFrom"`
	// The step's record in a run ("" / 0 in a WorkflowView): State is
	// pending, running, done or failed; Chat the chat of its latest attempt,
	// RunTab the run tab of a script's; Output the end of what it said.
	State    string `json:"state"`
	Attempts int    `json:"attempts"`
	Chat     string `json:"chat"`
	RunTab   string `json:"runTab"`
	Output   string `json:"output"`
	Skipped  bool   `json:"skipped"`
	// TakenBy is the agent that takes the step instead of its own (the
	// fallback after a usage limit), "" when none.
	TakenBy string `json:"takenBy"`
	// Parallel is the name of the group of steps that run at the same time
	// with this one ("" = alone); Artifacts the files it must leave; If
	// when it runs, as the user reads it ("changed docs/**", "Test
	// continued"; "" = always).
	Parallel  string   `json:"parallel"`
	Artifacts []string `json:"artifacts"`
	If        string   `json:"if"`
	// Checks are what Flint checks itself at a gate, as the workflow file
	// writes them, and Server the run configuration that serves the requests.
	Checks []string `json:"checks"`
	Server string   `json:"server"`
	// NotRun: in a run, the step's condition did not hold (Output says
	// why). Kept are the files its latest attempt left.
	NotRun bool           `json:"notRun"`
	Kept   []ArtifactView `json:"kept"`
	// Question is the oldest open permission question of a running step's
	// chat (nil for none): the step waits for the user's answer.
	Question *QuestionView `json:"question"`
	// Stuck is what Flint saw in a running step's chat that may mean that
	// its agent is stuck (feature.Host.ChatStuck), "" for nothing.
	Stuck string `json:"stuck"`
	// Failures is what Flint recognised as failing in a script step's
	// output ("" when none); Outputs the attempts whose whole output is
	// kept (API.StepOutput reads it), oldest first.
	Failures string       `json:"failures"`
	Outputs  []OutputFile `json:"outputs"`
	// Command is what a script step, or the server of a gate, runs, as the folder's checkout
	// resolves its run configuration ("npm run test"); CommandProblem why
	// it cannot be resolved. Set by List only (scripts.go).
	Command        string `json:"command,omitempty"`
	CommandProblem string `json:"commandProblem,omitempty"`
}

// QuestionView is the permission question a running step's chat waits on
// (feature.Host.ChatQuestions): the run tab shows it with its options as
// buttons, which answer it through the chat (AgentChatAPI.Respond).
type QuestionView struct {
	Chat    string                       `json:"chat"`
	Request string                       `json:"request"`
	Title   string                       `json:"title"`
	Kind    string                       `json:"kind"`
	Input   string                       `json:"input"`
	Since   int64                        `json:"since"`
	Options []feature.ChatQuestionOption `json:"options"`
}

// ArtifactView is a file a step left: its size, whether Flint keeps a copy
// (API.Artifact shows it) and, when not, why.
type ArtifactView struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Kept bool   `json:"kept"`
	Note string `json:"note"`
}

// agents are the agents that take steps of the run.
func (v RunView) agents() []string {
	out := []string{v.Agent}
	for _, s := range v.Steps {
		if s.Agent != "" && !slices.Contains(out, s.Agent) {
			out = append(out, s.Agent)
		}
	}
	return out
}

// RunView is a run as the run view and the Workflows panel show it.
type RunView struct {
	ID       string `json:"id"`
	Workflow string `json:"workflow"`
	Title    string `json:"title"`
	// Description is the task the user wrote.
	Description string `json:"description"`
	// Task is the run's agent task; Dir the checkout it started from; Agent
	// the run's agent.
	Task  string `json:"task"`
	Dir   string `json:"dir"`
	Agent string `json:"agent"`
	// Origin says who started the run: "" the user, "schedule:<name>" a
	// schedule, "item" a project item's Delegate, "agent" an agent's
	// start_workflow call.
	Origin string `json:"origin"`
	// State is running, waiting, failed, paused, done or stopped; Error
	// says why it failed.
	State string `json:"state"`
	Error string `json:"error"`
	// Current is the index of the current step (len(Steps) when done).
	Current int `json:"current"`
	// Paused: a pause was asked for; the run holds before the next step.
	Paused bool `json:"paused"`
	// Feedback is the note the current step's agent gets.
	Feedback string `json:"feedback"`
	// TaskState is the agent task's state ("" when the task is gone);
	// Queued: the first step waits for a free slot (agentTasks.maxParallel).
	TaskState string `json:"taskState"`
	Queued    bool   `json:"queued"`
	// NeedsUser: the run waits for the user (a gate, a failure, a hold
	// that does not resume by itself).
	NeedsUser bool `json:"needsUser"`
	// Hold is set while the run is paused by a limit (null otherwise).
	Hold *Hold `json:"hold"`
	// Actions are what the user can do now: approve, sendBack, recheck,
	// retry, skip, pause, resume, stop, remove.
	Actions []string `json:"actions"`
	// Repos are the repositories of a run across several (empty for a run in
	// one repository), the lead first.
	Repos []RepoView `json:"repos"`
	Steps []StepView `json:"steps"`
	Log   []LogEntry `json:"log"`
	// Created and Updated are unix seconds.
	Created int64 `json:"created"`
	Updated int64 `json:"updated"`
}

// Actions are what the user can do with r now (the table of
// docs/design/workflows.md), in the order the buttons show.
func Actions(r Run) []string {
	out := []string{}
	add := func(ok bool, action string) {
		if ok {
			out = append(out, action)
		}
	}
	add(r.State == StateWaiting, ActionApprove)
	add(r.State == StateWaiting || r.State == StateFailed || r.State == StatePaused, ActionSendBack)
	add(r.Recheckable(), ActionRecheck)
	add(r.State == StateFailed, ActionRetry)
	add(r.State == StateFailed, ActionSkip)
	add(r.State == StateRunning && !r.Paused, ActionPause)
	add(r.Paused && (r.State == StateRunning || r.State == StatePaused), ActionResume) // never on a failed run
	add(!r.Over(), ActionStop)
	add(r.Over(), ActionRemove)
	return out
}

func stepView(s Step, steps []Step) StepView {
	v := StepView{
		ID: s.ID, Title: s.Title, Kind: string(s.Kind), Agent: s.Agent, Run: s.Run, OnFail: s.OnFail, Text: s.Text, Model: s.Model,
		Parallel: s.Parallel, Artifacts: slices.Clone(s.Artifacts), Kept: []ArtifactView{}, Outputs: []OutputFile{},
		Repos: slices.Clone(s.stepRepoNames()), Checks: []string{}, Server: s.Server,
	}
	for _, c := range s.Checks {
		v.Checks = append(v.Checks, c.String())
	}
	if v.Repos == nil {
		v.Repos = []string{}
	}
	if v.Artifacts == nil {
		v.Artifacts = []string{}
	}
	if s.If != nil {
		v.If = conditionText(*s.If, steps)
	}
	return v
}

func stepViews(steps []Step) []StepView {
	out := make([]StepView, len(steps))
	for i, s := range steps {
		out[i] = stepView(s, steps)
	}
	return out
}

// withChats sets what each running step's chat says now: the oldest question
// it waits on (Host.ChatQuestions) and whether its agent may be stuck
// (Host.ChatStuck).
func withChats(v RunView, host feature.Host) RunView {
	if v.State != StateRunning {
		return v
	}
	for i, s := range v.Steps {
		if s.State != StepRunning || s.Chat == "" {
			continue
		}
		v.Steps[i].Stuck = host.ChatStuck(s.Chat)
		if qs := host.ChatQuestions(s.Chat); len(qs) > 0 {
			q := qs[0]
			v.Steps[i].Question = &QuestionView{
				Chat: s.Chat, Request: q.Request, Title: q.Title, Kind: q.Kind, Input: q.Input, Since: q.Since,
				Options: slices.Clone(q.Options),
			}
		}
	}
	return v
}

// runView shows r; taskState is its agent task's state ("" when gone).
func runView(r Run, taskState string) RunView {
	v := RunView{
		ID: r.ID, Workflow: r.Workflow, Title: r.Title, Description: r.Description,
		Task: r.Task, Dir: r.Dir, Agent: r.Agent, Origin: r.Origin, State: r.State, Error: r.Error,
		Current: r.Current, Paused: r.Paused, Feedback: r.Feedback,
		TaskState: taskState,
		Queued:    byTask(r) && taskState == agenttask.Queued,
		NeedsUser: r.NeedsUser() || (r.Hold != nil && r.Hold.Until == 0), Actions: Actions(r),
		Repos: []RepoView{},
		Steps: make([]StepView, len(r.Steps)), Log: slices.Clone(r.Log),
		Created: r.Created, Updated: r.Updated,
	}
	if r.Hold != nil {
		h := *r.Hold
		v.Hold = &h
	}
	if v.Log == nil {
		v.Log = []LogEntry{}
	}
	for i, s := range r.Steps {
		sv := stepView(s, r.Steps)
		if i < len(r.Records) {
			rec := r.Records[i]
			sv.State, sv.Attempts, sv.Chat, sv.RunTab, sv.Output, sv.Skipped = rec.State, rec.Attempts, rec.Chat, rec.RunTab, rec.Output, rec.Skipped
			sv.TakenBy, sv.NotRun, sv.Failures = rec.Agent, rec.NotRun, rec.Failures
			sv.Outputs = append(sv.Outputs, rec.Outputs...)
			sv.ModelUsed, sv.ModelFrom = rec.Model, rec.ModelFrom
			for _, a := range rec.Artifacts {
				av := ArtifactView{Path: a.Path, Size: a.Size, Kept: a.Kept}
				if !a.Kept {
					av.Note = notKeptNote
				}
				sv.Kept = append(sv.Kept, av)
			}
		}
		v.Steps[i] = sv
	}
	return v
}

// RepoView is one repository of a run across several: its agent task's
// branch and state, and its pull request once there is one.
type RepoView struct {
	Name     string `json:"name"`
	Dir      string `json:"dir"`
	Task     string `json:"task"`
	Branch   string `json:"branch"`
	Base     string `json:"base"`
	Worktree string `json:"worktree"`
	// TaskState is the task's state ("" when the task is gone); Ahead how
	// many commits its branch has beyond its base.
	TaskState   string `json:"taskState"`
	Ahead       int    `json:"ahead"`
	PullRequest string `json:"pullRequest"`
	Merged      bool   `json:"merged"`
}

// withRepos fills in the repositories of v, the view of r, from tasks (the
// host's agent tasks by id), and offers Create pull requests… when the run
// is not taking a step and some repository has commits without a pull
// request. A run in one repository is returned as it is.
func withRepos(v RunView, r Run, tasks map[string]feature.AgentTask) RunView {
	if !r.multi() {
		return v
	}
	offer := false
	for _, rr := range r.Repos {
		t := tasks[rr.Task]
		v.Repos = append(v.Repos, RepoView{
			Name: rr.Name, Dir: rr.Dir, Task: rr.Task, Branch: t.Branch, Base: t.Base, Worktree: t.Worktree,
			TaskState: t.State, Ahead: t.Ahead, PullRequest: t.PullRequest, Merged: t.Merged,
		})
		offer = offer || t.Ahead > 0 && t.PullRequest == ""
	}
	if offer && r.State != StateRunning {
		v.Actions = append(slices.Clone(v.Actions), ActionPullRequests)
	}
	return v
}
