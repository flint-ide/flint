package workflows

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"flint/internal/agenttask"
)

// The keys parallel, artifacts and if (docs/design/workflows.md, "Parallel
// steps, artifacts and conditions"). Each is optional and has no effect when
// it is not given: a file without them parses to the steps it always did.

// Bounds of the keys.
const (
	// MaxGroup bounds the steps of one parallel group.
	MaxGroup = 6
	// MaxArtifacts bounds the files one step must leave.
	MaxArtifacts = 8
	// MaxArtifactPath bounds an artifact's path, in bytes.
	MaxArtifactPath = 200
	// MaxPatterns bounds the patterns of a changed condition.
	MaxPatterns = 10
	// MaxPattern bounds one pattern, in bytes.
	MaxPattern = 200
)

// The outcomes an if can name.
const (
	// OutcomePassed: the step passed by its own result (DONE, PASS, exit 0,
	// the user's approval).
	OutcomePassed = "passed"
	// OutcomeContinued: the user chose Continue anyway past it.
	OutcomeContinued = "continued"
	// OutcomeSkipped: its own condition did not hold.
	OutcomeSkipped = "skipped"
)

var outcomes = []string{OutcomePassed, OutcomeContinued, OutcomeSkipped}

// Condition is when a step runs: when a changed file matches one of Changed
// (Not: when none does), or when the earlier step Step had Outcome (Not:
// did not).
type Condition struct {
	Changed []string `json:"changed,omitempty"`
	Step    string   `json:"step,omitempty"`
	Outcome string   `json:"outcome,omitempty"`
	Not     bool     `json:"not,omitempty"`
}

// String is the condition as a file writes it, with the step's id.
func (c Condition) String() string {
	not := ""
	if c.Not {
		not = "not "
	}
	if c.Step == "" {
		return not + "changed " + strings.Join(c.Changed, ", ")
	}
	return not + c.Step + " " + c.Outcome
}

// setNew reads the keys parallel, artifacts and if.
func (s *Step) setNew(key, value string) error {
	switch key {
	case "parallel":
		if value == "" {
			return errors.New("parallel needs the name of a group of steps that run at the same time")
		}
		s.Parallel = agenttask.Slug(value)
	case "artifacts":
		paths, err := parseArtifacts(value)
		if err != nil {
			return err
		}
		s.Artifacts = paths
	case "if":
		c, err := parseCondition(value)
		if err != nil {
			return err
		}
		s.If = c
	}
	return nil
}

// checkNew refuses the new keys on the kinds they mean nothing for.
func (s Step) checkNew() error {
	var errs []error
	if s.Parallel != "" {
		switch s.Kind {
		case KindAgent:
			errs = append(errs, errors.New("agent steps run one at a time: they would edit the same worktree (parallel is for script and review steps)"))
		case KindGate:
			errs = append(errs, errors.New("a gate waits for you alone: it has no parallel"))
		case KindWorkflow:
			errs = append(errs, errors.New("a workflow step has no parallel: give its own steps a group in its file"))
		}
	}
	if len(s.Artifacts) > 0 && s.Kind != KindAgent && s.Kind != KindScript {
		errs = append(errs, fmt.Errorf("a %s step has no artifacts (only agent and script steps leave files)", s.Kind))
	}
	if s.If != nil {
		switch s.Kind {
		case KindGate:
			errs = append(errs, errors.New("a gate always waits for you: it has no if"))
		case KindWorkflow:
			errs = append(errs, errors.New("a workflow step has no if"))
		}
	}
	return errors.Join(errs...)
}

// prefixed is a step of a workflow put in by the step id: its group and
// the step its condition names are prefixed like its id and on-fail.
func (s Step) prefixed(id string) Step {
	if s.Parallel != "" {
		s.Parallel = id + "-" + s.Parallel
	}
	if s.If != nil {
		c := *s.If
		if c.Step != "" {
			c.Step = id + "-" + c.Step
		}
		s.If = &c
	}
	return s
}

// parseArtifacts reads "PLAN.md, reports/junit.xml".
func parseArtifacts(value string) ([]string, error) {
	var out []string
	for p := range strings.SplitSeq(value, ",") {
		p = strings.TrimSpace(p)
		if err := checkArtifactPath(p); err != nil {
			return nil, err
		}
		if slices.Contains(out, p) {
			return nil, fmt.Errorf("artifacts names %s twice", p)
		}
		out = append(out, p)
	}
	if len(out) > MaxArtifacts {
		return nil, fmt.Errorf("more than %d artifacts", MaxArtifacts)
	}
	return out, nil
}

