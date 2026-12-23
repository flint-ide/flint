package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"flint/internal/agenttask"
	"flint/internal/config"
	"flint/internal/feature"
	"flint/internal/git"
	"flint/internal/redact"
	"flint/internal/runconfig"
	"flint/internal/terminal"
)

// What an agent task's worktree gets besides its files
// (docs/design/worktree-setup.md): a block of ports of its own, told to what
// Flint runs there, and the repository's command that prepares it, the run
// configuration with preparesWorktree. That command is the repository's code:
// it runs only in a trusted folder and only after the user said yes to exactly
// that command, once, before the task's agent starts, and in the sandbox of
// the task's agent when that is confined.

const (
	// prepareRunPrefix starts the id of a run that prepares a worktree.
	prepareRunPrefix = "prepare-"
	// maxPrepareOutput bounds what is kept of a failed one's output.
	maxPrepareOutput = 2 << 10
	// maxPreparationsAllowed bounds appState.PreparationsAllowed.
	maxPreparationsAllowed = 200
	// maxPrepareLine bounds one command line in the question.
	maxPrepareLine = 300
	// portProbe bounds asking whether something listens on a port.
	portProbe = 50 * time.Millisecond
)

// prepareUnit is what agentTasks.prepareMinutes counts (tests shorten it).
var prepareUnit = time.Minute

var (
	errTaskGone       = errors.New("the task was removed while its worktree was being prepared")
	errNoPreparation  = errors.New("no run configuration prepares the worktrees of this repository: tick “Prepares agent tasks’ worktrees” in one (.flint/run.json)")
	errRunFile        = errors.New(".flint/run.json cannot be used")
	errPrepareRefused = errors.New("the worktree was not prepared: cancelled")
)

// portFree reports whether nothing listens on port of this computer now. The
// connection finds a server on all addresses where the system lets another
// one listen on localhost next to it (macOS).
var portFree = func(port int) bool {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return false
	}
	_ = l.Close()
	c, err := net.DialTimeout("tcp", addr, portProbe)
	if err != nil {
		return true
	}
	_ = c.Close()
	return false
}

// taskEnv are the variables of the agent task whose worktree holds dir
// (agenttask.Task.Env), none for any other folder.
func (a *App) taskEnv(dir string) []string {
	store := a.taskStore()
	if dir == "" || len(store) == 0 {
		return nil
	}
	task, ok := taskContaining(store, cleanFolder(dir))
	if !ok {
		return nil
	}
	return task.Env()
}

// preparation is the command that prepares the worktrees of a checkout, as it
// would run now.
type preparation struct {
	checkout string
	cfg      runconfig.Config
	launch   feature.RunLaunch
	// confined: it runs in the sandbox of the task's agent.
	confined bool
}

// preparationOf reads the command from checkout, as a workflow's script step
// is read (checkoutConfig), so an agent that edits .flint/run.json in its
// worktree does not change it; nil when there is none. sandboxed: a confined
// agent already worked in the worktree.
func (a *App) preparationOf(checkout string, sandboxed bool) (*preparation, error) {
	if !a.isTrusted(checkout) {
		return nil, nil
	}
	configs, err := runconfig.Load(checkout)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errRunFile, err)
	}
	i := slices.IndexFunc(configs, func(c runconfig.Config) bool { return c.PreparesWorktree })
	if i < 0 {
		return nil, nil
	}
	l, err := a.resolveRun(checkout, configs[i])
	if err != nil {
		return nil, fmt.Errorf("run configuration %q: %w", configs[i].Name, err)
	}
	on, _ := a.tasksConfined()
	return &preparation{checkout: checkout, cfg: configs[i], launch: runLaunch(checkout, configs[i].Name, l), confined: on || sandboxed}, nil
}

