// Package featuretest is an in-memory feature.Host for the tests of feature
// modules: settings, roots and state.json keys are plain fields, events and
// opened links are recorded, and nothing touches the disk or a window.
package featuretest

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"flint/internal/agentsession"
	"flint/internal/agenttask"
	"flint/internal/feature"
	"flint/internal/settings"
	"flint/internal/terminal"
	"flint/internal/testcheck"
	"flint/internal/usage"
)

var _ feature.Host = (*Host)(nil)

// Host implements feature.Host. Its zero value is not ready: use New.
type Host struct {
	Ctx context.Context
	// Version is what Version reports ("v1.0.0" by default).
	VersionString string

	// PlanNote is what LowPlan answers.
	PlanNote string

	// Dir is ConfigDir (a test's temporary folder).
	Dir string
	// Answer is what Confirm returns; Choice what Choose returns.
	Answer bool
	Choice string
	// OnConfirm, when set, runs in Confirm before it answers (outside the
	// host's lock): what happens while the user reads the question.
	OnConfirm func()

	// ForkErr is what ForkChat fails with.
	ForkErr error

	mu        sync.Mutex
	chatInfos map[string]feature.ChatInfo
	forks     []feature.ChatFork
	written   []feature.FileWrite
	settings  settings.Settings
	roots     []string
	trusted   map[string]bool
	asked     []string
	state     map[string]json.RawMessage
	events    []Event
	opened    []string
	streams   map[string]terminal.Stream

	// The agent tasks part: tasks by id, repositories by folder, agents, the
	// requests CreateAgentTasks got, and an error it fails with.
	tasks         map[string]feature.AgentTask
	repos         map[string]feature.Repository
	agents        feature.Agents
	requested     [][]feature.NewAgentTask
	joint         []JointRequest
	jointWorkflow func(context.Context, []feature.NewAgentTask) (feature.PlannedJointWorkflow, error)
	prCalls       []PullRequestCall
	prResults     []feature.PullRequestResult
	prErr         error
	createErr     error
	nextID        int
	// origins are the tasks' origins by task id; chats the task of each chat.
	origins map[string]string
	chats   map[string]string
	// taskWorkflow plans the runs of requests that name a workflow
	// (SetTaskWorkflow); taskRun answers AgentTask.Run (SetTaskRuns);
	// tasksChanged counts TasksChanged calls.
	taskWorkflow func(context.Context, feature.NewAgentTask) (feature.PlannedWorkflow, error)
	taskRun      func(string) (feature.TaskRun, bool)
	chatRuns     map[string]feature.ChatRun // SetChatRun
	stuck        map[string]string          // SetChatStuck
	tasksChanged int
	// workflowCheck answers CheckTaskWorkflow (SetTaskWorkflowCheck);
	// folderProjects answers FolderProjects (SetFolderProjects).
	workflowCheck  func(context.Context, feature.NewAgentTask) error
	folderProjects func(context.Context, string) feature.FolderProjects
	// readSQL answers ReadSQL (SetReadSQL).
	readSQL func(ctx context.Context, connection, sql string) (feature.SQLResult, error)

	// checkTest answers CheckTest (SetCheckTest).
	checkTest func(ctx context.Context, taskID, name string, opts feature.RunOptions) (testcheck.Result, error)

	// The workflow steps part: the StartStepChat calls, the scripted chat
	// results and outputs, the tasks' latest chats, the stopped chats, and
	// the scripted and recorded RunConfiguration calls.
	stepChats []StepChat
	stepErr   error
	// stepPrompts are the PromptStepChat calls; promptErr scripts a refusal.
	stepPrompts []StepPrompt
	promptErr   error
	// continued are the ContinueStepChat calls; continueErr and
	// continueChat script their answer (SetContinueError, SetContinueChat).
	continued    []StepChat
	continueErr  error
	continueChat string
	results      map[string]feature.ChatResult
	finished     map[string]chan struct{} // closed by FinishChat
	outputs      map[string]string
	questions    map[string][]feature.ChatQuestion
	taskChats    map[string]string
	stopped      []string
	runResults   map[string]runScript
	runs         []RunCall
	onRun        map[string]func(context.Context)
	// launches answer RunLaunch, by checkout and name; sandbox answers
	// ScriptSandbox.
	launches map[string]feature.RunLaunch
	sandbox  feature.SandboxSupport
	// chatModel answers ChatModel (SetChatModel); taskUsage answers TaskUsage
	// (SetTaskUsage).
	chatModel func(agent, stepAgent, model string) (feature.ModelChoice, error)
	taskUsage map[string]usage.TaskUsage
	// changed answers TaskChangedFiles (SetChangedFiles), with its error.
	changed    map[string]feature.ChangedFiles
	changedErr map[string]error
	// budget is BudgetPause's answer.
	budget error
	// issues is GitHubIssues' answer (SetGitHubIssues).
	issues feature.GitHubIssues
	// moved are the ContainerChanged calls.
	moved []string
}

// StepPrompt is one PromptStepChat call that sent a message.
type StepPrompt struct {
	Chat, Text string
}

// StepChat is one StartStepChat call and the chat it opened ("" when it
// failed).
type StepChat struct {
	Task, Agent, Prompt string
	Chat                string
	// Reviewer, ReviewerAsks and CodexReview are the call's
	// StepChatOptions.
	Reviewer, ReviewerAsks, CodexReview bool
	// Alone is the call's StepChatOptions.Alone.
	Alone bool
	// Model and Engine are the call's StepChatOptions'.
	Model, Engine string
}

