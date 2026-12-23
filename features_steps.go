package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"flint/internal/agent"
	as "flint/internal/agentsession"
	"flint/internal/agenttask"
	"flint/internal/extensions/sandbox"
	"flint/internal/feature"
	"flint/internal/mcptools"
	"flint/internal/orchestrate"
	"flint/internal/redact"
	"flint/internal/runconfig"
	"flint/internal/runner"
	"flint/internal/usage"
)

// The workflow steps part of the feature Host (the Workflows feature takes
// the steps of a run in one agent task's worktree through it). Nothing here
// is new machinery: a step's chat is opened by openChat and prompted by
// promptChat, waited for in the orchestration registry, and a script step is
// a run configuration started by startConfig in a run tab. Every argument
// comes from the feature's Go code, never from the UI.

const (
	// maxStepPrompt bounds a step's first message.
	maxStepPrompt = 64 << 10
	// maxStepOutputLines bounds ChatOutput.
	maxStepOutputLines = 200
	// stepRunLines and maxStepRunOutput bound the output RunConfiguration
	// returns: its last lines, then its last bytes.
	stepRunLines     = 60
	maxStepRunOutput = 8 << 10
	// maxStepConfigName bounds a run configuration's name in a request.
	maxStepConfigName = 256
	// stepRunPrefix starts the id of a run a workflow started.
	stepRunPrefix = "workflow-"
)

// stepOrigin labels a step's first message: Flint sent it for a workflow.
var stepOrigin = as.Origin{Agent: "Flint", Role: "workflow"}

// StartStepChat opens the step's chat in the task's worktree (the lead's for
// a joint group, as startTaskChat does) and sends prompt as its first
// message. When openChat returns, promptChat has already marked the turn
// started in the registry (orch.Prompted, before agents.Prompt), so a
// WaitChat right after this never sees the idle state of before the prompt.
// A reviewer's chat (opts.Reviewer) is marked on its context
// (as.WithReviewer): its driver loads none of the worktree's project
// settings or instruction files where the engine can leave them out, and
// Flint answers its requests with the reviewer policy (or the user every
// one, opts.ReviewerAsks). A reviewer whose agent resolves to Codex is
// refused unless opts.CodexReview (as.ReviewerEngineError).
func (h featureHost) StartStepChat(ctx context.Context, taskID, agent, prompt string, opts feature.StepChatOptions) (string, error) {
	a := h.a
	if err := checkStepPrompt(prompt); err != nil {
		return "", err
	}
	task, err := a.stepChatTask(taskID, opts)
	if err != nil {
		return "", err
	}
	if err := a.checkStepFolder("the worktree", task.Worktree); err != nil {
		return "", err
	}
	if err := a.prepareFolder(ctx, task.Worktree); err != nil {
		return "", err
	}
	sctx, cancel := context.WithTimeout(ctx, agentStartTimeout)
	defer cancel()
	if opts.Reviewer {
		sctx = as.WithReviewer(sctx)
		if opts.ReviewerAsks {
			sctx = as.WithReviewerAsks(sctx)
		}
		if opts.CodexReview {
			// The user accepted that Codex runs its read-only commands
			// unseen; otherwise the manager refuses a Codex reviewer
			// (as.UnaskedCommander), whichever name led to Codex.
			sctx = as.WithUnaskedReviewer(sctx)
		}
	}
	if opts.Alone {
		sctx = withoutJointFolders(sctx)
	}
	sctx = a.stepChatContext(sctx, cmp.Or(agent, task.Agent), opts)
	origin := stepOrigin
	info, err := a.openChat(sctx, ChatRequest{
		Agent: cmp.Or(agent, task.Agent), Cwd: task.Worktree, Prompt: prompt, TaskID: task.ID, Origin: &origin,
	})
	var down *agentStartError
	switch {
	case errors.As(err, &down):
		return "", fmt.Errorf("start %s for task %s: %w", agentLabel(cmp.Or(agent, task.Agent)), task.ID, err)
	case err != nil:
		return info.ID, err // "" unless the chat opened and only its prompt failed
	}
	return info.ID, nil
}

// maxStepChatID bounds the session id of a step's chat to continue.
const maxStepChatID = 128

