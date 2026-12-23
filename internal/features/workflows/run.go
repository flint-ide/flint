package workflows

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"flint/internal/agenttask"
	"flint/internal/textsafe"
)

// Run states.
const (
	// StateRunning: the current step is being taken (or is about to be).
	StateRunning = "running"
	// StateWaiting: a gate waits for the user.
	StateWaiting = "waiting"
	// StateFailed: a step failed and nothing sends the work back by itself.
	StateFailed = "failed"
	// StatePaused: the user paused the run; the next step has not started.
	StatePaused = "paused"
	// StateDone and StateStopped: the run is over.
	StateDone    = "done"
	StateStopped = "stopped"
)

// Step record states.
const (
	StepPending = "pending"
	StepRunning = "running"
	StepDone    = "done"
	StepFailed  = "failed"
)

// Bounds of a run.
const (
	// MaxOutput bounds the output a record keeps (its end), in bytes.
	MaxOutput = 4096
	// MaxNote bounds the note of a send-back, in characters.
	MaxNote = 4000
	// MaxLog bounds a run's log; the oldest entries are dropped.
	MaxLog = 200
	// maxRunTitle bounds a run's title, in characters.
	maxRunTitle = 80
	// resultLines is how many of the last non-empty lines ParseResult reads.
	resultLines = 20
)

// Record is what happened to one step of a run.
type Record struct {
	State string `json:"state"`
	// Attempts is how many times the step was started.
	Attempts int `json:"attempts,omitempty"`
	// Chat is the chat id of an agent or review step's latest attempt.
	Chat string `json:"chat,omitempty"`
	// RunTab is the run id of a script step's latest attempt.
	RunTab string `json:"runTab,omitempty"`
	// Output is the end of what the step said or printed (MaxOutput bytes).
	Output string `json:"output,omitempty"`
	// Skipped: the step was passed with "Continue anyway".
	Skipped bool `json:"skipped,omitempty"`
	// Seen is the engine's note that the first step's task was seen working.
	Seen bool `json:"seen,omitempty"`
	// Agent is who takes the step instead of its own agent (a fallback
	// after a usage limit, Fallback); cleared when the step passes or the
	// user sends the work back.
	Agent string `json:"agent,omitempty"`
	// Holds counts the holds of the step (Held) since it last passed.
	Holds int `json:"holds,omitempty"`
	// Nudges counts how many times Flint asked this attempt's chat to
	// finish after a turn without a result line (Nudged).
	Nudges int `json:"nudges,omitempty"`
	// Exec is the run's Exec of this step's start, for a step of a parallel
	// group (0 for a step outside one: Run.Exec says which start is live).
	Exec int `json:"exec,omitempty"`
	// NotRun: the step's condition did not hold; it is done, with the
	// reason as its output.
	NotRun bool `json:"notRun,omitempty"`
	// Reason and Rework are why a step of a parallel group failed and
	// whether that failure may send the work back; Limit is the kind of
	// limit that stopped it, until the group settles. Unused outside a
	// group (Run.Error and Run.Hold say it there).
	Reason string `json:"reason,omitempty"`
	Rework bool   `json:"rework,omitempty"`
	Limit  string `json:"limit,omitempty"`
	// Artifacts are the files the step's latest attempt left (artifacts.go).
	Artifacts []Artifact `json:"artifacts,omitempty"`
	// Failures is what Flint recognised as failing in the output of the
	// step's latest attempt (failureText, MaxFailures bytes); "" when it
	// passed or nothing was recognised.
	Failures string `json:"failures,omitempty"`
	// Outputs are the attempts of a script step whose whole output is kept
	// (output.go), oldest first, at most maxStepOutputs.
	Outputs []OutputFile `json:"outputs,omitempty"`
	// Evidence is what an agent step's latest attempt said about the run's
	// criteria (evidence.go); Code the code a script step's ran on
	// (codestate.go).
	Evidence []Evidence `json:"evidence,omitempty"`
	Code     *CodeState `json:"code,omitempty"`
	// Checks are what Flint's checks at a gate gave, since the run last
	// reached it (gatecheck.go).
	Checks []CheckResult `json:"checks,omitempty"`
	// Restarts counts how many times this attempt's chat was continued
	// after Flint restarted (Continuing); a new attempt starts at 0.
	Restarts int `json:"restarts,omitempty"`
	// Model is the model the step's latest attempt was asked to run on ("" =
	// its agent's own) and ModelFrom the layer that chose it (agent.From*).
	Model     string `json:"model,omitempty"`
	ModelFrom string `json:"modelFrom,omitempty"`
	// SentBack counts how many times work was sent back to this step, by
	// the user (SendBack) or automatically (Failed, a group settling). It
	// is never reset. A retry of a failed step is not a send-back.
	SentBack int `json:"sentBack,omitempty"`
	// Duration is the seconds this step spent running, summed over its
	// attempts, and Started the unix second the running attempt began (0
	// while none runs). A run stored before they existed reads as 0: no
	// duration is known, which is not the same as instant.
	Duration int64 `json:"duration,omitempty"`
	Started  int64 `json:"started,omitempty"`
}