// RunCall is one RunConfiguration call; Sandbox is its options' (a copy).
type RunCall struct {
	Task, Name string
	Sandbox    *feature.Sandbox
	// Unconfined: the step asked for the sandbox and ran without one
	// (RunOptions.Unconfined).
	Unconfined bool
}

type runScript struct {
	res feature.RunResult
	err error
}

// Event is one Emit call.
type Event struct {
	Name string
	Data []any
}

// New returns a host with default settings and a context that ends with the test.
func New(ctx context.Context) *Host {
	return &Host{
		Ctx: ctx, VersionString: "v1.0.0", settings: settings.Default(),
		state: map[string]json.RawMessage{}, streams: map[string]terminal.Stream{},
		tasks: map[string]feature.AgentTask{}, repos: map[string]feature.Repository{},
		origins: map[string]string{}, chats: map[string]string{},
		results: map[string]feature.ChatResult{}, finished: map[string]chan struct{}{},
		outputs: map[string]string{}, questions: map[string][]feature.ChatQuestion{}, taskChats: map[string]string{}, runResults: map[string]runScript{},
		launches: map[string]feature.RunLaunch{}, sandbox: feature.SandboxSupport{Available: true, Mechanism: "fake"},
	}
}

func (h *Host) Context() context.Context { return h.Ctx }

func (h *Host) Settings() settings.Settings {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.settings.Clone()
}

// SetSettings replaces the settings the feature reads.
func (h *Host) SetSettings(s settings.Settings) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.settings = s
}

func (h *Host) Roots() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string{}, h.roots...)
}

// Trusted reports a folder marked with SetTrusted or inside one, as the app
// does (paths compared as given).
func (h *Host) Trusted(path string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for p := range h.trusted {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}

// RunTrusted is Trusted: the fake host has no sandboxed agents.
func (h *Host) RunTrusted(path string) bool { return h.Trusted(path) }

// SetTrusted marks folders as trusted.
func (h *Host) SetTrusted(paths ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.trusted == nil {
		h.trusted = map[string]bool{}
	}
	for _, p := range paths {
		h.trusted[p] = true
	}
}

// SetUntrusted takes the trust of folders marked with SetTrusted back.
func (h *Host) SetUntrusted(paths ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, p := range paths {
		delete(h.trusted, p)
	}
}

func (h *Host) ConfigDir() string { return h.Dir }

func (h *Host) Confirm(title, message, _ string) bool {
	h.mu.Lock()
	h.asked = append(h.asked, title+"\n"+message)
	on := h.OnConfirm
	h.mu.Unlock()
	if on != nil {
		on()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.Answer
}

func (h *Host) Choose(title, message string, _ []string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asked = append(h.asked, title+"\n"+message)
	return h.Choice
}

// Asked returns the questions Confirm and Choose were asked.
func (h *Host) Asked() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string{}, h.asked...)
}

// SetRoots replaces the open project folders.
func (h *Host) SetRoots(roots ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.roots = roots
}

func (h *Host) Emit(event string, data ...any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.events = append(h.events, Event{event, data})
}

// Events returns the events emitted so far.
func (h *Host) Events() []Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]Event{}, h.events...)
}

func (h *Host) OpenURL(link string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.opened = append(h.opened, link)
	return nil
}

// Opened returns the links passed to OpenURL.
func (h *Host) Opened() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string{}, h.opened...)
}

func (h *Host) Version() string { return h.VersionString }

func (h *Host) LowPlan([]string) string { return h.PlanNote }

// TasksChanged counts the calls (TasksChangedCount).
func (h *Host) TasksChanged() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.tasksChanged++
}

// ChatRun answers with the run SetChatRun gave the chat.
func (h *Host) ChatRun(chat string) (feature.ChatRun, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	run, ok := h.chatRuns[chat]
	return run, ok
}

// SetChatRun makes a step of run the one that opened the chat.
func (h *Host) SetChatRun(chat string, run feature.ChatRun) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.chatRuns == nil {
		h.chatRuns = map[string]feature.ChatRun{}
	}
	h.chatRuns[chat] = run
}

// Chat answers with what SetChatInfo gave the chat.
func (h *Host) Chat(id string) (feature.ChatInfo, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	info, ok := h.chatInfos[id]
	return info, ok
}

// SetChatInfo makes id an open chat that Chat describes with info.
func (h *Host) SetChatInfo(id string, info feature.ChatInfo) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.chatInfos == nil {
		h.chatInfos = map[string]feature.ChatInfo{}
	}
	h.chatInfos[id] = info
}

// ForkChat records the request (Forks) and answers with a chat "fork-1",
// "fork-2", … or, when set, ForkErr.
func (h *Host) ForkChat(_ context.Context, f feature.ChatFork) (agentsession.SessionInfo, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ForkErr != nil {
		return agentsession.SessionInfo{}, h.ForkErr
	}
	h.forks = append(h.forks, f)
	return agentsession.SessionInfo{ID: fmt.Sprintf("fork-%d", len(h.forks)), Agent: f.Agent, Engine: f.Engine, Cwd: f.Cwd}, nil
}

// Forks are the copies ForkChat was asked for.
func (h *Host) Forks() []feature.ChatFork {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.forks)
}

// FileWrites records the files (Written).
func (h *Host) FileWrites(files ...feature.FileWrite) func() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.written = append(h.written, files...)
	return func() {}
}

// Written are the files FileWrites was told about.
func (h *Host) Written() []feature.FileWrite {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.written)
}

// TasksChangedCount is how many times TasksChanged was called.
func (h *Host) TasksChangedCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.tasksChanged
}