// ContinueStepChat continues the step's chat chat after Flint restarted:
// with the checks of StartStepChat (the task, its worktree, trusted), the
// conversation is reopened by the engine's session id as Open reopens an
// agent task's chat (resumeChat), unless the registry already has it (the
// window or a client reopened it first), and prompt is sent from Flint
// through promptChat (the usage budget, redaction). A reviewer's chat is
// reopened as a reviewer's (as.WithReviewer). The id is a stored value: it
// is checked before it reaches a driver. Errors are redacted: a driver's may
// carry what it read.
func (h featureHost) ContinueStepChat(ctx context.Context, taskID, agent, chat, prompt string, opts feature.StepChatOptions) (string, error) {
	a := h.a
	if err := checkStepChatID(chat); err != nil {
		return "", err
	}
	if err := checkStepPrompt(prompt); err != nil {
		return "", err
	}
	task, err := a.stepChatTask(taskID, opts)
	if err != nil {
		return "", err
	}
	if err := a.checkStepFolder("the worktree", task.Worktree); err != nil {
		return "", err
	}
	id := chat
	if _, open := a.orch.Get(chat); !open {
		sctx, cancel := context.WithTimeout(ctx, agentStartTimeout)
		defer cancel()
		if opts.Reviewer {
			sctx = as.WithReviewer(sctx)
		}
		if opts.Alone {
			sctx = withoutJointFolders(sctx)
		}
		// resumeChat returns the chat the window reopened meanwhile (it
		// serializes reopening one conversation), so one session attaches.
		info, err := a.resumeChat(sctx, cmp.Or(agent, task.Agent), task.Worktree, chat, "")
		if err != nil {
			return "", fmt.Errorf("%s could not reopen the chat: %s", agentLabel(cmp.Or(agent, task.Agent)), redact.Secrets(err.Error()))
		}
		id = info.ID
		// A restored tab of the chat becomes the live one (the window adopts
		// ids it does not have, and wakes those it has).
		a.emit(eventChatOpened, ChatOpened{Info: info, TaskID: task.ID, Background: true})
	}
	origin := stepOrigin
	if err := a.promptChat(id, prompt, nil, false, &origin); err != nil {
		return id, errors.New(redact.Secrets(err.Error()))
	}
	return id, nil
}

// checkStepChatID checks the stored session id of a step's chat.
func checkStepChatID(chat string) error {
	switch {
	case strings.TrimSpace(chat) == "":
		return errors.New("the step has no chat to continue")
	case len(chat) > maxStepChatID || strings.ContainsFunc(chat, unicode.IsControl):
		return errors.New("the step's chat id is invalid")
	}
	return nil
}

func checkStepPrompt(prompt string) error {
	switch {
	case strings.TrimSpace(prompt) == "":
		return errors.New("a step's chat needs a first message")
	case len(prompt) > maxStepPrompt:
		return fmt.Errorf("a step's first message is %d bytes, more than %d", len(prompt), maxStepPrompt)
	}
	return nil
}

// stepTask is the stored agent task with this id.
func (a *App) stepTask(taskID string) (agenttask.Task, error) {
	if !agenttask.ValidID(taskID) {
		return agenttask.Task{}, fmt.Errorf("invalid agent task id %q", shortText(taskID, 40))
	}
	_, task, ok := a.taskStore().Find(taskID)
	if !ok {
		return agenttask.Task{}, fmt.Errorf("no agent task %s (it was removed)", taskID)
	}
	return task, nil
}

// stepChatTask is the task a step's chat runs for: the task with this id
// when the step works in its repository alone (opts.Alone: a member of a
// joint group is not mapped to the lead), else chatTask's.
func (a *App) stepChatTask(taskID string, opts feature.StepChatOptions) (agenttask.Task, error) {
	task, err := a.stepTask(taskID)
	if err != nil || opts.Alone {
		return task, err
	}
	return a.chatTask(task)
}

// chatTask is the task whose worktree a chat of task runs in: the task, or
// the lead of its joint group.
func (a *App) chatTask(task agenttask.Task) (agenttask.Task, error) {
	if task.Joint == "" {
		return task, nil
	}
	members := a.taskStore().Joint(task.Joint)
	if len(members) == 0 {
		return agenttask.Task{}, fmt.Errorf("the joint group of agent task %s is gone", task.ID)
	}
	return members[0], nil
}

