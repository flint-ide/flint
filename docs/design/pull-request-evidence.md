# What Flint recorded, in the pull request

Status: implemented. **Create PR** of an agent task published the task's first line as the title and its text as the description. A reviewer on GitHub, who may not have Flint, saw nothing of what Flint knows: which [acceptance criteria](evidence.md) are shown and by what, which checks ran on this code, which changed lines no test ran, and [where to look first](review-by-risk.md). Now the description ends with that, as plain Markdown.

## What is published

After the task's text and a line across, under the heading "What Flint recorded":

- **Which commit it is about,** and that later commits do not change it. It is a record of one moment, not a status.
- **The acceptance criteria**, when a workflow run of this task has some: missing first, then out of date, claimed by the agent, checked by Flint, in the states of [evidence.md](evidence.md). An agent's claim is quoted behind "Claimed by the agent, not checked". A checked one names the script step, test, file or check that passed, and a sentence says that the agent chose which result shows which criterion. When the user had Flint [check the test without the change](test-check.md) on this code, the line says what came of it; a check that could not tell, or of other code, is left out.
- **The script steps and checks of the run**: passed on this code, passed but the code changed since, failed, failed and continued past, not run. Counts of the tests in a step's output, never the output.
- **The changed lines the tests ran**, from the last run with coverage, counted only where the text it measured is the text of the commit. Files nobody measured are counted as such.
- **The files to look at first**, with the reason for each, at most ten; how many files only moved or were reformatted.

A part Flint has nothing for says so ("none, because no workflow run took this task", "3 files not measured"). A gap would read as "fine".

## What Flint trusts

The description is public, and much of what goes into it was written by an agent, or by the code an agent wrote.

- **States come from Flint's records and the code, when the pull request is made.** The rows are the gate's own (`evidenceRows`), so nothing can be checked here that is not at the gate.
- **It is about the commit that is pushed.** The branch is pushed, not the worktree. Changed files, risk and coverage are read from the branch's newest commit. The results of a run are judged in the worktree, so they are out of date when that has another commit checked out than the branch, or edits that are not committed.
- **The yes is for that commit.** If the branch got commits while the question was open, nothing is pushed.
- **Flint's words are plain text, everything else is in a code span.** On GitHub a backslash before `@name` still notifies the person, and `&#64;` does too. Inside a code span nothing is a mention, a reference, a link, an image, HTML or emphasis. So every criterion, claim, name and path is on one line in a span whose fence is longer than any run of backticks in it. A claim that reads "Checked by Flint" is a quoted claim.
- **The task's text cannot swallow the part.** An unclosed code fence, comment or `<details>` before it would hide it or take it in. Flint parses the whole description, and when its heading would not stand on its own, publishes the task's text in a code block.
- **What stays in Flint**: the output of scripts, the answers of checks, error messages, the names of uncommitted files, and which patterns the user marked as sensitive (only that the author marked the path). Quoted text goes through `internal/redact`, and absolute paths in it become "[local path]".
- **Bounds**: 200 characters a quote, 20 criteria and 20 results, 10 files, about 24 KiB in all. The rest is counted.

## Before it is published

The native question shows the counts of each part, in Flint's own words. The whole text can be read first: **PR text** above the task's changed files shows it as the exact Markdown, since a rendered one would hide a comment or HTML in it. `flint task pr <task> --preview` prints the same, and `flint run pr <run> --preview` the descriptions of a run across several repositories, where each pull request lists what ran in its own repository.

Nothing here stands in the way of the pull request. What cannot be read is said in the description and written to the log.

`agentTasks.pullRequestEvidence` (on) leaves the part out; the description is then the task's text, as before.

## How

`internal/prtext` writes the text from plain facts and knows neither git nor workflows. `tasks_pr.go` collects them: `git.CommitStat` and `CommitTexts` read the commit, `riskOrder` is the one of the review, and a feature hook, `Instance.TaskEvidence`, gives what the workflow run recorded (`workflows/published.go`).

A script step's code fingerprint used to be taken only in a run with criteria. It is now taken for every script step, because the description says of each whether it ran on this code. A step of an older run has none, so it is published as "Flint did not record which code it ran on".

## Left out

- **Updating the description after later commits, or a comment from a bot.** The part names its commit instead.
- **A score**, or a single "ready".
- **Pull requests made elsewhere**, on GitHub or by an agent with `gh`.
- **A rendered preview.** GitHub's rendering is not Flint's.
- **Ordering the files of Flint's pull request view by risk.** It has patches, not whole texts ([review-by-risk.md](review-by-risk.md#left-out)).
- **Changing the title**, which is the task's first line as before.