// ended closes the running attempt at now, adding its time to Duration.
// Called when the attempt passes, fails or is stopped; times are whole seconds.
func (rec *Record) ended(now int64) {
	if rec.Started > 0 {
		// At least a second: 0 must keep meaning "not recorded" (a run
		// stored before durations existed), never "instant".
		rec.Duration += max(now-rec.Started, 1)
	}
	rec.Started = 0
}

// StepChat is a chat a step opened, for the run's cost: every attempt of a
// step adds one.
type StepChat struct {
	Step  string `json:"step"`
	Chat  string `json:"chat"`
	Model string `json:"model,omitempty"`
}

// MaxChats bounds Run.Chats; the oldest are dropped past it (ChatsCut).
const MaxChats = 200

// Hold says why a run is paused by a limit rather than by the user: Flint's
// usage budget ("budget") or the agent's own usage limit ("limit").
type Hold struct {
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
	// Until is when the run resumes by itself (unix seconds; 0: it waits
	// for the user).
	Until int64 `json:"until,omitempty"`
	// Count is how many times the step was held since it last passed.
	Count int `json:"count,omitempty"`
}

// LogEntry is one line of a run's log.
type LogEntry struct {
	At   int64  `json:"at"`
	Step string `json:"step,omitempty"`
	Text string `json:"text"`
}

// Run is one taking of a workflow. It is a value: every transition returns a
// new Run and leaves the receiver (and the slices it holds) untouched. Steps
// is never modified at all, so copies share it.
type Run struct {
	ID          string `json:"id"`
	Workflow    string `json:"workflow"`
	Title       string `json:"title"`
	Description string `json:"description"` // the task text the user wrote
	// Criteria are the acceptance criteria in Description as the run
	// started (criteria.go); CriteriaCut counts those past MaxCriteria.
	Criteria    []string `json:"criteria,omitempty"`
	CriteriaCut int      `json:"criteriaCut,omitempty"`
	// Task is the agent task id; Dir the checkout the run was started from;
	// Agent the run's default agent.
	Task  string `json:"task"`
	Dir   string `json:"dir"`
	Agent string `json:"agent"`
	// Repos are the repositories of a run across several, the first the
	// joint group's lead (Task and Dir are its task and checkout); empty
	// for a run in one repository (runrepos.go).
	Repos []RunRepo `json:"repos,omitempty"`
	// Steps is the frozen, resolved copy of the workflow's steps.
	Steps []Step `json:"steps"`
	// Records has one entry per step.
	Records []Record `json:"records"`
	State   string   `json:"state"`
	// Error says why State is failed.
	Error string `json:"error,omitempty"`
	// Current is the index of the current step (len(Steps) when done).
	Current int `json:"current"`
	// Paused: a pause was requested; the run holds before the next step.
	Paused bool `json:"paused,omitempty"`
	// Feedback is a note for the current step's agent (from a failed check or
	// a send-back); cleared when that step passes.
	Feedback string `json:"feedback,omitempty"`
	// Hold is set while the run is paused by a limit (Held). It is never
	// changed in place: a transition sets a new one or nil.
	Hold *Hold `json:"hold,omitempty"`
	// Exec is bumped every time a step is started, so the completion of an
	// earlier start is recognised as stale and ignored.
	Exec int        `json:"exec"`
	Log  []LogEntry `json:"log,omitempty"`
	// Created and Updated are unix seconds.
	Created int64 `json:"created"`
	Updated int64 `json:"updated"`
	// Chats lists every chat the steps opened, attempts included (a
	// send-back resets records, not this list); ChatsCut: the oldest were
	// dropped past MaxChats, so a step's cost is partial.
	Chats    []StepChat `json:"chats,omitempty"`
	ChatsCut bool       `json:"chatsCut,omitempty"`
	// Origin is an opaque note of who started the run ("" the user,
	// "schedule:<name>", "item:<...>", "agent").
	Origin string `json:"origin,omitempty"`
}