// SetTaskWorkflow makes CreateAgentTasks plan a request that names a
// workflow with fn, as the app asks the Workflows feature
// (feature.Set.TaskWorkflow); nil: such a request fails with
// feature.ErrWorkflowsOff.
func (h *Host) SetTaskWorkflow(fn func(context.Context, feature.NewAgentTask) (feature.PlannedWorkflow, error)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.taskWorkflow = fn
}

// SetTaskRuns makes AgentTasks and CreateAgentTasks fill AgentTask.Run from
// fn, as the app asks the Workflows feature (feature.Set.TaskRun).
func (h *Host) SetTaskRuns(fn func(taskID string) (feature.TaskRun, bool)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.taskRun = fn
}

// SetTaskWorkflowCheck makes CheckTaskWorkflow answer with fn, as the app
// asks the Workflows feature (feature.Set.TaskWorkflowCheck). Without it,
// CheckTaskWorkflow plans the request with SetTaskWorkflow's function and
// drops the plan at once (feature.ErrWorkflowsOff without either).
func (h *Host) SetTaskWorkflowCheck(fn func(context.Context, feature.NewAgentTask) error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.workflowCheck = fn
}

// CheckTaskWorkflow answers as SetTaskWorkflowCheck says.
func (h *Host) CheckTaskWorkflow(ctx context.Context, req feature.NewAgentTask) error {
	h.mu.Lock()
	check, plan := h.workflowCheck, h.taskWorkflow
	h.mu.Unlock()
	switch {
	case check != nil:
		return check(ctx, req)
	case plan == nil:
		return feature.ErrWorkflowsOff
	}
	p, err := plan(ctx, req)
	if err == nil && p.Drop != nil {
		p.Drop()
	}
	return err
}

// SetFolderProjects makes FolderProjects answer with fn, as the app asks
// the Projects feature (feature.Set.FolderProjects); nil: no projects.
func (h *Host) SetFolderProjects(fn func(context.Context, string) feature.FolderProjects) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.folderProjects = fn
}

// FolderProjects answers as SetFolderProjects says (outside the lock: fn
// may call the host).
func (h *Host) FolderProjects(ctx context.Context, dir string) feature.FolderProjects {
	h.mu.Lock()
	fn := h.folderProjects
	h.mu.Unlock()
	if fn == nil {
		return feature.FolderProjects{}
	}
	return fn(ctx, dir)
}

// SetReadSQL makes ReadSQL answer with fn; nil: no feature has connections.
func (h *Host) SetReadSQL(fn func(ctx context.Context, connection, sql string) (feature.SQLResult, error)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.readSQL = fn
}

// ReadSQL answers as SetReadSQL says (outside the lock).
func (h *Host) ReadSQL(ctx context.Context, connection, sql string) (feature.SQLResult, error) {
	h.mu.Lock()
	fn := h.readSQL
	h.mu.Unlock()
	if fn == nil {
		return feature.SQLResult{}, errors.New("the Databases feature is switched off in Settings ▸ Features")
	}
	return fn(ctx, connection, sql)
}

// SetCheckTest makes CheckTest answer with fn; nil: it finds no test.
func (h *Host) SetCheckTest(fn func(ctx context.Context, taskID, name string, opts feature.RunOptions) (testcheck.Result, error)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.checkTest = fn
}

// CheckTest answers as SetCheckTest says (outside the lock).
func (h *Host) CheckTest(ctx context.Context, taskID, name string, opts feature.RunOptions) (testcheck.Result, error) {
	h.mu.Lock()
	fn := h.checkTest
	h.mu.Unlock()
	if fn == nil {
		return testcheck.Result{Test: name, Verdict: testcheck.Unknown, Why: "no test has this name"}, nil
	}
	return fn(ctx, taskID, name, opts)
}

// withRuns fills in the tasks' runs (outside the lock: fn may call the host).
func (h *Host) withRuns(tasks map[string]feature.AgentTask) {
	h.mu.Lock()
	fn := h.taskRun
	h.mu.Unlock()
	if fn == nil {
		return
	}
	for id, t := range tasks {
		if r, ok := fn(id); ok {
			t.Run = r
			tasks[id] = t
		}
	}
}

func (h *Host) LoadState(key string, v any) error {
	h.mu.Lock()
	raw, ok := h.state[key]
	h.mu.Unlock()
	if !ok {
		return nil
	}
	return json.Unmarshal(raw, v)
}

func (h *Host) SaveState(key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.state[key] = raw
	return nil
}

// State returns the raw state of key (nil when never saved).
func (h *Host) State(key string) json.RawMessage {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.state[key]
}

func (h *Host) StartStream(termID, _ string, st terminal.Stream) error {
	if st.Reader == nil {
		return errors.New("no output")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.streams[termID] = st
	return nil
}

// Stream is the stream started in the terminal tab termID.
func (h *Host) Stream(termID string) terminal.Stream {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.streams[termID]
}

// RunTool runs the program to its end, without a tab; its id is "tool".
func (h *Host) RunTool(ctx context.Context, t feature.ToolRun) (feature.RunResult, error) {
	if t.Started != nil {
		t.Started("tool")
	}
	cmd := exec.CommandContext(ctx, t.Command.Program, t.Command.Args...)
	cmd.Dir, cmd.Env = t.Root, t.Env
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return feature.RunResult{}, ctx.Err()
	}
	res := feature.RunResult{ID: "tool"}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		res.Code = exit.ExitCode()
	} else if err != nil {
		res.Error = err.Error()
	}
	for line := range bytes.Lines(out) {
		if t.Line != nil {
			t.Line(line)
		}
	}
	return res, nil
}

