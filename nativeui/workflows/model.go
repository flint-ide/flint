package workflows

// The words and rules of the views (features/workflows/workflows.ts and
// stepLook.ts), on the Go service's own views.

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	fw "flint/internal/features/workflows"
	"flint/internal/usage"
	"flint/nativeui/workflows/cards"
)

// The bounds of the dialogs (MAX_TASK_BYTES, MAX_NOTE, MAX_NAME).
const (
	MaxTaskBytes = 8000
	MaxNote      = 4000
	MaxName      = 64
)

// WorkflowView is the diagram tab's kind (WORKFLOW_VIEW).
const WorkflowView = "workflow-view"

// RunTabID is the tab of a run (contrib:workflow-run:<id>).
func RunTabID(id string) string { return "contrib:" + cards.RunView + ":" + id }

// WorkflowTabID is the diagram tab of a workflow of a folder.
func WorkflowTabID(dir, name string) string {
	return "contrib:" + WorkflowView + ":" + dir + "\x00" + name
}

// WorkflowViewTitle is the diagram tab's title.
func WorkflowViewTitle(name string) string { return "Workflow: " + name }

// WorkflowGone is the diagram of a workflow no longer listed.
const WorkflowGone = "This workflow is not offered for the folder any more."

// ---- runs

// RunStateLabel and RunTone are a run's state in words and colour.
func RunStateLabel(r fw.RunView) string { return cards.RunStateText(r.State, r.Queued) }
func RunTone(r fw.RunView) cards.Tone   { return cards.RunStateTone(r.State, r.Queued) }

var months = []string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}

func dayNumber(t time.Time) int {
	y, m, d := t.Date()
	return int(time.Date(y, m, d, 12, 0, 0, 0, time.UTC).Unix() / 86400)
}

// FormatWhen is a unix time as local time: "15:40" today, "tomorrow
// 02:10", else "3 Feb 15:40".
func FormatWhen(unix int64, now time.Time) string {
	d := time.Unix(unix, 0).In(now.Location())
	clock := fmt.Sprintf("%02d:%02d", d.Hour(), d.Minute())
	switch dayNumber(d) - dayNumber(now) {
	case 0:
		return clock
	case 1:
		return "tomorrow " + clock
	}
	return fmt.Sprintf("%d %s %s", d.Day(), months[d.Month()-1], clock)
}

// CurrentStep is the step the run is at (nil when it is over).
func CurrentStep(r fw.RunView) *fw.StepView {
	if r.Current >= 0 && r.Current < len(r.Steps) {
		return &r.Steps[r.Current]
	}
	return nil
}