// print identifies what the user says yes to: the command in this checkout,
// in the sandbox or not.
func (p *preparation) print() string {
	data, _ := json.Marshal([]any{p.checkout, p.launch, p.confined}) // strings and bools: never fails
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (a *App) preparationAllowed(p *preparation) bool {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	return slices.Contains(a.state.PreparationsAllowed, p.print())
}

func (a *App) allowPreparation(p *preparation) error {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	next := a.state
	next.PreparationsAllowed = append(slices.Clone(next.PreparationsAllowed), p.print())
	if extra := len(next.PreparationsAllowed) - maxPreparationsAllowed; extra > 0 {
		next.PreparationsAllowed = next.PreparationsAllowed[extra:]
	}
	if err := config.SaveJSON(a.statePath(), next); err != nil {
		return err
	}
	a.state = next
	return nil
}

// question shows the user what would run. Values of the configuration's
// environment are left out: they may be secrets.
func (p *preparation) question() string {
	var b strings.Builder
	fmt.Fprintf(&b, "The run configuration %q of %s prepares the worktree of each agent task before the agent starts. It runs:\n\n", p.cfg.Name, p.checkout)
	for _, c := range p.launch.Commands {
		b.WriteString("  " + shortText(redact.Secrets(c.Line), maxPrepareLine) + "\n")
	}
	if p.launch.Cwd != "." {
		fmt.Fprintf(&b, "\nin the folder %s of the worktree", p.launch.Cwd)
	}
	if len(p.cfg.Env) > 0 {
		names := make([]string, 0, len(p.cfg.Env))
		for k := range p.cfg.Env {
			names = append(names, k)
		}
		slices.Sort(names)
		fmt.Fprintf(&b, "\nwith %s set in .flint/run.json", strings.Join(names, ", "))
	}
	if p.confined {
		b.WriteString("\nin the sandbox of the task's agent.")
	} else {
		b.WriteString("\nwith your access to this computer.")
	}
	b.WriteString("\n\nFlint remembers a yes until the command changes. Without it the task starts in a worktree that was not prepared.")
	return b.String()
}

// allow asks the user about p unless they already said yes to it.
func (a *App) allow(p *preparation) (bool, error) {
	if a.preparationAllowed(p) {
		return true, nil
	}
	if !a.askUser("Prepare the worktrees of agent tasks?", p.question(), "Prepare") {
		return false, nil
	}
	return true, a.allowPreparation(p)
}

// offerPreparation asks about the command of dir's repository before the user
// makes a task there. Tasks made without the user at hand (a schedule, an
// agent) never ask: newPreparation marks them.
func (a *App) offerPreparation(dir string) {
	if _, err := a.rootOf(dir); err != nil {
		return // refused when the task is made
	}
	ctx, cancel := context.WithTimeout(a.ctx, gitTimeout)
	defer cancel()
	r, err := git.Open(ctx, dir)
	if err != nil {
		return
	}
	wts, err := r.Worktrees(ctx)
	if err != nil || len(wts) == 0 {
		return
	}
	p, err := a.preparationOf(cleanFolder(wts[0].Path), false)
	if err != nil || p == nil {
		return
	}
	if _, err := a.allow(p); err != nil {
		a.logf("remember the command that prepares worktrees: %v", err)
	}
}

// newPreparation is where a task made now in a repository with this checkout
// starts.
func (a *App) newPreparation(checkout string) *agenttask.Preparation {
	p, err := a.preparationOf(cleanFolder(checkout), false)
	switch {
	case errors.Is(err, errRunFile):
		a.logf("prepare the worktrees of %s: %v", checkout, err) // the run widget shows it
		return nil
	case err != nil:
		return &agenttask.Preparation{State: agenttask.PrepareFailed, Error: redact.Secrets(err.Error())}
	case p == nil:
		return nil
	case !a.preparationAllowed(p):
		return &agenttask.Preparation{State: agenttask.PrepareAsks}
	}
	return &agenttask.Preparation{State: agenttask.PreparePending}
}

// prepares are the worktrees being prepared now, by task id.
type prepares struct {
	mu   sync.Mutex
	runs map[string]*prepareRun
}

type prepareRun struct {
	cancel context.CancelFunc
	done   chan struct{} // closed when it is over and saved
	// stopped: its task goes away, or Flint does (read after done).
	stopped bool
}

func (p *prepares) running(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.runs[id] != nil
}

// stop ends the preparation of a task that goes away and waits for it.
func (p *prepares) stop(id string) {
	p.mu.Lock()
	r := p.runs[id]
	p.mu.Unlock()
	if r != nil {
		r.cancel()
		<-r.done
	}
}

// preparing reports whether a worktree of the task's chat is being prepared
// (the slot held for its start then outlives startGrace).
func (a *App) preparing(store agenttask.Store, id string) bool {
	_, task, _ := store.Find(id)
	for _, m := range append(store.Joint(task.Joint), task) {
		if a.prepares.running(m.ID) {
			return true
		}
	}
	return false
}

// prepareFolder prepares the worktree that dir is before a chat or a script
// starts there, once: nothing to do later, or in any other folder. For the
// lead of a joint group it prepares the worktrees of all of them. A command
// that fails does not hold the task up: the panel says so, and the agent or
// the user can put it right. The error is that of a wait that ended, or of a
// task removed meanwhile.
func (a *App) prepareFolder(ctx context.Context, dir string) error {
	ids := a.tasksByFolder(dir)
	waited := false
	for _, id := range ids {
		ran, err := a.prepareOnce(ctx, id)
		if err != nil {
			return err
		}
		waited = waited || ran
	}
	if !waited {
		return nil
	}
	if a.taskByFolder(dir) == "" {
		return errTaskGone
	}
	a.restartGrace(ids)
	return nil
}

// restartGrace gives the tasks that hold a slot for their start the whole
// startGrace again: the start begins only now.
func (a *App) restartGrace(ids []string) {
	a.queue.startMu.Lock()
	defer a.queue.startMu.Unlock()
	for _, id := range ids {
		if _, ok := a.queue.starting[id]; ok {
			a.queue.starting[id] = time.Now()
		}
	}
}

// prepareOnce runs a pending preparation, or waits for the one that runs;
// ran is false when there was neither.
func (a *App) prepareOnce(ctx context.Context, id string) (ran bool, err error) {
	run := a.beginPreparation(id, func(p *agenttask.Preparation) bool { return p != nil && p.State == agenttask.PreparePending })
	if run == nil {
		return false, nil
	}
	select {
	case <-run.done:
		if run.stopped {
			return true, errTaskGone
		}
		return true, nil
	case <-ctx.Done():
		return true, fmt.Errorf("the worktree is still being prepared, so nothing was started in it: %w", ctx.Err())
	}
}

// beginPreparation starts preparing the task's worktree in the background when
// its state is wanted, and returns the run: the one already going, if any.
func (a *App) beginPreparation(id string, wanted func(*agenttask.Preparation) bool) *prepareRun {
	p := &a.prepares
	p.mu.Lock()
	defer p.mu.Unlock()
	if r := p.runs[id]; r != nil {
		return r
	}
	// Read under the lock: a run that just ended has saved its state.
	_, task, ok := a.taskStore().Find(id)
	if !ok || !wanted(task.Preparation) {
		return nil
	}
	ctx, cancel := context.WithCancel(a.ctx)
	run := &prepareRun{cancel: cancel, done: make(chan struct{})}
	if p.runs == nil {
		p.runs = map[string]*prepareRun{}
	}
	p.runs[id] = run
	go func() {
		defer cancel()
		a.tasksChanged()
		result := a.runPreparation(ctx, task)
		run.stopped = ctx.Err() != nil || a.shuttingDown.Load()
		if !run.stopped { // else it stays pending
			err := a.saveTasks(func(s agenttask.Store) (agenttask.Store, error) {
				return s.Update(id, func(t agenttask.Task) agenttask.Task { t.Preparation = result; return t }), nil
			})
			if err != nil {
				a.logf("save the preparation of task %s: %v", id, err)
			}
			if result != nil && result.State == agenttask.PrepareFailed {
				a.alert("The worktree of an agent task was not prepared", task.Title+": "+result.Error, "")
			}
		}
		p.mu.Lock()
		delete(p.runs, id)
		p.mu.Unlock()
		close(run.done)
		a.tasksChanged()
	}()
	return run
}

// runPreparation runs the command in the task's worktree, in a run tab of its
// own, and returns how it went (nil: there is no command any more).
func (a *App) runPreparation(ctx context.Context, task agenttask.Task) *agenttask.Preparation {
	failed := func(err error, output string) *agenttask.Preparation {
		return &agenttask.Preparation{State: agenttask.PrepareFailed, Error: redact.Secrets(err.Error()), Output: output}
	}
	p, err := a.preparationOf(task.Checkout, task.Sandboxed)
	switch {
	case err != nil:
		return failed(err, "")
	case p == nil:
		return nil
	case !a.preparationAllowed(p):
		return &agenttask.Preparation{State: agenttask.PrepareAsks} // it changed since the yes
	}
	if err := a.checkStepFolder("the worktree", task.Worktree); err != nil {
		return failed(err, "")
	}
	var confine func(runconfig.Launch) (runconfig.Launch, string, error)
	if p.confined {
		sb, err := a.taskSandbox(ctx, a.currentSettings().AgentTasks, a.taskStore(), task.Worktree, "")
		if err != nil {
			return failed(err, "")
		}
		defer sb.close()
		confine = sb.confineRun
	}
	minutes := a.currentSettings().AgentTasks.PrepareLimit()
	rctx, cancel := context.WithTimeout(ctx, time.Duration(minutes)*prepareUnit)
	defer cancel()
	id := prepareRunPrefix + randomID()
	res, err := a.runStepConfig(rctx, id, task.Worktree, p.cfg, a.toolsFor(task.Checkout, p.cfg), confine)
	output := func() string { return keepEnd(a.stepRunOutput(id, task.Worktree), maxPrepareOutput) }
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return failed(fmt.Errorf("%s took longer than %d minutes and was stopped (agentTasks.prepareMinutes)", p.cfg.Name, minutes), output())
	case err != nil:
		return failed(err, "")
	case res.Error != "":
		return failed(errors.New(res.Error), output())
	case res.Stopped:
		return failed(fmt.Errorf("%s was stopped", p.cfg.Name), output())
	case res.Code != 0:
		return failed(fmt.Errorf("%s ended with exit code %d", p.cfg.Name, res.Code), output())
	}
	return &agenttask.Preparation{State: agenttask.PrepareDone}
}