// checkStepFolder refuses a folder that is gone or in Restricted Mode: a step
// never starts project code (an agent, a script) in an untrusted folder.
func (a *App) checkStepFolder(what, dir string) error {
	if dir == "" || !isDir(dir) {
		return fmt.Errorf("%s %s is gone", what, dir)
	}
	if !a.isTrusted(dir) {
		return fmt.Errorf("%s %s is in Restricted Mode: trust the folder first", what, dir)
	}
	return nil
}

// PromptStepChat sends text as Flint's next message in a step's chat
// (promptChat, as StartStepChat's first). A busy chat (its agent started a
// turn of its own) gets nothing: the step waits for that turn instead.
func (h featureHost) PromptStepChat(ctx context.Context, chat, text string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := checkStepPrompt(text); err != nil {
		return err
	}
	if _, ok := h.a.orch.Get(chat); !ok {
		return fmt.Errorf("the chat %s was closed", shortText(chat, 80))
	}
	origin := stepOrigin
	if err := h.a.promptChat(chat, text, nil, false, &origin); err != nil && !errors.Is(err, as.ErrBusy) {
		return fmt.Errorf("ask chat %s again: %w", shortText(chat, 80), err)
	}
	return nil
}

// WaitChat waits in the registry until the chat's turn is over
// (orchestrate.TurnOver): not merely until its state is failed, which a
// non-fatal error in the middle of a turn makes it while the turn goes on.
func (h featureHost) WaitChat(ctx context.Context, chat string) (feature.ChatResult, error) {
	live, err := h.a.orch.WaitFor(ctx, chat, orchestrate.TurnOver)
	switch {
	case errors.Is(err, orchestrate.ErrUnknown), errors.Is(err, orchestrate.ErrRemoved):
		return feature.ChatResult{}, fmt.Errorf("the chat %s was closed", shortText(chat, 80))
	case err != nil:
		return feature.ChatResult{}, fmt.Errorf("wait for chat %s: %w", shortText(chat, 80), err)
	}
	return feature.ChatResult{State: live.State, Error: live.Error, NetworkRefused: h.a.chatSandboxes.networkRefused(chat)}, nil
}

// ChatOutput is the registry's output of the chat, which Registry.Output
// already redacts.
func (h featureHost) ChatOutput(chat string, lines int) string {
	return h.a.orch.Output(chat, min(max(lines, 1), maxStepOutputLines))
}

// StopChat ends the chat and the agents it started (stopChatTree). An id
// the registry does not know, with no children either, is a no-op.
func (h featureHost) StopChat(chat string) error {
	if chat == "" {
		return nil
	}
	if _, ok := h.a.orch.Get(chat); !ok && len(h.a.orch.Children(chat)) == 0 {
		return nil
	}
	return h.a.stopChatTree(chat)
}

