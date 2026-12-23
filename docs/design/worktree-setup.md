# Worktree setup: ports and a preparation command for each agent task

An agent task gets a fresh worktree: the files of a commit and nothing else. Two things were missing before an agent could work there. Two agents that start the same dev server fight over one port, and nothing is installed: each agent spends its first minutes (and tokens) on `npm install`, or gives up on the tests.

## Ports

`agenttask.Store.Ports` gives each task ten consecutive ports (`Task.Port` is the first) when it is made: the lowest block from 20000 to 31999 that no task of any repository has and on which nothing listens then. The range lies below the ports the systems give out by themselves (Linux from 32768, macOS and Windows from 49152).

- **Stored with the task, nothing else.** What is taken is read from the tasks themselves, so a block stays the task's across restarts and is free again when the task is removed. No second list can disagree.
- **Told through the environment**: `FLINT_PORT`, `FLINT_PORT_LAST` and `FLINT_TASK_ID` (16 hexadecimal digits, fit for a database name). `App.taskEnv` derives them from the folder, so everything Flint runs in the worktree gets them: the task's chats (`agentsession.WithEnv`, read by each driver), terminals, run configurations, script steps, tests and debugging. A configuration's own `env` wins.
- **A promise among tasks, not a reservation.** Flint does not hold the ports open: the server must be able to. Another program can take one later. Flint checks by listening on `127.0.0.1` for a moment and connecting there, never on all addresses, which would raise the firewall's question on macOS.
- When no block is free the task has no ports. It is still made.

An agent confined with `sandboxNetwork: "allowlist"` has a loopback of its own, so a server it starts can't be opened from the user's browser. A run configuration started by the user in the worktree can.

## Preparation

A run configuration in `.flint/run.json` with `"preparesWorktree": true` (at most one) runs once in each new task's worktree, before the task's agent starts.

- **A run configuration, not a new kind of command.** It has everything needed already: an editor, validation, a working directory, an environment, a run tab with the output.
- **Read from the checkout**, as a workflow's script steps are: an agent that edits `.flint/run.json` in its worktree doesn't change what Flint runs.
- **The user says yes to exactly this command.** Only in a trusted folder. Flint's native question shows the command lines, the folder, the names of the variables and whether it runs in the sandbox. The answer is kept as a hash of all that (`state.json`, `preparationsAllowed`); any change asks again. As with every run configuration, what a script *does* can change without its command line changing; trusting the folder covers that.
- **Asked only when the user makes the task.** A task made by a schedule, a project item or another agent never opens a dialog. If the command isn't allowed yet, the task starts unprepared and its row says so, with **Prepare…**.
- **In the agent's sandbox** when tasks are confined, or when a confined agent already worked in the worktree: the same policy as the agent's, without the engine's folders and hosts. A preparation that downloads needs its hosts in `sandboxAllowedHosts` with `"allowlist"`.
- **Just before the first chat, not when the worktree is made.** Queued tasks would otherwise all install at once. The task keeps its slot in the queue while the command runs.
- **A failure doesn't stop the task.** After `agentTasks.prepareMinutes` (10) the command is stopped. The agent starts either way, the row says what went wrong, a notification is sent, **Prepare again** repeats it and **✦ Ask agent** puts the end of the output (redacted, 2 KB) in the chat's draft.
- **Interrupted runs start over.** If Flint quits while the command runs, the task is still `pending` and the command runs again before the next chat, so it should be safe to repeat.

**Flint copies no `.env` or other secret by itself**, and doesn't suggest it: the worktree is where an agent works. A repository that wants a configuration there names an example file in its own command.

## Left out

- **A command when the task is removed** (drop the database). It would run on a worktree the agent changed, during a removal the user wants to finish. `FLINT_TASK_ID` in the name makes leftovers easy to find.
- **Ports for tasks made before this version**, and for worktrees made by hand.
- **Sharing `node_modules` between worktrees.** Package managers do it better (pnpm's store, `npm ci --prefer-offline`).
