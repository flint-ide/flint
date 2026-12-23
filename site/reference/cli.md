# Command line

The `flint` command does everything the Workflows panel, the Projects panel and board, and the Agent Tasks panel do, answers the permission questions agents wait on, and asks the language servers about your code, from a terminal or a script. It talks to the Flint that is running for your user and prints the answer; it never opens a window.

```sh
flint workflow run bug-fix --task "The export button does nothing on Safari"
flint run wait 3f2a9c0d1e4b5a6f && flint task pr 7b1c2d3e
```

Flint must be running: otherwise every command says `flint: Flint is not running: start it first (flint <folder>)` and exits with status 1. Without a window (a server, CI, a container), run the headless build's `flint daemon <folder>…` instead: the same commands talk to it, and its questions are asked on the daemon's terminal. See [Run Flint headless](../how-to/run-flint-headless.md).

## Installing

- **macOS, Homebrew:** the cask links `flint` into your `PATH`.
- **macOS, `make install`:** installs `scripts/flint` as `~/.local/bin/flint`.
- **Linux:** the archive's `bin/flint` is Flint itself; the same binary runs the commands.
- **Windows (preview):** `flint.com` next to `flint.exe` in `build\bin`; put that folder on your `PATH` ([Windows](#on-windows)).
- **Linux, headless:** the headless archive's `bin/flint` runs the commands and `flint daemon` ([Run Flint headless](../how-to/run-flint-headless.md)).

On macOS `flint` is a small script: `flint [folder]` opens a folder as before, and for a command it runs the app's own binary (`flint.app/Contents/MacOS/flint`), which sends the command and exits within milliseconds, without a window or a Dock icon.

A folder whose name is a command word (`workflow`, `run`, `project`, `task`, `chat`, `file`, `code`, `usage`, `help`) opens with a path: `flint ./task`. A command quoted as one argument, `flint "workflow list"`, is not taken for a folder (unless one of that name exists): `flint` says `flint: "workflow list" is one argument: write flint workflow list` and exits with 2.

## Conventions

- **Folder.** Commands marked *folder* work in a folder that is open in Flint (or inside one): `--folder <path>`, or the current directory. A folder that is not open in Flint, or that is in [Restricted Mode](../guides/restricted-mode.md) where the command needs trust, is refused with the same sentence the window shows.
- **Projects.** Project commands take `--project <folder|name>` (or a `[<project>]` argument); without it, the project the current directory is in, or the only project Flint knows.
- **Output.** Plain, aligned text by default. `--json` prints JSON instead: the same objects the panels show (a run as the run view has it, a task as the Agent Tasks panel has it, a project as the board has it). Errors go to standard error as `flint: <reason>`, also with `--json`. Text from files and agents is printed without control characters.
- **Long text from a file.** Every option marked *file* also takes `--<option>-file <path>`, or `-` for standard input: `flint task new --description-file spec.md`, `git log -1 --format=%B | flint workflow run fix --task-file -`. The `flint` command reads the file (a regular file, at most 64 KiB) and sends its text; Flint never opens a path given there.
- **Questions.** Where the window asks you in a native dialog (creating a pull request, deleting a task's uncommitted work, reverting a file of a task, delegating an item of an untrusted project, cloning, the first script steps without a sandbox in a repository), Flint shows the same dialog and the command waits for your answer. There is no option that skips it.
- **Help.** `flint help` lists the commands of the running Flint (a feature switched off in **Settings ▸ Extensions ▸ Built-in** has none); `flint <group> --help` and `flint <command> --help` say more.

## Exit status

| Status | Meaning |
|---|---|
| 0 | Done. |
| 1 | Failed or refused (the reason is on standard error). |
| 2 | Wrong usage: an unknown command or option, a missing argument. |
| 3 | `run wait`: the run needs you (a gate waits for approval, a step failed, the run is paused). |
| 4 | `run wait`: `--timeout` passed. |

## Your decisions are asked in Flint

Approving a step (`flint run approve`), continuing past a failed step (`flint run continue`) allowing an agent's permission question (`flint chat allow`) and going back in a chat (`flint chat back`, `flint chat undo`) are decisions only you take. Whoever runs these two commands, you in a terminal included, Flint first asks in a dialog in its own window: "Approve this step?" or "Continue past the failed step?", with the run's title, the workflow, the step, and which process asked ("Asked from the command line (pid 4242, zsh)"). Cancel is the default button. The command waits for your answer; when you cancel, it changes nothing and exits with status 1:

```text
flint: not approved in Flint
```

The dialog is drawn by Flint, not by the web page, so neither a page nor an agent can answer it. When the run moved on while the dialog was open (another step, another attempt), nothing is done and the command says so. At most 8 commands that wait (dialogs and `flint run wait`) run at once; another one is refused until one ends.

## Agents ask you first

The command line is for you and your scripts, and for an agent you run yourself. A coding agent could type `flint run approve …` into its shell, so for every command that changes something Flint also checks which program sent it.

**An agent you run outside Flint** (Claude Code, Codex and others in Terminal, iTerm, `tmux` or one of Flint's own terminal tabs) can run the commands that change something only after you allow each call. Flint shows the same dialog as for its agents' tools, in its own window: "Allow this agent action?", with the agent and its process, the folder, what the command does and the whole command line (the text of `--<option>-file` options included, secrets redacted, at most 600 characters). **Allow** runs that one call; **Cancel** is the default. The command waits for your answer, at most 5 minutes, like an agent's tool call. Declined, it changes nothing and exits with status 1:

```text
flint: not approved in Flint
```

Unanswered in time, it says `flint: the user did not answer Flint's question in time, so nothing was run` (exit 1). There is no "Always allow": every call is asked. The rules of the agents' own tools still hold, and Flint checks them before it asks:

- **Your decisions stay yours.** `flint run approve`, `flint run continue`, `flint run check`, `flint task reviewed`, `flint task repair` and `flint task repair-push` are refused to every agent, with no dialog: an agent can never approve a gate, check a failed step again or continue past it, nor say in your name that you read a file, nor let itself repair CI or push the fix. Nor can an agent run `flint project start-when-ready` (an agent never delegates an item that waits for others), `flint project clone` (a clone into a trusted folder is trusted at once), `flint project report` (it writes to an issue under your name) or `flint run remove`:

  ```text
  flint: only you can take this decision: an agent (claude) cannot run flint run approve, not even with your yes. Run it yourself in a terminal.
  ```

- **Not from inside handed-out work.** A command sent from an agent task's worktree (the work of an agent task or of a workflow step) is refused: work Flint handed out never hands out or steers work.
- **Trusted folders only.** The folder of a command marked *folder*, the project of a `project` command, the folder a run started from and an agent task's repository must be trusted: nothing an agent sends acts in [Restricted Mode](../guides/restricted-mode.md).
- **The same switches as the tools.** In Settings ▸ Agent Context ▸ Actions: `flint workflow run` and the `flint run` commands need **Run and steer workflows** (`mcpServer.actions.workflows`), `flint project delegate` needs **Delegate project items** (`mcpServer.actions.delegate`) and `flint project add`, `import-issues`, `refresh-issues` and `use-issue-title` need **Add project items** (`mcpServer.actions.projects`). All are off by default.

`flint <command> --help` says whether an agent can run the command.

**Agents Flint started** (a chat, an agent task, a workflow step, or anything else Flint runs that is not one of its terminal tabs) are refused every command that changes something, with no dialog. They act through Flint's own tools, which ask you before each call:

```text
flint: this command was run by an agent (claude). Agents change things through Flint's tools, which ask you first.
```

Flint recognises an agent by its program among the command's ancestors: a known agent CLI (`claude`, `codex`, `gemini` and others, plus the agents you configured), or an agent CLI that reports its state in one of Flint's terminal tabs. It is one Flint started when the walk up reaches Flint through anything but a terminal tab's shell, or when Flint cannot follow it to the end. A custom agent you configured is named by its id when its command line matches the settings' ("run by the agent fake-cli"), not by its program (`node`).

**A process that is not in a terminal** is refused every command that changes something: one without a terminal (started in the background by a program without one, by `launchd`, `cron` or a service), or one that left the terminal session it was started in (a background job whose shell ended, `nohup`, `setsid`). The command must come from a terminal whose shell is one of its ancestors:

```text
flint: this command did not come from a terminal (it has no terminal: it runs in the background or under a service), so Flint changes nothing for it. Run it in a terminal.
```

Commands you type in Terminal, iTerm, an `ssh` session, `tmux` or Flint's own terminal tabs pass without a question. Scripts that change things must run in a terminal too; read-only commands (marked *reads* below) work from anywhere, agents included.

What this check does not cover, and why the dialogs are what protect you: a process can hide where it came from. A program that gives itself a new terminal (`script`, a pseudo-terminal of its own), a command handed to an already running `tmux` or `screen` server, another terminal app driven by AppleScript, or an agent under a name Flint does not know running outside Flint all look like your own terminal. Such a program can still run the commands that change something but are not your decisions (start, send back, retry, pause, resume, stop, remove, and the other groups' commands) without the agent dialog, and can ask the dialog of a decision; only you can answer it. An agent Flint started that detaches itself from Flint gets the agent dialog instead of the refusal.

## Workflows

| Command | | What it does |
|---|---|---|
| `flint workflow list` | reads, folder | The workflows offered in the folder: name, source, number of steps, description. |
| `flint workflow show <name>` | reads, folder | A workflow's steps: kind, agent or run configuration, where a failure goes back to. |
| `flint workflow metrics` | reads | Per workflow, step and agent, from the stored runs: runs, attempts, how often work was sent back to the step (count and share of runs), average time running and usage. `--json` has the same figures. Covers only the runs Flint still keeps (the newest 100) and the usage it still has; a run from before times were recorded has no time and is left out of the average. |
| `flint workflow new <name>` | folder | Writes a starter `.flint/workflows/<name>.md` (trusted folders; never overwrites). |
| `flint workflow run <name> --task <text> [--agent <agent>] [--repos <folder>,<folder>] [--expect <glob>,<glob>]` | folder, file | Starts a run, like **Run Workflow…**: one agent task takes the steps in order. Prints the run's id. `--expect` gives the run's task expected paths, as `flint task new` does (each repository's task the same globs). With `--repos` the run works in several repositories at once (the folder is the first): one agent task each, as a group, and the agent must be Claude Code for steps in several; see [Run across several repositories](../guides/workflows.md#run-across-several-repositories). The first time script steps would run without a sandbox in the repository, Flint asks you in its own dialog; Cancel starts nothing (exit 1). |
| `flint workflow coordinate --goal <text>` | reads, folder, file | Prints the prompt of **Coordinate with Agent…**, to paste into an agent chat. |

```sh
flint workflow run feature --task-file issue.md --agent codex
```

## Workflow runs

| Command | | What it does |
|---|---|---|
| `flint run list` | reads | Every run, newest first: id, state (and "needs you"), workflow, current step, title. |
| `flint run show <run>` | reads | A run: its state, error or limit, task, folder, its repositories (branch, commits, task state, pull request) when it works in several, what you can do now, what may mean that a step's agent is stuck, the steps and the end of its log. At a gate of a run whose task has [acceptance criteria](../guides/workflows.md#see-the-evidence-for-each-criterion), each one with its evidence comes first, as missing, out of date, claimed by the agent or checked by Flint (`--json`: `gate.evidence`). An "At this gate:" block says what you are approving: files changed with +/− totals, how many of them you marked reviewed ("Reviewed by you: 2 of 12 files"), files outside the requested scope, other tasks that changed the same files, review verdicts, send-backs, steps continued past a failure or not run, files kept and the cost so far (`--json`: `gate`). It is information only. |
| `flint run pr <run> [--preview]` | | Creates one pull request per repository of a run across several that has commits and none yet, each linking the others. Flint asks in its own dialog first; refused to agents. `--preview` prints the title and the descriptions instead and publishes nothing. |
| `flint run artifact <run> --step <step> --path <path>` | reads | Prints the copy Flint keeps of a file the step left (its `artifacts`); for a file that is not text, such as a screenshot, it says where the copy is. |
| `flint run log <run> [step] [--attempt <n>]` | reads | Prints the whole output Flint keeps of a script step (up to 1 MiB of each of its last 5 attempts, redacted; its beginning and end when longer). Without a step: the script step that failed last. Without `--attempt`: the latest kept. `--json` gives `run`, `step`, `attempt`, `size`, `cut` and `text`. |
| `flint run wait <run> [--timeout <s>]` | reads | Waits without polling until the run needs you, is paused or is over. Exit status 0 done, 3 needs you (waiting for your approval, a failed step, paused by you or by a limit that does not resume by itself), 1 stopped or removed, 4 timed out. A run paused by a limit that resumes by itself keeps waiting. Ctrl-C stops waiting, not the run. |
| `flint run approve <run>` | asks in Flint | Approves the step the run waits at for your approval, after you say yes in Flint's dialog (see above). |
| `flint run send-back <run> --step <step> [--note <text>]` | file | Takes the steps from that step on again; the note goes to its agent (4,000 characters at most). |
| `flint run check <run>` | | Check again: after you answered the agent in the failed step's chat, reads its result line again. DONE or PASS passes the step and the run goes on; otherwise the run stays failed. |
| `flint run evidence <run>` | asks in Flint | Makes the [checks](../guides/workflows.md#let-flint-ask-your-server-or-database) of the approval the run waits at again and shows the run. Flint's dialog shows each request or query the run added or changed. |
| `flint run testcheck <run> [criterion]` | | For a run that waits for your approval: checks whether the test an agent named for a criterion (all of them without a number) [fails without the change](../guides/ai-agents.md#check-that-the-tests-notice-the-change), waits for it and shows the run. |
| `flint run retry <run>` | | Takes the failed step again. |
| `flint run continue <run>` | asks in Flint | Continue anyway: the failed step counts as passed, after you say yes in Flint's dialog. |
| `flint run pause <run>` | | Pauses the run before its next step. |
| `flint run resume <run>` | | Lets a paused run go on. |
| `flint run stop <run>` | | Stops the run and its running step; the agent task stays. |
| `flint run remove <run>` | | Forgets a run that is over; its agent task stays. |

```sh
id=$(flint workflow run bug-fix --task "Fix #142" --json | jq -r .id)
flint run wait "$id"; [ $? -eq 3 ] && flint run show "$id"
```

## Projects

| Command | | What it does |
|---|---|---|
| `flint project list` | reads | The projects Flint knows: name, folder, notes (workspace folder, Restricted Mode, old format). |
| `flint project open <dir>` | | Opens a folder with `flint-project.json` as a project (**Open Project…**). |
| `flint project new <dir> [--name <name>]` | | Makes a folder a project (**New Project…**). |
| `flint project close <project>` | | Forgets the project and its items' links to agent tasks; the tasks stay. |
| `flint project show [<project>]` | reads | Name, folder, context file, item counts, repositories and their checkouts, problems. |
| `flint project items [<project>] [--status <status>]` | reads | The items in the board's order: id, status, priority, agent, title, what they wait for. |
| `flint project add --title <title> [--text <text>] [--priority low\|normal\|high] [--agent <agent>] [--repos <a,b>] [--after <x,y>] [--workflow <name>] [--together]` | file | Adds an item with status todo, checked like **New Item…** and the agents' `add_project_item`. |
| `flint project status <item> <todo\|doing\|review\|done>` | | Sets an item's status. |
| `flint project delegate <item>` | folder | **Delegate**: starts the item's agent tasks (or its workflow runs). An item of an untrusted project asks in Flint first. An item without repositories works in the folder. |
| `flint project start-when-ready <item>` | folder | Starts the item by itself once the items it waits for are done. |
| `flint project cancel-start <item>` | | Forgets that waiting start. |
| `flint project plan --goal <text>` | reads, file | Prints the prompt of **Plan with Agent…**. |
| `flint project context [<project>]` | | Adds `PROJECT.md`, the context every item's agent gets. |
| `flint project locate <repo> <dir>` | | Uses a checkout for one of the project's repositories (**Locate…**). |
| `flint project clone <repo> <parent>` | | Clones a repository into a new folder inside `<parent>` (**Clone…**), after Flint's own dialog. |
| `flint project cancel-clone` | | Stops the project's running clone. |
| `flint project rename-config [<project>]` | | Renames an old project's `flint-backlog.json` to `flint-project.json`. |
| `flint project issues [<project>] --repo <name> [--state open\|closed\|all] [--label <a,b>] [--milestone <title>] [--assignee <login\|none>] [--search <text>]` | reads | The preview of **Import Issues…**: number, state, title, labels, "imported as <item>". |
| `flint project import-issues --repo <name> <number,…>` | | Makes an item from each issue (`12,15,#18`), linked to it; an issue already linked is skipped. |
| `flint project refresh-issues [<project>]` | | **Refresh from Issues**: prints what was updated, the conflicts and the notes. |
| `flint project use-issue-title <item>` | | Gives the item its issue's title after a conflict. |
| `flint project watch-issues [project] [--repo <name> --label <label>]` | | [Proposes](../guides/projects.md#propose-issues-with-a-label) the open issues with one label of a repository as items in todo; `--repo <name> --off` stops. Without them it prints what Flint looks for. Agents cannot run it. |
| `flint project report <item>` | | **Report to Issue…**: comments on the item's issue (and optionally closes it) after Flint's own dialog. Needs `projectIssues.writeBack`. |

The item commands take `--project <folder|name>`.

```sh
flint project add --project Acme --title "Rate limit the API" --text-file rl.md --repos api --after auth
flint project delegate rate-limit --project Acme --folder ~/src/api
```

## Agent tasks

| Command | | What it does |
|---|---|---|
| `flint task list [--all]` | reads, folder | The tasks of the folder's repository (`--all`: of every folder open in Flint). |
| `flint task show <task>` | reads | A task: state, agent, branch and base, commits ahead, worktree, pull request, usage, and what may mean that [its agent is stuck](../guides/ai-agents.md#an-agent-that-may-be-stuck). |
| `flint task new --description <text> [--agent <agent>] [--base <branch>] [--expect <glob>,<glob>]` | folder, file | **New Agent Task…**: a branch and a worktree, and Flint starts the agent's chat (or queues the task). `--expect` sets the task's expected paths: globs relative to the worktree in the syntax of a profile's `scope` (`src` a folder, `src/**` its files, `*.go` a name at any depth; at most 20). A review aid only: `task diff` marks the files changed outside them, the agent is not stopped from editing there. |
| `flint task start <task>` | | Starts a queued task now. |
| `flint task prepare <task>` | | Runs the repository's command that [prepares the task's worktree](../guides/ai-agents.md#ports-and-preparing-the-worktree) and waits for it, for the first time or again. Flint asks first if you have not allowed the command yet. Exit code 1 when it failed. |
| `flint task diff <task> [--plain]` | reads | The files the task changed since its base, with line counts, ordered by [where a person should look](../guides/ai-agents.md#what-to-look-at-first), with the reason for each. `--plain` prints file order without the reasons (`--json`: `files` in file order, and `risk` with each file's `section`, `reasons`, `why`, `tests` and changed blocks). Files you marked reviewed whose content has not changed since are marked "(reviewed)", with a count line (`--json`: `reviewed`). Files outside the task's expected paths are marked "(outside expected paths)"; for a task without them whose defined agent's profile declares a `scope`, files outside that are marked "(outside scope)". Either way they are counted (`--json`: `scope`, `scopeFrom` (`task`, `agent` or empty), `outside`): a review aid, since expected paths are not enforced and commands the agent runs can write outside a scope. |
| `flint task coverage <task>` | | Runs the tests of what the task changed, with coverage, in Flint's Tests tab, one project after the other, and waits for them: how many changed lines they ran. `flint task diff` then lists the lines no test ran. Needs a [trusted folder](../guides/restricted-mode.md); refused to agents (`--json`: `runs`, `lines`, `ran`, `unknown`). |
| `flint task compare <group>` | reads | The tasks started together from one description, file by file. |
| `flint task overlaps` | folder, reads | Live unmerged tasks of the folder's repository that also changed the same files (`--json`: `task`, `with[]` of `task`, `files`, `more`). File level only: a hint that they may conflict when merged, not a merge preview. Tasks of one group are not paired. |
| `flint task update <task>` | | **Update from base**: merges the base into the task's branch; lists conflicts (status 1). |
| `flint task merge <task>` | | Merges the task's branch into its base; lists conflicts (status 1). |
| `flint task pr <task> [--preview]` | | Pushes the branch and opens a pull request, after Flint's own dialog, which also names [secrets in the commits](../guides/ai-agents.md#secrets-in-an-agents-commits). `--preview` prints the title and the description, with [what Flint recorded](../guides/ai-agents.md#what-a-pull-request-says), instead and publishes nothing. |
| `flint task stop <task>` | | Stops the task's running chats and keeps its worktree and the task (the Stop button of the panel). |
| `flint task testcheck <task> [test]` | | Checks whether the tests the task added or changed, or the one named, [fail without its change](../guides/ai-agents.md#check-that-the-tests-notice-the-change), in a copy of the worktree. Ctrl-C stops it (`--json`: `tests` with `test`, `file`, `verdict` (`fails`, `passes`, `broken`, `unknown`), `text`, `detail` and `output`; `left`, `why`). |
| `flint task repair <task> [--push-without-asking]` | | Switches [Keep CI green](../guides/git-and-github.md#keep-ci-green) on for the task's open pull request, after your yes in Flint's dialog. `--push-without-asking` needs the sandbox for agent tasks. `flint task show` says where it is and why it stopped. |
| `flint task repair-push <task>` | | Pushes the CI fix that waits, after your yes in a dialog that names the commit and its files. |
| `flint task repair-stop <task>` | | Stops repairing CI, with the agent's turn Flint started for it. |
| `flint task reviewed <task> <path> [--unmark]` | | Marks one file of the task's changes (relative to the worktree, as `task diff` lists it) as reviewed by you, the panel's checkbox: it records the file's content now and clears by itself when the file changes again. `--unmark` removes the mark. Only you can run it: Flint asks in its own dialog first, and agents are refused with no dialog (`--json`: the task's changes, as `task diff`). |
| `flint task revert <task> <path>` | | Undoes the task's change to one file it changed (`path` relative to the worktree, as `task diff` lists it): the file goes back to how it was where the branch left its base; a file the task added is deleted, one it deleted is restored, a rename is undone on both paths. A change already committed on the task's branch is undone by a new commit there (so a merge carries it); an uncommitted one is only discarded. Flint shows what will be lost in its own dialog first. Refused while the task's agent is working (`--json`: `paths`, `commit`). |
| `flint task remove <task>` | | Stops the task's chats, deletes its worktree and forgets it. Uncommitted or ignored files, and a branch with commits its base lacks, are asked about in Flint first. |

```sh
flint task new --description "Add a --verbose flag to the CLI" --agent claude
flint task list --json | jq -r '.[] | select(.state == "finished") | .id'
```

## Agent chats

The permission questions agents wait on (a step of a run, a chat in a window you closed, the headless daemon's agents), and the chats themselves: list them, read one, send a message, stop it. The desktop app's [remote workspaces](../how-to/work-on-a-remote-machine.md) use these commands on the machine.

| Command | | What it does |
|---|---|---|
| `flint chat questions` | | Lists the open questions: the chat and the request (their first 8 characters), the agent, how long it waits, the tool call and its folder. `--json` gives the full ids, the kind, the input (redacted) and the options. Only a person in a terminal: agents, and processes that did not come from a terminal, are refused. |
| `flint chat deny <chat> <request>` | | Refuses the question (its reject option, or ends the agent's turn when it has none). Only a person in a terminal: agents, and processes that did not come from a terminal, are refused. |
| `flint chat allow <chat> <request>` | your decision | Allows this one call, never "always". Flint asks you first in its own dialog (the daemon: on its console), with the tool call and its folder; when the question is answered elsewhere meanwhile, the dialog is withdrawn and nothing is done. |
| `flint chat list [--all]` | acts, folder | The chats in the folder or in one of its tasks' worktrees (`--all`: every chat): id, agent, state, task, folder, and below what may mean that [an agent is stuck](../guides/ai-agents.md#an-agent-that-may-be-stuck). `--json` adds the newest event number and whether the chat is open. Only a person in a terminal. |
| `flint chat show <chat> [--after <n>]` | | The chat's events (the assistant's text and the tools' titles; `--json`: the events, the newest number, and whether the transcript was reset or cut). The headless daemon keeps the newest 2,000 events of each chat in memory when it was started with `--allow-desktop`, and nothing from before it started. Only a person in a terminal. |
| `flint chat send <chat> --text <text> [--image <path>]` | file | Sends a message, as typing in the chat, with an image if you name one (PNG, JPEG, GIF or WebP, up to 3.75 MB and 8000 pixels a side; it is not scaled down, and its metadata is removed). Refused while the chat waits for a permission answer or works on the previous message. Only a person in a terminal. |
| `flint chat stop <chat>` | | Ends the chat and the agents it started. Only a person in a terminal. |
| `flint chat points <chat>` | acts | The messages you can go back to: id, time, how many files the turn changed, text. Not for agents. |
| `flint chat changes <chat> <point>` | acts | What going back to that message would do to the files, and which are left alone and why. Changes nothing. Not for agents. |
| `flint chat back <chat> <point> [--all]` | your decision | Brings the files back to what they were before the message. Files someone else may have changed stay, unless you add `--all`. The conversation is not changed: that is in the chat's own *Go Back to Here…*. |
| `flint chat undo <chat>` | your decision | Undoes the last `flint chat back` or *Go Back*, in the files nobody changed since. |

`<chat>` and `<request>` are the ids or unique prefixes of at least 8 characters, as `flint chat questions` prints them. No agent can list or answer questions, through the command line or Flint's tools.

```sh
flint chat questions
flint chat deny 7c1e0a92 toolu_01
```

## Files

The versions of [local history](../guides/local-history.md), and blame with the agents behind the commits. The file must be in a folder open in Flint.

| Command | | What it does |
|---|---|---|
| `flint file history <path>` | reads | Lists the versions of a file, newest first: id, when, size and what made it. A path where no file is any more works too. |
| `flint file show <path> <version>` | reads | Prints a version. Without `--json` control characters are left out. |
| `flint file restore <path> <version>` | acts | Writes a version back to disk, also of a deleted file; the text it replaces becomes a version first. An open tab with unsaved edits keeps them and says that the file changed on disk. |
| `flint file deleted` | reads, folder | Lists the deleted files `file restore` can bring back. |
| `flint file instructions [<path>]` | reads | What `CLAUDE.md`, `AGENTS.md` and other [agent instructions](../guides/ai-agents.md#instructions-that-no-longer-fit) name that the repository does not have: paths, links and commands. Without a path, all of them in the open folders. The exit code is 0 also when something is listed. |
| `flint file blame <path> [<line>]` | reads | Git blame of the file on disk, with the [agent that made the commit](../guides/git-and-github.md#which-agent-made-a-commit) where Flint recorded one. |
| `flint file prompt <path> <line>` | | The prompt the agent was answering when it committed that line. Only a person in a terminal. |
| `flint file clear` | your decision | Deletes the local history of every file, after Flint asked you in its own dialog. |

`<version>` is the id `flint file history` prints.

```sh
flint file history src/cart.go
flint file show src/cart.go 5f0c21ab > /tmp/cart.go
```

## Code

`flint code` asks the language servers about the code of the current folder, like the editor's Go to Definition, Find Usages and [Find Call Path](../guides/editor-and-navigation.md#language-servers).

| Command | What it does |
|---|---|
| `flint code definition <symbol>` | Where it is declared. |
| `flint code usages <symbol>` | Where it is used, with the function around each place. |
| `flint code implementations <symbol>` | What implements an interface or its method. |
| `flint code callers <function>` | Who calls it. |
| `flint code calls <function>` | What it calls. |
| `flint code symbols <file or name>` | A file's declarations, or those of the folder whose name contains the text. |
| `flint code path <from> <to>` | The chains of calls that lead from one function to the other, up to three. |

A symbol is a name (`LoadLCOV`), a type and its member (`CoverageAPI.StartTests`), a file and a name (`api_run.go:StartTests`) or a file and a line (`api_run.go:300`, the function around it). When several fit, Flint lists them and exits with 1.

- `--file <path>`: only the symbol of this name in this file (not for `path`).
- `--limit <n>`: at most so many lines (default 40, at most 200; not for `path`). A cut answer says how many there are.

`flint code path` exits with 1 when it finds no chain, and says where the calls it knows end. That is no proof that there is none: calls of function values can't be followed.

The folder must be one you trust. For Go and TypeScript Flint starts the language server if none runs, so a first question in a big project takes a while; for other languages, open a file of the language in Flint first. Folders that a sandboxed agent wrote get no answer, because a language server runs outside the sandbox.

To open a folder named `code`, write `flint ./code`.

## Usage

| Command | | What it does |
|---|---|---|
| `flint usage show` | reads | Tokens and cost of the agent chats today, in 7 and in 30 days and per agent, and what is used of the [plans behind Claude Code and Codex](../guides/ai-agents.md#what-is-left-of-the-plan): each window's percentage, when it resets and how old the figure is, or "not reported". Flint asks nobody for it. |

`flint task new` and `flint workflow run` add a line when a window of the plan their agents use is nearly used up. They start all the same.

## Dev containers

The [dev container](../guides/dev-containers.md) of the folder you are in. The commands do what the status bar's menu does; agents can only use `status`.

| Command | | What it does |
|---|---|---|
| `flint devcontainer status` | folder | The configurations, whether a container runs, what it has beyond a usual one, and the command that opens a shell in it. |
| `flint devcontainer start [--config <path>]` | acts, folder | Starts the container and waits until it is ready. `--config` is a configuration as `status` lists it (default: the one in use, else the first). When it is new or changed, Flint shows in its own dialog first what it runs on your computer. The output is in the run panel. |
| `flint devcontainer rebuild [--config <path>]` | acts, folder | Replaces the container with a new one, with the same question. What only the old container holds is lost. |
| `flint devcontainer stop` | acts, folder | Stops the container. |

## On Windows

`build\bin\flint.com` is the program a terminal runs for `flint`: put `build\bin` on your `PATH` (`flint.exe` has no console of its own, so a terminal could not show its answers). `flint .` and `flint C:\src\app` open a folder in the app and return at once. Commands that only read work from any terminal. Commands that change something are accepted from Flint's own terminal tabs only: on Windows Flint cannot tell Windows Terminal or another console from a program running in the background, so it refuses them with "this command did not come from one of Flint's terminal tabs", and you run them in a Flint tab. Agents still follow the rules above.

## How it works

On Windows the running Flint listens on a named pipe, `\\.\pipe\flint-<hash>-cli`, in a namespace shared by the whole machine; the name holds a hash of your user and your run directory (`%AppData%\flint\run\`), so users and configurations stay apart. Only your user (and the system) can open it, a process of a lower integrity level cannot write to it, and the `flint` command checks that the pipe's server runs as you before it sends anything. The token file is in the run directory, whose access list admits only you. The rest of this section describes the Unix socket; the token and the protocol are the same.

The running Flint listens on a Unix socket, `cli.sock`, in its run directory (`~/Library/Application Support/flint/run/` on macOS, `$XDG_RUNTIME_DIR/flint-<hash>/` on Linux), next to a token file the `flint` command reads. When that path would be too long for a socket (a long `FLINT_CONFIG_DIR`), the run directory is `/tmp/flint-<uid>-<hash>/` instead. Both are private to your user, and each `FLINT_CONFIG_DIR` has its own. See [Privacy and security](privacy-and-security.md).
