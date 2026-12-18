# Unattended runs: a review Flint answers for, questions that are never lost, steps that end with their turn

Status: implemented (first increment). It answers items 1 to 3 and decision 1 of [the dogfooding note](../discovery/2026-11-29-dogfooding.md): six reviews waited two hours for a person, permission questions disappeared when a page reloaded, and three implement steps failed because the agent ended its turn "waiting for the background job". The three parts are independent and can be merged in this order; each keeps `make test` and `make lint` green.

1. **The reviewer policy.** A `type: review` step's chat gets a fixed read-only policy that Flint answers itself, instead of asking the user for every tool call.
2. **Questions that stay.** The session manager keeps every open permission question until it is answered or its turn ends; a page that connects later shows it, the run tab shows it on the step that waits, and `flint chat questions | allow | deny` list and answer it, for a human only.
3. **The step ends with the turn.** Flint's own instruction to every agent and review step says so: no background jobs, no waiting for notifications, commit before the result line.

Related designs: [workflows.md](workflows.md) (review steps, the run tab, the command line), [agent-profiles.md](agent-profiles.md) (the profile machinery the reviewer reuses), [headless.md](headless.md) (the daemon's console), [agent-runtime.md](agent-runtime.md) (the manager and the attention model).

## What the user sees

- **A review step runs by itself.** The reviewer reads and searches the worktree and reads git through Flint's review tools (`review_status`, `review_diff`, `review_log`, `review_show`, `review_blame`), which Flint runs itself with a hardened git, without anyone answering. Everything else (an edit, any command, git included, a fetch, a tool of Flint or of another MCP server that acts) is refused at once, and the chat shows why: "refused (review step): a reviewer runs no commands (not even git …). Read git through Flint's tools instead: …". The run goes on; the reviewer explains in its findings what it could not check. Settings ▸ Workflows ▸ **Ask me for every tool call of a review step** (`workflows.reviewerAsks`, off) brings back today's behaviour for those who want to watch.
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

  Only a person can list or answer questions: an agent caller, even one Flint started, is refused.
- **Agent steps finish their work in their turn.** The step's instruction says that the turn ending is the end of the step, so an agent no longer leaves CI running in the background and its work uncommitted.

## Part 1: the reviewer policy

### What is allowed

A reviewer chat (started with `agentsession.WithReviewer`: today only a workflow's `review` step, through `feature.StepChatOptions.Reviewer`) gets one decision per permission request, `reviewerDecide(req, cwd)` in `internal/agentsession/reviewer.go`, pure and table-tested:

| Request | Answer |
|---|---|
| `read` or `search` whose paths are all inside the chat's folder (symbolic links resolved, `Inside`), none in or naming a `.git` folder or file at any depth (any letter case), none a secret file (`redact.SecretFile`, the path as given and resolved) | allowed once |
| `read` or `search` with no path | refused: "say which file or folder to read" (Claude Code's own reads inside its folder never ask; only those that leave it, or name no folder, reach Flint) |
| a tool of Flint's MCP server that only reads (`MCPReadTools`) or a review tool (`MCPReviewTools`, below), both already a `read` of the chat's folder | allowed once, by the first row |
| `execute`, any command, git included | refused: "a reviewer runs no commands (not even git …). Read git through Flint's tools instead: mcp__flint__review_status, …" |
| anything else: `edit`, `move`, `delete`, `fetch`, `think`, `other`, a request that widens the engine's sandbox (`ToolCall.Grants`), a tool of Flint that acts, a tool of another MCP server | refused, with the reason |

"Allowed once" is the request's `allow_once` option, never "always allow": a standing rule in the engine would let later calls pass without Flint. "Refused" is the request's `reject_once` option (else `reject_always`), as a profile refuses today (`Manager.refuse`); a request with no reject option is shown to the user, as for a profile. The chat gets `refused (review step): <reason>` as an error line.

**The reason reaches the agent.** Today a refusal tells Claude Code only `rejectMessage`. A driver may implement a new optional interface, `agentsession.Refuser{ Refuse(sessionID, requestID, reason string) error }`: Claude Code's driver sends the reason as the deny message (`permissionDeny.Message`), so the reviewer reads "a reviewer runs no commands … Read git through Flint's tools instead: mcp__flint__review_status, …" and adapts. Codex's decline has no message field, and an ACP agent's neither: they get the plain reject, and the step's prompt already says what a reviewer may do (Part 3). The manager prefers `Refuse` when the driver has it.

**Running the tests is not the reviewer's.** A workflow runs tests in a `script` step, sandboxed by default, from the run configuration of the checkout the run started in. A reviewer that ran them would run the reviewed agent's code with the reviewer's rights, outside that sandbox, from a command line the reviewed agent chose: the isolation that keeps the reviewer from being configured by the code under review would be gone. So it is refused and not configurable in this version (Not yet: a reviewer that may start the run's own script steps).

### Review tools: Flint runs git for the reviewer

A reviewer runs **no command at all**, not even git. An earlier version of this design approved an allowlist of read-only git commands (`git diff`, `log`, `show`, `status`, `blame` with checked options) after reading git's configuration for the programs it names. A security review showed that this cannot be made safe: the agent under review can write the repository's configuration, its hooks folder or the worktree's `.git` file, and git then runs its programs on commands that only read. Each of these was shown to run an attacker's program on an approved command: a `filter.<x>.clean` chosen by `.gitattributes` (on `git diff --no-ext-diff --no-textconv`, `git --no-optional-locks status`, `git blame --no-textconv`), a `post-index-change` hook in the hooks folder or `core.hooksPath` (plain `status` and `diff` refresh the index), `core.fsmonitor` on `git diff`, and `pretty.<x>=format:%G?` with `--pretty=<x>` or `format.pretty` with a bare `git log`, which runs `gpg.program` on a commit with a forged `gpgsig` header.

So git is read through tools of Flint's own MCP server, which Flint runs itself (`mcptools.ReviewTools`, `internal/mcptools/review.go`; the git side is `git.ReviewRepo`, `internal/git/reviewread.go`):

| Tool | Arguments (typed, checked) | Runs |
|---|---|---|
| `review_status` | none | `git status --porcelain=v1 --branch --untracked-files=normal --ignore-submodules=all --no-renames` |
| `review_diff` | `base`, `head` (commits), `merge_base`, `staged`, `stat`, `context` (0–50), `paths` | `git diff --no-ext-diff --no-textconv --no-color --ignore-submodules=all --src-prefix=a/ --dst-prefix=b/ […] [base [head]] -- paths` |
| `review_log` | `base`, `head` (commits; the range `base..head`), `max` (1–200, default 30), `patch`, `stat`, `paths` | `git log --no-show-signature --no-ext-diff --no-textconv --no-color --no-mailmap --format=<Flint's> --max-count=<n> […] -- paths` |
| `review_show` | `rev` (a commit, a tag or a tree), `path`, `stat` | `git show --no-show-signature --no-ext-diff --no-textconv … --format=<Flint's> --end-of-options rev[:path]` |
| `review_blame` | `path`, `rev`, `start`, `end` | `git blame --no-textconv --date=short [-L start,end] [rev] -- path` |

Unknown arguments are an error (`strictDecode`), so a misspelt option is not silently dropped.

**The arguments.** A revision is a name, an id or a relative revision (`HEAD~2`, `main^`, `v1.0^{}`): it starts with a letter, a digit or `@`, and has only `A–Z a–z 0–9 . _ / @ ^ ~ { } + -`, no `..` (a range is `base` and `head`), no `:` (a file is `path`), at most 200 bytes (`checkRev`). Each revision of `review_diff`, `review_log` and `review_blame` must name a commit (`git rev-parse --verify <rev>^{commit}`), and `review_show` refuses a revision that names a blob once tags are peeled, so no secret file is shown by its id. A path is relative to the worktree, UTF-8 without control characters or backslashes, not absolute, not starting with `-`, `~` or `:`, with no `..` part and no `.git` part (any letter case), and not a secret file (`redact.SecretFile`, `git.CheckReviewPath`); at most 32 paths. Pathspecs are literal (`--literal-pathspecs`, `GIT_LITERAL_PATHSPECS=1`): no globs, no magic.

**The hardened git.** Every command runs with an environment of Flint's own making, not Flint's environment (no `GIT_*` variable, no `GIT_CONFIG_PARAMETERS`, no pager of the user's): `GIT_CONFIG_NOSYSTEM=1`, `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_ATTR_NOSYSTEM=1`, `HOME=/dev/null`, `GIT_OPTIONAL_LOCKS=0`, `GIT_TERMINAL_PROMPT=0`, `GIT_NO_LAZY_FETCH=1`, `GIT_NO_REPLACE_OBJECTS=1`, `GIT_PAGER=cat`, `GIT_DIR`, `GIT_COMMON_DIR` and `GIT_WORK_TREE` set to the verified locations (below), and configuration overrides through `GIT_CONFIG_COUNT`/`KEY`/`VALUE`, which win over every file: `core.hooksPath=/dev/null`, `core.fsmonitor=false`, `core.pager=cat`, `core.attributesFile` and `core.excludesFile` `/dev/null`, `core.sshCommand=false`, `credential.helper=`, `diff.external=`, `diff.noprefix=false`, `diff.mnemonicPrefix=false`, `diff.ignoreSubmodules=all`, `submodule.recurse=false`, `log.showSignature=false`, `log.mailmap=false`, `mailmap.file=`, `blame.ignoreRevsFile=`, `gpg.program`, `gpg.openpgp.program`, `gpg.ssh.program` and `gpg.x509.program` `false`, `protocol.allow=never` (a partial clone's lazy fetch would start a transport), `color.ui=false`. The global options are always `--no-pager --no-optional-locks --literal-pathspecs`, and log and show always get an explicit `--format` without `%G`, so no `pretty.<name>` alias or `format.pretty` applies.

**Filters are refused.** A clean, smudge or process filter is chosen per path by `.gitattributes` and no override can switch off every filter name, so before each command Flint lists the repository's configuration (`git config --null --includes --list` under the same environment: the repository's and the worktree's files and what they include) and refuses to run anything when a `filter.<name>.clean`, `.smudge` or `.process` has a value: "the repository's git configuration defines a filter program (filter.x.clean): Flint runs no git command for a review there; review the files by reading them".

**The repository is verified.** The tools run only in the worktree of an agent task (`App.reviewRepo`, `api_mcp_review.go`, the MCP token's folder matched against the task store), and only when the worktree's links to its repository are the ones git made: the common folder is the one Flint recorded for the task (sandboxed tasks) or the main checkout's `.git`, which the agent did not choose; a linked worktree's `.git` file must lead into `<common>/worktrees` and back, with its `commondir` unchanged and no added `config.worktree` (`sandbox.GitLinks`, as for Flint's own git in a sandboxed worktree); a main checkout's `.git` must be the common folder. `GIT_DIR` and `GIT_COMMON_DIR` are then those locations, never what the `.git` file says when the command runs.

**Output.** At most 1 MiB of git's output is kept (a note says when it was cut), then the MCP server's own bound of 64 KiB applies. The patch of every file whose name is a secret file's is left out of `review_diff`, `review_log` and `review_show` output: its header line stays, followed by "(the patch of a secret file is not shown to a reviewer)" (`git.OmitSecretPatches`, which errs on the side of leaving out: every word of the header is checked). Everything is then redacted (`redact.Secrets`), as every answer of the server is.

**Who is offered them.** Only a reviewer chat's MCP token is offered the review tools (`mcpToolFilter`): its tools are those of its `ReviewerProfile` (the review tools, and the Flint tools that read which its own profile allows); every other chat's token is offered the tools its profile allows minus the review tools, so `tools/call review_diff` from it is an unknown tool. In a reviewer's engine they are reads of its folder (`claude/tools.go`'s `flintTool`), and `reviewerDecide` allows them once. They need Flint's MCP server on (Settings ▸ Agents, the default) and a trusted folder; without it a reviewer reads only files.

**Pagers.** Git starts no pager: `--no-pager`, `GIT_PAGER=cat`, `core.pager=cat`, and its output is a pipe.

### The engine is narrowed too

Flint answers only the requests that reach it. A reviewer must not be able to edit without asking because the user's own settings let the engine decide alone, so a reviewer chat runs under a fixed profile, `agentsession.ReviewerProfile(p Profile) Profile`, the narrowing of the chat's own profile (a defined agent named by `agent:` keeps its narrower limits):

- `Tools` is `read` only: no `edit`, no `commands`, no `web`. Claude Code gets `--disallowedTools Edit Write MultiEdit NotebookEdit Bash BashOutput KillShell WebFetch WebSearch` (`profileArgs`): it has no shell. Codex runs with the `read-only` sandbox (`narrowed`).
- `ApproveNone` is set, so `NarrowsApproval` holds: Claude Code runs with `--permission-mode default` whatever `agents.claude.permissionMode` says (today a user's `acceptEdits` or `bypassPermissions` reaches a reviewer: a bug this fixes), Codex with approval `untrusted` (it runs only the commands it knows to be read-only, in its read-only sandbox, and asks for the rest), and "always allow" is withheld (`KeepsAsking`).
- `FlintTools` is the review tools (`MCPReviewTools`, always, even for a defined agent with `flint-tools: none`: without them a reviewer cannot see the change) and `MCPReadTools` intersected with `p`'s: the token is not even offered the tools that act.
- `Agent` is `p.Agent`, or `reviewer`; the limits (`MaxTurns`, budgets) are `p`'s.

Claude Code additionally gets the deny rules of headless runs (`agent.HeadlessDenyRules`: secret files anywhere in the folder, the usual credential folders) and `Read(**/.git/**)`, `Read(**/.git)`, so its own reads inside its folder, which never ask, stay out of them too. The drivers apply this when `agentsession.Reviewer(ctx)` holds (`claude/driver.go`, `codex/driver.go`), the manager when it registers the session (`managed.profile`), so what the engine is started with and what Flint decides agree. `SessionInfo.Profile` shows it: the chat header's profile chip reads "reviewer: read; asks", as for a defined agent.

The rest of the reviewer's isolation is unchanged: Claude Code with `--setting-sources user` (no project `.claude` settings, hooks or `CLAUDE.md`), Codex with `project_doc_max_bytes=0`, neither with the user's extra arguments, a custom ACP agent as it is (it has no such switch; it gets the policy, and its commands are refused).

### Where it plugs in

`Manager.route` today sends every reviewer request to the user. It becomes:

1. The profile's refusal (with `ReviewerProfile`, an edit, a command or a fetch is refused here), with the reviewer's reason when `reviewerDecide` refuses it too ("refused (review step): a reviewer runs no commands …"), so the reviewer is told what to use instead. This holds with `WithReviewerAsks` too: nobody is asked to approve a reviewer's command.
2. For a reviewer chat whose context does not carry `WithReviewerAsks`: `reviewerDecide` allows once or refuses. Nothing reaches the user.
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
| `flint chat questions [--json]` | acts | a person only (agents, detached and unknown callers are refused: the list shows every chat's questions, folders and inputs): chat (the first 8 characters), agent, request, how long it waits, the tool call's title and folder; `--json` the full ids, kind, options and input (redacted, 1,500 bytes) |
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

> You may read and search files in this folder. You run no commands, not even git: read git through Flint's tools review_status, review_diff, review_log, review_show and review_blame (mcp__flint__review_diff with base set to the branch this one started from shows the whole change; review_log with base and head lists its commits). You cannot edit files, run commands or fetch anything, and you need not run the tests: a script step does that. The review ends when your turn ends: do not start background jobs or wait for them.

The text is the same whatever `workflows.reviewerAsks` says, and true in both modes. Changing the intro changes every prompt, so `compat_test.go`'s golden hash of prompts is taken again in the same commit, with the reason in the commit message; the hashes of steps and run states stay. A schedule's fingerprint does not include the intro, so no schedule says "changed".

## Settings

| Key | Default | Where |
|---|---|---|
| `workflows.reviewerAsks` | `false` | Settings ▸ Workflows: "Ask me for every tool call of a review step". On: the user answers every request of a reviewer chat, as before this change. |
| `workflows.codexReview` | `""` | Settings ▸ Workflows: "Let review steps run on Codex". `"allow"`: a reviewer chat may run on Codex, with the risk below ("Codex reviewers"); `""` (also for any other value) refuses it. |

The review tools' arguments, the bounds and the refusals are security limits and stay constants (principle 5).

## Security

- **The reviewer only reads, and runs nothing.** Its engine has no edit, shell or web tools and keeps asking (Claude Code `default` mode, Codex `read-only` and `untrusted`), and Flint allows only reads inside the worktree outside `.git` and secret files, and its own review tools, which run a git that the repository's configuration, hooks and links cannot make run a program, write a file or reach the network (see "Review tools"; each attack has a test that first shows it working with plain git); it refuses everything else at once, so no request waits for a person. "Always allow" is never given. A reviewer's project settings and instruction files are still not loaded.
- **What Flint does not see.** Claude Code reads inside its folder without asking (the deny rules keep it out of `.git` and secret files). Codex runs the commands it considers read-only (`cat`, `rg`, `git status`, `git diff`, `git log`, `git show` …) without asking anyone, even with approval `untrusted`, so Flint never sees them; this is true of every Codex chat and is documented in the guide. For a reviewer that is a hole: its own `git diff` can run a program the repository's git configuration names (written by the agent under review) and read the disk outside the worktree into the review, inside Codex's read-only sandbox (no writes, no network). Codex has no verified switch that takes its shell away, so **a reviewer does not run on Codex** (see "Codex reviewers").
- **Codex reviewers.** A driver whose engine runs commands unasked implements `agentsession.UnaskedCommander` (the Codex driver does, whatever its profile, so a defined agent on Codex is covered). `Manager.open`, the one path every start and resume takes, refuses a reviewer chat (`Reviewer(ctx)`) on such a driver with `*ReviewerEngineError` before the engine starts: "a review step does not run on codex: Codex runs the commands it considers read-only (git diff, git log, cat …) without asking, so Flint cannot stop the repository's git configuration from running a program for the reviewer or the reviewer from reading files outside the worktree. Choose Claude Code or an ACP agent for review steps, or set workflows.codexReview to "allow" (Settings ▸ Workflows) to accept that risk". It is decided on the driver, not the name, so `codex`, a defined agent whose engine is Codex and Codex as `workflows.fallbackAgent` are all refused, and so is a run resumed or retried after the setting went off; `workflows.reviewerAsks` does not lift it (the user would not see those commands either). The step fails with the reason and the run waits (not held, not sent back): pick another agent and Retry. `workflows.codexReview: "allow"` reaches the app as `feature.StepChatOptions.CodexReview` and the manager as `agentsession.WithUnaskedReviewer`, decided by Flint from the user's setting, never by an agent. Should Codex gain a verified way to turn its shell off, the driver passes it and stops reporting `RunsCommandsUnasked`, with a test that it is passed.
- **A decision about an agent is never an agent's.** Allowing a question is a human decision (Flint's own dialog or the daemon's console, after the caller walk refused agents); denying and listing need a human caller (an agent would see every chat's questions, their folders and inputs); no MCP tool answers.
- **Text is redacted and bounded.** A question's input reaches the command line, the run view and the console redacted (`internal/redact`), cleaned (`cli.Clean`) and cut at 1,500 bytes; the UI renders it as text.
- **Bounded.** 32 open questions per chat, 256 in all; a review tool's revision 200 bytes, 32 paths of 1,024 bytes, 200 commits, 50 context lines, 1 MiB of git's output (64 KiB reach the agent); one configuration read per review tool call.
- **Unchanged.** Script steps, their sandbox and consent; gates and Continue anyway; the approval policy of every chat that is not a reviewer.

## How it is built

- `internal/agentsession`: `reviewer.go` (`reviewerDecide`, `ReviewerProfile`, `WithReviewerAsks`, `UnaskedCommander`, `WithUnaskedReviewer`, `ReviewerEngineError`; `Manager.open` refuses), `mcp.go` (`MCPReviewTools`), `questions.go` (the open questions, `Answer`, `WaitQuestion`, the hook), `Refuser` in `agentsession.go`; `manager.go`'s `route` calls them.
- `internal/agentsession/claude` and `codex`: `ReviewerProfile` and the deny rules for a reviewer; Claude Code's `Refuse`; Codex's `RunsCommandsUnasked`.
- `internal/git/reviewread.go`: `ReviewRepo` and its five reads, `CheckReviewPath`, `OmitSecretPatches`; `internal/mcptools/review.go`: `ReviewTools`; package main: `api_mcp_review.go` (`reviewRepo`, `mcpToolFilter`).
- `internal/cli`: `Question.Done`; `chat` in `Groups`.
- Package main: `cli_chat.go`; `AgentChatAPI.Questions`, `Live`; the `chat:questions` event; `featureHost.ChatQuestions`; `features_steps.go` (`ReviewerAsks`); `confirm_headless.go` (withdrawal).
- `internal/feature`: `StepChatOptions.ReviewerAsks`, `Host.ChatQuestions`, `ChatQuestion`; `featuretest`'s host gets both.
- `internal/features/workflows`: `prompt.go`, `settings.go` (`reviewerAsks`, `codexReview`), `views.go` (`StepView.Question`), `engine.go` (passes the setting), `cli.go` (`run show`'s line).
- Frontend: `lib/agentQuestions.ts` (`mergeQuestions`), `store/agentChat.ts` (restore live chats, merge questions), the workflows store (reload on `chat:questions`), `StepDetail.tsx` and the step card (question and buttons), `stepLook.ts`, `lib/workflows.ts` (`needsYou`). Bindings regenerated.

## Tests

All with the fake agents of the existing tests (`newFake` in `agentsession`, `featuretest`'s host, the fake drivers of `headless_test.go`); nothing needs a real agent or the network.

- `internal/git/reviewread_test.go` with a temporary repository and linked worktree, and a planted program that leaves a marker: each attack (a clean filter, a process filter through an include, a smudge filter in `config.worktree`, a `post-index-change` hook in the hooks folder and through `core.hooksPath`, `core.fsmonitor`, an external diff and textconv, `gpg.program` through `format.pretty`, a `pretty` alias and `log.showSignature` on a forged signed commit, a promisor remote's lazy fetch) is first shown to run the program with plain git where that is reliable, then every review read runs without running it or refuses the repository; a `.git` file repointed at the agent's own git folder changes nothing; secret files are refused as paths (`HEAD:.env`, `diff -- .env`, a blob id, blame) and their patches left out of diff, log and show; `checkRev`, `CheckReviewPath` and `OmitSecretPatches` are table-tested. `api_mcp_review_test.go`: only a reviewer's token is offered the review tools (a plain chat's call is an unknown tool), a reviewer is offered nothing that acts, unknown arguments are refused, and a worktree whose `.git` file was repointed is refused before git runs.
- `reviewer_test.go` (replaces `TestReviewerChatAsksForEveryEdit`): a reviewer's read inside the folder is allowed once without the user; reads in `.git`, of `.env`, outside the folder, through a link that leaves it, or with no path are refused with their reasons; a review tool is allowed once and every command, git included, refused with a reason naming the review tools (with `WithReviewerAsks` too); an edit, a fetch, a widening grant, an acting Flint tool and another server's tool are refused; no request is shown to the user; a driver with `Refuser` gets the reason; a request without a reject option reaches the user; with `WithReviewerAsks` everything but a command reaches the user as before; "always allow" is never chosen.
- `ReviewerProfile` (`profile_test.go`): narrows tools (no commands), approvals and Flint tools (always the review tools), keeps a defined agent's narrower limits; the drivers' argument tests: a reviewer Claude Code gets `--permission-mode default` over a user's `bypassPermissions`, the disallowed tools (Bash included) and the deny rules; a reviewer Codex thread starts `read-only` and `untrusted`.
- Codex reviewers: `reviewer_test.go` (`TestReviewerRefusesUnaskedEngine`: a reviewer on a driver that runs commands unasked is refused at start and at resume, with `WithReviewerAsks` too, and the message names the reason, Claude Code, an ACP agent and `workflows.codexReview`; allowed with `WithUnaskedReviewer`; a plain chat is not affected); `codex/driver_test.go` (`TestReviewerRefusedOnCodex`: the real driver, plain and with a defined agent's profile, is refused before Codex starts, allowed with the opt-in); `features_steps_test.go` (`TestStepChatRefusesACodexReviewer`: the step start fails with the reason and Codex never starts, unless `CodexReview`); `internal/features/workflows` `security_test.go` (`CodexReview` follows the setting, an agent step never carries it; a review step handed to the fallback agent Codex is started without the opt-in and its refusal fails the run, neither held nor sent back); `settings_test.go` and the frontend's `settings.test.ts` (only a literal `"allow"`).
- `questions_test.go`: a question shown to the user is listed; gone on `Respond`, on the driver's settle, at the turn's end and on `Stop`; an auto-approved or refused request is never listed; the bounds; `WaitQuestion` returns when it goes and when its context ends; the hook runs on every change; `Answer` allows once, denies with reject once or always, cancels without a reject option, and refuses an unknown request, a missing one-time allow and a withheld option.
- `cli_chat_test.go`: `questions` lists (text and JSON, redacted, bounded) for a person and is refused to agents inside and outside Flint, detached, unknown and unclassified callers; `deny` from a human answers and is refused to agents inside and outside Flint, detached and unknown callers; `allow` is refused to all of those before any dialog, asks a human, answers only after a yes with the same key, says "answered meanwhile" when the question went, and is withdrawn (`Done`) when the question is answered elsewhere; prefixes and ambiguity. `internal/cli`'s dispatch tests: `Question.Done` ends the confirmation's context. A source test: nothing but `cli_chat.go` calls `Answer`, and no MCP tool reaches `Respond`.
- `headless_test.go`: the console's question for a request answered elsewhere ends and answers nothing.
- `internal/features/workflows`: `prompt_test.go` (the new lines for agent and review steps; the golden hash in `compat_test.go` taken again); `views_test.go` (a running step whose chat has a question carries it, a finished one does not); `engine_test.go` (`ReviewerAsks` follows the setting); `settings_test.go`; `cli_test.go` (`run show`'s line).
- Frontend: `agentQuestions.test.ts` (a question is added once, a request already in the transcript is not added again, a chat the store lacks is ignored), `workflows.test.ts` (`needsYou` with a question), `stepLook.test.ts`.

## Documentation

- [workflows.md](workflows.md): "Security" (the reviewer's policy instead of "every edit, read and command asks"), the run tab's question, the command line's `chat` group, the step instruction; [agent-runtime.md](agent-runtime.md) Phase 1: open questions kept and re-sent; [headless.md](headless.md): the console's withdrawal, `chat allow`; [agent-profiles.md](agent-profiles.md): `ReviewerProfile`. Each links here.
- [FEATURES.md](../FEATURES.md): the review step's policy and setting, open questions in restored chats and the run tab, the `chat` commands, the step instruction.
- [site/guides/workflows.md](../../site/guides/workflows.md): "Let reviews run by themselves" (what a reviewer may do, the setting, what Codex reads without asking) and "When a step waits for your answer" (run tab, `flint chat`); [site/reference/cli.md](../../site/reference/cli.md): the `chat` group, and "Your decisions are asked in Flint" gains `chat allow`; the settings reference gains `workflows.reviewerAsks`.

## Not yet

- **A reviewer that runs tests**, e.g. allowed to start the run's own script steps in their sandbox; and more review tools (`git grep`, `git ls-files`).
- **Taking Codex's shell away** for a reviewer, when Codex has a switch for it; until then a Codex reviewer needs `workflows.codexReview: "allow"`.
- **Replaying a chat's transcript** to a page that connects later: only its live state and open questions are restored, not what it said meanwhile.
- **`flint run wait` ending on a question**, and questions in `get_workflow_runs` or a desktop notification beyond today's waiting notification.
- **Telling the user about an open permission question on a machine nobody watches.** `workflows.waitingCommand` ([workflows.md](workflows.md#the-waiting-command)) runs the user's own command when a run starts waiting at a gate, after a failure or at a limit; it does not run for a chat's permission question (the run is still `running` then), and it is one-way text: no remote approval, no webhook that Flint serves or calls itself.
- **Answering "always allow" from the command line**, and answering Codex's other requests (`requestUserInput`, still answered empty).
- **Withdrawing a native dialog** on the desktop when its question goes away.
- **Keeping Codex's own read-only commands out of secret files** inside the worktree: Codex has no deny list Flint can set; an OS sandbox rule for the worktree's secret files would be the way.

## Unverified behaviour to check before the step that relies on it

1. That `Read(**/.git/**)` in `--disallowedTools` keeps `Read`, `Grep` and `Glob` out of `.git`.
2. That `Bash` in `--disallowedTools` leaves Claude Code without a shell even when the user's own settings allow commands (a reviewer loads only the user's settings).
