package workflows

import (
	"fmt"
	"slices"
	"strings"
)

// gateCLIText is the "At this gate:" part of run show, the run tab's summary
// next to Approve in words (frontend gateLines says the same). Lines with
// nothing to say are left out; what could not be read is said.
func gateCLIText(s GateSummary) string {
	var lines []string
	add := func(format string, a ...any) { lines = append(lines, fmt.Sprintf(format, a...)) }
	for _, g := range s.Repos {
		in := ""
		if g.Repo != "" {
			in = " in " + g.Repo
		}
		if g.Note != "" {
			add("Changes%s: %s", in, g.Note)
			continue
		}
		add("Changes%s: %s", in, changedText(g))
		if g.Files > 0 {
			add("Reviewed by you%s: %d of %s", in, g.Reviewed, plural(g.Files, "file"))
		}
		if g.OutsideCount > 0 {
			add("Outside the requested scope%s: %s", in, namedList(quoteAll(g.Outside), g.OutsideCount, "file"))
		}
		if g.Truncated && g.Scoped {
			add("Scope%s: only the first files were checked; open the changes for the rest", in)
		}
		if g.OverlapCount > 0 {
			names := make([]string, len(g.Overlaps))
			for i, o := range g.Overlaps {
				names[i] = fmt.Sprintf("%q (%s)", o.Title, plural(o.Files, "file"))
			}
			add("Also changed by other tasks%s: %s", in, namedList(names, g.OverlapCount, "task"))
		}
		if g.OverlapNote != "" {
			add("Other tasks%s: could not be compared: %s", in, g.OverlapNote)
		}
	}
	for _, rv := range s.Reviews {
		verdict := "review passed"
		if rv.Verdict != "pass" {
			verdict = "review failed"
		}
		add("%q: %s", rv.Title, verdict)
	}
	if len(s.SentBack) > 0 {
		parts := make([]string, len(s.SentBack))
		for i, st := range s.SentBack {
			parts[i] = fmt.Sprintf("%q %s", st.Title, plural(st.Count, "time"))
		}
		add("Sent back: %s", strings.Join(parts, ", "))
	}
	if len(s.Continued) > 0 {
		add("Continued past a failure: %s", strings.Join(stepTitles(s.Continued), ", "))
	}
	if len(s.NotRun) > 0 {
		add("Not run (condition did not hold): %s", strings.Join(stepTitles(s.NotRun), ", "))
	}
	if len(s.Artifacts) > 0 {
		parts := make([]string, len(s.Artifacts))
		for i, st := range s.Artifacts {
			parts[i] = fmt.Sprintf("%q %d", st.Title, st.Count)
			if st.Missed > 0 {
				parts[i] += fmt.Sprintf(" (%d not kept)", st.Missed)
			}
		}
		add("Files kept: %s", strings.Join(parts, ", "))
	}
	if c := s.Cost; c.Total.Tokens() > 0 {
		cost := totalsText(c.Total)
		if c.Partial {
			cost += " (partial)"
		}
		add("Cost so far: %s", cost)
	}
	criteria := evidenceCLIText(s) + checksCLIText(s)
	if len(lines) == 0 {
		return criteria
	}
	return criteria + "\nAt this gate:\n  " + strings.Join(lines, "\n  ") + "\n"
}

// stateWords are the states of a criterion as the user reads them (the run
// tab's STATE_WORDS).
var stateWords = map[string]string{
	EvidenceMissing: "missing",
	EvidenceStale:   "out of date",
	EvidenceClaimed: "claimed by the agent",
	EvidenceChecked: "checked by Flint",
}

// evidenceNote closes the list of criteria: what Flint cannot check.
const evidenceNote = "Flint checks what a step or a check gave on this code, not that it shows the criterion."

// evidenceCLIText is the "Acceptance criteria" part of run show, "" for a
// run without criteria.
func evidenceCLIText(s GateSummary) string {
	if len(s.Evidence) == 0 {
		return ""
	}
	count := map[string]int{}
	checked := false
	var rows strings.Builder
	for _, g := range s.Evidence {
		count[g.State]++
		checked = checked || g.State == EvidenceChecked
		fmt.Fprintf(&rows, "  [%s] %d. %s\n", stateWords[g.State], g.Criterion, g.Text)
		if g.Claim != "" {
			fmt.Fprintf(&rows, "      %s says: %q\n", g.By, g.Claim)
		}
		fmt.Fprintf(&rows, "      %s\n", g.Detail)
		rows.WriteString(testCheckCLIText(g))
	}
	var parts []string
	for _, st := range evidenceStates {
		if count[st] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", count[st], stateWords[st]))
		}
	}
	text := "\nAcceptance criteria (" + strings.Join(parts, ", ") + "):\n" + rows.String()
	if s.CriteriaCut > 0 {
		text += fmt.Sprintf("  %d more not listed: a run follows at most %d criteria.\n", s.CriteriaCut, MaxCriteria)
	}
	if checked {
		text += "  " + evidenceNote + "\n"
	}
	return text
}

// checksCLIText is the "Checks" part of run show: the gate's checks no
// criterion names; "" without any.
func checksCLIText(s GateSummary) string {
	var b strings.Builder
	for _, c := range s.Checks {
		if slices.ContainsFunc(s.Evidence, func(g GateEvidence) bool { return g.Check == c.ID }) {
			continue
		}
		if b.Len() == 0 {
			b.WriteString("\nChecks:\n")
		}
		fmt.Fprintf(&b, "  [%s] %s %s\n      %s\n", stateWords[c.State], c.Title, c.Expects, c.Detail)
	}
	return b.String()
}

// changedText is "12 files, +340 −25" ("no files" when nothing changed).
func changedText(g GateRepo) string {
	if g.Files == 0 {
		return "no files changed"
	}
	return fmt.Sprintf("%s, +%d −%d", plural(g.Files, "file"), g.Added, g.Deleted)
}

// namedList is "a, b, c and 4 more" for the first names of total.
func namedList(names []string, total int, noun string) string {
	s := strings.Join(names, ", ")
	if more := total - len(names); more > 0 {
		s += fmt.Sprintf(" and %d more", more)
	}
	return fmt.Sprintf("%s: %s", plural(total, noun), s)
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func quoteAll(ss []string) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = fmt.Sprintf("%q", s)
	}
	return out
}

func stepTitles(steps []GateStep) []string {
	out := make([]string, len(steps))
	for i, s := range steps {
		out[i] = fmt.Sprintf("%q", s.Title)
	}
	return out
}
