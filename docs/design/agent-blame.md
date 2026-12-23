# Agent blame

Git blame names a line's author. With agents that is you for every line, because agents commit with your git identity.
Agent blame adds what Flint itself saw: which agent chat made the commit, for which agent task or workflow step, from
which prompt, and when you approved the run. It is idea 4 of
[the feature ideas](../discovery/2026-12-16-feature-ideas.md).

Code: `internal/features/agentblame`, the git part `internal/git/origin.go`, the window's part
`frontend/src/features/agentblame` (shown by `components/editor/useBlame.ts`).

## How a commit gets a record

Agents commit with their own git, in a shell, so no call through Flint makes the commit. What Flint has are the events
of the chat and git's own log of `HEAD`:

1. An agent's shell command starts (its tool call event). Flint notes how long the `HEAD` reflog of its folder is: the
   worktrees of its agent tasks, else the chat's folder. That is a `stat`, no process.
2. The command ends. If its text speaks of a commit and the reflog grew, Flint reads the new lines.
3. A line counts when it says `commit` (git writes that for `git commit`; merges, rebases, cherry-picks, resets and
   pulls say something else), when the commit exists with the parent the line names and is no merge, and when its
   committer time is within the command's.
4. The record is the commit's hash, an id of its change, the chat, agent, task, workflow run and step, and the prompt
   of the turn (redacted, at most 4,000 bytes).

Nothing is recorded when it isn't clear whose the commit is:

- another chat's committing command ran in the same worktree at that moment;
- Flint made the commit for you (Commit panel, undoing a task's file) while the command ran;
- it amends a commit no agent is known to have made: it holds someone else's lines;
- Flint wasn't running, the feature was off, or git keeps no reflog there.

### What it doesn't prove

The text says "Committed while claude ran a command", because that is what was seen. A person who runs `git commit` in a
terminal in the same worktree during the second an agent's own `git commit` takes gets the agent's record. A line is the
commit's: if an agent commits work you had left in the folder, blame shows the agent's commit, as git does.

**Forging.** The author, the message and trailers of a commit are never read. The agent's words are used once, to
*leave out* commands that don't speak of a commit. An agent that writes to the reflog can at most claim, for itself,
a commit that was really made during its own command; it can't put a commit on another chat, a person or an earlier
time. It can hide its own commits (a commit from a background process has no record). So a mark is
evidence, and a missing mark is not.

## Finding it again

A blamed commit is looked up by its hash; a fast-forward or a merge commit keeps the hash of the agent's commit. After a rebase or a
cherry-pick the hash is new, so commits made since the first record are compared by change: the diff without line
numbers, like `git patch-id` but with whitespace counted. A match is shown as "Same change as 1a2b3c4". At most 200
commits per file are compared, the newest first, and the ids are kept in memory.

A squash of several commits, a rebase with conflicts and commits with binary files are not found again. The tooltip of
such a commit says that no agent is recorded, in repositories that have records; it doesn't guess from messages,
branches or pull requests.

## Storage

`<Flint's configuration folder>/agent-commits/<hash of the repository>.jsonl`, folder 0700, files 0600, appended under a
lock across processes. At most 8 MB per repository (the older half goes) and 200 repositories. Nothing is written to the
repository: no trailers, no notes, no changed commits.

## Decisions

- **On by default** (`agentBlame.enabled`, Settings ▸ Agents), because it can't be filled in later. **Forget all…** there
  deletes the records.
- **Prompts** are shown only to a person: in the window, and by `flint file prompt`, which refuses agents. `flint file
  blame`, which agents may run, leaves the prompt out.
- **Approval** is read from the workflow run when asked: the first gate approved after the commit. Flint keeps the last
  100 runs, so it is gone when the run is. Flint has no names of approvers; a gate is approved by the person at this
  Flint.
- **Restricted Mode**: works; it only reads git, hardened as everywhere in such a folder.
- **A push** asks the records which of its commits an agent made, and looks for secrets in those ([push-secrets.md](push-secrets.md)).

## Left out

Uncommitted lines (local history says which agent wrote a version), the cost of a commit, a jump to the exact message in
a transcript (Flint keeps a chat's last 200 entries, without a link from tool calls to commits), sharing records with
other people, and commits of agents outside Flint, in terminals too.