// ContainerChanged records the call.
func (h *Host) ContainerChanged(root string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.moved = append(h.moved, root)
}

// ContainersChanged are the folders of the ContainerChanged calls so far.
func (h *Host) ContainersChanged() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.moved)
}

// CreateAgentTasks records the requests and makes a task for each, working
// in a folder named after the request's; with SetCreateError it creates none.
// Dir must be inside a root, as the app requires. As the app does, a request
// that names a workflow is planned first (SetTaskWorkflow; every request
// before any task is made), takes the planned agent, and its run is bound
// once every task exists or dropped when the call fails.
func (h *Host) CreateAgentTasks(ctx context.Context, reqs []feature.NewAgentTask) ([]feature.AgentTask, error) {
	h.mu.Lock()
	h.requested = append(h.requested, slices.Clone(reqs))
	plan := h.taskWorkflow
	h.mu.Unlock()
	reqs = slices.Clone(reqs)
	planned := make([]feature.PlannedWorkflow, len(reqs))
	drop := func() {
		for _, p := range planned {
			if p.Drop != nil {
				p.Drop()
			}
		}
	}
	for i, r := range reqs {
		if r.Workflow == "" {
			continue
		}
		if plan == nil {
			drop()
			return nil, feature.ErrWorkflowsOff
		}
		p, err := plan(ctx, r)
		if err != nil {
			drop()
			return nil, err
		}
		planned[i], reqs[i].Agent = p, p.Agent
	}
	out, err := h.createTasks(ctx, reqs)
	if err != nil {
		drop()
		return nil, err
	}
	for i, p := range planned {
		if p.Bind == nil {
			continue
		}
		if err := p.Bind(out[i].ID); err != nil {
			h.mu.Lock()
			for _, t := range out {
				delete(h.tasks, t.ID)
			}
			h.mu.Unlock()
			drop()
			return nil, err
		}
	}
	byID := map[string]feature.AgentTask{}
	for _, t := range out {
		byID[t.ID] = t
	}
	h.withRuns(byID)
	for i, t := range out {
		out[i] = byID[t.ID]
	}
	return out, nil
}

func (h *Host) createTasks(ctx context.Context, reqs []feature.NewAgentTask) ([]feature.AgentTask, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.createErr != nil {
		return nil, h.createErr
	}
	if err := ctx.Err(); err != nil { // as the app's git calls would
		return nil, err
	}
	if len(reqs) == 0 {
		return nil, errors.New("no agent task to create")
	}
	for _, r := range reqs {
		if !h.inRoot(r.Dir) {
			return nil, fmt.Errorf("%s is outside the open folders", r.Dir)
		}
		if !slices.Contains(h.agents.Available, r.Agent) {
			return nil, fmt.Errorf("the agent %q is not installed", r.Agent)
		}
	}
	var out []feature.AgentTask
	for _, r := range reqs {
		h.nextID++
		id := fmt.Sprintf("%016x", h.nextID)
		t := feature.AgentTask{ID: id, Title: r.Description, Agent: r.Agent, Branch: "task-" + id, Base: "main", Worktree: r.Dir + "-" + id, State: "working"}
		h.tasks[id] = t
		h.origins[id] = r.Origin
		out = append(out, t)
	}
	return out, nil
}

// PullRequestCall is one CreatePullRequests call.
type PullRequestCall struct {
	Tasks []string
	Title string
}

// SetPullRequests sets what CreatePullRequests returns (a copy of results,
// or err).
func (h *Host) SetPullRequests(results []feature.PullRequestResult, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prResults, h.prErr = slices.Clone(results), err
}

// PullRequestCalls returns the CreatePullRequests calls.
func (h *Host) PullRequestCalls() []PullRequestCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.prCalls)
}

// PullRequestTexts is a text for each of the tasks: "description of <id>".
func (h *Host) PullRequestTexts(_ context.Context, ids []string) ([]feature.PullRequestText, error) {
	out := make([]feature.PullRequestText, len(ids))
	for i, id := range ids {
		out[i] = feature.PullRequestText{Task: id, Body: "description of " + id}
	}
	return out, nil
}

// CreatePullRequests records the call and returns what SetPullRequests set.
func (h *Host) CreatePullRequests(_ context.Context, ids []string, title string) ([]feature.PullRequestResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prCalls = append(h.prCalls, PullRequestCall{slices.Clone(ids), title})
	return slices.Clone(h.prResults), h.prErr
}

// JointRequest is one CreateJointAgentTasks call.
type JointRequest struct {
	Reqs  []feature.NewAgentTask
	Agent string
}

