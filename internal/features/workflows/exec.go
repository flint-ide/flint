package workflows

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"flint/internal/agenttask"
	"flint/internal/feature"
	"flint/internal/textsafe"
)

// outputLines is how many of a chat's last lines a step reads for its result.
const outputLines = 60

// The reasons a step fails with that the user reads in the run view.
const (
	reasonBlocked   = "The agent could not finish this step."
	reasonNoResult  = "The agent ended its turn without a result line."
	reasonReview    = "the review found problems"
	reasonNoVerdict = "The reviewer gave no verdict."
	reasonCanceled  = "the turn was cancelled"
	reasonClosed    = "the step's chat was closed"
	reasonRemoved   = "its agent task was removed"
	reasonNoChat    = "Flint does not know which chat took this step: read the task's chat, then choose Continue anyway or Retry"
)

// outcome is how a step start ended: passed, stopped by a limit (limit is
// its kind), or failed with a reason (and, with rework, may send the work
// back to the step's on-fail step).
type outcome struct {
	pass   bool
	limit  string
	reason string
	output string
	rework bool
	// hint is a line for the user after a failure (sandboxHint), kept out
	// of the feedback an agent gets.
	hint string
	// note is a line logged on the step whatever its end (the hosts the
	// agent's sandbox refused, networkNote).
	note string
	// kept are the files a passing step left (artifacts.go); feedback is
	// the note an agent step gets when it failed for one (Retry tells it).
	kept     []Artifact
	feedback string
	// script: a script step's end, which records its kept output (out,
	// when its attempt is set), the failures read in it and, when it
	// passed in a run with criteria, the code it ran on.
	script   bool
	out      OutputFile
	failures string
	code     *CodeState
}

func passed(output string) outcome { return outcome{pass: true, output: output} }

func failed(reason, output string, rework bool) outcome {
	return outcome{reason: reason, output: output, rework: rework}
}

// failure is a failure with reason, or a limit when text says so.
func failure(reason, text, output string) outcome {
	if kind := LimitKind(text); kind != "" {
		return outcome{limit: kind, reason: reason, output: output}
	}
	return failed(reason, output, false)
}

// apply is the transition the outcome makes.
func (o outcome) apply(r Run, p policy, now int64) Run {
	switch {
	case o.pass:
		return r.Passed(o.output, now)
	case o.limit != "":
		return limited(r, o.limit, o.reason, p, now)
	}
	cur := r.Current
	r = r.Failed(o.reason, o.output, o.rework, p.maxAttempts, now)
	switch {
	case o.hint == "":
	case r.State == StateFailed && r.Error == o.reason:
		r.Error += "\n" + o.hint
	default: // sent back automatically: the agent's feedback stays the reason alone
		r = r.logged(now, cur, o.hint)
	}
	return r
}

// applyTo is the transition the outcome makes for step m: apply outside a
// group, the member's own end in one.
func (o outcome) applyTo(r Run, m int, p policy, now int64) (out Run) {
	if o.note != "" {
		defer func() { out = out.logged(now, m, o.note) }()
	}
	if o.pass && o.kept != nil {
		r = r.withKept(m, o.kept)
	}
	if o.script {
		r = r.withOutput(m, o.out, o.failures)
		r.Records[m].Code = o.code
	}
	if !r.grouped() {
		r = o.apply(r, p, now)
		if o.feedback != "" && r.State == StateFailed {
			r.Feedback = textsafe.Plain(o.feedback)
		}
		return r
	}
	switch {
	case o.pass:
		return r.memberPassed(m, o.output, p, now)
	case o.limit != "":
		return r.memberLimited(m, o.limit, o.reason, p, now)
	}
	r = r.memberFailed(m, o.reason, o.output, o.rework, p, now)
	if o.hint != "" {
		r = r.logged(now, m, o.hint)
	}
	return r
}