// checkArtifactPath: a path relative to the worktree's top, with / between
// folders, that cannot leave it or name git's own files.
func checkArtifactPath(p string) error {
	switch {
	case p == "":
		return errors.New("artifacts needs file paths, separated by commas")
	case len(p) > MaxArtifactPath:
		return fmt.Errorf("the artifact path %q is longer than %d bytes", p, MaxArtifactPath)
	case strings.HasPrefix(p, "/") || strings.Contains(p, `\`):
		return fmt.Errorf("the artifact path %q must be relative to the worktree's top, with / between folders", p)
	case strings.ContainsFunc(p, unicode.IsControl):
		return fmt.Errorf("the artifact path %q contains a control character", p)
	}
	for part := range strings.SplitSeq(p, "/") {
		switch part {
		case "", ".", "..":
			return fmt.Errorf("the artifact path %q has an empty, . or .. part", p)
		case ".git":
			return fmt.Errorf("the artifact path %q is inside .git", p)
		}
	}
	return nil
}

// errIf is the form of an if.
var errIf = errors.New(`if needs "changed <patterns>", "not changed <patterns>", or "<step> passed", "continued" or "skipped" (optionally with "not" before the step)`)

// parseCondition reads "changed docs/**, *.md", "not changed …" or
// "[not] <step> passed|continued|skipped".
func parseCondition(value string) (*Condition, error) {
	c := &Condition{}
	rest := strings.TrimSpace(value)
	if word, after, ok := strings.Cut(rest, " "); ok && strings.EqualFold(word, "not") {
		c.Not, rest = true, strings.TrimSpace(after)
	}
	if word, after, ok := strings.Cut(rest, " "); ok && strings.EqualFold(word, "changed") {
		for p := range strings.SplitSeq(after, ",") {
			p = strings.TrimSpace(p)
			if err := checkPattern(p); err != nil {
				return nil, err
			}
			c.Changed = append(c.Changed, p)
		}
		if len(c.Changed) > MaxPatterns {
			return nil, fmt.Errorf("more than %d patterns in if", MaxPatterns)
		}
		return c, nil
	}
	i := strings.LastIndexByte(rest, ' ')
	if i < 0 {
		return nil, errIf
	}
	outcome := strings.ToLower(rest[i+1:])
	step := strings.TrimSpace(rest[:i])
	if !slices.Contains(outcomes, outcome) || step == "" {
		return nil, errIf
	}
	c.Step, c.Outcome = agenttask.Slug(step), outcome
	return c, nil
}

// checkPattern: a pattern of the simple part of .gitignore (match.go).
func checkPattern(p string) error {
	switch {
	case p == "":
		return errors.New("changed needs file patterns, separated by commas")
	case len(p) > MaxPattern:
		return fmt.Errorf("the pattern %q is longer than %d bytes", p, MaxPattern)
	case strings.ContainsAny(p, `![]\`):
		return fmt.Errorf("the pattern %q uses !, [ ] or \\: only *, ? and ** are supported", p)
	case strings.ContainsFunc(p, unicode.IsControl):
		return fmt.Errorf("the pattern %q contains a control character", p)
	}
	return nil
}

// group is the half-open range of the parallel group step i is in (i, i+1
// for a step without parallel).
func group(steps []Step, i int) (int, int) {
	if i < 0 || i >= len(steps) {
		return i, i + 1
	}
	name := steps[i].Parallel
	if name == "" {
		return i, i + 1
	}
	lo, hi := i, i+1
	for lo > 0 && steps[lo-1].Parallel == name {
		lo--
	}
	for hi < len(steps) && steps[hi].Parallel == name {
		hi++
	}
	return lo, hi
}

// checkGroups: a group's steps stand next to each other, there are 2 to
// MaxGroup of them, and no two of its scripts run the same configuration.
func checkGroups(steps []Step) error {
	seen := map[string]bool{}
	for i := 0; i < len(steps); {
		name := steps[i].Parallel
		if name == "" {
			i++
			continue
		}
		lo, hi := group(steps, i)
		switch {
		case seen[name]:
			return fmt.Errorf("the steps of the group %q must stand next to each other", name)
		case hi-lo < 2:
			return fmt.Errorf("the group %q needs at least two steps (step %q)", name, steps[i].Title)
		case hi-lo > MaxGroup:
			return fmt.Errorf("the group %q has more than %d steps", name, MaxGroup)
		}
		seen[name] = true
		var runs []string
		for _, s := range steps[lo:hi] {
			if s.Kind != KindScript {
				continue
			}
			key := s.Run + "\x00" + s.Repo // the same configuration in two repositories is fine
			if slices.Contains(runs, key) {
				if s.Repo != "" {
					return fmt.Errorf("two steps of the group %q run %s in %s", name, s.Run, s.Repo)
				}
				return fmt.Errorf("two steps of the group %q run %s", name, s.Run)
			}
			runs = append(runs, key)
		}
		i = hi
	}
	return nil
}

// checkConditions: not on the first step; a step an if names is an earlier
// one, outside the step's own group.
func checkConditions(steps []Step) error {
	for i, s := range steps {
		if s.If == nil {
			continue
		}
		if i == 0 {
			return fmt.Errorf("step %q: the first step has no if: it is the task's own first chat", s.Title)
		}
		if s.If.Step == "" {
			continue
		}
		j := slices.IndexFunc(steps, func(t Step) bool { return t.ID == s.If.Step })
		switch {
		case j < 0:
			return fmt.Errorf("step %q: if names no step of this workflow", s.Title)
		case j >= i:
			return fmt.Errorf("step %q: if must name an earlier step", s.Title)
		case s.Parallel != "" && steps[j].Parallel == s.Parallel:
			return fmt.Errorf("step %q: if cannot name a step of its own group, %q runs at the same time", s.Title, steps[j].Title)
		}
	}
	return nil
}
