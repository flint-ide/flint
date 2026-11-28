# Ask the agent from every failure: database, HTTP, debugger, run exits

Status: implemented. Where the code and this text disagree, fix one of them in the same pull request.

## Problem

[Principle 4](../PRINCIPLES.md#4-ai-first) says every failure is one step from the agent, with the context gathered, redacted and put in the chat draft for the user to review. The [October audit](../audits/2026-10-principles.md#4-ai-first--35) found two gaps:

1. **Missing hand-offs.** LSP problems, terminal output, failed tests, CI, review threads and merge conflicts go through `askAgent` (`frontend/src/lib/askAgent.ts`). A SQL error, a failed HTTP request, a debugger stopped on a panic and a run configuration that exits non-zero do not. `store/run.ts` only has *Fix with agent* for failed **tests**: a run configuration's exit, and a test run that fails before any test reports (a compile error), have nothing.
2. **Redaction is not applied in one place.** CI, review threads, merge conflicts and the Kubernetes diagnosis are redacted in Go before they reach the frontend; terminal output, test output and LSP snippets go into the draft as they are. The frontend has no redaction of its own.

This increment closes both: one redaction step inside `askAgent` that every hand-off passes through, and an **Ask agent** / **Fix with agent** action in the four panels.

## What the user sees

| Panel | When the action shows | Label | What goes into the draft |
|---|---|---|---|
| Run tab of a configuration | The process ended with a non-zero code, a signal it was not stopped with, or failed to start | **Fix with agent** | Configuration name and type, the command line, working directory, the names (not values) of its environment variables, how it ended, the last 80 lines of output |
| Tests tab | The run failed but no test failed (build error, panic in `TestMain`, the runner crashed) | **Fix with agent** (the same button as for failed tests; it picks the run-exit prompt when there are no failed tests) | As above, with the test request (package or file, test names) as the command |
| SQL console | The last run or EXPLAIN ended with an error (including "cannot connect") | **Ask agent** under the error | The driver, database name and whether the connection is read-only; the statement; the error; up to 100 table names of that database, the ones the statement names first |
| HTTP response tab | The send failed (network, TLS, timeout, a request Flint could not prepare) or the response status is ≥ 400 | **Ask agent** in the response toolbar | The request as written in the `.http` file (variables unresolved), with sensitive header values redacted; the environment's name; status line, response headers (sensitive ones redacted) and the first 60 lines / 4 KiB of the body, or the error |
| Debug tab | Paused | **Fix with agent** when stopped on an exception or panic, **Ask agent** on any other pause (breakpoint, step) | Stop reason, the adapter's text and, for an exception, its description (Delve: the panic message); the top 10 frames as `function (path:line)`; the top-level locals and arguments of the frame shown (at most 40, each value cut at 120 characters); the frame's file and line as an attachment |

Every one behaves like the existing hand-offs:

- The same button style as the tests tab's *Fix with agent* (`Button variant="plain" size="sm"` in a toolbar, `variant="ghost"` where the panel's other actions are ghost) and the title `"… (⌥-click sends right away)"` built with `modifierName('Alt')`.
- Click puts the text in the draft of the folder's active or most recent chat (or a new chat with the preferred agent) and focuses it; ⌥-click sends at once (a busy agent keeps it in the draft). This is `askAgent({ send: e.altKey })`, unchanged.
- One command-palette entry per action, in the *Agent* category, with a `when` and **no default key** (like `test.fixWithAgent`); the user can bind one in Settings ▸ Keybindings:
  - `run.fixExitWithAgent` "Fix Failed Run with Agent": the active run tab, else the last run session (`lastKey`).
  - `database.askAgent` "Ask Agent about Query Error": the active SQL console (`activeSqlConsole()`, which gets an `askAgent` action).
  - `http.askAgent` "Ask Agent about HTTP Failure": the active `.http` file or response tab.
  - `debug.askAgent` "Ask Agent about Debugger Stop": the paused debug session.
