# Discovery: feature ideas that set Flint apart (16 December 2026)

Flint's thesis is that the agent writes and the person decides and checks. What sets it apart is therefore not another editor feature, but whatever saves the three things the person runs short of: attention, trust and understanding of the code. This note records eight ideas along that line, from a brainstorm. None of them is designed or scheduled yet.

## Ideas

Ordered from the strongest.

1. **Evidence instead of a diff at the gate.** A work item has acceptance criteria, and the agent must attach evidence to each one: a test run, a query result, an HTTP response, a screenshot. At the gate you approve a list of "criterion → evidence", and read the diff only where the evidence is missing.
2. **Review by risk, not by file order.** The diff is sorted and collapsed by where a person is needed: lines no test covers, changes to a public API, sensitive paths, files outside the scope that was asked for. The rest goes into a collapsed "mechanical" section.
3. **Comprehension coverage.** Like test coverage, but for your head: a map of the code an agent wrote and no person has read. With it, a "tour of the change": the diff in dependency order with a narrative, instead of an alphabetical list of files.
4. **Provenance ("agent blame").** Every line knows which agent wrote it, in which workflow run, from which prompt, who approved the gate, and what it cost. From a line you jump to the moment in the transcript where the decision was made.
5. **A process that learns.** The agent turns your review corrections into a proposed rule, a file in the repository that you approve at a gate and that the next agent receives. With it, metrics per workflow step: how often review sends the work back, which agent does best on which step, what a step costs.
6. **Regression tests for workflows.** When you change a prompt or a workflow, replay it on past work items and compare the result and the cost with the old version. These are tests for the process, not for the code.
7. **The gate in your pocket.** Agents work for hours, and the headless daemon already exists. A notification on the phone with a summary of the evidence and two buttons: approve, or send back with a comment.
8. **Predicting collisions between parallel agents.** Flint sees live that two worktrees are heading into the same functions, and warns before the merge conflict exists.

## Where to start

Ideas 1 and 2 together change the review model itself, and review is the bottleneck when working with agents. The smallest version of idea 2 is a single "outside the requested scope" section in the existing review panel, with no full risk scoring. Ideas 3 and 4 are the most original and also the most expensive.

## What was checked

Only the README and a keyword search of `docs/FEATURES.md`; neither the code nor `docs/design` was read. "Provenance", "tour", "coverage", "mobile" and "trace" do not occur in `docs/FEATURES.md` at all. Ideas 5, 6 and 8 may exist in part: "replay", "memory" and "compare" do occur there, and the repository has `tasks_compare.go` and `usage_state.go`. Check for overlap before designing any of them.