// NewRun makes a running run at its first step. The title is the first line
// of the description (80 characters at most), or the workflow's name when the
// description is empty.
func NewRun(id, workflow string, steps []Step, description, agent, dir string, now int64) Run {
	r := Run{
		ID: id, Workflow: workflow, Description: description, Agent: agent, Dir: dir,
		Title:   runTitle(description, workflow),
		Steps:   slices.Clone(steps),
		Records: make([]Record, len(steps)),
		State:   StateRunning,
		Created: now, Updated: now,
	}
	r.Criteria, r.CriteriaCut = parseCriteria(description)
	for i := range r.Records {
		r.Records[i].State = StepPending
	}
	if len(steps) == 0 {
		r.State = StateDone
	}
	return r.logged(now, -1, "Run started")
}

func runTitle(description, fallback string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(description), "\n")
	line = strings.TrimSpace(line)
	if line == "" {
		return fallback
	}
	if utf8.RuneCountInString(line) > maxRunTitle {
		line = string([]rune(line)[:maxRunTitle-1]) + "…"
	}
	return line
}

// Over reports whether the run is done or stopped.
func (r Run) Over() bool { return r.State == StateDone || r.State == StateStopped }

// NeedsUser reports whether the run waits for the user: at a gate, or after a
// failure.
func (r Run) NeedsUser() bool { return r.State == StateWaiting || r.State == StateFailed }

// Next is the step the engine must start now: only while the run is running
// and its current step is pending.
func (r Run) Next() (Step, bool) {
	if r.grouped() {
		return r.nextMember()
	}
	if r.State != StateRunning || r.Current >= len(r.Steps) || r.Records[r.Current].State != StepPending {
		return Step{}, false
	}
	return r.Steps[r.Current], true
}

// ---- helpers (all work on a run that is already a private copy) ----

// clone copies what a transition changes.
func (r Run) clone() Run {
	r.Records = slices.Clone(r.Records) // a record's Artifacts and Outputs are never changed in place
	r.Log = slices.Clone(r.Log)
	return r
}

// logged adds a log line about step i (-1: none) and stamps the run.
func (r Run) logged(now int64, i int, text string) Run {
	e := LogEntry{At: now, Text: text}
	if i >= 0 && i < len(r.Steps) {
		e.Step = r.Steps[i].ID
	}
	r.Log = append(r.Log, e)
	if len(r.Log) > MaxLog {
		r.Log = slices.Clone(r.Log[len(r.Log)-MaxLog:])
	}
	r.Updated = now
	return r
}

func (r Run) title(i int) string {
	if i >= 0 && i < len(r.Steps) {
		return r.Steps[i].Title
	}
	return ""
}

// stepTitle is the title of the step with this id.
func (r Run) stepTitle(id string) string {
	return r.title(slices.IndexFunc(r.Steps, func(s Step) bool { return s.ID == id }))
}

// valid reports whether Current points at a step.
func (r Run) valid() bool { return r.Current >= 0 && r.Current < len(r.Steps) }

// advance moves past the current step, which is already marked.
func (r Run) advance(now int64) Run {
	r.Feedback, r.Hold = "", nil
	r.Current++
	switch {
	case r.Current >= len(r.Steps):
		r.State, r.Paused = StateDone, false
		return r.logged(now, -1, "Run done")
	case r.Paused:
		r.State = StatePaused
		return r.logged(now, r.Current, "Paused before "+r.title(r.Current))
	}
	r.State = StateRunning
	return r
}

