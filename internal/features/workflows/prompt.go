package workflows

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"flint/internal/feature"
	"flint/internal/textsafe"
)

// MaxPrompt bounds the text of a step prompt, in bytes. When it is too long,
// the feedback is cut first, then the task, then the step's own text.
const MaxPrompt = 48 << 10

const (
	promptHead     = "===== Workflow step (from Flint) ====="
	promptFeedback = "===== Sent back to this step ====="
	promptStep     = "===== Your step ====="
	promptTask     = "===== The task ====="
	promptFiles    = "===== Files earlier steps left ====="
	promptCriteria = "===== Acceptance criteria ====="
	cutNote        = "[cut: too long]"

	// defaultReview is what a review step says when its file says nothing.
	defaultReview = "Review the diff of this branch against its base: look for bugs, missing tests, " +
		"and whether the change does what the task asks."
)

// StepPrompt is the text the agent of the run's current step (agent or
// review) gets. With withTask the task's description closes it; without, the
// text ends with the "===== The task =====" line (no newline after it),
// because Flint appends the task's description itself for the first step.
// Every text put in is made fence-safe, and the whole is at most MaxPrompt
// bytes.
func StepPrompt(r Run, withTask bool) string { return stepPrompt(r, r.Current, withTask) }

// stepPrompt is StepPrompt for step m of the current group.
func stepPrompt(r Run, m int, withTask bool) string { return stepPromptWith(r, m, withTask, "") }

// stepPromptWith is stepPrompt with the section that says where a run across
// several repositories works (reposBlock; "" for a run in one).
func stepPromptWith(r Run, m int, withTask bool, repos string) string {
	if !r.valid() || m < 0 || m >= len(r.Steps) {
		return ""
	}
	step := r.Steps[m]
	text := strings.TrimSpace(step.Text)
	if text == "" && step.Kind == KindReview {
		text = defaultReview
	}
	p := promptParts{
		head:     promptIntro(r, m) + repos + filesBlock(r, m) + criteriaBlock(r, m),
		feedback: strings.TrimSpace(r.Feedback),
		text:     text,
		desc:     strings.TrimSpace(r.Description),
		withTask: withTask,
	}
	return p.fit().render()
}

// turnRules tell an agent step that its turn is the step: an agent that
// ends its turn "waiting for the background job" leaves its work unfinished
// and uncommitted (docs/design/unattended-runs.md, part 3).
const turnRules = "The step ends when your turn ends: Flint reads your last message then and goes on. " +
	"Do not start background jobs or wait for notifications, CI or other processes: run what you need in the foreground and wait for it in this turn. " +
	"If you changed files, commit them before the result line, unless this step says otherwise."

// reviewerRules say what Flint lets a reviewer do by itself (the reviewer
// policy, agentsession.reviewerDecide), so it does not try the rest.
const reviewerRules = "You may read and search files in this folder. You run no commands, not even git: " +
	"read git through Flint's tools review_status, review_diff, review_log, review_show and review_blame " +
	"(mcp__flint__review_diff with base set to the branch this one started from shows the whole change; review_log with base and head lists its commits). " +
	"You cannot edit files, run commands or fetch anything, and you need not run the tests: a script step does that. " +
	"The review ends when your turn ends: do not start background jobs or wait for them."