// CreateJointAgentTasks records the call and makes one joint group, a task
// per request (lead first, State as CreateAgentTasks'), with the checks the
// app makes that need no git: 2 to agenttask.MaxJoint requests in folders
// inside a root, each a different one, agent available. With
// SetCreateError it fails with that error and creates none: to fake the
// app's refusals, wrap feature.ErrJointEngine or feature.ErrJointUntrusted.
//
// Requests that name a workflow (all the same) are planned first with
// SetJointTaskWorkflow's function (feature.ErrWorkflowsOff without it), the
// planned agent replaces agent, and the run is bound to the tasks once they
// exist, as the app does.
func (h *Host) CreateJointAgentTasks(ctx context.Context, reqs []feature.NewAgentTask, agent string) ([]feature.AgentTask, error) {
	var planned feature.PlannedJointWorkflow
	if len(reqs) > 0 && reqs[0].Workflow != "" {
		h.mu.Lock()
		plan := h.jointWorkflow
		h.mu.Unlock()
		for _, r := range reqs {
			if r.Workflow != reqs[0].Workflow {
				return nil, feature.ErrJointWorkflow
			}
		}
		if plan == nil {
			return nil, feature.ErrWorkflowsOff
		}
		var err error
		if planned, err = plan(ctx, reqs); err != nil {
			return nil, err
		}
		agent = planned.Agent
		reqs = slices.Clone(reqs)
		for i := range reqs {
			reqs[i].Agent = ""
		}
	}
	out, err := h.createJoint(ctx, reqs, agent)
	if err != nil {
		if planned.Drop != nil {
			planned.Drop()
		}
		return nil, err
	}
	if planned.Bind != nil {
		ids := make([]string, len(out))
		for i, t := range out {
			ids[i] = t.ID
		}
		if err := planned.Bind(ids); err != nil {
			h.mu.Lock()
			for _, t := range out {
				delete(h.tasks, t.ID)
			}
			h.mu.Unlock()
			if planned.Drop != nil {
				planned.Drop()
			}
			return nil, err
		}
	}
	byID := map[string]feature.AgentTask{}
	for _, t := range out {
		byID[t.ID] = t
	}
	h.withRuns(byID)
	for i, t := range out {
		out[i] = byID[t.ID]
	}
	return out, nil
}

// SetJointTaskWorkflow makes CreateJointAgentTasks plan requests that name
// a workflow with fn (feature.Set.JointTaskWorkflow), and CheckJointTaskWorkflow
// plan and drop; nil: they fail with feature.ErrWorkflowsOff.
func (h *Host) SetJointTaskWorkflow(fn func(context.Context, []feature.NewAgentTask) (feature.PlannedJointWorkflow, error)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.jointWorkflow = fn
}

// CheckJointTaskWorkflow plans the requests with SetJointTaskWorkflow's
// function and drops the plan at once.
func (h *Host) CheckJointTaskWorkflow(ctx context.Context, reqs []feature.NewAgentTask) error {
	h.mu.Lock()
	plan := h.jointWorkflow
	h.mu.Unlock()
	if plan == nil {
		return feature.ErrWorkflowsOff
	}
	p, err := plan(ctx, reqs)
	if err == nil && p.Drop != nil {
		p.Drop()
	}
	return err
}

func (h *Host) createJoint(ctx context.Context, reqs []feature.NewAgentTask, agent string) ([]feature.AgentTask, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.joint = append(h.joint, JointRequest{slices.Clone(reqs), agent})
	if h.createErr != nil {
		return nil, h.createErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch {
	case len(reqs) < 2:
		return nil, errors.New("a joint agent task needs at least two repositories")
	case len(reqs) > agenttask.MaxJoint:
		return nil, fmt.Errorf("a joint agent task works in at most %d repositories", agenttask.MaxJoint)
	case !slices.Contains(h.agents.Available, agent):
		return nil, fmt.Errorf("the agent %q is not installed", agent)
	}
	seen := map[string]bool{}
	for _, r := range reqs {
		switch {
		case !h.inRoot(r.Dir):
			return nil, fmt.Errorf("%s is outside the open folders", r.Dir)
		case r.Agent != "" && r.Agent != agent:
			return nil, fmt.Errorf("%s: a joint agent task has one agent", r.Dir)
		case seen[r.Dir]:
			return nil, fmt.Errorf("%s is listed twice", r.Dir)
		}
		seen[r.Dir] = true
	}
	h.nextID++
	group := fmt.Sprintf("j%015x", h.nextID)
	var out []feature.AgentTask
	for i, r := range reqs {
		h.nextID++
		id := fmt.Sprintf("%016x", h.nextID)
		t := feature.AgentTask{ID: id, Title: r.Description, Agent: agent, Branch: "task-" + id, Base: "main", Worktree: r.Dir + "-" + id,
			State: "working", Joint: group, Lead: i == 0}
		h.tasks[id] = t
		h.origins[id] = r.Origin
		out = append(out, t)
	}
	return out, nil
}

// JointRequested returns the CreateJointAgentTasks calls.
func (h *Host) JointRequested() []JointRequest {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.joint)
}

func (h *Host) inRoot(dir string) bool {
	for _, root := range h.roots {
		if dir == root || len(dir) > len(root) && dir[:len(root)] == root && dir[len(root)] == '/' {
			return true
		}
	}
	return false
}

// SetCreateError makes CreateAgentTasks and CreateJointAgentTasks fail with
// err (nil: succeed).
func (h *Host) SetCreateError(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.createErr = err
}

// Requested returns the requests CreateAgentTasks got, one slice per call.
func (h *Host) Requested() [][]feature.NewAgentTask {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.requested)
}

func (h *Host) AgentTasks(_ context.Context, ids []string) map[string]feature.AgentTask {
	h.mu.Lock()
	out := map[string]feature.AgentTask{}
	for _, id := range ids {
		if t, ok := h.tasks[id]; ok {
			out[id] = t
		}
	}
	h.mu.Unlock()
	h.withRuns(out)
	return out
}

// SetAgentTask adds or replaces a task.
func (h *Host) SetAgentTask(t feature.AgentTask) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.tasks[t.ID] = t
}

// UpdateAgentTask changes a task in place (nothing when it does not exist).
func (h *Host) UpdateAgentTask(id string, fn func(*feature.AgentTask)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if t, ok := h.tasks[id]; ok {
		fn(&t)
		h.tasks[id] = t
	}
}

// RemoveAgentTask forgets a task, as removing it in the Agent Tasks panel does.
func (h *Host) RemoveAgentTask(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.tasks, id)
}