// resetFrom sets the records from index from to the end back to pending
// (their attempts are kept) and makes from the current step.
func (r Run) resetFrom(from int) Run {
	for i := from; i < len(r.Records); i++ {
		r.Records[i].State = StepPending
		r.Records[i].Skipped = false
		r.Records[i].Seen = false
		r.Records[i].NotRun = false
		r.Records[i].Reason, r.Records[i].Rework, r.Records[i].Limit = "", false, ""
		r.Records[i].Started = 0
	}
	r.Hold = nil
	r.Current = from
	return r
}

func tailBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[len(s)-max:]
	for len(s) > 0 && !utf8.RuneStart(s[0]) {
		s = s[1:]
	}
	return s
}

// ---- transitions ----

// Started marks the current step as started: its record is running, Attempts
// and Exec go up and what its earlier attempt left (chat, run tab, output) is
// cleared. A gate is not started: the run waits (StateWaiting) with the
// record still pending, Attempts and Exec unchanged, and Approve (or
// SendBack, Stop) goes on from there.
func (r Run) Started(now int64) Run {
	if !r.valid() {
		return r
	}
	r = r.clone()
	if r.Steps[r.Current].Kind == KindGate {
		r.State = StateWaiting
		r.Records[r.Current].Checks = nil
		return r.logged(now, r.Current, "Waiting for your approval: "+r.title(r.Current))
	}
	if r.grouped() {
		return r.startGroup(now)
	}
	old := r.Records[r.Current]
	r.Records[r.Current] = Record{State: StepRunning, Attempts: old.Attempts + 1, Agent: old.Agent, Holds: old.Holds, Outputs: old.Outputs,
		SentBack: old.SentBack, Duration: old.Duration, Started: now}
	r.Exec++
	return r.logged(now, r.Current, fmt.Sprintf("Started %s (attempt %d)", r.title(r.Current), r.Records[r.Current].Attempts))
}

// WithChat records the chat of the current step's attempt.
func (r Run) WithChat(chat string) Run {
	if !r.valid() {
		return r
	}
	r = r.clone()
	r.Records[r.Current].Chat = chat
	return r.addChat(r.Current, chat)
}

// WithModel records the model the current step's attempt was asked to run on.
func (r Run) WithModel(model, from string) Run {
	if !r.valid() {
		return r
	}
	return r.withModel(r.Current, model, from)
}

// withModel records the model step m's attempt was asked to run on.
func (r Run) withModel(m int, model, from string) Run {
	r = r.clone()
	r.Records[m].Model, r.Records[m].ModelFrom = model, from
	return r
}

// addChat remembers that step m opened chat (once), with the model it asked
// for; the list is bounded.
func (r Run) addChat(m int, chat string) Run {
	if chat == "" || slices.ContainsFunc(r.Chats, func(c StepChat) bool { return c.Chat == chat }) {
		return r
	}
	chats := append(slices.Clone(r.Chats), StepChat{Step: r.Steps[m].ID, Chat: chat, Model: r.Records[m].Model})
	if len(chats) > MaxChats {
		chats, r.ChatsCut = chats[len(chats)-MaxChats:], true
	}
	r.Chats = chats
	return r
}

// WithRunTab records the run tab of the current step's attempt.
func (r Run) WithRunTab(id string) Run {
	if !r.valid() {
		return r
	}
	r = r.clone()
	r.Records[r.Current].RunTab = id
	return r
}

// Nudged records that Flint asked step m's chat, whose turn ended without a
// result line, to finish: the nth of at most max times.
func (r Run) Nudged(m, max int, now int64) Run {
	if m < 0 || m >= len(r.Records) {
		return r
	}
	r = r.clone()
	r.Records[m].Nudges++
	return r.logged(now, m, fmt.Sprintf("%s ended its turn without a result line: Flint asked it to finish (%d of %d)",
		r.title(m), r.Records[m].Nudges, max))
}

// WithSeen records that the first step's task was seen working.
func (r Run) WithSeen() Run {
	if !r.valid() {
		return r
	}
	r = r.clone()
	r.Records[r.Current].Seen = true
	return r
}