// chatOutcome reads how an agent or review step's chat ended: the state of
// its turn and, for a turn that finished, its result line. A failed turn
// whose error or last lines name a limit is a limit; so is a finished turn
// without a result line whose last lines name the agent's limit (an agent
// may print it as ordinary text and end the turn).
func chatOutcome(kind Kind, res feature.ChatResult, out string) outcome {
	tail := lastLines(out, limitLines)
	switch res.State {
	case agenttask.Failed:
		return failure(cmp.Or(res.Error, "the agent failed"), res.Error+"\n"+tail, out)
	case agenttask.Idle:
		return failed(reasonCanceled, out, false)
	case agenttask.Finished:
	default:
		return failed(fmt.Sprintf("the agent's turn ended as %q", res.State), out, false)
	}
	word, _ := ParseResult(out)
	if word == "" && LimitInOutput(tail) == LimitAgent {
		return outcome{limit: LimitAgent, reason: tail, output: out}
	}
	// The one rule the first evaluation and "Check again" share.
	switch v := Decide(kind, word); {
	case v.Pass:
		return passed(out)
	default:
		return failed(v.Reason, out, v.Rework)
	}
}

// scriptOutcome reads how a script step's run configuration ended. A run
// the user stopped in its tab waits for the user instead of sending the
// work back: the user is already at it.
func scriptOutcome(res feature.RunResult) outcome {
	switch {
	case res.Stopped:
		return failed("it was stopped", res.Output, false)
	case res.Error != "":
		return failed(res.Error, res.Output, true)
	case res.Code != 0:
		return failed(fmt.Sprintf("it exited with code %d", res.Code), res.Output, true)
	}
	return passed(res.Output)
}

