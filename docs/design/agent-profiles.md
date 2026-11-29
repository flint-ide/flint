# Agent profiles: permissions, tools, scope and limits per defined agent

Status: implemented. This document is the contract for the implementation; where the code and this text disagree, fix one of them in the same pull request. It extends [agent definitions](agent-definitions.md), whose version 1 left these out ("Not in version 1").

## Problem

A [defined agent](agent-definitions.md) is a role: a reviewer, a planner, a backend developer. Today only its instructions say what the role may do. A reviewer told "do not change files" still gets the same tools and the same approval policy as every other chat: with Flint's default policy its edits are auto-approved. A role cannot be kept to its part of the repository, cannot be kept from running commands, and cannot be given a budget of its own. A workflow step or an agent started by another agent with `start_agent` gets the same powers whichever role it plays.

A **profile** is the part of a definition that says what the agent may do: which tools it has, which of its requests Flint answers by itself, where it may edit, how many turns a chat may take and how much it may spend in a day. A profile only **narrows**: whatever a definition says, an agent never gets more than the user's own settings give every chat (the approval policy, the MCP tools switched on, the usage budgets).

## A profile

New optional keys in the front matter of a definition. Lists are comma-separated, since the front matter is simple `key: value` lines.

```markdown
---
description: Reviews a change for bugs; reports, never edits
model: strong
tools: read, commands
auto-approve: reads
flint-tools: get_diagnostics, get_test_results
max-turns: 20
daily-usd: 3
---
You are the reviewer of this project. …
```

```markdown
---
description: Works on the API only
engine: claude
scope: internal/api/**, docs/api/**
outside-scope: refuse
daily-tokens: 2000000
---
You are the API developer. …
```