// Passed marks the current step done, keeping the end of output, and goes on:
// to done after the last step, to paused when a pause was requested, else to
// the next step (pending, for Next).
func (r Run) Passed(output string, now int64) Run {
	if !r.valid() {
		return r
	}
	r = r.clone()
	r.Records[r.Current].State = StepDone
	r.Records[r.Current].ended(now)
	r.Records[r.Current].Output = tailBytes(output, MaxOutput)
	r.Records[r.Current].Agent, r.Records[r.Current].Holds = "", 0
	if r.Steps[r.Current].Kind == KindAgent { // never what a script printed
		r.Records[r.Current].Evidence = parseEvidence(output, len(r.Criteria))
	}
	r = r.logged(now, r.Current, "Passed: "+r.title(r.Current))
	return r.advance(now)
}

// Failed marks the current step failed. With rework, an on-fail step and
// attempts left (the failing record's Attempts below maxAttempts) the work
// goes back to the on-fail step by itself: it and everything after it is
// pending again and Feedback tells that agent which step failed, why and what
// it printed. Otherwise the run is failed with reason as its Error.
func (r Run) Failed(reason, output string, rework bool, maxAttempts int, now int64) Run {
	if !r.valid() {
		return r
	}
	r = r.clone()
	r.Records[r.Current].State = StepFailed
	r.Records[r.Current].ended(now)
	r.Records[r.Current].Output = tailBytes(output, MaxOutput)
	step, attempts := r.Steps[r.Current], r.Records[r.Current].Attempts
	r = r.logged(now, r.Current, fmt.Sprintf("Failed: %s: %s", step.Title, reason))
	if rework && step.OnFail != "" && attempts < maxAttempts {
		if j := slices.IndexFunc(r.Steps[:r.Current], func(s Step) bool { return s.ID == step.OnFail }); j >= 0 {
			fb := r.failureFeedback(r.Current, reason, maxStoredLogText)
			r = r.resetFrom(j)
			r.Records[j].SentBack++
			// The feedback goes into a prompt: what a script printed or a
			// reviewer wrote must not hide or break lines there.
			r.Feedback, r.Error = textsafe.Plain(fb), ""
			r.State = StateRunning
			if r.Paused {
				r.State = StatePaused
			}
			return r.logged(now, j, "Sent back to "+r.title(j)+" automatically")
		}
	}
	r.State, r.Error = StateFailed, reason
	return r
}

// approvedLog starts the log line of a gate the user approved.
const approvedLog = "Approved: "

// Approve passes the gate the run waits at.
func (r Run) Approve(now int64) (Run, error) {
	if r.State != StateWaiting || !r.valid() || r.Steps[r.Current].Kind != KindGate {
		return r, errors.New("the run is not waiting for approval")
	}
	r = r.clone()
	r.Records[r.Current].State = StepDone
	r = r.logged(now, r.Current, approvedLog+r.title(r.Current))
	return r.advance(now), nil
}

// SendBack takes the steps from stepID (an id, or a title) on again, with
// note for its agent. It is allowed while the run waits, failed or paused,
// and only to the current step or an earlier one.
func (r Run) SendBack(stepID, note string, now int64) (Run, error) {
	if r.State != StateWaiting && r.State != StateFailed && r.State != StatePaused {
		return r, errors.New("a run can be sent back only while it waits, has failed or is paused")
	}
	target := slices.IndexFunc(r.Steps, func(s Step) bool { return s.ID == stepID })
	if target < 0 {
		id := agenttask.Slug(stepID)
		target = slices.IndexFunc(r.Steps, func(s Step) bool { return s.ID == id })
	}
	if target >= 0 {
		target, _ = r.group(target) // a group is taken again from its first step
	}
	switch {
	case target < 0:
		return r, fmt.Errorf("the run has no step %q", stepID)
	case target > r.Current:
		return r, fmt.Errorf("the step %q has not been reached: send back to the current step or an earlier one", r.Steps[target].Title)
	}
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > MaxNote {
		return r, fmt.Errorf("the note is longer than %d characters", MaxNote)
	}
	if c, bad := textsafe.HiddenRune(note); bad {
		return r, fmt.Errorf("the note contains %s", textsafe.RuneKind(c))
	}
	r = r.sentBack(target, note, "Sent back to "+r.title(target), now)
	r.Records[target].SentBack++ // Retry also uses sentBack, but is no send-back
	for i := target; i < len(r.Records); i++ {
		r.Records[i].Agent = "" // the user chose: each step's own agent again
	}
	return r, nil
}

