package workflows

import (
	"context"
	"errors"

	"flint/internal/cli"
	"flint/internal/feature"
	"flint/internal/usage"
)

// What the user approves at a gate (docs/design/workflows.md, "What you are
// approving"): the run's changes and what the steps before the gate did, in
// one read the run tab and flint run show share. Information only: nothing
// here decides, enables or takes an approval.

// Bounds of a gate summary: names listed per line (the rest are counted)
// and the characters of a name or a note.
const (
	gateNames = 3
	gateName  = 120
	gateNote  = 300
)

// GateSummary is what a run that waits at a gate produced.
type GateSummary struct {
	// Gate is the id of the gate step the run waits at.
	Gate string `json:"gate"`
	// Evidence has one entry per acceptance criterion of the run
	// (evidence.go), what is missing first; CriteriaCut counts the criteria
	// past MaxCriteria, which are not listed.
	Evidence    []GateEvidence `json:"evidence"`
	CriteriaCut int            `json:"criteriaCut"`
	// Checks are the gate's own checks (gatecheck.go), whether a criterion
	// names them or not; Checking: Flint is making them now.
	Checks   []GateCheck `json:"checks"`
	Checking bool        `json:"checking"`
	// Repos has one entry per repository (one, with Repo "", for a run in
	// one repository).
	Repos []GateRepo `json:"repos"`
	// Reviews are the review steps before the gate that ran, in order.
	Reviews []GateReview `json:"reviews"`
	// SentBack are the steps work was sent back to, Count the times.
	SentBack []GateStep `json:"sentBack"`
	// Continued are the steps that failed and were passed with "Continue
	// anyway"; NotRun those whose condition did not hold.
	Continued []GateStep `json:"continued"`
	NotRun    []GateStep `json:"notRun"`
	// Artifacts are the steps that left files: Count kept, Missed not kept.
	Artifacts []GateStep `json:"artifacts"`
	Cost      GateCost   `json:"cost"`
}

// GateStep is one step a line of the summary names.
type GateStep struct {
	// Index is the step's place in the run (the run tab selects it).
	Index  int    `json:"index"`
	Step   string `json:"step"`
	Title  string `json:"title"`
	Count  int    `json:"count"`
	Missed int    `json:"missed"`
}

// GateReview is a review step's verdict: "pass", or "fail" for one the user
// continued past.
type GateReview struct {
	Index   int    `json:"index"`
	Step    string `json:"step"`
	Title   string `json:"title"`
	Verdict string `json:"verdict"`
}

// GateRepo is what one repository's task changed.
type GateRepo struct {
	Repo string `json:"repo"`
	Task string `json:"task"`
	// Note says why the changes could not be read ("": they could, and the
	// counts are real; otherwise they mean nothing).
	Note    string `json:"note"`
	Files   int    `json:"files"`
	Added   int    `json:"added"`
	Deleted int    `json:"deleted"`
	// Truncated: only the first files were listed, so OutsideCount may be
	// low.
	Truncated bool `json:"truncated"`
	// Reviewed counts the files (of Files) the user marked reviewed in the
	// Agent Tasks panel whose content has not changed since. It is what the
	// user said they read, shown to them: it never affects the approval.
	Reviewed int `json:"reviewed"`
	// Scoped: the task declares a scope. Outside names the first files
	// outside it, OutsideCount counts them all.
	Scoped       bool     `json:"scoped"`
	Outside      []string `json:"outside"`
	OutsideCount int      `json:"outsideCount"`
	// Overlaps name the first other live tasks that changed some of the
	// same files, OverlapCount counts them all; OverlapNote says why they
	// could not be compared.
	Overlaps     []GateOverlap `json:"overlaps"`
	OverlapCount int           `json:"overlapCount"`
	OverlapNote  string        `json:"overlapNote"`
}

// GateOverlap is another task that changed Files of the same files.
type GateOverlap struct {
	Task  string `json:"task"`
	Title string `json:"title"`
	Files int    `json:"files"`
}

// GateCost is what the run cost so far (RunCost's total).
type GateCost struct {
	Total     usage.Totals `json:"total"`
	Estimated bool         `json:"estimated"`
	Unpriced  bool         `json:"unpriced"`
	Partial   bool         `json:"partial"`
}

var errNotAtGate = errors.New("the run is not waiting at a gate")

// atGate reports whether r waits at a gate step.
func atGate(r Run) bool {
	return r.State == StateWaiting && r.valid() && r.Steps[r.Current].Kind == KindGate
}