// AllAgentTasks returns every task.
func (h *Host) AllAgentTasks() map[string]feature.AgentTask {
	h.mu.Lock()
	defer h.mu.Unlock()
	return maps.Clone(h.tasks)
}

// Repository describes the repository set for dir or a folder above it
// (SetRepository); git.ErrNotRepository's text otherwise.
func (h *Host) Repository(_ context.Context, dir string) (feature.Repository, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for d := dir; ; {
		if r, ok := h.repos[d]; ok {
			r.Remotes = slices.Clone(r.Remotes)
			return r, nil
		}
		i := len(d) - 1
		for i > 0 && d[i] != '/' {
			i--
		}
		if i <= 0 {
			return feature.Repository{}, errors.New("not a git repository")
		}
		d = d[:i]
	}
}

// SetRepository makes dir (and folders in it) a checkout with these remotes.
func (h *Host) SetRepository(dir string, remotes ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.repos[dir] = feature.Repository{Root: dir, Remotes: remotes}
}

// SetTaskWorktree marks the checkout at dir as an agent task's worktree.
func (h *Host) SetTaskWorktree(dir string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r := h.repos[dir]
	r.TaskWorktree = true
	h.repos[dir] = r
}

func (h *Host) Agents() feature.Agents {
	h.mu.Lock()
	defer h.mu.Unlock()
	return feature.Agents{Available: slices.Clone(h.agents.Available), Default: h.agents.Default}
}

// TaskOrigin is the origin of the task SetChat bound chat to ("" when none).
func (h *Host) TaskOrigin(chat string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if id, ok := h.chats[chat]; ok {
		return h.origins[id]
	}
	return ""
}

// SetChat binds a chat (a session id) to the task with this id, as the app's
// tracker does for a chat in the task's worktree.
func (h *Host) SetChat(chat, taskID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.chats[chat] = taskID
}

// Origin is the origin a task was created with.
func (h *Host) Origin(taskID string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.origins[taskID]
}

// SetAgents sets the available agents and the default one.
func (h *Host) SetAgents(def string, available ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.agents = feature.Agents{Available: available, Default: def}
}

// StartStepChat records the call and opens "chat-1", "chat-2"… bound to the
// task (TaskChat then returns it); with SetStepChatError it opens none. The
// task must exist (SetAgentTask or CreateAgentTasks), as the app requires.
func (h *Host) StartStepChat(ctx context.Context, taskID, agent, prompt string, opts feature.StepChatOptions) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	call := StepChat{Task: taskID, Agent: agent, Prompt: prompt, Alone: opts.Alone, Reviewer: opts.Reviewer, ReviewerAsks: opts.ReviewerAsks, CodexReview: opts.CodexReview, Model: opts.Model, Engine: opts.Engine}
	err := h.stepErr
	switch {
	case err != nil:
	case ctx.Err() != nil:
		err = ctx.Err()
	case strings.TrimSpace(prompt) == "":
		err = errors.New("a step's chat needs a first message")
	default:
		if _, ok := h.tasks[taskID]; !ok {
			err = fmt.Errorf("no agent task %s (it was removed)", taskID)
		}
	}
	if err != nil {
		h.stepChats = append(h.stepChats, call)
		return "", err
	}
	call.Chat = fmt.Sprintf("chat-%d", len(h.stepChats)+1)
	h.stepChats = append(h.stepChats, call)
	h.chats[call.Chat] = taskID
	h.taskChats[taskID] = call.Chat
	h.finished[call.Chat] = make(chan struct{})
	return call.Chat, nil
}

// ContinueStepChat records the call (StepChat.Chat is the chat asked for)
// and opens the chat again under the same id, or SetContinueChat's (a
// fork), bound to the task, with a new turn that WaitChat waits for; with
// SetContinueError it opens none. The task must exist.
func (h *Host) ContinueStepChat(ctx context.Context, taskID, agent, chat, prompt string, opts feature.StepChatOptions) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.continued = append(h.continued, StepChat{Task: taskID, Agent: agent, Prompt: prompt, Chat: chat, Reviewer: opts.Reviewer, Alone: opts.Alone})
	err := h.continueErr
	switch {
	case err != nil:
	case ctx.Err() != nil:
		err = ctx.Err()
	case chat == "" || strings.TrimSpace(prompt) == "":
		err = errors.New("a step's chat to continue needs its id and a message")
	default:
		if _, ok := h.tasks[taskID]; !ok {
			err = fmt.Errorf("no agent task %s (it was removed)", taskID)
		}
	}
	if err != nil {
		return "", err
	}
	// The message starts a new turn: an earlier FinishChat is over.
	id := cmp.Or(h.continueChat, chat)
	h.chats[id] = taskID
	h.taskChats[taskID] = id
	h.finished[id] = make(chan struct{})
	delete(h.results, id)
	return id, nil
}

// SetContinueError makes ContinueStepChat fail with err (nil: succeed).
func (h *Host) SetContinueError(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.continueErr = err
}

// SetContinueChat makes ContinueStepChat return chat as the continued
// chat's id (a fork; "": the id asked for).
func (h *Host) SetContinueChat(chat string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.continueChat = chat
}

// ContinuedChats returns the ContinueStepChat calls, in order.
func (h *Host) ContinuedChats() []StepChat {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.continued)
}