// sentBack is SendBack without its checks.
func (r Run) sentBack(target int, feedback, log string, now int64) Run {
	r = r.clone().resetFrom(target)
	r.State, r.Paused, r.Error, r.Feedback = StateRunning, false, "", feedback
	return r.logged(now, target, log)
}

// Retry takes the failed step again, keeping the feedback it had.
func (r Run) Retry(now int64) (Run, error) {
	if r.State != StateFailed || !r.valid() {
		return r, errors.New("the run has not failed")
	}
	if r.grouped() {
		return r.retryGroup(now), nil
	}
	return r.sentBack(r.Current, r.Feedback, "Taking "+r.title(r.Current)+" again", now), nil
}

// Recheckable reports whether Rechecked applies: the run has failed at an
// agent or review step that has a chat.
func (r Run) Recheckable() bool {
	if r.State != StateFailed || !r.valid() {
		return false
	}
	if r.grouped() {
		return len(r.recheckMembers()) > 0
	}
	k := r.Steps[r.Current].Kind
	return (k == KindAgent || k == KindReview) && r.Records[r.Current].Chat != ""
}

// Rechecked is "Check again": output is the end of the failed step's chat as
// it reads now (the user answered the agent there), and its result line is
// judged as when the turn first ended (Decide). DONE or PASS passes the step
// (it is not marked continued) and the run goes on; a reviewer's FAIL fails
// as usual, with rework; BLOCKED or no result line leaves the run failed with
// the same reason. Attempts are not counted.
func (r Run) Rechecked(output string, maxAttempts int, now int64) (Run, error) {
	if !r.Recheckable() || r.grouped() {
		return r, errors.New("only a run that failed at an agent or review step with a chat can be checked again")
	}
	step := r.Steps[r.Current]
	word, _ := ParseResult(output)
	v := Decide(step.Kind, word)
	r = r.clone()
	switch {
	case v.Pass:
		r.Error, r.Paused = "", false
		r = r.logged(now, r.Current, "Checked again: "+step.Title+" ends with RESULT: "+word)
		return r.Passed(output, now), nil
	case v.Rework:
		r.Error = ""
		return r.logged(now, r.Current, "Checked again: "+step.Title+" ends with RESULT: "+word).
			Failed(v.Reason, output, true, maxAttempts, now), nil
	}
	r.State, r.Error = StateFailed, v.Reason
	r.Records[r.Current].Output = tailBytes(output, MaxOutput)
	return r.logged(now, r.Current, "Checked again: "+v.Reason), nil
}

// Skip passes the failed step ("Continue anyway") and goes on.
func (r Run) Skip(now int64) (Run, error) {
	if r.State != StateFailed || !r.valid() {
		return r, errors.New("the run has not failed")
	}
	if r.grouped() {
		return r.skipGroup(now), nil
	}
	r = r.clone()
	// A pause asked for before the failure is over: the run goes on.
	r.Error, r.Paused = "", false
	r.Records[r.Current].State = StepDone
	r.Records[r.Current].Skipped = true
	r = r.logged(now, r.Current, "Continued anyway past "+r.title(r.Current))
	return r.advance(now), nil
}

// Pause holds the run before its next step. While a step runs, the run stays
// running with Paused set; when no step runs (the next one is pending), it is
// paused at once.
func (r Run) Pause(now int64) (Run, error) {
	switch {
	case r.State == StatePaused || (r.State == StateRunning && r.Paused):
		return r, errors.New("the run is already paused")
	case r.State != StateRunning:
		return r, errors.New("only a running run can be paused")
	}
	r = r.clone()
	r.Paused = true
	if r.valid() && (r.grouped() && !r.groupRunning() || !r.grouped() && r.Records[r.Current].State == StepPending) {
		r.State = StatePaused
		return r.logged(now, r.Current, "Paused"), nil
	}
	return r.logged(now, r.Current, "Pause requested: the run pauses before the next step"), nil
}

