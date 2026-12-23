# Discovery: feature ideas that set Flint apart (16 December 2026)

Flint's thesis is that the agent writes and the person decides and checks. What sets it apart is therefore not another editor feature, but whatever saves the three things the person runs short of: attention, trust and understanding of the code. This note records ideas along that line, from a brainstorm. It lists only what is still open: the parts that were built are described in [FEATURES.md](../FEATURES.md) and are no longer here. The ideas keep their original numbers, which other documents refer to. None of what remains is designed or scheduled yet.

## Ideas

Ordered from the strongest.

- **Idea 1. Evidence of more kinds at the gate.** Query results, HTTP responses and screenshots as evidence for an acceptance criterion that Flint makes or checks itself, and an answer to whether a test that passed really covers the criterion it is named for.
- **Idea 2. Review by risk in pull requests.** An agent task's changes are ordered by where a person is needed ([the design](../design/review-by-risk.md)). The files of a pull request are not.
- **Idea 3. Comprehension coverage.** Like test coverage, but for your head: a map of the code an agent wrote and no person has read. With it, a "tour of the change": the diff in dependency order with a narrative, instead of an alphabetical list of files.
- **Idea 4. Provenance ("agent blame").** Every line knows which agent wrote it, in which workflow run, from which prompt, who approved the gate, and what it cost. From a line you jump to the moment in the transcript where the decision was made.
- **Idea 5. A process that learns.** The agent turns your review corrections into a proposed rule, a file in the repository that you approve at a gate and that the next agent receives.
- **Idea 6. Regression tests for workflows.** When you change a prompt or a workflow, replay it on past work items and compare the result and the cost with the old version. These are tests for the process, not for the code.
- **Idea 7. The gate in your pocket.** Answering a waiting gate from the phone: approve, or send back with a comment.
- **Idea 8. Predicting collisions between parallel agents.** Flint sees live that two worktrees are heading into the same functions, and warns before the merge conflict exists.

## Where to start

Idea 1 saves the most reading, and review is the bottleneck when working with agents. Ideas 3 and 4 are the most original and also the most expensive.

## What was checked

The code and `docs/design` were read for each idea on 18 December 2026. What stands in the way of each:

- **Idea 1:** Flint trusts a script step's result and the files it writes ([the design](../design/evidence.md)), and a gate can declare HTTP requests and queries that Flint makes itself. A screenshot a step wrote is shown, and a named test is looked up in the step's output. Whether a picture is right, and whether a test fits its criterion, remains the agent's word.
- **Idea 2:** the pull request view reads its files and patches from GitHub, not from a work tree, so the whole texts the rules compare and the test coverage of exactly that code are missing there.
- **Idea 3:** what a person read is recorded only as per-file "reviewed" marks on an agent task's changes (the person's own, cleared when the file changes again, counted at a workflow's gate). Nothing records which lines or which code outside a task's change list a person read, so there is no map of unread code across the repository. The tour needs a dependency graph and a narrative written by an agent.
- **Idea 4:** agents commit with their own git, so no commit is tied to a run, a step or a chat, and an approval records a time but no person. (Since then: [agent blame](../design/agent-blame.md) ties a commit to a chat, a task and a workflow step from what Flint observed.)
- **Idea 5:** a step's prompt is built in one place (`internal/features/workflows/prompt.go`), which is where an approved rules file would go in. Nothing proposes a rule.
- **Idea 6:** a run stores its task text and a frozen copy of its steps, but not the commit it started from, so a replay would not start where the original did. Each replay spends real agent usage, and one sample is noise.
- **Idea 7:** a decision from a phone needs an inbound channel, which [the headless design](../design/headless.md) rules out ("no new listener"), and a way to keep a human decision a person's.
- **Idea 8:** nothing in Flint knows which functions a change touches.
