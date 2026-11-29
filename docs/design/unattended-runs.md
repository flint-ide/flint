# Unattended runs: a review Flint answers for, questions that are never lost, steps that end with their turn

Status: implemented (first increment). It answers items 1 to 3 and decision 1 of [the dogfooding note](../discovery/2026-11-29-dogfooding.md): six reviews waited two hours for a person, permission questions disappeared when a page reloaded, and three implement steps failed because the agent ended its turn "waiting for the background job". The three parts are independent and can be merged in this order; each keeps `make test` and `make lint` green.

1. **The reviewer policy.** A `type: review` step's chat gets a fixed read-only policy that Flint answers itself, instead of asking the user for every tool call.
2. **Questions that stay.** The session manager keeps every open permission question until it is answered or its turn ends; a page that connects later shows it, the run tab shows it on the step that waits, and `flint chat questions | allow | deny` list and answer it, for a human only.
3. **The step ends with the turn.** Flint's own instruction to every agent and review step says so: no background jobs, no waiting for notifications, commit before the result line.

Related designs: [workflows.md](workflows.md) (review steps, the run tab, the command line), [agent-profiles.md](agent-profiles.md) (the profile machinery the reviewer reuses), [headless.md](headless.md) (the daemon's console), [agent-runtime.md](agent-runtime.md) (the manager and the attention model).

## What the user sees

- **A review step runs by itself.** The reviewer reads and searches the worktree and runs `git diff`, `git log`, `git show`, `git status` and `git blame` without anyone answering. Everything else (an edit, another command, a fetch, a tool of Flint or of another MCP server that acts) is refused at once, and the chat shows why: "refused (review step): a reviewer runs only git diff, log, show, status and blame, as one command without pipes". The run goes on; the reviewer explains in its findings what it could not check. Settings ▸ Workflows ▸ **Ask me for every tool call of a review step** (`workflows.reviewerAsks`, off) brings back today's behaviour for those who want to watch.
- **An open question is never lost.** A chat restored in a page that opened later, while the agent still waits, shows the question with its buttons. A step that waits for an answer shows "Waiting for your answer" on its card in the run tab, with the tool call and the same buttons, and the Workflows panel counts the run as needing you.
- **The command line sees and answers questions.**

  ```bash
  $ flint chat questions
  CHAT      AGENT   REQUEST   WAITING  WHAT
  7c1e0a92  claude  toolu_01  4m       Run: npm install left-pad   (~/src/app/.flint-worktrees/fix-login)
  $ flint chat deny 7c1e0a92 toolu_01
  Denied.
  $ flint chat allow 7c1e0a92 toolu_02   # Flint asks you first, in its own dialog (the daemon: on its console)
  ```

  An agent can list questions (a reading command, redacted) but can never answer one.
- **Agent steps finish their work in their turn.** The step's instruction says that the turn ending is the end of the step, so an agent no longer leaves CI running in the background and its work uncommitted.

## Part 1: the reviewer policy

### What is allowed

A reviewer chat (started with `agentsession.WithReviewer`: today only a workflow's `review` step, through `feature.StepChatOptions.Reviewer`) gets one decision per permission request, `reviewerDecide(tc, cwd, git)` in `internal/agentsession/reviewer.go`, pure and table-tested:

| Request | Answer |
|---|---|
| `read` or `search` whose paths are all inside the chat's folder (symbolic links resolved, `Inside`), none in or naming a `.git` folder or file at any depth (any letter case), none a secret file (`redact.SecretFile`, the path as given and resolved) | allowed once |
| `read` or `search` with no path | refused: "say which file or folder to read" (Claude Code's own reads inside its folder never ask; only those that leave it, or name no folder, reach Flint) |
| `execute` whose command is one read-only git command (below) and whose working folder, when the request names one, is inside the chat's folder | allowed once |
| a tool of Flint's MCP server that only reads (`MCPReadTools`, already a `read` of the chat's folder) | allowed once, by the first row |
| anything else: `edit`, `move`, `delete`, another command, `fetch`, `think`, `other`, a request that widens the engine's sandbox (`ToolCall.Grants`), a tool of Flint that acts, a tool of another MCP server | refused, with the reason |

"Allowed once" is the request's `allow_once` option, never "always allow": a standing rule in the engine would let later calls pass without Flint. "Refused" is the request's `reject_once` option (else `reject_always`), as a profile refuses today (`Manager.refuse`); a request with no reject option is shown to the user, as for a profile. The chat gets `refused (review step): <reason>` as an error line.

**The reason reaches the agent.** Today a refusal tells Claude Code only `rejectMessage`. A driver may implement a new optional interface, `agentsession.Refuser{ Refuse(sessionID, requestID, reason string) error }`: Claude Code's driver sends the reason as the deny message (`permissionDeny.Message`), so the reviewer reads "a reviewer runs only git diff, log, show, status and blame …" and adapts. Codex's decline has no message field, and an ACP agent's neither: they get the plain reject, and the step's prompt already says what a reviewer may do (Part 3). The manager prefers `Refuse` when the driver has it.

**Running the tests is not the reviewer's.** A workflow runs tests in a `script` step, sandboxed by default, from the run configuration of the checkout the run started in. A reviewer that ran them would run the reviewed agent's code with the reviewer's rights, outside that sandbox, from a command line the reviewed agent chose: the isolation that keeps the reviewer from being configured by the code under review would be gone. So it is refused and not configurable in this version (Not yet: a reviewer that may start the run's own script steps).

### Read-only git commands

`ReviewGit(command string) (argv []string, err error)` in `internal/agentsession/reviewgit.go`, pure, parses the command as the agent's shell would and accepts it only when it is exactly one git command of the allowlist:

- **Words.** The command is split into words separated by spaces or tabs. A word is bare characters from `A–Z a–z 0–9 _ . / : @ ^ ~ = + , % -`, or a single-quoted string (any printable character but `'`), or a double-quoted string with none of `$`, `` ` ``, `\`, `!` or `"` in it; quotes may join with bare characters (`--format='%h %s'`). Anything else refuses the whole command: `; | & < > ( ) $ ` `` ` `` `\ * ? [ ] { } # !`, a newline, a control or invisible character, an empty command, more than 64 words or 4,000 bytes. So no pipes, redirections, substitutions, globs, subshells, `cd … &&`, or variable assignments.
- **The program** is the word `git`, not a path.
- **Global options** before the subcommand: only `--no-pager`, `-P`, `--no-optional-locks` and `--literal-pathspecs`. Never `-c`, `-C`, `--git-dir`, `--work-tree`, `--exec-path`, `--config-env`, `--namespace`, `-p` / `--paginate` or anything else.
- **The subcommand** is `diff`, `log`, `show`, `status` or `blame`.
- **Options** are checked against a table per subcommand (`reviewGitOptions`), by name; the value of an option that takes one is checked as a word like the others. The table, which tests pin:

  | Subcommand | Options |
  |---|---|
  | `diff`, `log`, `show` | `-p` `-u` `--patch` `-s` `--no-patch` `--raw` `--stat[=…]` `--numstat` `--shortstat` `--dirstat[=…]` `--summary` `--compact-summary` `--name-only` `--name-status` `-U<n>` `--unified=<n>` `-W` `--function-context` `-z` `--abbrev[=<n>]` `--full-index` `-M[<n>]` `-C[<n>]` `--find-renames[=<n>]` `--find-copies[=<n>]` `--no-renames` `-B` `--diff-filter=<x>` `-w` `-b` `--ignore-all-space` `--ignore-space-change` `--ignore-blank-lines` `--ignore-cr-at-eol` `--word-diff[=…]` `--color[=…]` `--no-color` `--relative[=<path>]` `--minimal` `--patience` `--histogram` `--diff-algorithm=<x>` `--check` `--exit-code` `--quiet` `--no-prefix` `--no-ext-diff` `--no-textconv` |
  | `diff` also | `--cached` `--staged` `--merge-base` `-R` |
  | `log`, `show` also | `-<n>` `-n <n>` `--max-count=<n>` `--skip=<n>` `--since=` `--after=` `--until=` `--before=` `--author=` `--committer=` `--grep=` `-i` `--all-match` `--invert-grep` `-E` `-F` `-S<text>` `-G<regex>` `--oneline` `--format=` `--pretty[=…]` `--graph` `--decorate[=…]` `--no-decorate` `--abbrev-commit` `--date=<x>` `--no-merges` `--merges` `--first-parent` `--reverse` `--follow` `--all` `--branches` `--tags` `--left-right` `--cherry-pick` `--boundary` `--ancestry-path` `--topo-order` `--date-order` `-L<range>:<file>` `--no-show-signature` |
  | `status` | `-s` `--short` `--porcelain[=v1\|v2]` `-b` `--branch` `--long` `-v` `-u[<mode>]` `--untracked-files[=<mode>]` `--ignored[=<mode>]` `-z` `--ahead-behind` `--no-ahead-behind` `--renames` `--no-renames` `--show-stash` |
  | `blame` | `-L <range>` `-l` `-t` `-s` `-e` `-n` `-f` `-w` `-M[<n>]` `-C[<n>]` `--porcelain` `--line-porcelain` `--root` `--show-stats` `--date=<x>` `--abbrev=<n>` `--no-textconv` |

  Not in it, so refused: `--output`, `--ext-diff`, `--textconv`, `-O<file>`, `--no-index` (compares files outside the repository), `--show-signature`, `--submodule`, `--contents`, `--ignore-revs-file`, `--open-files-in-pager`, and every option not listed.
- **Formats.** A `--format` or `--pretty` value with `%G` (signature placeholders, which run GPG) is refused.
- **Revisions and paths.** A word that is not an option is a revision or, after `--`, a path. It may not start with `-` before `--`, be absolute, be `..`, start with `../` or contain `/../`; revision ranges (`main..HEAD`, `a...b`) are words like others. Git itself refuses a path outside the repository.

**What git's configuration can run.** Some read commands run a program the configuration names: an external diff (`diff.external`, `diff.<driver>.command`, `GIT_EXTERNAL_DIFF`), a text conversion (`diff.<driver>.textconv`, chosen by the worktree's `.gitattributes`), GPG when `log.showSignature` is on, and a file-system monitor hook (`core.fsmonitor` set to a command) for `status`. So before allowing a git command, Flint reads the effective configuration in the chat's folder: `git.ReviewRisks(ctx, dir)` in `internal/git/reviewrisks.go`, one `git config --null --get-regexp '^(diff\..*|log\.showsignature|core\.fsmonitor)$'` with the user's environment (what the agent's git sees: system, global, repository, worktree and include files), plus `GIT_EXTERNAL_DIFF` in Flint's environment, which the agents inherit. It is injected into the manager (`Manager.SetReviewGit`), so `agentsession` runs no program itself, and is read for every git request (a few milliseconds; nothing is cached, so a change by a script that runs beside the reviewer is seen):

- An external diff or a text conversion configured: `diff`, `log`, `show` and `blame` are allowed only with `--no-ext-diff` and `--no-textconv` in the command (`blame` with `--no-textconv`); the reason says so: "your git configuration runs a program for diffs (diff.img.textconv): add --no-ext-diff --no-textconv".
- `log.showSignature` on: `log` and `show` need `--no-show-signature`.
- `core.fsmonitor` set to anything but a boolean: `status` is refused.
- The configuration cannot be read: every git command is refused ("could not read git's configuration: …").

**Pagers.** Git starts a pager only when its output is a terminal; an agent's command has none (Claude Code's shell and Codex's exec run without one; checked before the implementation relies on it, see the list at the end). `--no-pager` and `-P` are allowed, `--paginate` is not.

### The engine is narrowed too

Flint answers only the requests that reach it. A reviewer must not be able to edit without asking because the user's own settings let the engine decide alone, so a reviewer chat runs under a fixed profile, `agentsession.ReviewerProfile(p Profile) Profile`, the narrowing of the chat's own profile (a defined agent named by `agent:` keeps its narrower limits):

- `Tools` is `read` and `commands` (whatever `p` allowed of them): no `edit`, no `web`. Claude Code gets `--disallowedTools Edit Write MultiEdit NotebookEdit WebFetch WebSearch` (`profileArgs`), Codex runs with the `read-only` sandbox (`narrowed`).
- `ApproveNone` is set, so `NarrowsApproval` holds: Claude Code runs with `--permission-mode default` whatever `agents.claude.permissionMode` says (today a user's `acceptEdits` or `bypassPermissions` reaches a reviewer: a bug this fixes), Codex with approval `untrusted` (it runs only the commands it knows to be read-only, in its read-only sandbox, and asks for the rest), and "always allow" is withheld (`KeepsAsking`).
- `FlintTools` is `MCPReadTools`, intersected with `p`'s: the token is not even offered the tools that act.
- `Agent` is `p.Agent`, or `reviewer`; the limits (`MaxTurns`, budgets) are `p`'s.

Claude Code additionally gets the deny rules of headless runs (`agent.HeadlessDenyRules`: secret files anywhere in the folder, the usual credential folders) and `Read(**/.git/**)`, `Read(**/.git)`, so its own reads inside its folder, which never ask, stay out of them too. The drivers apply this when `agentsession.Reviewer(ctx)` holds (`claude/driver.go`, `codex/driver.go`), the manager when it registers the session (`managed.profile`), so what the engine is started with and what Flint decides agree. `SessionInfo.Profile` shows it: the chat header's profile chip reads "reviewer: read, commands; asks", as for a defined agent.

The rest of the reviewer's isolation is unchanged: Claude Code with `--setting-sources user` (no project `.claude` settings, hooks or `CLAUDE.md`), Codex with `project_doc_max_bytes=0`, neither with the user's extra arguments, a custom ACP agent as it is (it has no such switch; it gets the policy, and its commands, which carry no shell text Flint can check, are refused).

### Where it plugs in

`Manager.route` today sends every reviewer request to the user. It becomes:

1. The profile's refusal, as today (with `ReviewerProfile`, an edit or a fetch is refused here, "refused: reviewer may not edit files").
2. For a reviewer chat whose context does not carry `WithReviewerAsks`: `reviewerDecide` (with `ReviewRisks` for a git command, asked without the manager's lock, as `gateAction` asks the gate) allows once or refuses. Nothing reaches the user.
3. For a reviewer chat with `WithReviewerAsks` (the setting is on): today's path, the user answers every request (acting Flint tools through `gateAction`).

The setting travels as `feature.StepChatOptions.ReviewerAsks`, read by the engine from `workflows.reviewerAsks` when it starts the step's chat; `features_steps.go` adds `as.WithReviewerAsks(sctx)` next to `as.WithReviewer`. The narrowed engine (above) applies in both modes.

## Part 2: questions that stay

### Kept by the session manager

A permission request the manager shows to the user (every `m.emit` of a `KindPermission` event in `route`, and a refusal without a reject option) is recorded first, in `managed.open` (by request id, under `Manager.mu`):

```go
// agentsession
type Question struct {
	SessionID string            `json:"sessionId"`
	Agent     string            `json:"agent"`
	Cwd       string            `json:"cwd"`
	Reviewer  bool              `json:"reviewer"`
	Request   PermissionRequest `json:"request"` // as emitted (withheld options taken out)
	Since     int64             `json:"since"`   // unix milliseconds
}
func (m *Manager) Questions() []Question                                  // oldest first
func (m *Manager) Question(sessionID, requestID string) (Question, bool)
func (m *Manager) WaitQuestion(ctx context.Context, sessionID, requestID string) // returns when it is gone
func (m *Manager) Answer(sessionID, requestID string, allow bool) error   // allow once, or refuse
func (m *Manager) SetQuestionsHook(func())                                // called after every change, without the lock
```

- **Gone when** the user answers it (`Respond`, before the driver hears it), the driver settles it (`KindPermissionSettled`: answered elsewhere, withdrawn), the session's turn ends (`KindTurnEnd`: nothing of that turn can be answered any more), the session stops (`Stop`) or the manager closes. Each question has a channel closed when it goes, for `WaitQuestion`; no polling.
- **Bounded**: 32 open questions per chat and 256 in all; past that the oldest leaves the list (it can still be answered in its chat while that page shows it). Agents ask one question at a time in practice.
- **`Answer`** is what the command line uses. It answers only a question in the list (an unknown or settled request: "no open question <request> in chat <chat>"). `allow` picks the `allow_once` option and fails when there is none ("this request offers no one-time allow: answer it in the chat"); never `allow_always`. Deny picks `reject_once`, else `reject_always`, else cancels the turn, as the daemon's console refuses (`refusePermission`). It goes through `Respond`, so a withheld option stays refused and an acting Flint tool's approval reaches the gate as from the chat.
- **The hook.** `newAgentManager` sets it to emit `chat:questions` (no payload: the page asks `AgentChatAPI.Questions()`), so one event serves every listener and a slow page never misses a change.

### Shown to every page

- **`AgentChatAPI.Questions() []as.Question`** and **`AgentChatAPI.Live() []LiveChat{ID string; Busy bool}`** (the chats open in this process). The background host keeps no agent chats yet (agent-runtime.md, Phase 3 step 6), so the window's manager is the only one.
- **Restoring a chat** (`store/agentChat.ts`). After the saved session is read, the store asks `Live()`: a saved chat that is still open in Go is restored live (not dormant, busy as Go says), no longer "Restored after restart"; then `Questions()`: a question of a chat the store has, whose request is not among the chat's items, is added as an open permission item, with buttons that answer through `Respond` as usual. The store asks again on every `chat:questions`. The merge is a pure function, `mergeQuestions(chat, questions)` in `frontend/src/lib/agentQuestions.ts`, with tests. What the chat said while no page listened is not replayed (Not yet).
- **The run tab.** `feature.Host.ChatQuestions(chat string) []feature.ChatQuestion` (`{Request, Title, Kind, Input, Since, Options []{ID, Name, Kind}}`; `Input` redacted and at most 1,500 bytes, `Title` one line) is answered by `featureHost` from `agents.Questions()`. A running step whose chat has one gets `StepView.Question *QuestionView` (the oldest; `views.go`), so the run view, `flint run show` and its `--json` carry it. The step card shows a "Waiting for your answer" look (`stepLook.ts`), the step detail the tool call (plain text, never HTML) and the options as buttons, which call `AgentChatAPI.Respond(chat, request, option)`. The workflows store reloads the runs on `chat:questions`. `needsYou(run)` (`lib/workflows.ts`) counts a run with such a step, so the panel's badge and its "waiting for you first" order include it. `flint run show` adds "Waiting for an answer in chat 7c1e0a92: Run: npm install left-pad (flint chat allow|deny 7c1e0a92 toolu_01)".

### The command line

A new group, `chat` ("Agent chats"), in `cli.Groups`, declared in `cli_chat.go` (package main, `AgentChatAPI.cliCommands`, like `cli_tasks.go`). As for the other groups, a folder named `chat` now opens with `flint ./chat`.

| Command | Kind | Who |
|---|---|---|
| `flint chat questions [--json]` | reads | anyone, agents too: chat (the first 8 characters), agent, request, how long it waits, the tool call's title and folder; `--json` the full ids, kind, options and input (redacted, 1,500 bytes) |
| `flint chat deny <chat> <request>` | acts, `AgentRefused` | a human caller only: refused to every agent (inside or outside Flint), and to a detached or unknown caller, before anything happens |
| `flint chat allow <chat> <request>` | acts, `Human` | a human decision: refused to agents, detached and unknown callers, then asked in Flint's own dialog |

- `<chat>` is the chat's id or a unique prefix of at least 8 characters; `<request>` the request's id or a unique prefix of at least 8 characters within that chat (`chat questions` prints them). A prefix that matches several is an error listing them.
- **Allowing is a human decision.** It widens what an agent does, like approving a gate, and the caller walk is a second line that a process can defeat (a `tmux` server hides an agent's ancestry: [ARCHITECTURE.md, "Command-line socket"](../ARCHITECTURE.md#command-line-socket)). So `chat allow` is `cli.Command.Human`: Flint asks in the native dialog the web view cannot answer (the daemon: on its console), "Allow claude to Run: npm install left-pad?", with the chat, the folder, the kind, the input and the process that asked, Cancel the default, `Key` the chat and request. After the yes the question must still be open with the same key, or "the question was answered meanwhile", exit 1.
- **Denying** can only stop work, so the caller classification is enough; it never shows a dialog, so a person at a remote terminal can unblock a run that waits for a question nobody will allow.
- **A question that goes away withdraws its dialog.** `cli.Question` gains `Done <-chan struct{}`: `DispatchWith` passes `Env.Confirm` a context that ends when it closes (`chat allow` sets it from `WaitQuestion`). On the daemon's console a waiting question whose context ends is never shown and one on screen ends (console rules, headless.md); a native dialog may stay on screen, and its yes then finds the question gone.
- No tool of Flint's MCP server answers a question, and none is added; `Answer` is called by `cli_chat.go` only (a test reads the sources, like `TestNoToolReachesApproveOrSkip`).

### The daemon's console

The headless build already asks every open question on its console and refuses it when there is none (`answerPermission` in `confirm_headless.go`). Two changes:

- The console's question for a request ends when the request is answered elsewhere (the chat of a page, `chat deny`, `chat allow`): `answerPermission` runs `Choose` with a context that also ends on `WaitQuestion`, and does nothing after such an end (it neither answers nor refuses).
- `chat allow` on the daemon asks on the console (it is `Human`), after the question it answers if both wait; the first answer withdraws the other. With no console it is refused, as every human decision there; and with no console there are no open questions anyway, since each is refused when asked.

## Part 3: the step ends with the turn

`promptIntro` (`internal/features/workflows/prompt.go`) adds lines to Flint's fixed block, after "Do only this step…" for an agent step:

> The step ends when your turn ends: Flint reads your last message then and goes on. Do not start background jobs or wait for notifications, CI or other processes: run what you need in the foreground and wait for it in this turn. If you changed files, commit them before the result line, unless this step says otherwise.

and for a review step, after "Do not change any files.":

> You may read and search files in this folder and run git diff, log, show, status and blame (one command, no pipes); you cannot edit files, run other commands or fetch anything, and you need not run the tests: a script step does that. The review ends when your turn ends: do not start background jobs or wait for them.

The text is the same whatever `workflows.reviewerAsks` says, and true in both modes. Changing the intro changes every prompt, so `compat_test.go`'s golden hash of prompts is taken again in the same commit, with the reason in the commit message; the hashes of steps and run states stay. A schedule's fingerprint does not include the intro, so no schedule says "changed".

## Settings

| Key | Default | Where |
|---|---|---|
| `workflows.reviewerAsks` | `false` | Settings ▸ Workflows: "Ask me for every tool call of a review step". On: the user answers every request of a reviewer chat, as before this change. |

The allowlist, the bounds and the refusals are security limits and stay constants (principle 5).

## Security

- **The reviewer only reads.** Its engine has no edit or web tools and keeps asking (Claude Code `default` mode, Codex `read-only` and `untrusted`), and Flint allows only reads inside the worktree outside `.git` and secret files, and five git commands in a strict form whose configuration can run nothing; it refuses everything else at once, so no request waits for a person. "Always allow" is never given. A reviewer's project settings and instruction files are still not loaded.
- **What Flint does not see.** Claude Code reads inside its folder without asking (the deny rules keep it out of `.git` and secret files), and Codex runs the commands it knows to be read-only (`cat`, `rg`, `git diff` …) in its read-only sandbox without asking anyone, which can read a secret file inside the worktree; this is true of every Codex chat today and is documented in the guide. Neither can write.
- **A decision about an agent is never an agent's.** Allowing a question is a human decision (Flint's own dialog or the daemon's console, after the caller walk refused agents); denying needs a human caller; no MCP tool answers. An agent may list questions, as it may list runs.
- **Text is redacted and bounded.** A question's input reaches the command line, the run view and the console redacted (`internal/redact`), cleaned (`cli.Clean`) and cut at 1,500 bytes; the UI renders it as text.
- **Bounded.** 32 open questions per chat, 256 in all; a git command of at most 64 words and 4,000 bytes; one configuration read per git request.
- **Unchanged.** Script steps, their sandbox and consent; gates and Continue anyway; the approval policy of every chat that is not a reviewer.

## How it is built

- `internal/agentsession`: `reviewer.go` (`reviewerDecide`, `ReviewerProfile`, `WithReviewerAsks`), `reviewgit.go` (`ReviewGit`, the option table), `questions.go` (the open questions, `Answer`, `WaitQuestion`, the hook), `Refuser` in `agentsession.go`; `manager.go`'s `route` calls them. `ToolCall.Shell` (`json:"-"`) is the command text the agent runs, set by the drivers (Claude Code: `Bash`'s `command`; Codex: the approval's command, its `<shell> -lc '<cmd>'` wrapper taken off by `displayCommand`'s rule; anything else is checked as is and fails unless it is plain git). A Codex approval's working folder (`cwd`) is kept on the call so the reviewer check can see it.
- `internal/agentsession/claude` and `codex`: `ReviewerProfile` and the deny rules for a reviewer; Claude Code's `Refuse`.
- `internal/git/reviewrisks.go`: `ReviewRisks`.
- `internal/cli`: `Question.Done`; `chat` in `Groups`.
- Package main: `cli_chat.go`; `AgentChatAPI.Questions`, `Live`; the `chat:questions` event; `featureHost.ChatQuestions`; `features_steps.go` (`ReviewerAsks`); `confirm_headless.go` (withdrawal).
- `internal/feature`: `StepChatOptions.ReviewerAsks`, `Host.ChatQuestions`, `ChatQuestion`; `featuretest`'s host gets both.
- `internal/features/workflows`: `prompt.go`, `settings.go` (`reviewerAsks`), `views.go` (`StepView.Question`), `engine.go` (passes the setting), `cli.go` (`run show`'s line).
- Frontend: `lib/agentQuestions.ts` (`mergeQuestions`), `store/agentChat.ts` (restore live chats, merge questions), the workflows store (reload on `chat:questions`), `StepDetail.tsx` and the step card (question and buttons), `stepLook.ts`, `lib/workflows.ts` (`needsYou`). Bindings regenerated.

## Tests

All with the fake agents of the existing tests (`newFake` in `agentsession`, `featuretest`'s host, the fake drivers of `headless_test.go`); nothing needs a real agent or the network.

- `reviewgit_test.go`, table-driven: each allowed subcommand and option, quoted formats, ranges; refused: every metacharacter, pipes, `&&`, redirection, `$(…)`, globs, newline, an assignment, `/usr/bin/git`, `-c`, `-C`, `--git-dir`, `--paginate`, `--output=x`, `--ext-diff`, `--textconv`, `--no-index`, `-O`, `--show-signature`, `%G?` in a format, an absolute or `../` path, an unknown option, more than 64 words.
- `reviewer_test.go` (replaces `TestReviewerChatAsksForEveryEdit`): a reviewer's read inside the folder is allowed once without the user; reads in `.git`, of `.env`, outside the folder, through a link that leaves it, or with no path are refused with their reasons; an allowed git command is allowed once and a refused one rejected; an edit, a fetch, a widening grant, an acting Flint tool and another server's tool are refused; no request is shown to the user; a driver with `Refuser` gets the reason; a request without a reject option reaches the user; with `WithReviewerAsks` everything reaches the user as before; "always allow" is never chosen. A fake `ReviewRisks`: textconv configured needs both flags, `log.showSignature` needs the flag, an fsmonitor command refuses `status`, an error refuses every git command.
- `ReviewerProfile` (`profile_test.go`): narrows tools, approvals and Flint tools, keeps a defined agent's narrower limits; the drivers' argument tests: a reviewer Claude Code gets `--permission-mode default` over a user's `bypassPermissions`, the disallowed tools and the deny rules; a reviewer Codex thread starts `read-only` and `untrusted`.
- `internal/git/reviewrisks_test.go` with a temporary repository: each risky key in the repository's configuration and through an include, and none.
- `questions_test.go`: a question shown to the user is listed; gone on `Respond`, on the driver's settle, at the turn's end and on `Stop`; an auto-approved or refused request is never listed; the bounds; `WaitQuestion` returns when it goes and when its context ends; the hook runs on every change; `Answer` allows once, denies with reject once or always, cancels without a reject option, and refuses an unknown request, a missing one-time allow and a withheld option.
- `cli_chat_test.go`: `questions` lists (text and JSON, redacted, bounded); `deny` from a human answers and is refused to agents inside and outside Flint, detached and unknown callers; `allow` is refused to all of those before any dialog, asks a human, answers only after a yes with the same key, says "answered meanwhile" when the question went, and is withdrawn (`Done`) when the question is answered elsewhere; prefixes and ambiguity. `internal/cli`'s dispatch tests: `Question.Done` ends the confirmation's context. A source test: nothing but `cli_chat.go` calls `Answer`, and no MCP tool reaches `Respond`.
- `headless_test.go`: the console's question for a request answered elsewhere ends and answers nothing.
- `internal/features/workflows`: `prompt_test.go` (the new lines for agent and review steps; the golden hash in `compat_test.go` taken again); `views_test.go` (a running step whose chat has a question carries it, a finished one does not); `engine_test.go` (`ReviewerAsks` follows the setting); `settings_test.go`; `cli_test.go` (`run show`'s line).
- Frontend: `agentQuestions.test.ts` (a question is added once, a request already in the transcript is not added again, a chat the store lacks is ignored), `workflows.test.ts` (`needsYou` with a question), `stepLook.test.ts`.

## Documentation

- [workflows.md](workflows.md): "Security" (the reviewer's policy instead of "every edit, read and command asks"), the run tab's question, the command line's `chat` group, the step instruction; [agent-runtime.md](agent-runtime.md) Phase 1: open questions kept and re-sent; [headless.md](headless.md): the console's withdrawal, `chat allow`; [agent-profiles.md](agent-profiles.md): `ReviewerProfile`. Each links here.
- [FEATURES.md](../FEATURES.md): the review step's policy and setting, open questions in restored chats and the run tab, the `chat` commands, the step instruction.
- [site/guides/workflows.md](../../site/guides/workflows.md): "Let reviews run by themselves" (what a reviewer may do, the setting, what Codex reads without asking) and "When a step waits for your answer" (run tab, `flint chat`); [site/reference/cli.md](../../site/reference/cli.md): the `chat` group, and "Your decisions are asked in Flint" gains `chat allow`; the settings reference gains `workflows.reviewerAsks`.

## Not yet

- **A reviewer that runs tests**, e.g. allowed to start the run's own script steps in their sandbox; and more git commands (`git grep`, `git ls-files`: `grep` can open a pager or editor through `-O`).
- **Pipes and compound commands** for the reviewer (`git diff | head`): each part would need the same checks; the reviewer runs one command at a time instead.
- **Replaying a chat's transcript** to a page that connects later: only its live state and open questions are restored, not what it said meanwhile.
- **`flint run wait` ending on a question**, and questions in `get_workflow_runs` or a desktop notification beyond today's waiting notification.
- **Answering "always allow" from the command line**, and answering Codex's other requests (`requestUserInput`, still answered empty).
- **Withdrawing a native dialog** on the desktop when its question goes away.
- **Keeping Codex's own read-only commands out of secret files** inside the worktree: Codex has no deny list Flint can set; an OS sandbox rule for the worktree's secret files would be the way.

## Unverified behaviour to check before the step that relies on it

1. Which Bash commands Claude Code runs in `default` mode without asking (any it runs alone are read-only by its own rules), and that `Read(**/.git/**)` in `--disallowedTools` keeps `Read`, `Grep` and `Glob` out of `.git`.
2. The form of the command in Codex's command approval (a string with a `bash -lc` wrapper, or an array) and its `cwd` field.
3. That neither Claude Code's shell nor Codex's exec gives a command a terminal, so git starts no pager.
4. Whether `git blame` applies text conversions by default (the rule asks for `--no-textconv` either way when one is configured).