// sandboxHint is what to show after a script step that ran sandboxed and
// exited with a non-zero code; "" otherwise (not sandboxed, passed, stopped
// by the user, or failed to start). With causes read from the output
// (RunResult.SandboxCauses) it names each and the setting that allows it;
// without, it says what the sandbox allows: the network it actually had
// (RunResult.SandboxNetwork), not the one asked for. The first thing a new
// user meets is a tool that writes a cache or needs the network.
func sandboxHint(sb *feature.Sandbox, res feature.RunResult) string {
	if sb == nil || res.Stopped || res.Error != "" || res.Code == 0 {
		return ""
	}
	network := sb.Network
	if res.SandboxNetwork != "" {
		network = res.SandboxNetwork
	}
	if len(res.SandboxCauses) == 0 {
		return fmt.Sprintf("This step ran in a sandbox: it writes only in the run's folder, its temporary folder and the folders you added, and its network is %s. "+
			"If the command needs a cache folder, the network, Unix sockets or a terminal, allow it in Settings ▸ Workflows.", networkName(network))
	}
	lines := []string{"This step ran in a sandbox."}
	for _, c := range res.SandboxCauses {
		if line := causeLine(c); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// networkName is how the hint names a sandbox's network.
func networkName(network string) string {
	switch NetworkMode(network) {
	case NetworkOn:
		return "full"
	case NetworkLoopback:
		return "its own loopback"
	}
	return "none"
}

// causeLine says what a cause was and which setting allows it.
func causeLine(c feature.SandboxCause) string {
	switch c.Kind {
	case "terminal":
		return "It could not open a pseudo-terminal (/dev/ptmx): turn on “Pseudo-terminals in the sandbox” (workflows.sandboxTerminals) in Settings ▸ Workflows."
	case "socket":
		if c.Note != "" {
			return fmt.Sprintf("It could not open a network socket: its own loopback is not available here (%s), so only “Full network” (sandboxNetwork: \"on\") allows it.", c.Note)
		}
		return "It could not open a network socket: with “Network in the sandbox” set to None it has none. " +
			"“Its own loopback” (sandboxNetwork: \"loopback\") allows local test servers, “Full network” downloads."
	case "network":
		return "It tried to reach beyond its own loopback (the network, or a service on this computer's localhost): that needs “Full network” (sandboxNetwork: \"on\")."
	case "unixSocket":
		return "It could not open a Unix socket: turn on “Unix sockets in the sandbox” (sandboxLocalSockets)."
	case "write":
		return fmt.Sprintf("It could not write %s, outside the folders it may write: add that folder under “Extra folders a script may write” (sandboxWritable).", c.Path)
	case "protected":
		return fmt.Sprintf("It could not use %s: keys, credentials, history and Flint's folder stay closed to a sandboxed step, whatever the settings.", c.Path)
	}
	return ""
}

// takeChat takes an agent or review step: a new chat in the task's worktree
// gets the step's prompt, and the end of its turn is the step's end.
func (e *engine) takeChat(ctx context.Context, r Run, s stepStart) {
	id, m := r.ID, s.member
	kind := r.Steps[m].Kind
	// A reviewer reads the implementer's worktree: it starts without that
	// worktree's project settings and instruction files, and Flint answers
	// its tool calls with the read-only reviewer policy, or the user every
	// one with workflows.reviewerAsks (feature.StepChatOptions).
	// A reviewer on Codex is refused unless workflows.codexReview allows
	// it: Codex runs its read-only commands without asking Flint.
	set := Section.Get(e.host.Settings())
	opts := feature.StepChatOptions{Reviewer: kind == KindReview}
	opts.ReviewerAsks = opts.Reviewer && set.ReviewerAsks
	opts.CodexReview = opts.Reviewer && set.CodexReview == CodexReviewAllow
	choice := e.chooseModel(r, m)
	opts.Model, opts.Engine = choice.Model, choice.Engine
	opts.Alone = r.stepAlone(m)
	prompt, problem := e.promptFor(ctx, r, m)
	var chat string
	var err error
	if problem != "" {
		err = errors.New(problem)
	} else {
		chat, err = e.host.StartStepChat(ctx, r.chatTask(m), r.memberAgent(m), prompt, opts)
	}
	e.addChat(id, chat)
	if err != nil {
		if ctx.Err() != nil { // Flint quits, or the run was stopped
			e.dropChat(id, s, chat)
			return
		}
		o := failure(err.Error(), err.Error(), "")
		_ = e.completeStep(id, s, func(r Run, m int, p policy, now int64) Run {
			r = r.withModel(m, choice.Model, choice.From)
			if chat != "" {
				r = r.withChat(m, chat)
			}
			return o.applyTo(r, m, p, now)
		})
		return
	}
	if e.completeStep(id, s, func(r Run, m int, _ policy, _ int64) Run {
		return r.withModel(m, choice.Model, choice.From).withChat(m, chat)
	}) != nil {
		e.dropChat(id, s, chat)
		return
	}
	e.followChat(ctx, r, s, chat, false)
}

// promptFor is the first message of step m's chat: stepPrompt, with where
// the step works when the run has several repositories.
// A step that is not alone in one repository also gets the problem
// reposProblem finds ("" when none): a task removed while the run goes on
// fails the step instead of dropping its repository.
func (e *engine) promptFor(ctx context.Context, r Run, m int) (string, string) {
	if !r.multi() {
		return stepPrompt(r, m, true), ""
	}
	tasks := e.host.AgentTasks(ctx, r.tasks())
	problem := ""
	if !r.stepAlone(m) {
		problem = reposProblem(r, tasks)
	}
	return stepPromptWith(r, m, true, reposBlock(r, m, tasks)), problem
}

// reasonNotContinued starts the reason of a continued chat whose turn
// failed (a conversation the engine reopened but cannot go on with).
const reasonNotContinued = "the step's chat could not be continued after the restart: "

// continueChat continues an agent or review step that was running when
// Flint quit (Continuing): its own chat is reopened by the engine's session
// id and gets continueMessage, and the end of that turn is the step's end,
// judged as takeChat's. A chat that cannot be continued fails the step
// (ContinueFailed) with the host's reason, or holds the run when the reason
// is a limit (limited); the attempt is not counted either way.
func (e *engine) continueChat(ctx context.Context, r Run, s stepStart) {
	id, m := r.ID, s.member
	kind, old := r.Steps[m].Kind, r.Records[m].Chat
	chat, err := e.host.ContinueStepChat(ctx, r.chatTask(m), r.memberAgent(m), old, continueMessage(r, m), feature.StepChatOptions{Reviewer: kind == KindReview, Alone: r.stepAlone(m)})
	e.addChat(id, chat)
	if err != nil {
		if ctx.Err() != nil { // Flint quits again, or the run was stopped
			e.dropChat(id, s, chat)
			return
		}
		// A limit (Flint's usage budget, the agent's usage limit) holds the
		// run as it does a new chat's start (takeChat): resumeAfterMinutes
		// or Continue anyway lifts it; the hold does not count the attempt.
		kind := LimitKind(err.Error())
		_ = e.completeStep(id, s, func(r Run, m int, p policy, now int64) Run {
			if chat != "" {
				r = r.withChat(m, chat)
			}
			if kind != "" {
				return limited(r, kind, err.Error(), p, now)
			}
			return r.ContinueFailed(err.Error(), now)
		})
		return
	}
	if e.completeStep(id, s, func(r Run, m int, _ policy, now int64) Run {
		return r.withChat(m, chat).logged(now, m, continuedText)
	}) != nil {
		e.dropChat(id, s, chat)
		return
	}
	e.followChat(ctx, r, s, chat, true)
}

// followChat waits for the end of the turn of chat, the step's, and
// records the step's end: the one judging of an agent or review step's
// chat, for a new chat (takeChat) and a continued one (continueChat).
// A turn without a result line is first asked to finish (nudge).
func (e *engine) followChat(ctx context.Context, r Run, s stepStart, chat string, continued bool) {
	id, m := r.ID, s.member
	kind := r.Steps[m].Kind
	complete := func(fn func(Run, int, policy, int64) Run) error { return e.completeStep(id, s, fn) }
	var refused []string // hosts the agent's sandbox refused, over every turn of the wait
	for {
		res, err := e.host.WaitChat(ctx, chat)
		for _, h := range res.NetworkRefused {
			if !slices.Contains(refused, h) {
				refused = append(refused, h)
			}
		}
		if err != nil {
			if ctx.Err() == nil {
				o := failed(reasonClosed, "", false)
				o.note = networkNote(refused)
				_ = e.completeStep(id, s, o.applyTo)
			}
			return // Flint quits: the step is continued or interrupted at the next start
		}
		out := e.host.ChatOutput(chat, outputLines)
		o := chatOutcome(kind, res, out)
		if continued && res.State == agenttask.Failed && o.limit == "" {
			o.reason = reasonNotContinued + o.reason
		}
		// A turn that ended without its result line is asked to finish
		// first (nudge), and the next turn is waited for.
		if cur, ok := e.get(id); ok && cur.live(s) && e.nudge(ctx, cur, m, chat, o, complete) {
			continue
		}
		o, release := e.withArtifacts(ctx, r, m, o)
		o.note = networkNote(refused)
		_ = e.completeStep(id, s, o.applyTo)
		release()
		return
	}
}

// withArtifacts checks the files step m must leave when o would pass it:
// a file that is missing fails a script like a non-zero exit (with rework),
// and an agent step waits for the user, its feedback saying what is
// missing.
// release ends the reservation of the copies' bytes: call it once the
// step's end is recorded (completeStep).
func (e *engine) withArtifacts(ctx context.Context, r Run, m int, o outcome) (_ outcome, release func()) {
	if !o.pass || len(r.Steps[m].Artifacts) == 0 {
		return o, func() {}
	}
	kept, release, err := e.checkArtifacts(ctx, r, m)
	if err == nil {
		o.kept = kept
		return o, release
	}
	if r.Steps[m].Kind == KindScript {
		return failed(err.Error(), o.output, true), release
	}
	f := failed(err.Error(), o.output, false)
	f.feedback = "The step ended without the files it must leave: " + err.Error() + "."
	return f, release
}

// dropChat stops a chat that was opened for a step start the run no longer
// waits for (it was stopped meanwhile), so no agent works for nothing.
func (e *engine) dropChat(id string, s stepStart, chat string) {
	if chat != "" && !e.alive(id, s) {
		_ = e.host.StopChat(chat)
	}
}

// takeScript takes a script step: the run configuration runs in the task's
// worktree (read from the checkout, never the worktree), in the sandbox when
// workflows.sandbox is on, and its exit code is the step's end.
func (e *engine) takeScript(ctx context.Context, r Run, s stepStart) {
	id := r.ID
	opts := e.scriptOptions()
	codeRan, wrote := e.watchCode(ctx, r, s.member), e.watchFiles(ctx, r, s.member)
	res, err := e.host.RunConfiguration(ctx, r.workTask(s.member), r.Steps[s.member].Run, opts)
	if len(res.Changed) > 0 && e.alive(id, s) {
		// The script planted what a later step would run (an agent's
		// settings or hooks, its instructions, the .git file): nothing
		// more runs in this worktree, not even a rework, nor the steps
		// that run next to it (stop cancels them and ends their chats).
		_ = e.stop(id, changedReason(res.Changed))
		return
	}
	if ctx.Err() != nil {
		return // stopped (Stop decides) or Flint quits (interrupted at the next start)
	}
	o := scriptOutcome(res)
	o.hint = sandboxHint(opts.Sandbox, res)
	if err != nil {
		o = failed(err.Error(), res.Output, false)
	}
	out, releaseOut := e.keepOutput(r, s.member, r.Records[s.member].Attempts, res.Log, res.LogCut)
	defer releaseOut()
	o, release := e.withArtifacts(ctx, r, s.member, o)
	o.script, o.out = true, out
	if o.pass {
		o.kept, o.code = wrote(o.kept), codeRan()
	}
	if err == nil && !res.Stopped && res.Error == "" && res.Code != 0 {
		o.failures = scriptFailures(res.Log, res.Output)
	}
	var rec *Record
	err = e.completeStep(id, s, func(r Run, m int, p policy, now int64) Run {
		if res.ID != "" {
			r = r.withRunTab(m, res.ID)
		}
		r = o.applyTo(r, m, p, now)
		rec = &r.Records[m]
		return r
	})
	if err != nil {
		rec = nil
	}
	e.dropUnlisted(r, s.member, out, rec)
	release()
}

// maxChangedNamed bounds the paths changedReason names.
const maxChangedNamed = 5

// changedReason is why a run stopped after its script changed what later
// steps run or read.
func changedReason(paths []string) string {
	named := paths
	if len(named) > maxChangedNamed {
		named = append(slices.Clone(named[:maxChangedNamed]), fmt.Sprintf("and %d more", len(paths)-maxChangedNamed))
	}
	return fmt.Sprintf("the script changed %s, which later steps would run: the run stopped", strings.Join(named, ", "))
}

// scriptOptions are how what a step runs is run now.
func (e *engine) scriptOptions() feature.RunOptions {
	opts := scriptOptions(Section.Get(e.host.Settings()), userHome())
	if sup := e.host.ScriptSandbox(); opts.Sandbox != nil && !sup.Available && sup.Unconfined {
		opts.Sandbox, opts.Unconfined = nil, true // Windows, allowed: no sandbox to give
	}
	return opts
}

// scriptOptions are how a script step runs under the settings s: in the
// sandbox, with its network, Unix sockets, terminals and the user's folders
// (~ expanded with home),
// when workflows.sandbox is on.
func scriptOptions(s Settings, home string) feature.RunOptions {
	if s.Sandbox != SandboxOn {
		return feature.RunOptions{}
	}
	writable := make([]string, len(s.SandboxWritable))
	for i, dir := range s.SandboxWritable {
		writable[i] = expandHome(dir, home)
	}
	return feature.RunOptions{Sandbox: &feature.Sandbox{
		Network: string(s.SandboxNetwork), LocalSockets: s.SandboxLocalSockets, Terminals: s.SandboxTerminals, Writable: writable,
	}}
}

// networkNote is the step's log line for the hosts its agent's sandbox
// refused: the hint names the setting, and is not sent to the agent (changing
// the sandbox is the user's decision).
func networkNote(hosts []string) string {
	if len(hosts) == 0 {
		return ""
	}
	return textsafe.Plain("The sandbox refused the agent's connections to " + strings.Join(hosts, ", ") +
		": add the hosts this step needs to agentTasks.sandboxAllowedHosts (Settings ▸ Agents ▸ Agent tasks).")
}