// GateSummary is what the user is asked to approve at the gate run id waits
// at. It runs git in the run's worktrees (through the host), so the run tab
// asks when the gate is shown, not with every list. Read-only.
func (a *API) GateSummary(id string) (GateSummary, error) {
	r, err := a.run(id)
	if err != nil {
		return GateSummary{}, err
	}
	if !atGate(r) {
		return GateSummary{}, errNotAtGate
	}
	ctx, cancel := a.ctx(requestTimeout)
	defer cancel()
	s := gateSummary(r, a.gateRepos(ctx, r), runCost(r, a.runUsage(r)))
	s.Checking = a.engine.checkingNow(r.ID)
	s.Evidence, s.Checks = a.evidence(ctx, r)
	s.CriteriaCut = r.CriteriaCut
	return s, nil
}

// gateRepos reads each repository's changes.
func (a *API) gateRepos(ctx context.Context, r Run) []GateRepo {
	if !r.multi() {
		c, err := a.host.TaskChangedFiles(ctx, r.Task)
		return []GateRepo{gateRepo("", r.Task, c, err)}
	}
	out := make([]GateRepo, len(r.Repos))
	for i, rr := range r.Repos {
		c, err := a.host.TaskChangedFiles(ctx, rr.Task)
		out[i] = gateRepo(rr.Name, rr.Task, c, err)
	}
	return out
}

// gateRepo bounds what the host read for one task.
func gateRepo(name, task string, c feature.ChangedFiles, err error) GateRepo {
	g := GateRepo{Repo: name, Task: task, Outside: []string{}, Overlaps: []GateOverlap{}}
	if err != nil {
		g.Note = cli.Cut("could not read the changes: "+err.Error(), gateNote)
		return g
	}
	g.Files, g.Added, g.Deleted, g.Truncated, g.Scoped = c.Files, c.Added, c.Deleted, c.Truncated, c.Scoped
	g.Reviewed = min(c.Reviewed, c.Files)
	g.OutsideCount = len(c.Outside)
	for _, p := range c.Outside[:min(len(c.Outside), gateNames)] {
		g.Outside = append(g.Outside, cli.Cut(p, gateName))
	}
	g.OverlapCount = len(c.Overlaps)
	for _, o := range c.Overlaps[:min(len(c.Overlaps), gateNames)] {
		g.Overlaps = append(g.Overlaps, GateOverlap{Task: o.Task, Title: cli.Cut(o.Title, gateName), Files: len(o.Files) + o.More})
	}
	if c.OverlapNote != "" {
		g.OverlapNote = cli.Cut(c.OverlapNote, gateNote)
	}
	return g
}

// gateSummary puts the run's own records next to the repositories' changes.
// Only the steps before the gate count: those after it have not run.
func gateSummary(r Run, repos []GateRepo, cost RunCost) GateSummary {
	s := GateSummary{
		Evidence: []GateEvidence{}, Checks: []GateCheck{}, Repos: repos, Reviews: []GateReview{}, SentBack: []GateStep{}, Continued: []GateStep{}, NotRun: []GateStep{}, Artifacts: []GateStep{},
		Cost: GateCost{Total: cost.Total, Estimated: cost.Estimated, Unpriced: cost.Unpriced, Partial: cost.Partial},
	}
	if r.valid() {
		s.Gate = r.Steps[r.Current].ID
	}
	for i := range min(r.Current, len(r.Steps), len(r.Records)) {
		st, rec := r.Steps[i], r.Records[i]
		ref := GateStep{Index: i, Step: st.ID, Title: cli.Cut(st.Title, gateName)}
		if rec.SentBack > 0 {
			sb := ref
			sb.Count = rec.SentBack
			s.SentBack = append(s.SentBack, sb)
		}
		switch {
		case rec.NotRun:
			s.NotRun = append(s.NotRun, ref)
			continue
		case rec.State != StepDone:
			continue
		case rec.Skipped:
			s.Continued = append(s.Continued, ref)
		}
		if st.Kind == KindReview {
			verdict := "pass"
			if rec.Skipped {
				verdict = "fail"
			}
			s.Reviews = append(s.Reviews, GateReview{Index: i, Step: st.ID, Title: ref.Title, Verdict: verdict})
		}
		if len(rec.Artifacts) > 0 {
			a := ref
			for _, f := range rec.Artifacts {
				if f.Kept {
					a.Count++
				} else {
					a.Missed++
				}
			}
			s.Artifacts = append(s.Artifacts, a)
		}
	}
	return s
}