// confineRun starts every command of a run through the sandbox of the chat,
// with the environment its agent gets.
func (sb *chatSandbox) confineRun(l runconfig.Launch) (runconfig.Launch, string, error) {
	steps := make([]runconfig.Command, len(l.Steps))
	for i, c := range l.Steps {
		program, err := programPath(c.Program, l.Cwd)
		if err != nil {
			return runconfig.Launch{}, "", err
		}
		argv, env, err := sb.confiner(append([]string{program}, c.Args...), slices.Concat(terminal.Environ(), l.Env, c.Env))
		if err != nil {
			return runconfig.Launch{}, "", fmt.Errorf("the sandbox cannot run %s: %w", c.Label, err)
		}
		steps[i] = runconfig.Command{Label: c.Label, Program: argv[0], Args: argv[1:], Env: env}
	}
	l.Steps, l.Env, l.Environ = steps, nil, []string{}
	return l, "In the sandbox of the task's agent (" + sb.view.Mechanism + ")", nil
}

// Prepare runs the command that prepares the task's worktree, whatever became
// of an earlier run, and waits for it: the user's Prepare in the panel or on
// the command line. It asks first when the user has not allowed the command.
func (t *TaskAPI) Prepare(ctx context.Context, id string) (TaskView, error) {
	a := t.app
	task, err := t.liveTask(id)
	if err != nil {
		return TaskView{}, err
	}
	if !a.prepares.running(id) {
		if err := a.checkStepFolder("the checkout", task.Checkout); err != nil {
			return TaskView{}, err
		}
		p, err := a.preparationOf(task.Checkout, task.Sandboxed)
		switch {
		case err != nil:
			return TaskView{}, err
		case p == nil:
			return TaskView{}, errNoPreparation
		}
		if ok, err := a.allow(p); err != nil {
			return TaskView{}, err
		} else if !ok {
			return TaskView{}, errPrepareRefused
		}
	}
	run := a.beginPreparation(id, func(*agenttask.Preparation) bool { return true })
	if run == nil {
		return TaskView{}, errTaskGone
	}
	select {
	case <-run.done:
	case <-ctx.Done():
		return TaskView{}, ctx.Err() // it goes on
	}
	return t.cliView(id)
}

// preparationText is where a task's preparation stands, on the command line;
// "" for none.
func preparationText(v TaskView) string {
	switch v.Preparation {
	case agenttask.PrepareAsks:
		return "no: the command needs your yes (flint task prepare " + v.ID + ")"
	case agenttask.PreparePending:
		return "before the agent starts"
	case agenttask.PrepareDone:
		return "yes"
	case agenttask.PrepareFailed:
		return "failed: " + v.PreparationError
	}
	return v.Preparation
}
