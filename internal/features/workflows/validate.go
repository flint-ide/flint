package workflows

import (
	"errors"
	"flint/internal/agent"
	"flint/internal/agentdefs"
	"flint/internal/textsafe"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"flint/internal/agenttask"
)

// A stored run comes back from state.json, a file any program of the user
// can write. The engine starts agents and scripts from what a run holds
// (its steps' kinds, agents, run configuration names, text), so a run is
// checked before it is kept: what this engine could have written, within
// the bounds it keeps, and nothing else (validRun).

// Bounds of a stored run, past the ones its transitions keep.
const (
	// maxStoredTitle bounds a step's title: a resolved step's title is
	// prefixed by the titles of the steps that named its workflow.
	maxStoredTitle = (MaxDepth + 1) * (MaxTitle + 3)
	// maxStoredID bounds a step's id (prefixed the same way).
	maxStoredID = (MaxDepth + 1) * (MaxTitle + 1)
	// maxStoredChat bounds a chat or run tab id.
	maxStoredChat = 128
	// maxStoredLogText bounds one log line.
	maxStoredLogText = 2 * (MaxNote + MaxOutput)
)

var (
	// stepID is a resolved step's id: slugs joined by dashes.
	stepID = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	// sha256Hex is an artifact's hash.
	sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// commitHex is a commit's full hash.
	commitHex = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
	// runStates and stepStates are the states a run and a record may have.
	runStates  = []string{StateRunning, StateWaiting, StateFailed, StatePaused, StateDone, StateStopped}
	stepStates = []string{StepPending, StepRunning, StepDone, StepFailed}
	// runKinds are the kinds of a resolved step (a workflow step is
	// replaced by its workflow's steps).
	runKinds = []Kind{KindAgent, KindScript, KindReview, KindGate}
)