// Resume lets a paused run go on.
func (r Run) Resume(now int64) (Run, error) {
	switch {
	case r.State == StateFailed:
		return r, errors.New("the run has failed: take the step again or continue past it instead")
	case !r.Paused:
		return r, errors.New("the run is not paused")
	}
	r = r.clone()
	r.Paused, r.Hold = false, nil
	if r.State == StatePaused {
		r.State = StateRunning
	}
	return r.logged(now, r.Current, "Resumed"), nil
}

// Stop ends the run; a step that was running is failed. reason is logged.
func (r Run) Stop(reason string, now int64) (Run, error) {
	if r.Over() {
		return r, errors.New("the run is already over")
	}
	r = r.clone()
	if r.valid() {
		lo, hi := r.group(r.Current)
		for i := lo; i < hi; i++ {
			if r.Records[i].State == StepRunning {
				r.Records[i].State = StepFailed
				r.Records[i].ended(now)
			}
		}
	}
	r.State, r.Paused, r.Hold = StateStopped, false, nil
	text := "Stopped"
	if reason = strings.TrimSpace(reason); reason != "" {
		text += ": " + reason
	}
	return r.logged(now, r.Current, text), nil
}

// interruptedText is why a step that was running when Flint quit failed.
const interruptedText = "Flint quit while this step was running: Retry takes it again"

// Interrupted is for the start of the app: a step that was running when
// Flint quit has failed, and Retry takes it again. Other runs are unchanged.
func (r Run) Interrupted(now int64) Run {
	return r.interrupted(interruptedText, now)
}

// interrupted is Interrupted with the reason the step failed for.
func (r Run) interrupted(reason string, now int64) Run {
	if r.grouped() && !r.Over() {
		return r.interruptedGroup(now)
	}
	if !r.valid() || r.Records[r.Current].State != StepRunning || r.Over() {
		return r
	}
	r = r.clone()
	r.Records[r.Current].State = StepFailed
	r.Records[r.Current].Started = 0 // no time added: how long Flint was down is unknown
	r.State = StateFailed
	r.Error = reason
	return r.logged(now, r.Current, r.Error)
}

// maxRestarts bounds how many times one attempt's chat is continued after
// a restart: a step that brings Flint down, or a crash loop, does not loop
// for ever. A protection, not a preference.
const maxRestarts = 3

// maxContinueReason bounds the host's reason in ContinueFailed (bytes).
const maxContinueReason = 500

// The reasons a step that was running when Flint quit is not continued
// (Continuable), and the log lines of one that is.
var (
	reasonPauseAsked  = "Flint quit while this step was running (you had asked to pause, so its chat was not continued): Retry takes it again"
	reasonRestarts    = fmt.Sprintf("Flint restarted %d times during this step: Retry takes it again", maxRestarts)
	continuingText    = "Flint restarted while this step was running: continuing its chat"
	continuedText     = "Continued the step's chat after the restart"
	continueFailedFmt = "Could not continue the step's chat after the restart (%s): Retry takes it again"
)

// Continuable reports whether the step that was running when Flint quit
// may be continued in its own chat (Continuing): the run is running
// without a pause asked for, its current step (outside a parallel group)
// is an agent or review step that is running with a chat, and that
// attempt's chat was continued fewer than maxRestarts times. Otherwise
// reason is why the step fails instead ("" when the run has no running
// step, or the step gets Interrupted's own text: a script, a group, a
// first step its task still follows). The setting is the engine's.
func (r Run) Continuable() (ok bool, reason string) {
	if r.State != StateRunning || !r.valid() || r.grouped() {
		return false, ""
	}
	rec := r.Records[r.Current]
	if rec.State != StepRunning {
		return false, ""
	}
	if k := r.Steps[r.Current].Kind; k != KindAgent && k != KindReview {
		return false, ""
	}
	switch {
	case r.Paused:
		return false, reasonPauseAsked
	case rec.Chat == "":
		return false, ""
	case rec.Restarts >= maxRestarts:
		return false, reasonRestarts
	}
	return true, ""
}

// Continuing is for the start of the app: the running current step is
// continued in its own chat. Its record stays running with the same
// Attempts; Restarts and Exec go up (a new execution of the same attempt,
// so a stale completion of the old one cannot apply, and a first step is
// followed by its chat rather than by its task, byTask).
func (r Run) Continuing(now int64) Run {
	if !r.valid() {
		return r
	}
	r = r.clone()
	r.Records[r.Current].Restarts++
	r.Records[r.Current].Started = now // the time before the restart is not known
	r.Exec++
	return r.logged(now, r.Current, continuingText)
}