// RunConfiguration takes the configuration from the task's checkout and runs
// it in the task's worktree: an agent that edits .flint/run.json in its
// worktree cannot change the command a later step runs. With opts.Sandbox
// every process of it runs in the sandbox (features_steps_sandbox.go); a
// sandbox that cannot be set up fails the step before anything starts.
func (h featureHost) RunConfiguration(ctx context.Context, taskID, name string, opts feature.RunOptions) (feature.RunResult, error) {
	a := h.a
	if err := ctx.Err(); err != nil {
		return feature.RunResult{}, err
	}
	task, err := a.stepTask(taskID)
	if err != nil {
		return feature.RunResult{}, err
	}
	if err := a.checkStepFolder("the checkout", task.Checkout); err != nil {
		return feature.RunResult{}, err
	}
	if err := a.checkStepFolder("the worktree", task.Worktree); err != nil {
		return feature.RunResult{}, err
	}
	cfg, err := checkoutConfig(task.Checkout, name)
	if err != nil {
		return feature.RunResult{}, err
	}
	if err := a.prepareFolder(ctx, task.Worktree); err != nil { // a run whose first step is a script
		return feature.RunResult{}, err
	}
	var confine func(runconfig.Launch) (runconfig.Launch, string, error)
	var sb *stepSandbox
	if opts.Unconfined {
		// The setting may have changed since the run started: ask again.
		on, err := scriptUnconfined()
		if err != nil {
			return feature.RunResult{}, err
		}
		if !on {
			return feature.RunResult{}, errors.New("this script step is not allowed to run without a sandbox here")
		}
	}
	if opts.Sandbox != nil {
		sb, err = a.stepSandbox(task.Worktree, *opts.Sandbox)
		if err != nil {
			return feature.RunResult{}, err
		}
		defer sb.cleanup() // the run has ended, however it ended
		confine = sb.confine
	}
	// What later steps run or read in the worktree (agent settings and
	// hooks, instruction files, the .git file): the macOS sandbox denies
	// writing it, and on every system, sandboxed or not, a change fails
	// the step (sandbox.WorktreeProtected).
	before, err := sandbox.TakeFingerprint(task.Worktree)
	if err != nil {
		return feature.RunResult{}, fmt.Errorf("Flint cannot check what the worktree holds for later steps, so the script did not run: %w", err)
	}
	// A task of a joint group (a run across several repositories): the
	// group's other worktrees too, since a script in one could plant what
	// the next step's chat reads in another.
	others := map[string]sandbox.Fingerprint{}
	for _, wt := range a.jointWorktrees(task) {
		fp, err := sandbox.TakeFingerprint(wt)
		if err != nil {
			return feature.RunResult{}, fmt.Errorf("Flint cannot check what %s holds for later steps, so the script did not run: %w", wt, err)
		}
		others[wt] = fp
	}
	id := stepRunPrefix + randomID()
	log := a.runEvents.capture(id) // before the run starts: none of its output is missed
	// The tools come from the checkout, as RunLaunch's (what the user saw
	// and approved, and a schedule's fingerprint): a .venv is gitignored,
	// so the worktree has none.
	res, err := a.runStepConfig(ctx, id, task.Worktree, cfg, a.toolsFor(task.Checkout, cfg), confine)
	changed := sandbox.ChangedSince(task.Worktree, before)
	for wt, fp := range others {
		for _, c := range sandbox.ChangedSince(wt, fp) {
			changed = append(changed, filepath.Join(filepath.Base(wt), c))
		}
	}
	if err != nil {
		return feature.RunResult{ID: id, Changed: changed}, err
	}
	out := feature.RunResult{
		ID: id, Code: res.Code, Stopped: res.Stopped, Error: res.Error,
		Output: a.stepRunOutput(id, task.Worktree), Changed: changed,
	}
	out.Log, out.LogCut = log.Text()
	if opts.Unconfined {
		out.Log = unconfinedStepNote + "\n" + out.Log
	}
	if sb != nil {
		out.SandboxNetwork = sb.grantedNetwork()
	}
	if sb != nil && res.Code != 0 && !res.Stopped && res.Error == "" {
		out.SandboxCauses = sb.causes(out.Output)
	}
	return out, nil
}

// jointWorktrees are the existing worktrees of the other tasks of task's
// joint group (none for a task on its own).
func (a *App) jointWorktrees(task agenttask.Task) []string {
	var out []string
	for _, m := range a.taskStore().Joint(task.Joint) {
		if m.ID != task.ID && m.Worktree != "" && isDir(m.Worktree) {
			out = append(out, m.Worktree)
		}
	}
	return out
}

// RunLaunch resolves the configuration called name of checkout as
// RunConfiguration would (read from the checkout, never a worktree), with
// RunConfiguration's checks of the checkout, and runs nothing: what a
// workflow's script step will run, for the user to see and for a schedule's
// fingerprint.
func (h featureHost) RunLaunch(checkout, name string) (feature.RunLaunch, error) {
	if !filepath.IsAbs(checkout) || filepath.Clean(checkout) != checkout {
		return feature.RunLaunch{}, fmt.Errorf("invalid checkout %q", shortText(checkout, 80))
	}
	if err := h.a.checkStepFolder("the checkout", checkout); err != nil {
		return feature.RunLaunch{}, err
	}
	cfg, err := checkoutConfig(checkout, name)
	if err != nil {
		return feature.RunLaunch{}, err
	}
	l, err := h.a.resolveRun(checkout, cfg)
	if err != nil {
		return feature.RunLaunch{}, fmt.Errorf("run configuration %q: %w", name, err)
	}
	return runLaunch(checkout, cfg.Name, l), nil
}