// validRun reports why a stored run is not one this engine wrote, nil when
// it is.
func validRun(r Run) error {
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	switch {
	case !runID.MatchString(r.ID):
		bad("invalid id")
	case !agenttask.ValidID(r.Task):
		bad("invalid agent task")
	case !ValidName(r.Workflow):
		bad("invalid workflow name")
	case r.Dir == "" || !filepath.IsAbs(r.Dir) || filepath.Clean(r.Dir) != r.Dir || len(r.Dir) > maxPath:
		bad("invalid checkout")
	case r.Agent != "" && !agentdefs.ValidName(r.Agent):
		bad("invalid agent")
	case len(r.Steps) == 0 || len(r.Steps) > MaxSteps || len(r.Records) != len(r.Steps):
		bad("%d steps, %d records", len(r.Steps), len(r.Records))
	case r.Current < 0 || r.Current > len(r.Steps):
		bad("current step %d", r.Current)
	case !slices.Contains(runStates, r.State):
		bad("state %q", r.State)
	case r.Exec < 0 || len(r.Log) > MaxLog:
		bad("exec %d, %d log entries", r.Exec, len(r.Log))
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	text := []struct {
		what string
		s    string
		max  int
	}{
		{"title", r.Title, 4 * maxRunTitle},
		{"description", r.Description, agenttask.MaxPrompt},
		{"error", r.Error, maxStoredLogText},
		{"feedback", r.Feedback, maxStoredLogText},
		{"origin", r.Origin, agenttask.MaxOrigin},
	}
	for _, t := range text {
		if len(t.s) > t.max {
			bad("%s over %d bytes", t.what, t.max)
		}
	}
	if len(r.Criteria) > MaxCriteria || r.CriteriaCut < 0 || slices.ContainsFunc(r.Criteria, func(c string) bool {
		return c == "" || !storedLine(c, MaxCriterion)
	}) {
		bad("invalid criteria")
	}
	if r.Hold != nil && (len(r.Hold.Reason) > maxStoredLogText || r.Hold.Kind != LimitBudget && r.Hold.Kind != LimitAgent) {
		bad("invalid hold")
	}
	for i, st := range r.Steps {
		if err := validStep(st); err != nil {
			bad("step %d: %v", i+1, err)
		}
		if err := validRecord(r.Records[i]); err != nil {
			bad("record %d: %v", i+1, err)
		}
		if err := validEvidence(r, i); err != nil {
			bad("record %d: %v", i+1, err)
		}
	}
	if len(r.Chats) > MaxChats {
		bad("%d chats", len(r.Chats))
	}
	for _, c := range r.Chats {
		if !stepID.MatchString(c.Step) || len(c.Step) > maxStoredID || c.Chat == "" || len(c.Chat) > maxStoredChat || hasHidden(c.Chat) || agent.CheckModel(c.Model) != nil {
			bad("invalid chat entry")
			break
		}
	}
	for _, l := range r.Log {
		if len(l.Text) > maxStoredLogText || len(l.Step) > maxStoredID {
			bad("log entry over its bound")
			break
		}
	}
	if err := validRunKeys(r); err != nil {
		bad("%v", err)
	}
	if err := validRepos(r); err != nil {
		bad("%v", err)
	}
	return errors.Join(errs...)
}

// validRunKeys checks what the keys parallel, artifacts and if left in a
// stored run: groups of the allowed kinds and sizes, standing together,
// the current step at a group's first; conditions naming earlier steps;
// starts no later than the run's; files the steps declare. The bound of
// the kept copies is not checked here: Start marks the copies past it not
// kept (boundKept) instead of dropping the run.
func validRunKeys(r Run) error {
	if err := checkGroups(r.Steps); err != nil {
		return err
	}
	if err := checkConditions(r.Steps); err != nil {
		return err
	}
	if r.Current < len(r.Steps) {
		if lo, _ := r.group(r.Current); lo != r.Current {
			return errors.New("the current step is not the first of its group")
		}
	}
	for i, rec := range r.Records {
		if rec.Exec > r.Exec || rec.Exec < 0 {
			return fmt.Errorf("record %d: exec %d", i+1, rec.Exec)
		}
		if len(rec.Artifacts) > len(r.Steps[i].Artifacts) {
			return fmt.Errorf("record %d: more files than the step declares", i+1)
		}
		for k, a := range rec.Artifacts {
			if a.Path != r.Steps[i].Artifacts[k] || a.Size < 0 || !sha256Hex.MatchString(a.SHA256) || a.Repo != "" && !validRepoName(a.Repo) {
				return fmt.Errorf("record %d: invalid artifact", i+1)
			}
		}
	}
	return nil
}

// validEvidence checks what record i holds for the run's criteria: evidence
// on an agent step only, each for one of the criteria, and the state of the
// code on a script step only.
func validEvidence(r Run, i int) error {
	kind, rec := r.Steps[i].Kind, r.Records[i]
	if len(rec.Evidence) > 0 && kind != KindAgent || len(rec.Evidence) > len(r.Criteria) {
		return errors.New("unexpected evidence")
	}
	for _, ev := range rec.Evidence {
		if ev.Criterion < 1 || ev.Criterion > len(r.Criteria) || ev.Text == "" || !storedLine(ev.Text, maxEvidence) ||
			!slices.Contains(evidenceKinds, ev.Kind) {
			return errors.New("invalid evidence")
		}
		if err := validTestCheck(ev); err != nil {
			return err
		}
	}
	if rec.Code != nil && kind != KindScript {
		return errors.New("unexpected code state")
	}
	if err := validChecks(r.Steps[i], rec.Checks); err != nil {
		return err
	}
	return validCode(rec.Code)
}

// validChecks checks the results a gate's record holds: one for each of its
// checks at most.
func validChecks(st Step, results []CheckResult) error {
	for k, c := range results {
		if !slices.ContainsFunc(st.Checks, func(d Check) bool { return d.ID == c.ID }) || slices.ContainsFunc(results[:k], func(o CheckResult) bool { return o.ID == c.ID }) ||
			c.At < 0 || !storedLine(c.Why, maxCheckWhy) || len(c.Answer) > maxAnswer || hasHidden(c.Answer) {
			return errors.New("invalid result of a check")
		}
		if err := validCode(c.Code); err != nil {
			return err
		}
	}
	return nil
}

// validCode checks a stored state of the code.
func validCode(c *CodeState) error {
	switch {
	case c == nil:
		return nil
	case c.Sum == "" && c.Base == "" && storedLine(c.Note, maxCodeNote):
		return nil
	case !sha256Hex.MatchString(c.Sum) || !commitHex.MatchString(c.Base) || c.Note != "":
		return errors.New("invalid code state")
	}
	return nil
}

// storedLine reports whether s is one line of at most max characters
// without hidden ones.
func storedLine(s string, max int) bool {
	return utf8.RuneCountInString(s) <= max && !hasHidden(s) && !strings.ContainsAny(s, "\r\n")
}

// validStep checks a stored step: a known kind, an id and a title of their
// form, an agent's name, a run configuration's name, an on-fail step's id
// and the text within their bounds and without hidden characters.
func validStep(st Step) error {
	switch {
	case !slices.Contains(runKinds, st.Kind):
		return fmt.Errorf("kind %q", st.Kind)
	case len(st.ID) > maxStoredID || !stepID.MatchString(st.ID):
		return errors.New("invalid id")
	case st.Title == "" || len(st.Title) > maxStoredTitle || hasHidden(st.Title) || strings.ContainsAny(st.Title, "\r\n"):
		return errors.New("invalid title")
	case st.Agent != "" && !agentdefs.ValidName(st.Agent):
		return errors.New("invalid agent")
	case len(st.Run) > MaxRunName || hasHidden(st.Run) || strings.ContainsAny(st.Run, "\r\n"):
		return errors.New("invalid run configuration")
	case st.Kind == KindScript && st.Run == "":
		return errors.New("a script step without a run configuration")
	case st.OnFail != "" && (len(st.OnFail) > maxStoredID || !stepID.MatchString(st.OnFail)):
		return errors.New("invalid on-fail")
	case st.Workflow != "" && !ValidName(st.Workflow):
		return errors.New("invalid workflow")
	case agent.CheckModel(st.Model) != nil:
		return errors.New("invalid model")
	case len(st.Text) > MaxText || hasHidden(st.Text):
		return errors.New("invalid text")
	case st.Parallel != "" && (len(st.Parallel) > maxStoredID || !stepID.MatchString(st.Parallel)):
		return errors.New("invalid group")
	case len(st.Artifacts) > MaxArtifacts:
		return errors.New("too many artifacts")
	}
	for _, p := range st.Artifacts {
		if checkArtifactPath(p) != nil || hasHidden(p) {
			return errors.New("invalid artifact")
		}
	}
	if err := validCondition(st.If); err != nil {
		return err
	}
	for _, n := range st.stepRepoNames() {
		if !validRepoName(n) {
			return errors.New("invalid repository name")
		}
	}
	if len(st.Repos) > MaxRepos {
		return errors.New("too many repositories")
	}
	if len(st.Checks) > MaxChecks || !storedLine(st.Server, MaxRunName) || !storedLine(st.Environment, maxEnvironment) {
		return errors.New("invalid checks")
	}
	for _, c := range st.Checks {
		if err := c.valid(); err != nil {
			return err
		}
	}
	return errors.Join(st.checkNew(), st.checkRepos(), st.checkChecks())
}

// validCondition checks a stored condition: patterns of the format's form,
// or a step id and an outcome.
func validCondition(c *Condition) error {
	switch {
	case c == nil:
		return nil
	case c.Step == "" && (len(c.Changed) == 0 || len(c.Changed) > MaxPatterns || c.Outcome != ""):
		return errors.New("invalid condition")
	case c.Step != "" && (len(c.Changed) > 0 || len(c.Step) > maxStoredID || !stepID.MatchString(c.Step) || !slices.Contains(outcomes, c.Outcome)):
		return errors.New("invalid condition")
	}
	for _, p := range c.Changed {
		if checkPattern(p) != nil || hasHidden(p) {
			return errors.New("invalid condition")
		}
	}
	return nil
}

// validRecord checks a stored record.
func validRecord(rec Record) error {
	switch {
	case !slices.Contains(stepStates, rec.State):
		return fmt.Errorf("state %q", rec.State)
	case rec.Attempts < 0 || rec.Holds < 0 || rec.SentBack < 0 || rec.Duration < 0 || rec.Started < 0:
		return errors.New("negative count")
	case rec.Restarts < 0 || rec.Restarts > maxRestarts:
		return errors.New("restarts over their bound")
	case len(rec.Chat) > maxStoredChat || hasHidden(rec.Chat) || len(rec.RunTab) > maxStoredChat || hasHidden(rec.RunTab):
		return errors.New("invalid chat or run tab")
	case rec.Agent != "" && !agentdefs.ValidName(rec.Agent):
		return errors.New("invalid agent")
	case agent.CheckModel(rec.Model) != nil || len(rec.ModelFrom) > 16 || hasHidden(rec.ModelFrom):
		return errors.New("invalid model")
	case len(rec.Output) > MaxOutput:
		return errors.New("output over its bound")
	case len(rec.Reason) > MaxNote || hasHidden(rec.Reason):
		return errors.New("invalid reason")
	case rec.Limit != "" && rec.Limit != LimitBudget && rec.Limit != LimitAgent:
		return errors.New("invalid limit")
	case len(rec.Artifacts) > MaxArtifacts:
		return errors.New("too many artifacts")
	case len(rec.Failures) > MaxFailures || hasHidden(rec.Failures):
		return errors.New("invalid failures")
	case len(rec.Outputs) > maxStepOutputs:
		return errors.New("too many outputs")
	}
	last := 0
	for _, o := range rec.Outputs {
		// Oldest first: increasing attempts, none past the record's.
		if o.Attempt <= last || o.Attempt > rec.Attempts || o.SHA256 != "" && !sha256Hex.MatchString(o.SHA256) || o.Size < 0 || o.Size > maxOutputFile {
			return errors.New("invalid output")
		}
		last = o.Attempt
	}
	return nil
}

// hasHidden reports a character the text rules refuse (textsafe.HiddenRune).
func hasHidden(s string) bool {
	_, bad := textsafe.HiddenRune(s)
	return bad
}