- The prompt says what to do and asks the agent to investigate read-only first; the SQL prompt adds "Do not run statements that change data or schema without asking me", the HTTP one "Do not send requests that change data without asking me" (principle 4: changes to live systems need an explicit request).

## How it is built

### One redaction step in `askAgent`

`askAgent` gains one step before it touches the draft: it sends the prompt and the texts of its attachments to Go and uses what comes back.

```go
// api_agent_session.go
// ChatContext is text on its way into a chat draft (askAgent).
type ChatContext struct {
	Prompt      string               `json:"prompt"`
	Attachments []ChatContextSnippet `json:"attachments"`
}
type ChatContextSnippet struct {
	Path string `json:"path"`
	Text string `json:"text"` // "" for a whole-file or line-range attachment
}

// RedactContext redacts what askAgent is about to put in a draft.
func (a *AgentChatAPI) RedactContext(in ChatContext) ChatContext
```

- `Prompt` and every `Text` go through `redact.String` (credentials by shape and by key name, home directory → `~`). Paths (`Path`, and the attachment's own path and lines) are not changed: the agent needs them.
- A snippet of a file `redact.SecretFile` recognises (`.env`, keys, kubeconfig…) comes back with `Text: ""`, and askAgent attaches the path alone; whether the agent may then read the file is its own permission rules' business, as for any path.
- `GitAPI.RedactForAgent` (merge conflicts) keeps its shape but calls the same helper, `redact.ForAgent(path, text) (string, bool)` in `internal/redact`, so there is one rule.
- **Fail closed:** if the call fails, askAgent shows an error toast and puts nothing in the draft.
- Text that was already redacted in Go (CI report, review draft) is redacted again; `redact.String` must be idempotent (`String(String(x)) == String(x)`), which the tests pin.
- Only what askAgent adds is redacted, never what the user typed in the draft.
- The frontend part is pure and tested: `lib/agentRedact.ts` turns `{prompt, attachments}` into a `ChatContext` and merges the answer back (`toChatContext`, `fromChatContext`), the same pattern as `mergeConflicts.ts`'s `redactionInput` / `applyRedaction`.

With this, terminal output, test output and LSP snippets are redacted too, which is the audit's "redact every agent-bound context in one place". The commit-message diff and conflict resolution in a terminal do not go through askAgent and stay as they are (see *Not yet*).

### Prompt builders (`frontend/src/lib/failurePrompts.ts`)

Plain data in, plain Markdown out, like `agentPrompt.ts` (whose `fenced`, `relativePath` and `codeFence` they reuse). Bounds are exported constants, the same choice as `MAX_TEST_OUTPUT_LINES` for failed tests: they keep the draft readable, and the agent can always read more itself (rerun, read the file, use Flint's MCP tools).

```ts
export const RUN_OUTPUT_LINES = 80        // lines from the end of a run's output
export const MAX_LINE_CHARS = 500         // one output or body line
export const SQL_MAX_TABLES = 100
export const HTTP_BODY_LINES = 60         // the Go side's bound, for the docs and tests
export const DEBUG_FRAMES = 10
export const DEBUG_VARIABLES = 40
export const DEBUG_VALUE_CHARS = 120

export function runExitPrompt(r: RunExitInfo, root: string): string
export function sqlErrorPrompt(q: SqlErrorInfo): string
export function debugStopPrompt(d: DebugStopInfo, root: string): string
export function outputLines(text: string): string[]                // ANSI/OSC stripped, \r progress collapsed
export function outputTail(text: string, lines: number): string   // the last lines of outputLines, each cut
export function describeRunCommand(c: RunCommandConfig): string     // "go run -race ./cmd/app --port 8080"
```

- `RunExitInfo`: `{ title, kind, command, cwd, envNames, exit: RunExit, output }`. `exit` becomes "exited with code 2", "killed by SIGSEGV" or "failed to start: <error>". Environment **values** are never read into the prompt, only the names. Prompt: *"`<title>` failed (exited with code 2). Find out why and fix it:"* followed by the command block and the output tail (`(last 80 lines)` when cut).
- `SqlErrorInfo`: `{ driver, database, readOnly, sql, error, tables: {schema, name}[] }`. There is no field for host, port, user, password or connection name, so the builder cannot leak them; the type is the guarantee and a test pins it. Tables named in the statement (case-insensitive identifier match, with or without schema) come first, then the rest in order, cut at `SQL_MAX_TABLES` with "…and N more". The tables come from the console's schema cache (`useDatabase().schemas` for the connection and database), loading them if needed; a failure to load leaves the list out rather than blocking the hand-off.
- `DebugStopInfo`: `{ reason, text, exception?: {id, description}, frames, frame?, variables }` (`frame` is the one the variables belong to). Frames with a source show `name (rel/path.go:42)`, the others `name`. A variable is `name = value  (type)`, the value cut at `DEBUG_VALUE_CHARS` with `…` (the name is followed by ` = ` directly, so redaction's secret-name rule applies: `password = "…"` is redacted, `password string = …` would not be); children are not expanded. The attachment is the shown frame's file with `startLine`/`endLine` at its line (no text: the agent reads the file).

### Run exits (`store/run.ts`)

- Each session keeps a bounded tail of its decoded output: `writeConsole` already sees every chunk; a `TextDecoder` per run (streaming) appends to a string capped at the last 64 KiB (a private map like `backlog`, not store state, cleared when the run is replaced or the tab closed). `outputTail` makes the lines from it at hand-off time.
- `fixRunExitWithAgent(key, send)` builds `RunExitInfo` from the session (`config` and `root` for a configuration, `request` for tests) and calls askAgent with `root`.
- `canFixRunExit(session)`: not running, `exit` set, not `stopped`, and `code !== 0 || signal || error`. For the tests tab it is offered only when `failedTests()` is empty; with failures the existing failed-tests prompt is the better one.
- `RunView` shows the button for both kinds; `fixFailedTestsWithAgent` stays as it is.

### SQL console (`features/database`)

- `RunState` remembers the driver and read-only flag of the connection the run went to (it already keeps `connId` and `database`).
- `ResultArea` shows **Ask agent** below the error text; the console's `registerSqlConsole` actions gain `askAgent(send)` for the palette command.
- `features/database/lib/` is not used for the builder: it lives in `lib/failurePrompts.ts` with the others so the four share bounds and tests. The database feature module adds the button, the command (registered with its other commands in `features/database/commands.ts`) and `store/sqlAgent.ts`, which resolves the default database and gathers the table names from the schema cache (waiting at most 3 s for a load).

### HTTP client (`internal/httpfile`, `api_http.go`, `store/httpClient.ts`)

The request as written and the response headers are best read in Go, which parses `.http` files and knows which header names carry credentials. The resolved request (with the environment's secrets substituted) is deliberately **not** used.

```go
// internal/httpfile/agent.go
// AgentReport describes a failed exchange for an agent: the request as written
// (variables unresolved), the environment's name, and the response or the error,
// bounded, with credential headers redacted. Not yet redacted by shape: askAgent does that.
func AgentReport(req *Request, env string, resp *Response, errText string) string // req nil: no longer in the file

// api_http.go
// AgentReport parses the request at target.Line and adds the kept response id (or errText).
func (h *HTTPAPI) AgentReport(target httpfile.Target, responseID, errText string) (string, error)
```

- Header values are replaced by `[redacted]` when the name is `Authorization`, `Proxy-Authorization`, `Cookie`, `Set-Cookie` or contains `token`, `secret`, `password`, `api-key`/`apikey`, `session` or `auth` (case-insensitive), **unless** the whole value is one or more `{{variable}}` references, which tell the agent which variable is involved without its value (`Authorization: Bearer {{token}}` stays). Before such references, only a known scheme name is kept (`Bearer`, `Basic`, `Token`, `Digest`, case-insensitive); any other first word may be part of the credential (`X-Api-Key: live_abc {{suffix}}` becomes `[redacted]`).
- Request body: the inline body, first 40 lines / 2 KiB; a `< file` body is named, not read.
- Response: status line, final URL, headers as above, the display body's first `HTTP_BODY_LINES` lines / 4 KiB with "(N more bytes)".
- The response tab remembers the text and line of the request it sent (`HttpView.sent`). The report reads the editor's current text when the file is open (else the sent text); if the request at that line no longer has the response's `Key`, it is looked up by its key, and when it is gone the report says so and gives the response alone with the method and URL.

### Debugger (`internal/dap`, `api_debug.go`, `store/debug.ts`)

- `dap.Session.ExceptionInfo(ctx, threadID) (ExceptionInfo, error)` sends the DAP `exceptionInfo` request (Delve supports it): `{exceptionId, description, breakMode}`. `DebugAPI.ExceptionInfo(id, threadID)` binds it; the description is cut at 4 KiB in Go. An adapter that does not support it returns an error and the prompt goes without it.
- `askAgentAboutStop(send)` in `store/debug.ts`: takes `stopReason`, `stopText`, `frames`; for `reason === 'exception'` fetches the exception info; takes the variables of the shown frame's non-expensive scopes, loading them with the existing `Scopes`/`Variables` calls when the panel has not; builds `DebugStopInfo`. It never evaluates expressions, so asking cannot change program state.
- `DebugView` shows the button in the toolbar while paused.

### Documentation

- `docs/FEATURES.md`: the AI agents "Send to agent" bullet lists every askAgent caller and says that everything is redacted in one place; each panel's section (Run, Database, HTTP client, Debugger) gets its action and what it sends.
- `site/guides/run-debug-test.md`, `databases.md`, `http-client.md`, `ai-agents.md`: the action, the ⌥-click, and what is (not) sent.
- `docs/ARCHITECTURE.md`: the askAgent bullet names `AgentChatAPI.RedactContext`.
- Docker lives in the extensions repository and is not part of this change; the docs do not promise it.

## Security

- **Nothing reaches a provider unseen.** Every action fills the draft; only ⌥-click sends, as today, and that is the user's explicit choice on a text built from what they see in the panel.
- **One redaction path, fail closed.** `askAgent` cannot put text in a draft without `RedactContext`'s answer. Callers do not redact for themselves on the frontend (there is no frontend redactor to drift from Go's).
- **Credentials kept out by construction, not only by pattern:**
  - SQL: the prompt type has no connection-string, host, user or password field; the connection's name is left out too (users name connections after environments and customers).
  - HTTP: the request is the unresolved template; credential headers are redacted by name before shape-based redaction; `< file` bodies are not read.
  - Run: environment values are never included; output goes through redaction.
  - Debugger: variable values are cut short and redacted; no expression is evaluated.
- **Bounded:** every part has a line, byte or count limit (above), so a huge body, a chatty process or a deep stack cannot fill the draft or the model's context.
- **URLs as sent:** the error text (Go's `*url.Error` quotes the resolved URL), the response's URL and the final URL after redirects had the environment's values filled in. `httpfile.agentURLs` replaces the user info of every URL in them with `[credentials]` and every query and fragment value with `[redacted]` (names stay: `?key=[redacted]&X-Amz-Signature=[redacted]`).
- **Request text unavailable:** when the `.http` file is not open and nothing was sent from it, `HTTPAPI.AgentReport` reads the saved `.http`/`.rest` file (at most 4 MB); when that fails, the report says the request's text is unavailable rather than that it was edited.
- **Cut before redaction:** prompts are bounded in the frontend and redacted in Go afterwards, so `internal/redact` also matches a secret whose end was cut: `scheme://user:pass…` cut before the `@`, and a quoted value of a secret-named key whose closing quote was cut (it ends at the line's end). SQL `PASSWORD '…'` (CREATE/ALTER USER/ROLE) and MySQL `IDENTIFIED [WITH plugin] BY '…'` are redacted by shape.
- **Built prompts checked by the Go redaction:** `failurePrompts.redact.test.ts` writes the prompts the builders produce, with secrets in them, to `internal/redact/testdata/agent_prompts.json` (and fails when the file is stale); `TestBuiltPromptsRedacted` runs each through `redact.String` and fails when a secret survives.
- **Secret files:** a snippet of a file `redact.SecretFile` recognises loses its text in every hand-off, not only in merge conflicts.
- Restricted Mode is unchanged: the actions only fill a draft, and chats already refuse to start in untrusted folders where they must.

## Tests

- Go, table tests:
  - `internal/redact`: `ForAgent` (secret file → empty and flagged; ordinary file → redacted); idempotency over the existing cases (`String(String(x)) == String(x)`), including labels such as `[github token]` and `Bearer [redacted]`.
  - `api_agent_session` `RedactContext`: prompt and snippet texts redacted, paths unchanged, secret-file snippet emptied; `api_merge_test` still passes through the shared helper.
  - `internal/httpfile` `AgentReport`: each sensitive header name redacted, `{{var}}` values kept, mixed `Bearer abc{{x}}` redacted; `Set-Cookie` in the response; body cut by lines and bytes; `< file` body named not read; error-only report; URL credentials and `?access_token=` removed; the response-key mismatch case.
  - `internal/dap`: `ExceptionInfo` against the fake adapter used by `conn_test.go`, and the not-supported error.
- Frontend, `node:test` (`lib/failurePrompts.test.ts`, `lib/agentRedact.test.ts`):
  - `outputTail`: ANSI and OSC sequences stripped, `\r` progress lines collapsed to their last state, `\r\n` normalised, line count and line length bounds, the "(last N lines)" note only when cut.
  - `runExitPrompt`: code / signal / failed-to-start wording; env names without values; `describeRunCommand` for each run type, with `before`.
  - `sqlErrorPrompt`: referenced tables first, the cap and "…and N more", fences around SQL containing backticks; a structural test that the input type's keys are exactly the allowed ones.
  - `debugStopPrompt`: frames bounded, paths relative to the root, frames without source, values cut, exception description included only when present.
  - `toChatContext` / `fromChatContext`: order kept, emptied snippet becomes a path-only attachment, a mismatched answer (wrong length) is refused.
- `make test` (Go tests under `internal/`, frontend type check and tests) and `go test .` for the root package's API tests pass; no new dependency on either side.

## Not yet

- **Settings for the bounds.** They are constants for now, like the failed-tests bounds; a `agentContext` settings group (output lines, body bytes, frames, variables) can follow if users ask, with these values as defaults.
- **The command line.** Principle 4 asks for every panel action in the `flint` command. These actions fill the chat draft the user reviews in the window, which has no command-line equivalent, and the `flint` command has no run-configuration, HTTP, SQL or debugger commands yet to attach them to; agents already reach the same failures through Flint's MCP tools (`run_configuration`, `send_http_request`, `run_sql_query`, terminal and run output). This is a stated exception, revisited when the headless CLI (another branch) adds those commands.
- **Commit messages and conflict resolution in a terminal** still bypass askAgent (audit §4, third recommendation); they need their own change (a preview of the diff before it is sent).
- **Schema details for SQL** (columns, types, indexes of the referenced tables): table names only; the agent can read the rest with the database tools.
- **Resolved HTTP requests**: the agent sees the template and the environment's name, never the substituted values.
- **Expanded debugger variables**, other threads' stacks, and debuggers other than Delve beyond what the DAP requests above give.
- **Fix with agent from the run alert** (the desktop notification of a failed run) and from the status bar.
- **Docker containers that exited**: in the Docker extension's repository, not here.
- **Exited agent tasks and PR review threads** already have *Ask agent* and are unchanged.