// PromptStepChat records the call and starts a new turn of the chat: its
// next WaitChat waits for the next FinishChat. A task bound to the chat that
// had finished is working again, as the app's prompt makes it. With
// SetStepPromptError it fails and sends nothing.
func (h *Host) PromptStepChat(ctx context.Context, chat, text string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.promptErr != nil:
		return h.promptErr
	case ctx.Err() != nil:
		return ctx.Err()
	case strings.TrimSpace(text) == "":
		return errors.New("a step's chat needs a message")
	case h.finished[chat] == nil:
		return fmt.Errorf("the chat %s was closed", chat)
	}
	h.stepPrompts = append(h.stepPrompts, StepPrompt{Chat: chat, Text: text})
	select {
	case <-h.finished[chat]:
		h.finished[chat] = make(chan struct{})
		delete(h.results, chat)
	default:
	}
	if id, ok := h.chats[chat]; ok {
		if t, ok := h.tasks[id]; ok && t.State == agenttask.Finished {
			t.State = agenttask.Working
			h.tasks[id] = t
		}
	}
	return nil
}

// SetStepPromptError makes PromptStepChat fail with err (nil: succeed).
func (h *Host) SetStepPromptError(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.promptErr = err
}

// StepPrompts returns the PromptStepChat calls that sent a message, in order.
func (h *Host) StepPrompts() []StepPrompt {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.stepPrompts)
}

// SetStepChatError makes StartStepChat fail with err (nil: succeed).
func (h *Host) SetStepChatError(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stepErr = err
}

// StepChats returns the StartStepChat calls, in order.
func (h *Host) StepChats() []StepChat {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.stepChats)
}

// TaskChat is the chat SetTaskChat or the last StartStepChat bound to the
// task, "" when none.
func (h *Host) TaskChat(taskID string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.taskChats[taskID]
}

// SetTaskChat makes chat the task's latest chat (as the task's own first
// chat would be) and lets WaitChat wait for it.
func (h *Host) SetTaskChat(taskID, chat string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.taskChats[taskID] = chat
	h.chats[chat] = taskID
	if h.finished[chat] == nil {
		h.finished[chat] = make(chan struct{})
	}
}

// WaitChat blocks until FinishChat ends the chat's turn or ctx ends; a chat
// that StartStepChat or SetTaskChat did not open, or that StopChat
// stopped, is "closed".
func (h *Host) WaitChat(ctx context.Context, chat string) (feature.ChatResult, error) {
	h.mu.Lock()
	done := h.finished[chat]
	h.mu.Unlock()
	if done == nil {
		return feature.ChatResult{}, fmt.Errorf("the chat %s was closed", chat)
	}
	select {
	case <-done:
	case <-ctx.Done():
		return feature.ChatResult{}, ctx.Err()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	res, ok := h.results[chat]
	if !ok {
		return feature.ChatResult{}, fmt.Errorf("the chat %s was closed", chat)
	}
	return res, nil
}

// FinishChat ends the chat's turn with res: its WaitChat calls, those
// waiting and later ones, return res. A chat finishes once; it may be
// unknown yet (it is then made known).
func (h *Host) FinishChat(chat string, res feature.ChatResult) {
	h.mu.Lock()
	defer h.mu.Unlock()
	done := h.finished[chat]
	if done == nil {
		done = make(chan struct{})
		h.finished[chat] = done
	}
	select {
	case <-done:
		return
	default:
	}
	h.results[chat] = res
	close(done)
}

// ChatOutput is what SetChatOutput set, its last lines (1 to 200).
func (h *Host) ChatOutput(chat string, lines int) string {
	h.mu.Lock()
	out := h.outputs[chat]
	h.mu.Unlock()
	all := strings.Split(out, "\n")
	n := min(max(lines, 1), 200)
	if len(all) > n {
		all = all[len(all)-n:]
	}
	return strings.Join(all, "\n")
}

// SetChatOutput sets what ChatOutput returns for the chat.
func (h *Host) SetChatOutput(chat, output string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.outputs[chat] = output
}

// ChatQuestions is what SetChatQuestions set for the chat.
func (h *Host) ChatQuestions(chat string) []feature.ChatQuestion {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.questions[chat])
}

// SetChatQuestions sets what ChatQuestions returns for the chat.
func (h *Host) SetChatQuestions(chat string, qs []feature.ChatQuestion) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.questions[chat] = slices.Clone(qs)
}

// ChatStuck is what SetChatStuck set for the chat.
func (h *Host) ChatStuck(chat string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stuck[chat]
}

// SetChatStuck sets what ChatStuck returns for the chat.
func (h *Host) SetChatStuck(chat, text string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stuck == nil {
		h.stuck = map[string]string{}
	}
	h.stuck[chat] = text
}

// StopChat records the chat and ends its waits with "closed" (an unknown
// or empty id is a no-op, as in the app).
func (h *Host) StopChat(chat string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	done := h.finished[chat]
	if chat == "" || done == nil {
		return nil
	}
	h.stopped = append(h.stopped, chat)
	select {
	case <-done:
	default:
		close(done) // no result: WaitChat says the chat was closed
	}
	return nil
}

// Stopped returns the chats StopChat stopped, in order.
func (h *Host) Stopped() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.stopped)
}

// RunConfiguration records the call and returns what SetRunResult scripted
// for name; an unscripted name fails as the app's lookup does. The task
// must exist. ctx's end is returned as its error.
func (h *Host) RunConfiguration(ctx context.Context, taskID, name string, opts feature.RunOptions) (feature.RunResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	call := RunCall{Task: taskID, Name: name, Unconfined: opts.Unconfined}
	if opts.Sandbox != nil {
		sb := *opts.Sandbox
		sb.Writable = slices.Clone(sb.Writable)
		call.Sandbox = &sb
	}
	h.runs = append(h.runs, call)
	if fn := h.onRun[name]; fn != nil {
		h.mu.Unlock()
		fn(ctx)
		h.mu.Lock()
	}
	if err := ctx.Err(); err != nil {
		return feature.RunResult{Changed: h.runResults[name].res.Changed}, err
	}
	if _, ok := h.tasks[taskID]; !ok {
		return feature.RunResult{}, fmt.Errorf("no agent task %s (it was removed)", taskID)
	}
	sc, ok := h.runResults[name]
	if !ok {
		return feature.RunResult{}, fmt.Errorf("no run configuration named %q: add it to .flint/run.json", name)
	}
	return sc.res, sc.err
}