// ContinueFailed fails the step whose chat could not be continued after a
// restart, with reason; Attempts are unchanged and Retry takes it again.
func (r Run) ContinueFailed(reason string, now int64) Run {
	if !r.valid() || r.Over() || r.Records[r.Current].State != StepRunning {
		return r
	}
	reason = cut(textsafe.Plain(oneLine(reason)), maxContinueReason)
	return r.interrupted(fmt.Sprintf(continueFailedFmt, reason), now)
}

// StepAgent is who takes the current step: its override (Record.Agent),
// else the step's agent, else the run's.
func (r Run) StepAgent() string { return r.memberAgent(r.Current) }

// memberAgent is who takes step i: its override, else its agent, else the
// run's.
func (r Run) memberAgent(i int) string {
	if i < 0 || i >= len(r.Steps) {
		return r.Agent
	}
	return cmp.Or(r.Records[i].Agent, r.Steps[i].Agent, r.Agent)
}

// unstarted puts the running current step back to pending, undoing the
// count of its start: a start a limit refused is not an attempt.
func (r Run) unstarted() Run {
	rec := &r.Records[r.Current]
	if rec.State == StepRunning && rec.Attempts > 0 {
		rec.Attempts--
	}
	rec.State = StepPending
	rec.Started = 0 // a refused start adds no time
	return r
}

// Held pauses the run because a limit stopped its current step: Flint's
// usage budget (LimitBudget) or the agent's usage limit (LimitAgent). The
// step goes back to pending without counting the start, nothing is sent
// back, and Resume takes the step again. until is when the engine resumes
// it by itself (0: the user does).
func (r Run) Held(kind, reason string, until, now int64) Run {
	if !r.valid() || r.Over() {
		return r
	}
	r = r.clone().unstarted()
	r.Records[r.Current].Holds++
	r.Hold = &Hold{Kind: kind, Reason: tailBytes(strings.TrimSpace(reason), MaxNote), Until: until, Count: r.Records[r.Current].Holds}
	r.State, r.Paused, r.Error = StatePaused, true, ""
	text := "Paused: Flint's usage budget is spent"
	if kind != LimitBudget {
		text = fmt.Sprintf("Paused: the agent %q reached its usage limit", r.StepAgent())
	}
	return r.logged(now, r.Current, text)
}

// Fallback takes the current step again at once with agent, because the
// agent that took it reached its usage limit: the start is not counted and
// the record keeps agent as its override.
func (r Run) Fallback(agent string, now int64) Run {
	if !r.valid() || r.Over() {
		return r
	}
	before := r.StepAgent()
	r = r.clone().unstarted()
	r.Records[r.Current].Agent = agent
	r.State, r.Error = StateRunning, ""
	if r.Paused {
		r.State = StatePaused
	}
	return r.logged(now, r.Current, fmt.Sprintf("%s reached its usage limit: %s takes the step", before, agent))
}

var resultLine = regexp.MustCompile(`(?i)^RESULT:\s*(DONE|BLOCKED|PASS|FAIL)$`)

// ParseResult finds the verdict an agent ended with: the last of the final
// 20 non-empty lines that, without surrounding spaces, '*' and '`', reads
// "RESULT: DONE", "BLOCKED", "PASS" or "FAIL" (any case). It returns the word
// in upper case.
func ParseResult(output string) (string, bool) {
	_, word := resultAt(outputLinesOf(output))
	return word, word != ""
}

// resultAt is the index of the result line among lines and its word (-1 and
// "" when there is none).
func resultAt(lines []string) (int, string) {
	seen := 0
	for i := len(lines) - 1; i >= 0 && seen < resultLines; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		seen++
		if m := resultLine.FindStringSubmatch(strings.Trim(line, "*` \t")); m != nil {
			return i, strings.ToUpper(m[1])
		}
	}
	return -1, ""
}

// outputLinesOf splits what a chat printed into its lines.
func outputLinesOf(output string) []string {
	return strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n")
}
