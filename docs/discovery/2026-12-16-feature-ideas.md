# Discovery: feature ideas that set Flint apart (16 December 2026)

Flint's thesis is that the agent writes and the person decides and checks. What sets it apart is therefore not another editor feature, but whatever saves the three things the person runs short of: attention, trust and understanding of the code. This note records ideas along that line, from a brainstorm. It lists only what is still open: the parts that were built are described in [FEATURES.md](../FEATURES.md) and are no longer here. The ideas keep their original numbers, which other documents refer to. None of what remains is designed or scheduled yet.

## Ideas

Ordered from the strongest.

- **Idea 1. Evidence instead of a diff at the gate.** A work item has acceptance criteria, and the agent must attach evidence to each one: a test run, a query result, an HTTP response, a screenshot. At the gate you approve a list of "criterion → evidence", and read the diff only where the evidence is missing.
- **Idea 2. Review by risk, not by file order.** The diff is sorted and collapsed by where a person is needed: lines no test covers, changes to a public API, sensitive paths. The rest goes into a collapsed "mechanical" section.
- **Idea 3. Comprehension coverage.** Like test coverage, but for your head: a map of the code an agent wrote and no person has read. With it, a "tour of the change": the diff in dependency order with a narrative, instead of an alphabetical list of files.
- **Idea 4. Provenance ("agent blame").** Every line knows which agent wrote it, in which workflow run, from which prompt, who approved the gate, and what it cost. From a line you jump to the moment in the transcript where the decision was made.
- **Idea 5. A process that learns.** The agent turns your review corrections into a proposed rule, a file in the repository that you approve at a gate and that the next agent receives.
- **Idea 6. Regression tests for workflows.** When you change a prompt or a workflow, replay it on past work items and compare the result and the cost with the old version. These are tests for the process, not for the code.
- **Idea 7. The gate in your pocket.** Answering a waiting gate from the phone: approve, or send back with a comment.
- **Idea 8. Predicting collisions between parallel agents.** Flint sees live that two worktrees are heading into the same functions, and warns before the merge conflict exists.

## Where to start

Idea 1 changes the review model itself, and review is the bottleneck when working with agents. Ideas 3 and 4 are the most original and also the most expensive.

## What was checked

The code and `docs/design` were read for each idea on 18 December 2026. What stands in the way of each:

- **Idea 1:** a work item has no acceptance criteria field, and nothing says which evidence Flint can trust (what it produced itself, such as a script step's result or a kept artifact) and which an agent only claims.
- **Idea 2:** Flint has no test coverage data and no notion of a public API or of sensitive paths to sort by.
- **Idea 3:** what a person read is recorded only as per-file "reviewed" marks on an agent task's changes (the person's own, cleared when the file changes again, counted at a workflow's gate). Nothing records which lines or which code outside a task's change list a person read, so there is no map of unread code across the repository. The tour needs a dependency graph and a narrative written by an agent.
- **Idea 4:** agents commit with their own git, so no commit is tied to a run, a step or a chat, and an approval records a time but no person.
- **Idea 5:** a step's prompt is built in one place (`internal/features/workflows/prompt.go`), which is where an approved rules file would go in. Nothing proposes a rule.
- **Idea 6:** a run stores its task text and a frozen copy of its steps, but not the commit it started from, so a replay would not start where the original did. Each replay spends real agent usage, and one sample is noise.
- **Idea 7:** a decision from a phone needs an inbound channel, which [the headless design](../design/headless.md) rules out ("no new listener"), and a way to keep a human decision a person's.
- **Idea 8:** nothing in Flint knows which functions a change touches.