// BudgetPause returns what SetBudgetPause set (nil by default).
func (h *Host) BudgetPause() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.budget
}

// GitHubIssues returns what SetGitHubIssues set (nil by default).
func (h *Host) GitHubIssues() feature.GitHubIssues {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.issues
}

// SetGitHubIssues makes GitHubIssues return gh (tests give it a client
// against githubtest's fake GitHub).
func (h *Host) SetGitHubIssues(gh feature.GitHubIssues) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.issues = gh
}

// SetBudgetPause makes BudgetPause return err.
func (h *Host) SetBudgetPause(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.budget = err
}

// SetRunResult makes RunConfiguration of name return res and err.
func (h *Host) SetRunResult(name string, res feature.RunResult, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.runResults[name] = runScript{res, err}
}

// OnRun makes fn what the configuration name does while it runs.
func (h *Host) OnRun(name string, fn func()) {
	h.OnRunUntil(name, func(context.Context) { fn() })
}

// OnRunUntil is OnRun for a configuration that runs until it is stopped: fn
// returns when its context ends.
func (h *Host) OnRunUntil(name string, fn func(context.Context)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.onRun == nil {
		h.onRun = map[string]func(context.Context){}
	}
	h.onRun[name] = fn
}

// Runs returns the RunConfiguration calls, in order.
func (h *Host) Runs() []RunCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.runs)
}

// RunLaunch returns what SetRunLaunch set for the checkout and name; an
// unset one fails as the app's lookup does.
func (h *Host) RunLaunch(checkout, name string) (feature.RunLaunch, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	l, ok := h.launches[checkout+"\x00"+name]
	if !ok {
		return feature.RunLaunch{}, fmt.Errorf("no run configuration named %q in %s: add it to .flint/run.json", name, checkout)
	}
	l.Commands = slices.Clone(l.Commands)
	l.Env = slices.Clone(l.Env)
	return l, nil
}

// SetRunLaunch makes RunLaunch of checkout and name return l.
func (h *Host) SetRunLaunch(checkout, name string, l feature.RunLaunch) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.launches[checkout+"\x00"+name] = l
}

// ScriptSandbox returns what SetScriptSandbox set (available by default).
func (h *Host) ScriptSandbox() feature.SandboxSupport {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sandbox
}

// SetScriptSandbox makes ScriptSandbox return s.
func (h *Host) SetScriptSandbox(s feature.SandboxSupport) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sandbox = s
}

// SetChatModel sets ChatModel's answer (nil: a tier maps to its own name on
// the agent's name as an engine, a model name belongs to the step's agent,
// every agent runs on one engine).
func (h *Host) SetChatModel(f func(agent, stepAgent, model string) (feature.ModelChoice, error)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.chatModel = f
}

// ChatModel returns what SetChatModel set; by default the model is the
// step's, with "step" as its source, on the engine named like the agent
// ("claude" for no agent).
func (h *Host) ChatModel(agent, stepAgent, model string) (feature.ModelChoice, error) {
	h.mu.Lock()
	f := h.chatModel
	h.mu.Unlock()
	if f != nil {
		return f(agent, stepAgent, model)
	}
	if agent == "" {
		agent = "claude"
	}
	if model == "" {
		return feature.ModelChoice{Agent: agent, Engine: agent, From: "cli"}, nil
	}
	return feature.ModelChoice{Agent: agent, Engine: agent, Model: model, From: "step"}, nil
}

// SetTaskUsage sets what TaskUsage reports for a task.
func (h *Host) SetTaskUsage(taskID string, u usage.TaskUsage) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.taskUsage == nil {
		h.taskUsage = map[string]usage.TaskUsage{}
	}
	h.taskUsage[taskID] = u
}

// TaskUsage returns what SetTaskUsage set (empty by default).
func (h *Host) TaskUsage(taskID string) usage.TaskUsage {
	h.mu.Lock()
	defer h.mu.Unlock()
	if u, ok := h.taskUsage[taskID]; ok {
		return u
	}
	return usage.TaskUsage{Chats: map[string]usage.Totals{}, ChatModels: map[string][]string{}}
}

// SetChangedFiles sets what TaskChangedFiles answers for the task: c, or err
// when err is not nil.
func (h *Host) SetChangedFiles(taskID string, c feature.ChangedFiles, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.changed == nil {
		h.changed, h.changedErr = map[string]feature.ChangedFiles{}, map[string]error{}
	}
	h.changed[taskID], h.changedErr[taskID] = c, err
}

// TaskChangedFiles returns what SetChangedFiles set; a task without one has
// changed nothing, and a task the host does not know is an error.
func (h *Host) TaskChangedFiles(_ context.Context, taskID string) (feature.ChangedFiles, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.changedErr[taskID]; err != nil {
		return feature.ChangedFiles{}, err
	}
	if c, ok := h.changed[taskID]; ok {
		return c, nil
	}
	if _, ok := h.tasks[taskID]; !ok {
		return feature.ChangedFiles{}, fmt.Errorf("no agent task %q", taskID)
	}
	return feature.ChangedFiles{}, nil
}