// promptIntro is the fixed part: where the step is in the run, and the rules.
func promptIntro(r Run, m int) string {
	step := r.Steps[m]
	var b strings.Builder
	b.WriteString(promptHead + "\n")
	fmt.Fprintf(&b, "You are taking step %d of %d, %q, of the workflow %q.\n",
		m+1, len(r.Steps), textsafe.FenceSafe(oneLine(step.Title)), textsafe.FenceSafe(oneLine(r.Workflow)))
	b.WriteString("The steps: " + stepList(r, m) + "\n")
	b.WriteString("Earlier steps left their work in this folder: read the files and the commits.\n")
	if lo, hi := r.group(m); hi-lo > 1 {
		var others []string
		for i := lo; i < hi; i++ {
			if i != m {
				others = append(others, textsafe.FenceSafe(oneLine(r.Steps[i].Title)))
			}
		}
		b.WriteString("Other steps run in this folder at the same time as this one (" + strings.Join(others, ", ") + "): files may change while you read.\n")
	}
	if len(step.Artifacts) > 0 {
		b.WriteString("Before you end, leave these files in this folder (Flint checks them): " + textsafe.FenceSafe(strings.Join(step.Artifacts, ", ")) + ".\n")
	}
	if step.Kind == KindReview {
		b.WriteString("You are reviewing work another agent did. Do not change any files.\n")
		b.WriteString(reviewerRules + "\n")
		b.WriteString("Do not ask the user questions: nobody reads this chat until the step is over.\n")
	} else {
		b.WriteString("Do only this step. Do not ask the user questions: nobody reads this chat until the step is over.\n")
		b.WriteString(turnRules + "\n")
	}
	b.WriteString(resultRule(step.Kind) + "\n")
	return b.String()
}

// resultRule is the line that tells a step's agent how to end its answer:
// the step prompt's and the continue message's.
func resultRule(kind Kind) string {
	if kind == KindReview {
		return "End your answer with one line, exactly: \"RESULT: PASS\" when the work is good as it is, " +
			"or \"RESULT: FAIL\" after listing what must change."
	}
	return "End your answer with one line, exactly: \"RESULT: DONE\" when the step is done, " +
		"or \"RESULT: BLOCKED\" when you cannot finish it, after saying why."
}

// continueText opens the message a step's chat gets when Flint continues
// it after a restart (continueMessage).
const continueText = "Flint restarted while you were working on this step. Check the state of the worktree " +
	"(git status, your last changes) and continue the step from where it stopped."

// continueMessage is the message step m's chat gets when it is continued
// after a restart: a constant text and the step's result rule, nothing
// from the user or the agent.
func continueMessage(r Run, m int) string {
	if m < 0 || m >= len(r.Steps) {
		return ""
	}
	return continueText + "\n" + resultRule(r.Steps[m].Kind) + evidenceReminder(r, m)
}

// stepList is "1. Plan (done) · 2. Implement (now) · 3. Test (script) · …",
// the steps of a group joined by " + " ("3. Test (script) + 4. Review (now)"),
// m the step the prompt is for.
func stepList(r Run, m int) string {
	var b strings.Builder
	for i, s := range r.Steps {
		label := ""
		switch {
		case r.Records[i].State == StepDone:
			label = " (done)"
		case i == m:
			label = " (now)"
		case s.Kind == KindScript:
			label = " (script)"
		case s.Kind == KindGate:
			label = " (you)"
		}
		if i > 0 {
			if s.Parallel != "" && r.Steps[i-1].Parallel == s.Parallel {
				b.WriteString(" + ")
			} else {
				b.WriteString(" · ")
			}
		}
		fmt.Fprintf(&b, "%d. %s%s", i+1, textsafe.FenceSafe(oneLine(s.Title)), label)
	}
	return b.String()
}

// maxFilesBlock bounds the list of files earlier steps left, in bytes.
const maxFilesBlock = 8 << 10

// filesBlock names the files the steps before m left (only their names:
// the agent reads them in the worktree), "" when none did.
func filesBlock(r Run, m int) string {
	var b strings.Builder
	for i := 0; i < m && i < len(r.Records); i++ {
		if r.Records[i].State != StepDone {
			continue
		}
		for _, a := range r.Records[i].Artifacts {
			in := ""
			if a.Repo != "" {
				in = ", in " + textsafe.FenceSafe(a.Repo)
			}
			fmt.Fprintf(&b, "- %s (from %s%s)\n", textsafe.FenceSafe(oneLine(a.Path)), textsafe.FenceSafe(oneLine(r.Steps[i].Title)), in)
		}
	}
	if b.Len() == 0 {
		return ""
	}
	list := b.String()
	if len(list) > maxFilesBlock {
		list = cutText(list, maxFilesBlock) + "\n"
	}
	return promptFiles + "\n" + list
}