| Key | Values | Without the key | What it does |
|---|---|---|---|
| `tools` | Any of `read`, `edit`, `commands`, `web` | all four | The tools the agent has at all. `read` (read, search, list files) is always there and may be written for clarity; `tools: read` is a read-only agent. `edit` covers writing, moving and deleting files; `commands` running shell commands; `web` fetching URLs and searching the web. A tool left out is removed from the engine where the engine can remove it ([Engines](#engines)) and refused by Flint where it still asks. |
| `auto-approve` | Any of `reads`, `edits`, `commands`, or `none` | the three | Which of its requests Flint may answer without asking, **when the global approval policy also does** ([Answering a request](#answering-a-request)). `commands` stands for everything that is neither a read nor an edit (commands, fetches, other tools), which only the global "approve everything" policy answers. `none`: the user answers every request. |
| `scope` | Globs relative to the chat's folder | the whole folder | Where the agent may edit. Edits outside are asked or refused (`outside-scope`). Reads are not limited. |
| `outside-scope` | `ask` or `refuse` | `ask` | An edit outside the scope: `ask` never auto-approves it, the user decides; `refuse` answers it with a rejection and a line in the chat. |
| `flint-tools` | Names of tools of [Flint's MCP server](../../site/guides/ai-agents.md#what-agents-can-see-in-flint), or `none` | every tool the user switched on | The Flint tools the agent's chats get: the server offers the agent only those listed that are also on in Settings. An unknown name matches nothing (tools come and go with features), so it is not a problem. |
| `max-turns` | 1 to 1000 | no limit | Turns per chat: a turn is one message to the agent and its work on it, from whoever the message comes (the user, Flint, a workflow, another agent). |
| `daily-usd` | Above 0, at most the usage budget's maximum (1,000,000) | no budget | What the agent may spend in a day, over all its chats, as the usage view counts it (reported costs plus estimates). |
| `daily-tokens` | 1 to the usage budget's maximum | no budget | The same in tokens (input plus output, cache reads per `usage.countCacheReads`). |

Rules:

- A value that breaks a rule (an unknown tool or approval name, a glob that breaks the [glob rules](#scope), a number out of range) makes the **whole definition** a problem, skipped and reported like any other. A broken profile must not load as an agent with no profile.
- `none` stands alone: `auto-approve: none, reads` is a problem, and so is an empty value.
- Unknown keys are still ignored, so newer files still load; an older Flint that does not know a narrowing key runs the agent without it. The template New Agent… writes lists the profile keys in its comment.
- A definition with none of these keys has no profile and runs exactly as today.

### Scope

- A glob is matched against the path of the edited file relative to the root it lies in: the chat's folder (`cwd`), or one of the chat's additional folders (a joint group's other worktrees), with symbolic links resolved (`agentsession.Resolve`), so a link inside the scope that points out of it is out of it. A path in no root is outside the scope.
- Syntax: `/` separates folders; `*` matches within one name, `?` one character, `**` any number of folders (`src/**`, `**/*.md`); a glob without `/` matches the name at any depth (`*.md`), and a glob that matches a folder covers everything inside it (`docs`, `docs/`), as in `.gitignore`. Matching is by letter case as written; on a file system that ignores case, a path spelled otherwise is outside the scope, which errs toward asking.
- Refused: an absolute path, a `.` or `..` segment, an empty segment, a backslash, `{`, `}`, `[`, `]` and control characters; at most 20 globs of at most 200 bytes each. The matcher is about 50 lines of our own in `agentsession` (`profile.go`, `MatchScope`, on `path.Match` per segment), not a dependency.
- A move or rename is inside the scope only when every path it names is: the Codex driver adds a move's target (`move_path`) to the call's paths, so the target is checked as the source is (and the global auto-approval checks it too).
- Paths are compared after `filepath.Rel`, with ".." recognised with the system's separator (`..\x` on Windows, `escapes`), and a relative path with a `..` segment never matches a glob, whatever `**` would match. The protected folders (`.git`, `.claude`, `.codex`, `.vscode`, `.idea`, `.flint`, `protectedDirs`) still always ask, inside the scope or not.

### Answering a request

The session manager already decides every permission request of a chat (`Manager.route`). With a profile, the order is:

1. **Refused by the profile.** A request for a tool the profile leaves out (`tools`), or an edit outside the scope with `outside-scope: refuse`, is answered with the request's reject option at once, and a line in the chat says why ("refused: reviewer may not run commands", "refused: edit outside reviewer's scope: internal/api/**"). A request without a reject option (none of the drivers sends one) is shown to the user with that line rather than left waiting. Neither the user nor a grant can allow it from the chat; the definition says no.
2. **The reviewer policy** for a reviewer chat, which runs under `ReviewerProfile` (its own profile narrowed to `read`, `ApproveNone`, the review tools and the Flint tools that read; [unattended-runs.md](unattended-runs.md)): reads inside the folder and the review tools (Flint runs a hardened git for the reviewer) are allowed once, every command refused, everything else refused with a reason; with `workflows.reviewerAsks` everything asks. Then, as today, the orchestration grants and Flint's acting tools (always the user's).
3. **Auto-approval** with the effective policy: a request is answered by Flint only when the global policy answers it (`Policy.autoApproves`) **and** the profile's `auto-approve` lists its kind **and**, for an edit, every path is inside the scope. Everything else asks.

- **No standing grants.** A chat whose profile narrows approvals, has a scope or leaves tools out (`Profile.KeepsAsking`) is never offered "always allow": the manager takes the `allow_always` options out of each request and `Manager.Respond` refuses them. Claude Code's "Always allow" sends its own suggestion (`setMode acceptEdits`, `addDirectories`, a rule), after which its edits would no longer reach Flint; Codex's `acceptForSession` does the same for the session.
- **Sandbox grants.** A Codex request that widens its sandbox for the session (a file change with `grantRoot`, a permissions request with `fileSystem.write` or `network`) carries `ToolCall.Grants` (`edit`, `web`) and the granted roots as its paths, with the kind of an edit (or a fetch for network only). A profile without the tool refuses it, a scope checks the roots, and Flint answers it by itself only under "approve everything" and a profile that narrows no approval; the global policy alone answers it only under "approve everything", as before.

So the effective policy is the intersection of the global one and the profile, computed per request; it never grants what the global policy does not (`Profile.Narrow(global Policy)` is the one function that combines them, tested on every combination).

### Engines

A profile is applied twice: by the engine, which is the hard boundary where the engine has one, and by Flint's answers, which work on any engine but only for what the engine asks about.

| Profile | Claude Code | Codex |
|---|---|---|
| `tools` without `edit` | `--disallowedTools Edit Write MultiEdit NotebookEdit` | `sandbox: read-only` |
| `tools` without `commands` | `--disallowedTools Bash BashOutput KillShell` | approval `untrusted`, and Flint refuses every command approval. Codex still runs its own known read-only commands (`ls`, `cat`, `rg`…) without asking, as reads. |
| `tools` without `web` | `--disallowedTools WebFetch WebSearch` | Codex's request for more sandbox permissions that include the network is a fetch (`ToolFetch`), which Flint refuses. Codex's own web search stays: its configuration key has changed between versions, and `-c` with a wrong key would fail the start. |
| `auto-approve` set (or `none`), or a `scope` | `--permission-mode default` (Flint's own default already), so edits reach Flint as questions | approval `untrusted`: with `on-request` Codex edits inside its workspace without asking, so a scope could not be kept. The driver does not know the global policy, so any `auto-approve` key counts as narrower (`Profile.NarrowsApproval`). |
| `flint-tools` | Flint's MCP server lists and serves only those tools to the chat's token | the same |

- Flint passes these itself, after the user's extra arguments (`--disallowedTools` right after `-p`, each tool its own value, so Flint's next flag ends the variadic option); `--disallowedTools`, `--tools`, the approval policy and the sandbox are already reserved flags (`agent.CheckArgs`), so a user argument cannot undo them. Deny rules win over allow rules in Claude Code, so a tool left out stays out whatever the user's or a trusted project's Claude Code settings allow.
- A narrower Codex approval policy asks more often than Codex's default: with a scope, every command asks unless the global policy approves everything. The definition's comment and the guide say so.
- What Claude Code itself pre-approves (an `allow` rule in the user's or a trusted project's `.claude/settings.json`) never reaches Flint, so `auto-approve` and `scope` do not apply to it: as for the global policy today. `tools` does apply (deny wins).
- **Custom ACP agents** are not engines of a defined agent yet ([agent definitions](agent-definitions.md#not-in-version-1)). When they are, a profile maps only onto Flint's answers: ACP has no standard way to remove a tool, so a definition whose `tools` leaves something out will not start on an ACP engine (a problem at start, naming the tool), while `auto-approve`, `scope`, `flint-tools` and the limits work unchanged.

### Limits

- **Turns.** Before a turn starts, `promptChat` (the one path every prompt takes, after `usageGate`) counts the chat's turns: every `turn_end` of the chat, counted in memory before any other observer of the event runs (`App.agentEvent` → `usageChats.turnEnded`, so nothing the turn's end sets off can start a turn the limit should have refused; a turn that reported no usage, an error or a cancel, counts, and a turn counts before its usage is written), from the turns `usage.json` held when the chat was bound (`turnsBefore`), or the `turns` of its rows there when that is more (`usage.Store.Turns`), so the count survives a restart and a resume (a turn without usage before a restart is not remembered). At `max-turns` the message is refused: "paused: this chat reached reviewer's limit of 20 turns. Start a new chat with reviewer, or raise max-turns in its definition". There is no "Continue anyway": a new chat starts from 0.
- **Daily budget.** A new budget scope in `internal/usage`, `ScopeAgent`: the rows of today whose `agent` is the defined agent's name (the usage breakdown already records it), priced as the day budget is. It is checked where the usage budget is: before every turn (`usageGate`, through `agentGate`) and before a task's chat starts or leaves the queue (`budgetPause(task, agent)`, which reads the agent's profile from its file, `definedProfile`). An agent's own budget **always** pauses it, whatever `usage.pauseOverBudget` says (setting it is asking for the pause), and only that agent: others go on.
- The alert is an `Alert` with `scope: "agent"` and `key: "<day>/<agent>"`, fired once per threshold and pruned with the day's alerts; the budget warning above the chat (`BudgetWarning`) shows it ("reviewer's daily budget of $3.00 is spent ($3.04)") with **Continue anyway**, which adds an `Override` for that agent and day as for the day budget. The refusal reads "paused: reviewer's daily budget of $3.00 is spent ($3.04). Choose Continue anyway in the budget warning above the chat, or raise daily-usd in its definition".
- The global budgets still apply to the agent: its own budget is one more limit, never a replacement.
- **Workflows.** A step's chat refused by either limit is a hold, not a failure, as for the usage budget: `budgetText` in `internal/features/workflows/limits.go` also matches the two new refusals (`paused: <agent>'s daily budget … is spent`, `paused: this chat reached <agent>'s limit of N turns`), so the run is `paused` with a hold of kind `budget`, the step goes back to pending, and **Resume** (or `workflows.resumeAfterMinutes`) takes it again in a new chat. `workflows.fallbackAgent` does not take over a budget hold, as today. `TestUsageGateIsAWorkflowHold` is extended to both wordings, so a change to them fails a test. A schedule does not skip a run for an agent's budget (the feature host's `BudgetPause` knows no agent); the run's step holds instead (Not yet).

## How it is built

- **`agentdefs`.** `Definition` gets a `Profile` (`agentsession.Profile`), parsed by `Parse` with the rules above. `Same` compares profiles too, so an edited profile gets new drivers for the next conversation. The package comment and the definition doc no longer say a definition cannot add tools or permissions; they say it can only take them away.
- **`agentsession.Profile`** (new file `profile.go`, pure): the fields above, with the zero value meaning no narrowing (lists are nil for "all"; `ApproveNone` and `NoFlintTools` say "none"); `Narrow(Policy) Effective`, `Decide(tc ToolCall, cwd string, folders []string, global Policy) (Decision, reason)` (refuse, ask or auto), `InScope`, `MatchScope` and `CheckScopeGlob`. The summary pickers show is built in the frontend (`profileSummary`). `Manager.route` calls `Decide` for a session that has a profile. A session gets its profile from its driver: a defined agent's engine drivers carry it (`claude.Options.Profile`, `codex.Options.Profile`) and implement `Profiled`, so every chat on them has it whichever path started it, without the app putting it in the context. `Manager.open` keeps it with the session, puts it in the start context (`WithProfile`) for the MCP provider, and `SessionInfo.Profile` returns it to the UI.
- **Engines.** `claude.Options` and `codex.Options` get the profile's engine part (the disallowed tool names, the forced permission mode, approval policy and sandbox), set by `newDefinedAgent` per engine; `buildArgs` / `thread/start` add them among Flint's own flags.
- **Flint's MCP server.** `mcpserver.EndpointFor` issues a token with a tool filter (`grant.allow`, nil for all; `Endpoint` is `EndpointFor` without one); `tools/list` and `tools/call` see only the tools the filter allows, so an agent cannot call a tool it was not offered. `App.offerMCP` reads the profile from the start context (`ProfileFrom`) and passes its `flint-tools`; `flint-tools: none` offers no server at all.
- **App.** The usage record of a chat (`usageChat`) keeps `SessionInfo.Profile`; `usageGate` and `budgetPause` check the turn limit and the agent's budget (`agentGate`: `usageChats.turnCount`, and `Blocked` with `Limits.ForAgent`). Headless runs (review, commit message, inline edit) keep their own fixed read-only tools and are not limited by `max-turns`.
- **Where it applies.** Every chat of a defined agent: the chat menu, New Agent Task and Compare agents, a project item's delegate, `start_agent`, a workflow step, a reviewer chat. A profile belongs to the definition the chat started with; a resumed chat gets the profile of the definition as it is now (as its instructions).

## API and UI

- `AgentDefsAPI.List` returns each definition's `profile`; `SessionInfo.profile` carries the profile a chat runs with.
- `frontend/src/lib/agentDefs.ts` gets `profileSummary(profile)`, pure and tested: "read-only · no web · asks for everything · 20 turns · $3/day", "edit tools: internal/api/**, docs/api/** (commands not scoped) · 2M tokens/day"; "read-only" only without `edit` and `commands` ("no edit tools" with commands, which can change files too); empty for no profile.
- **Where the agent is picked** (the chat's `+` menu, New Agent Task and Compare agents, the default-agent and review-agent pickers): the summary under the description.
- **Chat header**: a chip with the summary for a chat with a profile, with the full profile as its tooltip (tools, auto-approve, scope, the limits).
- **Settings ▸ Agents ▸ Defined agents**: the summary in each row. A profile is edited in the file, as the rest of a definition.
- The budget warning shows the agent budget like the day and task budgets.
- `docs/FEATURES.md` (Defined agents) and `site/guides/ai-agents.md` (Defined agents: a "What an agent may do" section with the table above, the engine table and the examples) are updated with the implementation.

## Security

- **Only narrowing.** Every part of a profile intersects with what the user's settings allow: `auto-approve` with the global policy, `flint-tools` with the tools switched on, the budgets add to the global ones. No key can approve something the global policy asks about, offer a tool the user switched off, or lift a budget. A repository's definition (`.flint/agents`, loaded only in a trusted folder, as today) is under the same rule as a personal one, so a trusted repository can make its agents stricter but never freer than the user's own settings.
- **Fail closed.** A profile that cannot be parsed skips the definition. A request whose paths are unknown is outside the scope. A move is inside only when every path is.
- **No new way to grant.** Flint adds engine flags that only remove tools or tighten the approval policy and the sandbox; it never adds `--allowedTools`, a permission mode that asks less, or a wider sandbox. A user argument cannot undo them (reserved flags).
- **Not a sandbox.** A profile is a policy over what the engine asks Flint and over the tools the engine has. An agent with `commands` can still edit any file through a shell command its user approves; `scope` keeps the agent's edit tools in place, not the processes it runs. Confining the processes is OS sandboxing, a separate setting.
- A refusal is said in the chat, so the user sees why an agent could not do something; the reason names only the agent, the kind of tool and the scope.

## Tests

- `agentsession`: `Profile.Decide` table over kinds × global policies × profile settings × paths (inside, outside, protected, symlink out, additional folder, move with one path out, move targets, sandbox grants, `..` with either separator); `Narrow` never grants what the global policy does not (exhaustive over the boolean combinations); the scope matcher (`**`, `*`, names at any depth, refused globs).
- `Manager.route`: a refused request is answered with the reject option and an error line, before grants and before the reviewer path; a session without a profile behaves exactly as before (existing tests unchanged). A narrowed chat's requests carry no "always allow" and `Respond` refuses it.
- `agentdefs.Parse`: every key, every refusal, `none` alone, the whole definition skipped on a bad value; `Same` with profiles.
- Drivers: `buildArgs` puts the disallowed tools and the permission mode among Flint's flags, after the user's arguments; Codex's `thread/start` and `thread/resume` carry the narrowed approval policy and sandbox (fake server).
- `mcpserver`: a filtered token lists and calls only its tools; a call to another tool fails as an unknown tool.
- `usage`: `ScopeAgent` alerts, overrides and pruning; turns per chat across days and resumes.
- App: `usageGate` and `budgetPause` refuse with the two wordings; `TestUsageGateIsAWorkflowHold` holds a workflow step on both; an agent's budget pauses it with `pauseOverBudget` off and leaves other agents running.
- Frontend: `profileSummary` for each key and their combinations.

## Not yet

- **OS sandboxing per agent** (a `sandboxed` key, or confining only some roles): another change brings a global setting for confining agent processes (`internal/extensions/sandbox`); a per-agent switch can come after it.
- A schedule skipping a run while its agent's own budget is spent (the step holds the run instead), and switching off Codex's own web search for an agent without `web`.
- The machine an agent runs on, and profiles in the background session host (defined agents are not there yet).
- Scope across repositories (a role kept to some repositories of a [project](projects.md)), and a scope for reads.
- A limit on the steps inside one turn (Claude Code's `--max-turns`); Codex has none to map to.
- Weekly or per-task budgets per agent; a per-agent budget for headless runs.
- Overrides of a repository agent's profile in the user's settings (making a repository's agent stricter without editing its file).
- Profiles for the plain engines and custom agents (`claude`, `codex`, a custom ACP agent): a profile belongs to a defined agent; define one to get one.
- An editor for profiles in Settings; a profile is edited in its file.