// runLaunch is l, resolved in checkout, as a feature sees it.
func runLaunch(checkout, name string, l runconfig.Launch) feature.RunLaunch {
	out := feature.RunLaunch{Name: name, Env: append([]string{}, l.Env...), Cwd: "."}
	if rel, err := filepath.Rel(checkout, l.Cwd); err == nil {
		out.Cwd = rel
	}
	for _, c := range l.Steps {
		out.Commands = append(out.Commands, feature.RunCommand{Line: c.Label, Program: c.Program, Args: append([]string{}, c.Args...)})
	}
	return out
}

// unconfinedStepNote is the first line of a script step's log that ran
// without a sandbox on Windows.
const unconfinedStepNote = "Not sandboxed: Flint has no sandbox for Windows, and you allowed script steps to run without one (Settings ▸ Windows)"

// scriptUnconfined is a variable so a test can make Windows allow or refuse
// script steps without a sandbox.
var scriptUnconfined = func() (bool, error) { return sandbox.Unconfined(sandbox.KindScriptSteps) }

// ScriptSandbox is what this system can enforce for a script step.
func (h featureHost) ScriptSandbox() feature.SandboxSupport {
	s := probeSandbox()
	out := feature.SandboxSupport{Available: s.Available, Mechanism: s.Mechanism, Reason: s.Reason}
	if !s.Available {
		switch on, err := scriptUnconfined(); {
		case err != nil:
			out.UnconfinedRefusal = err.Error()
		case on:
			out.Unconfined = true
		}
	}
	if s.Available {
		out.Loopback, out.LoopbackReason = probeLoopback()
	}
	return out
}

// checkoutConfig finds the configuration called name in checkout: the saved
// ones (.flint/run.json) first, then the detected ones, then for "test" how
// the project runs its tests (runconfig.DetectTest).
func checkoutConfig(checkout, name string) (runconfig.Config, error) {
	if name == "" || len(name) > maxStepConfigName {
		return runconfig.Config{}, fmt.Errorf("invalid run configuration name %q", shortText(name, 80))
	}
	saved, loadErr := runconfig.Load(checkout)
	for _, c := range saved {
		if c.Name == name {
			return c, nil
		}
	}
	for _, c := range runconfig.Detect(checkout) {
		if c.Name == name {
			return c, nil
		}
	}
	if name == runconfig.TestName {
		if c, ok := runconfig.DetectTest(checkout); ok {
			return c, nil
		}
	}
	err := fmt.Errorf("no run configuration named %q in %s: add it to %s", name, checkout, runconfig.Path(checkout))
	if loadErr != nil {
		err = fmt.Errorf("%w (%s cannot be used: %v)", err, runconfig.FileName, loadErr)
	}
	return runconfig.Config{}, err
}

// runStepConfig starts cfg under id with root as its project folder, in a
// run tab the UI adopts (as mcpActor.StartConfig does), and waits for its
// end without polling. When ctx ends first the run is stopped. confine, when
// set, rewrites the launch (startConfigWith); cfg runs with tools.
func (a *App) runStepConfig(ctx context.Context, id, root string, cfg runconfig.Config, tools runconfig.Tools, confine func(runconfig.Launch) (runconfig.Launch, string, error)) (runner.Result, error) {
	ended := a.runEvents.await(id)
	a.emit(eventRunAdopt, RunAdopt{ID: id, Kind: "config", Title: cfg.Name, Root: root, Config: &cfg})
	if err := a.startConfigWith(id, root, cfg, tools, mcptools.RunCols, mcptools.RunRows, confine); err != nil {
		a.runEvents.failed(id, err)
		return runner.Result{}, fmt.Errorf("run %q: %w", cfg.Name, err)
	}
	select {
	case res := <-ended:
		return res, nil
	case <-ctx.Done():
		a.runs.Stop(id) // returns once it ended; Exited then fills ended, which nobody reads
		return runner.Result{}, ctx.Err()
	}
}

// stepRunOutput is the end of what the run printed in root, redacted and
// at most maxStepRunOutput bytes, keeping the end.
func (a *App) stepRunOutput(id, root string) string {
	tail, _ := a.mcpSources.Terminals.Tail(id, root, stepRunLines)
	return keepEnd(redact.Secrets(tail), maxStepRunOutput)
}

// keepEnd is the last n bytes of s at most, cut at a rune boundary.
func keepEnd(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[len(s)-n:]
	for len(s) > 0 && !utf8.RuneStart(s[0]) {
		s = s[1:]
	}
	return s
}

// shortText bounds a value echoed in an error.
func shortText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}