// promptRepos heads the section of a run across several repositories.
const promptRepos = "===== Repositories ====="

// reposBlock tells the agent of step m of a run across several
// repositories where the step works: each repository's worktree, name,
// branch and base (tasks, from the host), the working directory first, and
// what is not part of the step. "" for a run in one repository.
func reposBlock(r Run, m int, tasks map[string]feature.AgentTask) string {
	idx := r.stepRepos(m)
	if len(idx) == 0 {
		return ""
	}
	line := func(i int, here string) string {
		t := tasks[r.Repos[i].Task]
		return fmt.Sprintf("- %s%s: repository %s, branch %s (from %s)\n",
			textsafe.FenceSafe(oneLine(t.Worktree)), here, textsafe.FenceSafe(r.Repos[i].Name), textsafe.FenceSafe(oneLine(t.Branch)), textsafe.FenceSafe(oneLine(t.Base)))
	}
	var b strings.Builder
	b.WriteString(promptRepos + "\n")
	fmt.Fprintf(&b, "This run works in %d repositories, each in its own worktree on its own branch.", len(r.Repos))
	switch {
	case len(idx) == 1:
		b.WriteString(" This step works in one of them, your working directory:\n")
		b.WriteString(line(idx[0], " (your working directory)"))
	default:
		b.WriteString(" This step works in:\n")
		for _, i := range idx {
			here := ""
			if i == 0 { // the chat runs in the lead's worktree
				here = " (your working directory)"
			}
			b.WriteString(line(i, here))
		}
		if !slices.Contains(idx, 0) { // the chat still runs in the lead's worktree
			b.WriteString(line(0, " (your working directory, not part of this step: do not change it)"))
		}
		if r.Steps[m].Kind == KindAgent {
			b.WriteString("Commit in each folder on its own branch.\n")
		}
	}
	var others []string
	for i := range r.Repos {
		if !slices.Contains(idx, i) && (i != 0 || len(idx) == 1) {
			others = append(others, textsafe.FenceSafe(r.Repos[i].Name))
		}
	}
	if len(others) > 0 {
		b.WriteString("The run's other repositories (" + strings.Join(others, ", ") + ") are not part of this step: do not change them.\n")
	}
	return b.String()
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// promptParts are the variable texts of a prompt; render shortens them until
// the whole fits.
type promptParts struct {
	head, feedback, text, desc string
	withTask                   bool
}

func (p promptParts) render() string {
	var b strings.Builder
	b.WriteString(p.head)
	if p.feedback != "" {
		b.WriteString(promptFeedback + "\n" + textsafe.FenceSafe(p.feedback) + "\n")
	}
	b.WriteString(promptStep + "\n" + textsafe.FenceSafe(p.text) + "\n")
	b.WriteString(promptTask)
	if p.withTask {
		b.WriteString("\n" + textsafe.FenceSafe(p.desc))
	}
	return b.String()
}

// fit cuts the feedback, then the task, then the step's text, until the
// prompt is at most MaxPrompt bytes.
func (p promptParts) fit() promptParts {
	for _, field := range []*string{&p.feedback, &p.desc, &p.text} {
		over := len(p.render()) - MaxPrompt
		if over <= 0 {
			return p
		}
		if *field == "" || (field == &p.desc && !p.withTask) {
			continue
		}
		*field = cutText(*field, len(*field)-over)
	}
	return p
}

// cutText keeps the beginning of s, at most keep bytes of it, and says that
// the rest was cut.
func cutText(s string, keep int) string {
	keep -= len(cutNote) + 1
	if keep <= 0 {
		return cutNote
	}
	if keep > len(s) {
		keep = len(s)
	}
	for keep > 0 && keep < len(s) && !utf8.RuneStart(s[keep]) {
		keep--
	}
	return strings.TrimRight(s[:keep], " \t\n") + "\n" + cutNote
}