// StepAgent is who takes a step: the fallback agent, the step's own, else
// the run's.
func StepAgent(s fw.StepView, runAgent string) string {
	return firstNonEmpty(s.TakenBy, s.Agent, runAgent)
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

const maxReasonLine = 160

var spaces = regexp.MustCompile(`\s+`)

func oneLine(s string) string {
	line := strings.TrimSpace(spaces.ReplaceAllString(s, " "))
	if utf8.RuneCountInString(line) > maxReasonLine {
		return string([]rune(line)[:maxReasonLine-1]) + "…"
	}
	return line
}

// HoldText is the pause of a run by a limit as a sentence.
func HoldText(r fw.RunView, now time.Time) string {
	h := r.Hold
	if h == nil {
		return ""
	}
	who := "the agent"
	if s := CurrentStep(r); s != nil {
		who = firstNonEmpty(StepAgent(*s, r.Agent), who)
	}
	why := who + " reached its usage limit"
	if h.Kind == "budget" {
		why = firstNonEmpty(oneLine(h.Reason), "the usage budget is spent")
	}
	head := "Paused by a limit: " + why
	if h.Until > 0 {
		return head + " · resumes at " + FormatWhen(h.Until, now)
	}
	return head
}

// HoldDetail is what Go says about a limit that HoldText doesn't show.
func HoldDetail(h *fw.Hold) string {
	if h == nil {
		return ""
	}
	if h.Kind == "budget" && utf8.RuneCountInString(strings.TrimSpace(spaces.ReplaceAllString(h.Reason, " "))) <= maxReasonLine {
		return ""
	}
	return Capitalize(h.Reason)
}

// OriginText is who started a run ("" for the user).
func OriginText(origin string) string {
	switch {
	case origin == "agent":
		return "Started by an agent"
	case origin == "item":
		return "Started from a project item"
	case strings.HasPrefix(origin, "schedule:") && len(origin) > len("schedule:"):
		return "Started by the schedule " + origin[len("schedule:"):]
	}
	return ""
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// RunStatus is the one line a run shows under its title.
func RunStatus(r fw.RunView, now time.Time) string {
	line := statusLine(r, now)
	if r.Paused && r.State == "running" {
		return line + " · pauses after this step"
	}
	return line
}

func statusLine(r fw.RunView, now time.Time) string {
	s := CurrentStep(r)
	total := len(r.Steps)
	if r.Hold != nil {
		return HoldText(r, now)
	}
	switch r.State {
	case "done":
		return "All " + plural(total, "step", "steps") + " done"
	case "stopped":
		if s != nil {
			return fmt.Sprintf("Stopped at step %d of %d · %s", r.Current+1, total, s.Title)
		}
		return "Stopped"
	case "failed":
		if s != nil {
			return "Failed · " + s.Title
		}
		return "Failed"
	case "paused":
		if s != nil {
			return "Paused · next: " + s.Title
		}
		return "Paused"
	case "waiting":
		if s == nil {
			return "Waiting for you"
		}
		if s.Kind == "gate" {
			return "Waiting for your approval · " + s.Title
		}
		return "Waiting for you · " + s.Title
	}
	if r.Queued {
		return "Waits for a free agent slot"
	}
	if s != nil {
		return fmt.Sprintf("Step %d of %d · %s", r.Current+1, total, s.Title)
	}
	return "Running"
}

// IsFinished: the run is over.
func IsFinished(r fw.RunView) bool { return r.State == "done" || r.State == "stopped" }

// NeedsYou: Go says the run waits for the user, or a step's chat waits for
// the answer to a permission question.
func NeedsYou(r fw.RunView) bool {
	return r.NeedsUser || slices.ContainsFunc(r.Steps, func(s fw.StepView) bool { return s.Question != nil })
}

// NeedsYouCount is the panel's badge and the status bar item's count.
func NeedsYouCount(runs []fw.RunView) int {
	n := 0
	for _, r := range runs {
		if NeedsYou(r) {
			n++
		}
	}
	return n
}

// NeedsYouText is "Workflows: 2 need you".
func NeedsYouText(n int) string {
	if n == 1 {
		return "Workflows: 1 needs you"
	}
	return fmt.Sprintf("Workflows: %d need you", n)
}

// RunGroup is a group of the panel's runs.
type RunGroup struct {
	ID, Title string
	Runs      []fw.RunView
}

// GroupRuns: the runs that need the user, then the ones going on, then the
// finished; newest first in each; empty groups left out.
func GroupRuns(runs []fw.RunView) []RunGroup {
	gs := []RunGroup{{ID: "needs", Title: "Needs you"}, {ID: "running", Title: "Running"}, {ID: "finished", Title: "Finished"}}
	for _, r := range runs {
		switch {
		case NeedsYou(r):
			gs[0].Runs = append(gs[0].Runs, r)
		case !IsFinished(r):
			gs[1].Runs = append(gs[1].Runs, r)
		default:
			gs[2].Runs = append(gs[2].Runs, r)
		}
	}
	var out []RunGroup
	for _, g := range gs {
		if len(g.Runs) > 0 {
			slices.SortStableFunc(g.Runs, func(a, b fw.RunView) int { return int(b.Updated - a.Updated) })
			out = append(out, g)
		}
	}
	return out
}

// RunTabTitle is the run's tab title.
func RunTabTitle(r fw.RunView) string { return firstNonEmpty(r.Title, r.Workflow) }

// RunTooltip is a run row's tooltip: the title, then the task when it says
// more.
func RunTooltip(r fw.RunView) string {
	title := strings.TrimSpace(RunTabTitle(r))
	task := strings.TrimSpace(r.Description)
	if task != "" && task != title {
		return title + "\n\n" + task
	}
	return title
}

// QuestionButtons are a question's options as buttons: "Always allow" is
// left to the chat itself; the one-time allow is the primary one.
type QuestionButton struct {
	ID, Name string
	Primary  bool
}

func QuestionButtons(q fw.QuestionView) []QuestionButton {
	var out []QuestionButton
	for _, o := range q.Options {
		if o.Kind == "allow_always" {
			continue
		}
		out = append(out, QuestionButton{ID: o.ID, Name: firstNonEmpty(o.Name, o.Kind), Primary: o.Kind == "allow_once"})
	}
	return out
}

// ---- steps

// StepKindLabel is a kind of step in words.
func StepKindLabel(kind string) string {
	switch kind {
	case "agent":
		return "Agent"
	case "script":
		return "Script"
	case "review":
		return "Review"
	case "gate":
		return "Approval"
	case "workflow":
		return "Workflow"
	}
	return firstNonEmpty(kind, "Step")
}

// StepWho is who or what takes a step.
func StepWho(s fw.StepView, defaultAgent string) string {
	switch s.Kind {
	case "gate":
		return "You"
	case "script":
		if s.Run != "" {
			return "Runs “" + s.Run + "”"
		}
		return "Runs a script"
	}
	return firstNonEmpty(StepAgent(s, defaultAgent), "The agent you choose")
}

// StepLook is the state of a step block (stepLook.ts).
type StepLook struct {
	Status, Label string
	Tone          cards.Tone
}

// WaitingForAnswer is the label of a step whose chat waits for an answer.
const WaitingForAnswer = "Waiting for your answer"

func stoppedStep(r fw.RunView, i int, s fw.StepView) bool {
	return r.State == "stopped" && i == r.Current && s.State == "failed"
}

// StepBadge is a step's state as a badge (ok false: none).
func StepBadge(s fw.StepView, stopped bool) (string, cards.Tone, bool) {
	switch {
	case s.Skipped:
		return "Continued", "yellow", true
	case s.NotRun && s.State == "done":
		return "Skipped", "grey", true
	case stopped:
		return "Stopped", "grey", true
	}
	switch s.State {
	case "pending":
		return "Not started", "grey", true
	case "running":
		return "Running", "blue", true
	case "done":
		return "Done", "green", true
	case "failed":
		return "Failed", "red", true
	}
	return "", "", false
}

// LookOf is the look of step i of a run (r nil: a definition).
func LookOf(r *fw.RunView, i int, s fw.StepView) StepLook {
	if r == nil {
		return StepLook{Status: "none", Tone: "grey"}
	}
	if s.State == "running" && s.Question != nil && r.State == "running" {
		return StepLook{"asking", WaitingForAnswer, "indigo"}
	}
	here := i == r.Current
	if here && r.State == "waiting" {
		return StepLook{"waiting", RunStateLabel(*r), "indigo"}
	}
	if here && (r.Hold != nil || r.State == "paused") && s.State != "done" && s.State != "failed" {
		return StepLook{"paused", cards.RunStateText("paused", false), "yellow"}
	}
	if here && r.Queued && r.State == "running" && s.State != "done" {
		return StepLook{"queued", RunStateLabel(*r), "yellow"}
	}
	label, tone, ok := StepBadge(s, stoppedStep(*r, i, s))
	if !ok {
		return StepLook{Status: "none", Tone: "grey"}
	}
	status := "pending"
	switch {
	case s.Skipped || (s.NotRun && s.State == "done"):
		status = "skipped"
	case label == "Stopped":
		status = "stopped"
	case s.State == "running", s.State == "done", s.State == "failed":
		status = s.State
	}
	return StepLook{status, label, tone}
}

// Progress is how far a run is: steps done (or continued) of all.
func Progress(r fw.RunView) (done, total int, text string) {
	total = len(r.Steps)
	for _, s := range r.Steps {
		if s.State == "done" || s.Skipped {
			done++
		}
	}
	word := "steps"
	if total == 1 {
		word = "step"
	}
	return done, total, fmt.Sprintf("%d of %d %s done", done, total, word)
}

// OutputLabel is the label over a step's output ("" for none).
func OutputLabel(s fw.StepView) string {
	if s.Output == "" {
		return ""
	}
	if s.State != "pending" {
		return "The end of what it said"
	}
	if s.Attempts > 0 {
		return fmt.Sprintf("What it said last time (attempt %d)", s.Attempts)
	}
	return ""
}

// Capitalize puts the first letter in upper case (Go's errors start in
// lower case).
func Capitalize(s string) string {
	if s == "" {
		return s
	}
	r, n := utf8.DecodeRuneInString(s)
	return strings.ToUpper(string(r)) + s[n:]
}

// FindStep is the step an on-fail key points at (an id or a title).
func FindStep(steps []fw.StepView, key string) *fw.StepView {
	if key == "" {
		return nil
	}
	for i := range steps {
		if steps[i].ID == key || steps[i].Title == key {
			return &steps[i]
		}
	}
	return nil
}

// OnFailHint is "fails → back to Implement" ("" when none).
func OnFailHint(s fw.StepView, steps []fw.StepView) string {
	if s.OnFail == "" {
		return ""
	}
	if t := FindStep(steps, s.OnFail); t != nil {
		return "fails → back to " + t.Title
	}
	return "fails → back to " + s.OnFail
}

// FlowColumn is a step alone or the steps of a parallel group.
type FlowColumn struct {
	Start, End int
	Group      string
}

// FlowColumns: consecutive steps with the same parallel name are one column.
func FlowColumns(steps []fw.StepView) []FlowColumn {
	var out []FlowColumn
	for i, s := range steps {
		if n := len(out); s.Parallel != "" && n > 0 && out[n-1].Group == s.Parallel && out[n-1].End == i {
			out[n-1].End = i + 1
			continue
		}
		out = append(out, FlowColumn{i, i + 1, s.Parallel})
	}
	return out
}

// ConditionLabel is "if changed docs/**" ("" for a step that always runs).
func ConditionLabel(s fw.StepView) string {
	if s.If == "" {
		return ""
	}
	return "if " + s.If
}

// SizeText is a file size: "820 B", "12.4 KiB", "3.1 MiB".
func SizeText(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MiB", float64(n)/(1024*1024))
}

// ArtifactRow is a file a step must leave, with what the latest attempt
// left of it.
type ArtifactRow struct {
	Path string
	Left *fw.ArtifactView
}

func ArtifactRows(s fw.StepView) []ArtifactRow {
	out := make([]ArtifactRow, len(s.Artifacts))
	for i, p := range s.Artifacts {
		out[i].Path = p
		for k := range s.Kept {
			if s.Kept[k].Path == p {
				out[i].Left = &s.Kept[k]
				break
			}
		}
	}
	return out
}

// OutputRows are the attempts whose whole output is kept, latest first.
func OutputRows(s fw.StepView) []fw.OutputFile {
	var out []fw.OutputFile
	for i := len(s.Outputs) - 1; i >= 0; i-- {
		if s.Outputs[i].Kept {
			out = append(out, s.Outputs[i])
		}
	}
	return out
}

// OutputNote is the note above a kept output.
func OutputNote(c fw.OutputContent) string {
	what := fmt.Sprintf("The whole output of attempt %d (%s).", c.Attempt, SizeText(c.Size))
	if c.Cut {
		return what + " It was longer than Flint keeps: its middle was left out."
	}
	return what
}

// FailedInGroup are the failed steps of the group the run is at.
func FailedInGroup(r fw.RunView) []string {
	if CurrentStep(r) == nil {
		return nil
	}
	var out []string
	for _, c := range FlowColumns(r.Steps) {
		if c.Start <= r.Current && r.Current < c.End {
			for _, s := range r.Steps[c.Start:c.End] {
				if s.State == "failed" {
					out = append(out, s.Title)
				}
			}
		}
	}
	return out
}

// AttemptsText is "Attempt 2" for a step taken more than once.
func AttemptsText(s fw.StepView) string {
	if s.Attempts > 1 {
		return fmt.Sprintf("Attempt %d", s.Attempts)
	}
	return ""
}

// StepCount is "2 steps".
func StepCount(n int) string { return plural(n, "step", "steps") }

// InitialStep is the step a run shows first: one that asks, else the one
// it is at, else the last.
func InitialStep(r fw.RunView) int {
	if i := slices.IndexFunc(r.Steps, func(s fw.StepView) bool { return s.Question != nil }); i >= 0 {
		return i
	}
	return max(0, min(r.Current, len(r.Steps)-1))
}

// ChatButton is what Open chat of a step does: "step", "task" or "none".
func ChatButton(r fw.RunView, i int) (target string, enabled bool, hint string) {
	if i >= 0 && i < len(r.Steps) && r.Steps[i].Chat != "" {
		return "step", true, "Show the chat of this step"
	}
	if i == 0 && r.Task != "" {
		if r.Queued {
			return "none", false, "Waiting for a free slot: the agent has not started yet"
		}
		return "task", true, "Show the agent task and the chat it is working in: this step's own chat is kept when the step ends"
	}
	return "none", false, "This step has no chat yet"
}

// The run notices' texts.
const (
	AgentAnswerNote = "Answer the agent in the step's chat, then choose Check again. Retry takes the step again in a new chat; Continue anyway accepts it as it is."
	DoneNote        = "All steps are done. Next: look at the changes, then merge them or open a pull request."
)

// NoTextNote is what a step without text of its own says.
func NoTextNote(kind string) string {
	switch kind {
	case "script":
		return "A script step has no text: it runs the command shown on its card."
	case "gate":
		return "An approval step has no text: the run waits here until you approve."
	}
	return "This step has no text of its own: the task is what the agent gets."
}

// ---- actions

// Action is a button of a run.
type Action struct {
	Name, Label string
	// Tone is "primary", "default" or "danger".
	Tone, Hint, Confirm, ConfirmLabel string
}

var actions = map[string]Action{
	"approve":  {"approve", "Approve", "primary", "Pass this step: the run goes on with the next one", "", ""},
	"resume":   {"resume", "Resume", "primary", "Let the run go on", "", ""},
	"recheck":  {"recheck", "Check again", "primary", "Read the end of the step's chat again: if the agent has finished there, the run goes on", "", ""},
	"retry":    {"retry", "Retry", "primary", "Take the failed step again", "", ""},
	"sendBack": {"sendBack", "Send back…", "default", "Take an earlier step again, with a note for its agent", "", ""},
	"skip": {"skip", "Continue anyway", "default", "Count the failed step as passed and go on",
		"Continue although this step failed?\n\nThe step counts as passed and the run goes on with the next one.", "Continue Anyway"},
	"pullRequests": {"pullRequests", "Create pull requests…", "default", "Open one pull request for each repository that has commits, each linking the others. Flint asks first.", "", ""},
	"pause":        {"pause", "Pause", "default", "Pause the run before its next step; the running step ends first", "", ""},
	"stop": {"stop", "Stop", "danger", "End the run. The agent task and its files stay",
		"Stop this run?\n\nThe step that is running is stopped and the run is over. The agent task and its files stay.", "Stop Run"},
	"remove": {"remove", "Remove", "danger", "Forget this run. The agent task and its files stay",
		"Remove this run from the list?\n\nThe agent task and its files stay.", "Remove Run"},
}

var actionOrder = []string{"approve", "resume", "recheck", "retry", "sendBack", "skip", "pullRequests", "pause", "stop", "remove"}

// OrderedActions are the actions Go offers in the fixed order; unknown ones
// are left out. With Check again offered, Retry is a plain one.
func OrderedActions(names []string) []Action {
	recheck := slices.Contains(names, "recheck")
	var out []Action
	for _, n := range actionOrder {
		if slices.Contains(names, n) {
			a := actions[n]
			if recheck && n == "retry" {
				a.Tone = "default"
			}
			out = append(out, a)
		}
	}
	return out
}

// PrimaryAction is the first primary action (nil for none).
func PrimaryAction(names []string) *Action {
	for _, a := range OrderedActions(names) {
		if a.Tone == "primary" {
			return &a
		}
	}
	return nil
}

// ActionHint is an action's tooltip for this run.
func ActionHint(a Action, r fw.RunView) string {
	if a.Name == "approve" && r.Current >= len(r.Steps)-1 {
		return "Approve and finish the run"
	}
	if failed := FailedInGroup(r); len(failed) > 1 && (a.Name == "skip" || a.Name == "retry") {
		if a.Name == "skip" {
			return "Pass the failed steps " + strings.Join(failed, ", ") + " and go on"
		}
		return "Take the failed steps " + strings.Join(failed, ", ") + " again"
	}
	return a.Hint
}

// WaitingNote is the notice of a run that waits for the user.
func WaitingNote(r fw.RunView) string {
	p := PrimaryAction(r.Actions)
	if p == nil {
		return ""
	}
	hint := ActionHint(*p, r)
	back := ""
	if slices.Contains(r.Actions, "sendBack") {
		back = " Or send the work back to an earlier step with a note."
	}
	rs := []rune(hint)
	return "Your turn: " + strings.ToLower(string(rs[:1])) + string(rs[1:]) + "." + back
}

// SendBackChoice is a step Send back… offers.
type SendBackChoice struct {
	ID, Title, Kind string
	Index           int
}

// SendBackChoices: every step up to and including the current one.
func SendBackChoices(r fw.RunView) []SendBackChoice {
	last := min(r.Current, len(r.Steps)-1)
	var out []SendBackChoice
	for i := 0; i <= last; i++ {
		s := r.Steps[i]
		out = append(out, SendBackChoice{s.ID, s.Title, s.Kind, i})
	}
	return out
}

// SendBackLabel is "2. Implement (Agent)".
func SendBackLabel(c SendBackChoice) string {
	return fmt.Sprintf("%d. %s (%s)", c.Index+1, c.Title, StepKindLabel(c.Kind))
}

// DefaultSendBack is the step Send back… starts with.
func DefaultSendBack(r fw.RunView) string {
	choices := SendBackChoices(r)
	var agents []SendBackChoice
	for _, c := range choices {
		if c.Kind == "agent" {
			agents = append(agents, c)
		}
	}
	if s := CurrentStep(r); s != nil {
		if t := FindStep(r.Steps, s.OnFail); t != nil && slices.ContainsFunc(agents, func(c SendBackChoice) bool { return c.ID == t.ID }) {
			return t.ID
		}
	}
	pool := agents
	if len(pool) == 0 {
		pool = choices
	}
	var before []SendBackChoice
	for _, c := range pool {
		if c.Index < r.Current {
			before = append(before, c)
		}
	}
	switch {
	case len(before) > 0:
		return before[len(before)-1].ID
	case len(pool) > 0:
		return pool[len(pool)-1].ID
	}
	return ""
}

// NoteProblem is why a Send back note can't be used.
func NoteProblem(note string) string {
	if utf8.RuneCountInString(note) > MaxNote {
		return fmt.Sprintf("At most %d characters.", MaxNote)
	}
	return ""
}

// ---- workflows

// SourceLabel is where a workflow comes from.
func SourceLabel(source string) string {
	switch source {
	case "builtin":
		return "built-in"
	case "personal":
		return "personal"
	case "project":
		return "this repository"
	}
	return source
}

// Usable: a workflow with no problem and some steps can be started.
func Usable(w fw.WorkflowView) bool { return w.Problem == "" && len(w.Steps) > 0 }

// PickWorkflow is the one Run Workflow… starts with.
func PickWorkflow(list []fw.WorkflowView, wanted string) string {
	for _, w := range list {
		if w.Name == wanted && Usable(w) {
			return w.Name
		}
	}
	for _, w := range list {
		if Usable(w) {
			return w.Name
		}
	}
	return ""
}

// TaskProblem is why Run Workflow… can't start yet.
func TaskProblem(description string) string {
	t := strings.TrimSpace(description)
	switch {
	case t == "":
		return "Say what should be done."
	case len(t) > MaxTaskBytes:
		return fmt.Sprintf("The text is too long (at most %d bytes).", MaxTaskBytes)
	}
	return ""
}

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// NameProblem is Go's rule for workflow file names.
func NameProblem(name string) string {
	switch {
	case name == "":
		return "Give the workflow a name."
	case len(name) > MaxName:
		return fmt.Sprintf("At most %d characters.", MaxName)
	case !nameRe.MatchString(name):
		return "Use lowercase letters, digits and dashes, and start with a letter or a digit."
	}
	return ""
}

// WhereItRuns says where a run happens.
func WhereItRuns(folderName string) string {
	return "A new branch and worktree of " + folderName + ", like an agent task."
}

// RestrictedNote is the note of a folder in Restricted Mode.
func RestrictedNote(hidden int) string {
	switch {
	case hidden == 1:
		return "This folder is in Restricted Mode, so its workflow is hidden. Trust the folder to use it."
	case hidden > 1:
		return fmt.Sprintf("This folder is in Restricted Mode, so its %d workflows are hidden. Trust the folder to use them.", hidden)
	}
	return "This folder is in Restricted Mode, so workflows from the repository are hidden. Trust the folder to use them."
}

// ---- schedules

var dayNames = [][2]string{{"mon", "Mon"}, {"tue", "Tue"}, {"wed", "Wed"}, {"thu", "Thu"}, {"fri", "Fri"}, {"sat", "Sat"}, {"sun", "Sun"}}

// DaysText is "every day", "weekdays", "weekends" or "Mon, Wed".
func DaysText(days []string) string {
	var known, names []string
	for _, d := range dayNames {
		if slices.Contains(days, d[0]) {
			known = append(known, d[0])
			names = append(names, d[1])
		}
	}
	switch strings.Join(known, ",") {
	case "", "mon,tue,wed,thu,fri,sat,sun":
		return "every day"
	case "mon,tue,wed,thu,fri":
		return "weekdays"
	case "sat,sun":
		return "weekends"
	}
	return strings.Join(names, ", ")
}

// ScheduleWhen is "02:30 every day".
func ScheduleWhen(s fw.ScheduleView) string { return s.At + " " + DaysText(s.Days) }

var clockOnly = regexp.MustCompile(`^\d\d:\d\d$`)

// FormatDayTime is "today 02:30", "tomorrow 02:30" or "3 Feb 02:30".
func FormatDayTime(unix int64, now time.Time) string {
	c := FormatWhen(unix, now)
	if clockOnly.MatchString(c) {
		return "today " + c
	}
	return c
}

// ScheduleLines are the lines under a schedule.
func ScheduleLines(s fw.ScheduleView, now time.Time) []string {
	next := "Cannot run now: its folder is not open and trusted in Flint"
	if s.Next > 0 {
		next = "Next: " + FormatDayTime(s.Next, now)
	}
	out := []string{next}
	if r := strings.TrimSuffix(strings.TrimSpace(s.LastSkipped), "."); r != "" {
		out = append(out, "Did not start last time: "+r)
	}
	if s.LastRun != "" {
		when := s.LastRun
		if s.LastAt > 0 {
			when = FormatDayTime(s.LastAt, now)
		}
		out = append(out, "Last run: "+when)
	}
	return out
}

// ScheduleChangedNote is the warning of a changed schedule.
const ScheduleChangedNote = "The workflow or a command it runs changed since you saved this schedule. It will not run until you accept the change."

// ---- models and cost

// ModelLabel is the model of a step in a run.
func ModelLabel(s fw.StepView) string { return firstNonEmpty(s.ModelUsed, s.Model) }

// ModelKey is the model as the file says it ("model: strong").
func ModelKey(s fw.StepView) string {
	if s.Model == "" {
		return ""
	}
	return "model: " + s.Model
}

// PreviewModel is what a step will run on, for Run Workflow….
func PreviewModel(m fw.StepModelView, stepModel string) string {
	if m.Engine == "" && m.From == "cli" {
		if stepModel != "" {
			return "the agent's own model"
		}
		return ""
	}
	if m.Off || stepModel == "" || m.From != "step" {
		if m.Model != "" {
			return "the agent's model · " + m.Model
		}
		return "the agent's default"
	}
	if stepModel == m.Model {
		return m.Model
	}
	return stepModel + " · " + m.Model
}

// FormatTokens and FormatCost are lib/usage.ts's.
func FormatTokens(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprint(n)
	case n < 10_000:
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	case n < 1_000_000:
		return fmt.Sprintf("%.0fk", float64(n)/1000)
	}
	return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
}

func FormatCost(usd float64) string {
	if usd < 1 {
		return fmt.Sprintf("$%.3f", usd)
	}
	return fmt.Sprintf("$%.2f", usd)
}

// CostLabel is "412k tokens · $3.10" ("≈" for an estimate; "" for none).
func CostLabel(t usage.Totals, estimated bool) string {
	tokens := t.InputTokens + t.OutputTokens
	if tokens == 0 && t.CostUSD == 0 && t.EstimatedUSD == 0 {
		return ""
	}
	var parts []string
	if tokens > 0 {
		parts = append(parts, FormatTokens(tokens)+" tokens")
	}
	if spent := t.CostUSD + t.EstimatedUSD; spent > 0 {
		p := FormatCost(spent)
		if estimated {
			p = "≈" + p
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, " · ")
}

// StepCostLabel is the cost of one step of a run.
func StepCostLabel(c *fw.RunCost, id string) string {
	if c == nil {
		return ""
	}
	for _, s := range c.Steps {
		if s.Step == id {
			return CostLabel(s.Totals, s.Estimated)
		}
	}
	return ""
}

// CostNotes say what is estimated, unpriced or partial.
func CostNotes(c fw.RunCost) []string {
	var out []string
	if c.Estimated {
		out = append(out, "≈ marks an estimate from the prices in Settings ▸ Usage: the agent reported no cost.")
	}
	if c.Unpriced {
		out = append(out, "Some tokens have no price (Settings ▸ Usage), so the cost is more than shown.")
	}
	if c.Partial {
		out = append(out, "Partial: the run forgot its oldest chats, so a step may have cost more.")
	}
	return out
}

// ---- several repositories

// OtherFolders are the workspace folders a run may also work in.
func OtherFolders(roots []string, dir string) []string {
	clean := func(p string) string { return strings.TrimRight(p, "/") }
	var out []string
	for _, r := range roots {
		if clean(r) != clean(dir) && clean(r) != "" {
			out = append(out, r)
		}
	}
	return out
}

// RunReposLabel is "api + web" ("" for a run in one repository).
func RunReposLabel(r fw.RunView) string {
	names := make([]string, len(r.Repos))
	for i, x := range r.Repos {
		names[i] = x.Name
	}
	return strings.Join(names, " + ")
}

// StepReposLabel is "in api, web" ("" when it works in all).
func StepReposLabel(s fw.StepView) string {
	if len(s.Repos) == 0 {
		return ""
	}
	return "in " + strings.Join(s.Repos, ", ")
}

// RepoLine is a repository of a run in a line.
func RepoLine(r fw.RepoView, c *fw.RepoChange) string {
	parts := []string{"no branch"}
	if r.Branch != "" {
		parts[0] = r.Branch + " ← " + firstNonEmpty(r.Base, "?")
	}
	if r.Ahead > 0 {
		parts = append(parts, plural(r.Ahead, "commit", "commits"))
	}
	if c != nil && c.Note == "" {
		if c.Files == 0 {
			parts = append(parts, "no files changed")
		} else {
			parts = append(parts, plural(c.Files, "file", "files")+" changed")
		}
	}
	if r.TaskState != "" {
		parts = append(parts, r.TaskState)
	}
	return strings.Join(parts, " · ")
}

// PullRequestsSummary is the toast after Create pull requests….
func PullRequestsSummary(rs []fw.PullRequestResult) string {
	lines := make([]string, len(rs))
	for i, p := range rs {
		switch {
		case p.URL != "":
			lines[i] = p.Repo + ": " + p.URL
		case p.Skipped:
			lines[i] = p.Repo + ": left out (" + p.Error + ")"
		default:
			lines[i] = p.Repo + ": failed (" + p.Error + ")"
		}
	}
	return strings.Join(lines, "\n")
}

// workflowFile is a file in a workflows folder (store.ts WORKFLOW_FILE).
// workflowDefinition is a workflow's own file (workflows.ts isWorkflowFile).
var workflowDefinition = regexp.MustCompile(`(?i)(^|/)\.flint/workflows/[^/]+\.md$`)

// IsWorkflowFile: path is a workflow's file, .flint/workflows/<name>.md.
func IsWorkflowFile(path string) bool { return workflowDefinition.MatchString(path) }

// WorkflowFileRoot is the folder whose .flint/workflows holds path, ""
// when path is not a workflow file (workflows.ts workflowFileRoot).
func WorkflowFileRoot(path string) string {
	if loc := workflowSuffix.FindStringIndex(path); loc != nil && loc[0] > 0 {
		return path[:loc[0]]
	}
	return ""
}

var workflowSuffix = regexp.MustCompile(`(?i)/\.flint/workflows/[^/]+\.md$`)

var workflowFile = regexp.MustCompile(`/workflows/[^/]+\.md$`)

// AffectsWorkflows: a changed path is a workflow file (followWorkflows).
func AffectsWorkflows(paths []string) bool {
	return slices.ContainsFunc(paths, workflowFile.MatchString)
}

// LogKind is what a line of the run's log is about.
func LogKind(text string) string {
	for _, k := range logKinds {
		if k.re.MatchString(text) {
			return k.kind
		}
	}
	return "info"
}

var logKinds = []struct {
	re   *regexp.Regexp
	kind string
}{
	{regexp.MustCompile(`^Run done`), "done"},
	{regexp.MustCompile(`^Stopped\b`), "stop"},
	{regexp.MustCompile(`^(Run started|Started )`), "start"},
	{regexp.MustCompile(`^(Passed|Approved)\b`), "pass"},
	{regexp.MustCompile(`^Failed\b`), "fail"},
	{regexp.MustCompile(`^Waiting\b`), "wait"},
	{regexp.MustCompile(`^Paused\b|^Pause requested`), "pause"},
	{regexp.MustCompile(`^Resumed\b`), "resume"},
	{regexp.MustCompile(`^Sent back\b`), "back"},
	{regexp.MustCompile(`^Continued anyway\b`), "skip"},
	{regexp.MustCompile(`^Skipped\b`), "skip"},
	{regexp.MustCompile(`(?i)usage limit|budget`), "limit"},
	{regexp.MustCompile(`^Checked again\b`), "check"},
}

// KindIcon is the icon of a kind of step (StepParts KIND_ICONS, with the
// icons the native window has).
func KindIcon(kind string) string {
	switch kind {
	case "script":
		return "terminal"
	case "review":
		return "search"
	case "gate":
		return "user"
	case "workflow":
		return "workflow"
	}
	return "sparkles"
}

// HistoryRuns is how many runs a workflow's history strip shows.
const HistoryRuns = 10

// HistoryItem is a run in a workflow's history strip.
type HistoryItem struct{ ID, State, Title string }

// History is the newest HistoryRuns runs of a workflow in a folder, oldest
// first (workflowHistory).
func History(runs []fw.RunView, dir, workflow string) []HistoryItem {
	var mine []fw.RunView
	for _, r := range runs {
		if r.Dir == dir && r.Workflow == workflow {
			mine = append(mine, r)
		}
	}
	slices.SortStableFunc(mine, func(a, b fw.RunView) int { return int(a.Created - b.Created) })
	if len(mine) > HistoryRuns {
		mine = mine[len(mine)-HistoryRuns:]
	}
	out := make([]HistoryItem, len(mine))
	for i, r := range mine {
		state := "running"
		switch {
		case r.State == "done":
			state = "ok"
		case r.State == "failed":
			state = "failed"
		case r.State == "stopped":
			state = "skipped"
		case NeedsYou(r) || r.State == "waiting" || r.State == "paused":
			state = "warn"
		}
		out[i] = HistoryItem{r.ID, state, RunTabTitle(r) + ": " + RunStateLabel(r)}
	}
	return out
}