// BudgetPause is budgetPause for no task: today's budget, which every new
// turn is checked against.
func (h featureHost) BudgetPause() error { return h.a.budgetPause("", "") }

// GitHubIssues is the app's GitHub client (nil before it exists: never a
// typed nil in the interface).
func (h featureHost) GitHubIssues() feature.GitHubIssues {
	if h.a.github == nil {
		return nil
	}
	return h.a.github
}

// ChatModel is the model a chat of agent runs on with the step model:
// step over a defined agent's model over the engine's settings
// (agent.ChooseModel), read now. A custom (ACP) agent chooses its own model:
// a tier does not apply to it and a model name for it is refused, as for an
// agent that does not pin an engine.
func (h featureHost) ChatModel(name, stepAgent, model string) (feature.ModelChoice, error) {
	return h.a.agentView().chatModel(name, stepAgent, model)
}

// TaskUsage is what the task's chats have used, priced with the settings'.
func (h featureHost) TaskUsage(taskID string) usage.TaskUsage {
	return h.a.usage.TaskUsage(taskID, h.a.currentSettings().Usage.Prices)
}

// chatModel implements ChatModel on one read of the settings and agents.
func (v agentView) chatModel(name, stepAgent, model string) (feature.ModelChoice, error) {
	name = cmp.Or(name, v.preferred)
	out := feature.ModelChoice{Agent: name}
	var (
		k       agent.Kind
		cfg     agent.Config
		defined string
		defEng  agent.Kind
	)
	switch {
	case isNative(name):
		k = agent.Kind(name)
		cfg = v.settings.AgentConfig(name)
	default:
		d, found := v.defined.Find(name)
		if _, custom := v.settings.CustomAgent(name); custom || !found {
			if model != "" && !agent.IsTier(model) {
				return out, fmt.Errorf("model %s needs an agent that runs on one engine (claude, codex, or a defined agent with engine:)", model)
			}
			out.From = agent.FromCLI
			if model != "" {
				out.Note = "this agent chooses its own model"
			}
			return out, nil
		}
		var err error
		if k, err = v.resolveEngine(d); err != nil {
			return out, err
		}
		cfg, defined, defEng = v.settings.AgentConfig(string(k)), d.Model, agent.Kind(d.Engine)
	}
	out.Engine = string(k)
	stepEngine, err := v.pinnedEngine(cmp.Or(stepAgent, name), model)
	if err != nil {
		return out, err
	}
	c := agent.ChooseModel(k, cfg, model, stepEngine, defined, defEng)
	out.Model, out.From = c.Model, c.From
	if model != "" && c.From != agent.FromStep {
		if agent.IsTier(model) {
			out.Note = fmt.Sprintf("%s has no model on %s: map it in Settings ▸ Agents", model, k)
		} else {
			out.Note = fmt.Sprintf("%s is a model of %s, not of %s", model, stepEngine, k)
		}
	}
	return out, nil
}

// pinnedEngine is the one engine a step's model name belongs to: the engine
// agent name runs on when that is fixed (claude, codex, a defined agent with
// engine:). "" for a tier or no model; an error for a name when the agent
// pins no engine.
func (v agentView) pinnedEngine(name, model string) (agent.Kind, error) {
	if model == "" || agent.IsTier(model) {
		return "", nil
	}
	if isNative(name) {
		return agent.Kind(name), nil
	}
	if d, ok := v.defined.Find(name); ok && d.Engine != "" {
		return agent.Kind(d.Engine), nil
	}
	return "", fmt.Errorf("model %s needs an agent that runs on one engine (claude, codex, or a defined agent with engine:)", model)
}

// stepChatContext puts the model of opts on ctx when it was chosen for the
// engine agent name resolves to now (an agent definition may have changed
// since the choice: the chat then starts without the override).
func (a *App) stepChatContext(ctx context.Context, name string, opts feature.StepChatOptions) context.Context {
	if opts.Model == "" || agent.CheckModel(opts.Model) != nil {
		return ctx
	}
	c, err := a.agentView().chatModel(name, "", "")
	if err != nil || c.Engine != opts.Engine {
		a.logf("workflow step: not starting %s on model %s (it was chosen for %s)", agentLabel(name), opts.Model, opts.Engine)
		return ctx
	}
	return as.WithModel(ctx, opts.Model)
}
