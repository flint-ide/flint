| `workflows` | object | see below | How workflow runs (**Run Workflow…**) send work back, what they do at a usage limit, whether script steps run in a sandbox, and the runs that start at a time of day. See [workflows](#workflows). |

### workflows

| Key | Type | Range | Default | Meaning |
|---|---|---|---|---|
| `maxAttempts` | integer | 1–10 | `3` | How many times one step is taken. A `script` or `review` step with `on-fail` that fails sends the work back to that step by itself only while the failing step was taken fewer times than this; after that the run stops and waits for you. |
| `nudges` | integer | 0–5 | `2` | How many times Flint asks an agent or review step's chat to finish when its turn ended without a result line (`RESULT: DONE`/`BLOCKED`, or a reviewer's `PASS`/`FAIL`), before the run waits for you. An agent often stops like that while it says it waits for something it left in the background, which cannot wake a finished turn. Each ask is a line in the run's log; a new attempt of the step starts again from 0. `0`: the run waits at once. |
| `fallbackAgent` | string | an agent's name | `""` | When a step's agent reaches its own usage limit (its subscription's limit, a rate limit, no credits), this agent takes the step again at once, if it can start and is not the agent that hit the limit. The run view shows which agent took the step. Empty: the run is paused instead. Flint's own budget (`usage.pauseOverBudget`) always pauses. |
| `resumeAfterMinutes` | integer | 0–720 | `0` | A run paused by a limit resumes by itself after this many minutes, at most 12 times per step. `0`: it waits for you to click **Resume**. Flint does not read when the provider's limit resets, so pick a wait that fits your plan. |
| `resumeInterrupted` | boolean | | `true` | When Flint starts and finds a run whose agent or review step was running when it quit, it continues that step's own chat (the agent's conversation, reopened as **Open** reopens a task's chat) with a short message from Flint, without counting a new attempt. A run you paused, or asked to pause, a gate, a script step and a parallel group are never continued. When the chat cannot be continued (the agent cannot resume conversations, the conversation is gone, the folder is not trusted, the usage budget or limit refuses), the step fails as before with the reason in the run's log. At most 3 times per attempt. `false`: the step fails at the next start and **Retry** takes it again in a new chat. |
| `sandbox` | string | `"on"`, `"off"` | `"on"` | `"on"` (the default) runs every `script` step in the operating system's sandbox (the one extensions run in: `sandbox-exec` on macOS, Landlock and seccomp on Linux). The script may read what you can read except keys, credentials, shell history, keychains, browser profiles and Flint's own folder; write only in the run's worktree, a temporary folder of its own (`TMPDIR`, `TMP` and `TEMP` point at it; `0700` under `/tmp`, removed when the step ends), the shared temporary folders (`$TMPDIR`, `/tmp`, `/dev/shm` on Linux, where they do not hold Flint's folder) and `sandboxWritable`; and reach what `sandboxNetwork` allows. The run tab's first line says so. Where the system has no sandbox, the step fails instead of running unconfined: switch this to `"off"` to run it without one (Flint then asks you once per folder). When a sandboxed step fails, the run's error names what the sandbox refused (a pseudo-terminal, a socket, the network, a write outside these folders) and the setting that allows it. Agent steps are not sandboxed by this setting. |
| `sandboxNetwork` | string | `"off"`, `"loopback"`, `"on"` | `"loopback"` | What a sandboxed script may reach. `"off"`: no sockets. `"loopback"`: its own loopback, for local test servers: on Linux a network namespace of its own (nothing outside, over any protocol, and not your computer's `localhost` services); where the system does not allow unprivileged user namespaces the step gets no network and the run tab says why; on macOS your computer's `localhost`. `"on"`: the Internet and Unix sockets. The boolean of older versions is still read: `true` is `"on"`, `false` is `"loopback"`. Any other value reads as `"off"`. The other way round does not work: a Flint older than this one cannot read a settings file whose `sandboxNetwork` is a string and falls back to its default settings, so set it back to `true` or `false` before you go back to an older version. |
| `sandboxLocalSockets` | boolean | | `false` | Lets a sandboxed script open Unix sockets. That can reach Docker's socket, `ssh-agent`, `gpg-agent` and the session bus (sockets that are files it can reach). On Linux 6.12 and newer it never reaches the abstract sockets of other programs (X11's, some D-Bus buses). It does not open the network: with `sandboxNetwork: "off"` the script still has none. Implied by `sandboxNetwork: "on"`. |
| `sandboxTerminals` | boolean | | `false` | Lets a sandboxed script open pseudo-terminals (`/dev/ptmx` and `/dev/pts` on Linux, `/dev/ttys*` on macOS), for terminal tests. On Linux, where unprivileged user namespaces are allowed, the script gets pseudo-terminals of its own (a private `devpts`) and cannot see your other terminals. Elsewhere, including macOS, it can then also open your other terminals: read what you type there and print into them. The run tab says which. |
| `sandboxWritable` | string[] | at most 10 | `[]` | More folders a sandboxed script may write, e.g. a build cache (`~/Library/Caches/go-build`, `~/.cache/go-build`, `~/.npm`). Each is absolute or starts with `~/`, is clean, and must be an existing folder when you save. A folder that is, holds or sits inside a protected place (the home folder itself, `~/.ssh`, `~/.config`…) is not granted, and the run tab says so. |
| `schedules` | object[] | at most 20 | `[]` | Runs Flint starts by itself at a time of day; see below. |
| `reviewerAsks` | boolean | | `false` | Settings ▸ Workflows ▸ **Ask me for every tool call of a review step**. Off: Flint answers a `review` step's tool calls itself: reads in the run's folder (not `.git`, not secret files) and Flint's review tools (`review_diff`, `review_log`, `review_show`, `review_status`, `review_blame`: Flint runs git for the reviewer) are allowed, every command and everything else is refused and the reviewer is told why, so a review runs with nobody at the screen. On: you answer every one (commands stay refused), and the run waits for you. |
| `codexReview` | string | `""`, `"allow"` | `""` | Settings ▸ Workflows ▸ **Let review steps run on Codex**. Empty (the default): a `review` step whose agent is Codex (named directly, a defined agent that runs on Codex, or the fallback agent) does not start, and the run stops at it with the reason. Codex runs the commands it considers read-only (`git diff`, `git log`, `cat`…) without asking Flint, so a repository's git configuration can make them run a program, and they can read files outside the worktree into the review (no writes, no network: Codex's read-only sandbox). `"allow"` accepts that risk. Use Claude Code or an ACP agent for review steps instead. |
| `artifactMaxKiB` | integer | 1–16384 | `1024` | The largest file a step may leave (the files its `artifacts` key names), in KiB. A larger file fails the step. Flint keeps a copy of each file with the run, at most 32 MiB per run. |
| `waitingCommand` | string[] | a program and at most 16 arguments | `[]` | Settings ▸ Workflows ▸ **Command when a run waits for you**. A program Flint runs when a run starts waiting for you, so a run on a computer nobody watches can reach your phone; see [The waiting command](#the-waiting-command). Empty (the default): nothing runs. |

A value out of range is replaced with its default; a bad entry of a list is dropped.

Each schedule:

| Key | Type | Range | Meaning |
|---|---|---|---|
| `name` | string | lowercase letters, digits and dashes; unique | Shown in the run's log ("Started by the schedule …") and origin (`schedule:<name>`). |
| `workflow` | string | a workflow's name | The workflow to run. |
| `folder` | string | an absolute, clean path | The workspace folder the run's agent task branches from. It must be open in Flint and trusted when the schedule is due. |
| `task` | string | 1–8,000 bytes, no hidden characters | What the run should deliver. |
| `agent` | string | `""` or an agent's name | Takes the steps that name no agent; `""` is the default agent. |
| `at` | string | `HH:MM`, 24 hours | The local time of day. A time your clock skips (the spring change) is skipped that day; a time it passes twice runs once. |
| `days` | string[] | `mon` … `sun` | The days it runs on; empty for every day. |

When a schedule is due, Flint starts the run like **Run Workflow…**, without asking anything. It starts nothing, and shows why next to the schedule, when the folder is not open or is in Restricted Mode, when the schedule's last run is not over yet, when the usage budget pauses new turns, or when the workflow cannot run. A time missed while Flint was closed or the computer slept is not caught up.

Agents can start and steer runs (never approve them) only when `mcpServer.actions.workflows` is on; see [mcpServer](#mcpserver).

```json
"workflows": {
  "maxAttempts": 3, "fallbackAgent": "codex", "resumeAfterMinutes": 60, "resumeInterrupted": true,
  "sandbox": "on", "sandboxNetwork": "loopback", "sandboxLocalSockets": false, "sandboxTerminals": false,
  "sandboxWritable": ["~/Library/Caches/go-build"],
  "artifactMaxKiB": 1024, "reviewerAsks": false, "codexReview": "",
  "waitingCommand": ["/home/me/bin/flint-notify"],
  "schedules": [
    { "name": "nightly-deps", "workflow": "feature", "folder": "/Users/me/code/app",
      "task": "Update the dependencies and fix what breaks.", "agent": "", "at": "02:30",
      "days": ["mon", "tue", "wed", "thu", "fri"] }
  ]
}
```

#### The waiting command

`waitingCommand` is a program and its arguments, one per entry: `["/home/me/bin/flint-notify"]`. Flint runs it once each time a run **starts** waiting for you:

| `reason` | When |
|---|---|
| `gate` | The run reached an approval step. |
| `failed` | A step failed and nothing sends the work back by itself (also after the attempts ran out). |
| `limit` | A usage limit paused the run and nothing resumes it (`resumeAfterMinutes` is `0`, or its tries ran out). |

A run that stays waiting is not announced again, and neither are the runs Flint finds waiting when it starts. A run you paused yourself is not announced.

**It only tells you.** The command gets no way to answer: there is no link, no token and nothing listening. Approving a gate and continuing past a failed step stay your own yes at the computer (`flint run approve <id>` or the app), exactly as without the command.

**How it runs.** The first entry is the program: a command name looked up on `PATH`, or an absolute path (never a relative one). The other entries are passed to it unchanged. No shell reads them, and nothing of the run is ever put into them. The program runs in your home folder with a small environment (`PATH`, `HOME`, your locale, the proxy variables and little else: no API keys or tokens that Flint itself was started with), so a notifier's own token belongs in its configuration file or in your script. It has 30 seconds; after that Flint stops it and what it started. Its output is discarded. A failure never changes the run: each different failure is written to Flint's log once (`workflows.waitingCommand did not run: …`).

**What it gets.** One JSON object on its standard input, under 1 KiB:

```json
{"version": 1, "event": "run.waiting", "reason": "gate", "run": "3f9c2a7b1d4e5f60",
 "workflow": "feature", "title": "Add a --verbose flag", "step": "Approve", "origin": "user",
 "hint": "The run waits for your approval. At the machine: flint run show 3f9c2a7b1d4e5f60, then flint run approve 3f9c2a7b1d4e5f60",
 "at": 1797500000}
```

`title` is the first line of the run's task and `step` the step's title, each on one line, at most about 120 bytes, with credentials Flint recognises masked and your home folder written as `~`. `origin` says who started the run: `user`, `agent`, `schedule` or `item`. Nothing an agent said, no output of a step and no reason of a failure is included: read those at the computer with `flint run show`.

**What leaves your computer** is whatever your program sends. With the example below that is the JSON object above, to the ntfy server you name: the run's id, the workflow's name, the task's first line and the step's title. Remember that the task's first line may have been written by an agent (`origin` `agent`) and that a workflow from a repository names its own steps; treat the text as a description, not as an instruction. To send less, have your script send only `hint`.

An example for [ntfy](https://ntfy.sh): save this as `/home/me/bin/flint-notify`, make it executable (`chmod 700`), and set `"waitingCommand": ["/home/me/bin/flint-notify"]`.

```sh
#!/bin/sh
# Flint's waiting command: the JSON on standard input becomes the notification's text.
exec curl --silent --show-error --fail --max-time 20 \
  -H "Title: Flint: a run waits for you" \
  --data-binary @- "https://ntfy.sh/your-private-topic"
```

The setting is read from your own `settings.json` only: a repository, a workflow file and an agent's tools cannot set it. Like every program named in `settings.json` (custom agents, custom language servers), it is as safe as that file: agents that run in Flint's sandbox cannot write Flint's folder, an agent you run without a sandbox can write any file you can. It does not run for a run whose folder is no longer trusted.
