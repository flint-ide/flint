# Remote workspaces, stage (c): language servers and debugging on the remote

Status: stage (c) implemented. This document is the contract for stage (c). Where the code and this text disagree, fix one of them in the same pull request, and mark differences found while building as **as built**.

Stage (a) ([remote-workspaces.md](remote-workspaces.md)) built the channel: the stdio bridge that ssh starts, the token, remote protocol 1 (`internal/remoteproto`), the daemon's session (`internal/remotesession`), the desktop's `remote.DaemonLink` and the remote workspace tab. Stage (b) ([remote-workspaces-files.md](remote-workspaces-files.md)) added the folder's files, search and git, and made remote documents their own kind of tab (`flint-remote://…`) that no local feature acts on. Stage (c) adds language servers and debugging for those documents. The language server or debug adapter runs **on the remote, in the session's folder**, started by the daemon. The desktop shows the results in Flint's existing editor and debugger UI.

The threat model of (a) and (b) holds unchanged:
- **A hostile remote must not be able to attack the desktop.** This includes a hostile language server or debug adapter on the remote, and a daemon that lies.
- **The desktop must not reach outside the session's folders** on the remote.
- **The remote's trust decides.** Nothing of the desktop decides for the remote: no desktop setting, trust or server choice is sent.

## Problem

A remote file tab is a plain editor. It has no completion, no hover, no go to definition and no diagnostics. Formatting has to be done by hand. To step through a failing program, the user still needs an ssh session and a terminal debugger on the machine. Remote development is not usable for real work until reading and debugging the code there works as well as it does locally.

## What the user sees

1. **Language features in a remote file tab.** When the remote serves a language for the file, the tab gets these features, with the same keys, menus and look as a local file:
   - completion (as you type and with `⌃Space`);
   - hover;
   - **Go to Definition** (`⌘B`, ⌘-click) and **Find References** (`⌥F7`);
   - diagnostics: squiggles, the lint gutter and the tooltip;
   - **Format Document** (`⌥⌘L`, and format on save when `formatOnSave` is on).

   A definition or reference in another file of the folder opens that file as a remote file tab at the right line. A target outside the folder is not opened. When every result was outside the folder, the editor says "The definition is outside <folder> on <machine>, which a remote workspace does not open". This covers the standard library, the module cache and `site-packages`.
2. **The language server runs on the machine.** It is the server the machine's own Flint would use for that folder:
   - built-in servers come from the remote's `languageServers` setting or its `PATH`;
   - custom servers come from the remote's `customLanguageServers`;
   - other servers come from the extensions installed and enabled on the remote.

   The desktop's settings, extensions and installed servers play no part. The status bar's language item for a remote tab reads "<Language> on <machine>: ready", "starting…", "not installed on <machine>: <the remote's install hint>" or "Restricted Mode on <machine>: <the remote's reason>".
3. **Restricted Mode on the machine is respected, with the machine's own reasons.** A server that runs the folder's code does not start in a folder that is untrusted on the machine. That covers Python's and Rust's built-in servers and every custom or extension server. The status item shows the remote's sentence, prefixed by "On <machine>:". gopls and the TypeScript server run in an untrusted folder, as they do locally.
4. **Debugging a remote run configuration.** The Remote panel gets a **Run and Debug** section. It lists the folder's run configurations as the machine reads them: `.flint/run.json` and the detected ones, each with its type. The configurations that can be debugged (Go with Delve, Python with debugpy, npm and node with js-debug, by `runconfig.DebugTargetOf`) have a **Debug** button. A configuration that cannot be debugged shows the reason.
   - **Debug** starts the debug adapter on the machine, in the folder, with the remote's `debug.*` settings and interpreters.
   - Flint's **Debug** tab opens as for a local session, titled "Debug <name> on <machine>". It has the console, threads, the stack, variables, evaluate, Continue, Step Over, Into, Out, Pause, Stop and Restart.
   - The console's first line names the machine: "Starting <name> on <machine> with debugpy…". The output shown is the program's output on the machine.
5. **Breakpoints in remote files.** Remote file tabs of `.go`, `.py` and the JavaScript and TypeScript file types get the breakpoint gutter and `⌘F8`, as local files of those types do.
   - Breakpoints are kept by the file's `flint-remote://` address and saved with the session like local ones.
   - A remote debug session gets only the breakpoints of its own machine and folder. A local session never gets a remote breakpoint.
   - When the program stops, the stop line shows in the remote file tab, which opens if needed. A frame outside the folder (the runtime, a library) shows its name and line and opens nothing.
6. **The trust check comes first for debugging.** Every remote debug start needs the folder to be trusted on the machine, Go included. Debugging runs the folder's code, as a run does, and stage (a) already refuses runs in Restricted Mode. The refusal is the remote's sentence: "On <machine>: Debugging <name> is off in Restricted Mode, because debugpy runs this folder's code…".
7. **Nothing runs on this computer for a remote document.** No local language server, debug adapter, interpreter, terminal or run configuration starts for a remote file or a remote debug session. A debug adapter's `runInTerminal` request is refused on the machine, as it is locally: Flint runs the program itself with the adapter's internal console. The desktop has no handler for it at all.
8. **A dropped connection.**
   - The language features of remote tabs pause: requests fail quietly and diagnostics stay as they were, dimmed.
   - After the reconnect the tabs open their documents again on the machine with their current text.
   - A remote debug session ends: when the session's connection closes, the daemon stops the adapter and the program. The Debug tab reads "Ended: the connection to <machine> dropped, so Flint stopped the program there". Nothing keeps running unattended on the machine.
9. **An older daemon.** A daemon that does not list the stage (c) methods still serves everything else. Remote file tabs then have no language features. The status item and the Run and Debug section say "Flint on <machine> is too old for language servers and debugging: update it", with the install steps.

## Decisions

- **The daemon is the LSP and DAP client. The wire carries Flint's own typed messages, not raw LSP or DAP.** The daemon drives the language server and the debug adapter with the code that drives them locally: `internal/lsp`'s `Manager` and `internal/dap`'s `Manager`, `Session` and adapters. It relays to the desktop only the typed, decoded results that the local bindings already return (`lsp.CompletionList`, `lsp.Location`, `dap.StackFrame` and the like), translated and bounded. Why not tunnel raw protocol bytes:
  - **Security.** A raw tunnel would hand the desktop whatever a hostile server writes: any URI in any field, any method, unbounded nesting. Validating it would mean writing a second, complete LSP and DAP parser on the desktop. With typed results, only the fields Flint uses cross the wire, and every path is in one known place.
  - **One place for every rule.** Trust, server choice, crash restarts, `workspace/configuration` answers, js-debug's child sessions, debugpy's install hint, `runInTerminal`'s refusal and `$/cancelRequest` are already solved in `internal/lsp` and `internal/dap`. A tunnel would need them again on the desktop, which would then decide for the remote.
  - **Simplicity (principle 2).** The desktop's editor and debugger already consume exactly these types.

  This is still a relay in the sense of the task: requests, cancellation and events go both ways over the one session, multiplexed by JSON-RPC ids, with bounds. The cost is that a feature the local bindings have and this stage does not relay (rename, code actions) needs its own method. That is the scoping this stage wants anyway.
- **New methods within protocol 1.** As stage (b) did, stage (c) adds JSON-RPC methods (`lsp.*`, `run.configs`, `dap.*`) and notifications, and lists them in hello's `methods`. `remoteproto.Protocol` stays 1. The desktop offers language features only when every `lsp.*` method is listed (`HasLanguages()`), and debugging only when every `dap.*` method and `run.configs` are listed (`HasDebug()`).
- **Per-session servers and adapters.** Each remote session gets its own `lsp.Manager` and its own `dap.Manager`. They do not touch the daemon's own `a.lsp` (its agents' diagnostics) or each other's. Closing the session shuts both down: servers and adapters are killed with their process groups, as `Manager.Shutdown` and `CloseAll` do. Two sessions on the same folder run two servers. That costs memory and buys isolation and a clear lifetime. There are at most 4 sessions.
- **Paths: relative on the wire, absolute only on the daemon.** Every method takes `{folder, path}` as in stage (b), with `remoteproto.CheckPath`. The daemon joins it to the folder for the server, so the server sees `file:///<folder>/<path>`. Every path that comes back from a server or adapter goes through one function, `remotecode.Rel(folder, abs)` ([Path translation](#path-translation)). It returns a relative path inside the folder, or nothing, and nothing means the entry is dropped (a location) or its path is cleared (a stack frame). The desktop checks every returned path with `CheckPath` again and builds the `flint-remote://` address itself, from the machine and folder of the request. A path from the remote can never name a file on the desktop: it only ever travels back to the same daemon inside the URI scheme.
- **The remote's settings decide which server and adapter run.** The desktop sends no command, setting, server name or adapter name. The daemon uses its own `settings.json` (`languageServers`, `customLanguageServers`, `debug.python`, `debug.jsDebug`, `debug.node`), its own extension registry and its own `PATH`. A debug start names a run configuration by its id. The daemon reads the configuration from its own `.flint/run.json` or detection. The desktop never sends a configuration, a command or a launch request.
- **The remote's trust decides, through the same functions as locally.**
  - The session's `lsp.Manager` gets `Trusted: a.runTrusted`, the function the daemon's own manager uses. So a built-in server with a trust reason, and every custom and extension server, starts only in a folder trusted on the remote.
  - Debug starts go through `a.debugTrusted` for every adapter, Delve included, before anything is looked up or started. That is stricter than local Go debugging, for the reason in [What the user sees](#what-the-user-sees) (6).
  - Trust is read on every start.
- **Debugging starts only from a run configuration in this stage.** Debug File, the test gutter's ⇧-click, Debug Tests in File, extension debuggers and attaching are [Not yet](#not-yet). A run configuration is the one start that names everything on the remote's side and already passes `DebugTargetOf`. Plain **Run** (without a debugger) is also not yet: it needs a remote run console, which is a separate process-output relay.
- **Not relayed in this stage:**
  - rename and prepare rename, code actions and organize imports, signature help, document and workspace symbols, implementation and type definition;
  - server-initiated `workspace/applyEdit`, which the session's manager refuses (`OnApplyEdit` is nil);
  - `window/showDocument`;
  - diagnostics of files that are not open in the session.

  Each of these is a separate method with its own checks. Several of them write to files across the folder, which needs stage (b)'s conflict handling for every file touched.
- **No new settings and no new stored files.** The limits are security constants in `remoteproto`. Breakpoints already live in the session snapshot, and remote ones are stored under their `flint-remote://` key. Nothing is written on the remote except what a server or the debugged program writes itself.
- **No new dependency.**

## Protocol additions (remote protocol 1)

`internal/remoteproto/code.go` holds the method names, the types, the limits and the checked decoders. `remoteproto.CodeMethods` is the stage (c) list. A daemon serves these methods only after hello, and only when it has a `Code` service. A daemon that does not serve them lists none, and anything else is "method not found", as before.

**Language servers** (desktop → daemon requests):

| Method | Params | Result |
|---|---|---|
| `lsp.open` | `{folder, path, text}` | `{served, status}`. `served` is false when the remote has no language server for the file; then the desktop sends nothing more for it. |
| `lsp.change` | `{folder, path, text}` | `{}`. The full text, as locally. |
| `lsp.saved` | `{folder, path}` | `{}` |
| `lsp.close` | `{folder, path}` | `{}` |
| `lsp.completion` | `{folder, path, line, character}` | `{incomplete, items}` |
| `lsp.hover` | same | `{text}` |
| `lsp.definition` | same | `{locations: [{path, range, preview}], outside}` |
| `lsp.references` | same | `{locations, outside, truncated}` |
| `lsp.format` | `{folder, path, tabSize, insertSpaces}` | `{edits: [{range, newText}]}` |

`outside` counts the results dropped because they were not in the folder.

**Language server notifications** (daemon → desktop):

| Notification | Params |
|---|---|
| `lsp.diagnostics` | `{folder, path, diagnostics: [{range, severity, message, source}]}`. Sent only for a document open in this session. |
| `lsp.status` | `{folder, language, state, message}`. `state` is from `lsp.State*`. |

**Debugging** (desktop → daemon requests):

| Method | Params | Result |
|---|---|---|
| `run.configs` | `{folder}` | `{configs: [{id, name, type, detected, debug, why}], error}`. `debug` is `dlv`, `debugpy`, `js-debug` or empty. `why` says why a configuration can't be debugged. |
| `dap.start` | `{folder, session, config, breakpoints: {<path>: [{line}]}}` | `{adapter}`. It returns once the program runs. `session` is an id the desktop chose. |
| `dap.stop` | `{session}` | `{}` |
| `dap.setBreakpoints` | `{session, path, breakpoints: [{line}]}` | `{breakpoints: [{id, verified, line, message}]}` |
| `dap.step` | `{session, action, thread}` | `{}`. `action` is `continue`, `next`, `stepIn`, `stepOut` or `pause`. |
| `dap.threads` | `{session}` | `{threads}` |
| `dap.stack` | `{session, thread}` | `{frames: [{id, name, path, line, column}]}`. `path` is relative, or empty for a frame outside the folder. |
| `dap.scopes` | `{session, frame}` | `{scopes}` |
| `dap.variables` | `{session, ref}` | `{variables, truncated}` |
| `dap.evaluate` | `{session, expression, frame}` | `{result, type, variablesReference}` |
| `dap.exceptionInfo` | `{session, thread}` | `{exceptionId, description, breakMode}` |

**Debug events** (daemon → desktop): `dap.event` is `{session, seq, name, body}`. The daemon rebuilds each body from typed fields and drops every other field and event:
- `stopped`: `{reason, threadId, allThreadsStopped, text}`;
- `continued`: `{threadId, allThreadsContinued}`;
- `output`: `{category, output}`, where `category` is `console`, `stdout`, `stderr` or `important`. Telemetry is dropped;
- `breakpoint`: `{reason, breakpoint: {id, verified, line, message}}`;
- `exited`: `{exitCode}`;
- `terminated`: `{}`;
- `ended`: `{reason}`, the daemon's own last event for the session.

**Errors** use stage (b)'s codes and one new code:
- `CodeRefused`: outside the folder, Restricted Mode (with the remote's sentence in `data.reason`), an unknown configuration or session, or one that cannot be debugged.
- `CodeTooLarge`: a document over `MaxEdit`.
- `CodeBusy` (new, -32013): a per-session limit or the rate limit was hit. The desktop drops a busy completion or hover quietly, and shows a busy start as "Flint on <machine> is busy: try again".

The remote's sentence is shown cleaned (`cli.Clean`) and bounded (`MaxMessageText`), after "On <machine>:".

### Limits

These are constants in `remoteproto`, beside those of (a) and (b). All of them protect one side from the other.

| Constant | Value | What it bounds |
|---|---|---|
| `MaxEdit` (stage b) | 512 KiB | a document's text in `lsp.open` and `lsp.change`. A larger file has no language features: "too large for a remote language server". |
| `MaxCodeDocs` | 32 | open documents per session. `lsp.open` past it is `CodeBusy`, and the editor says so in the status item. |
| `MaxCodeServers` | 4 | language servers (folder and language pairs) per session |
| `ServerIdle` | 30 s | how long a server with no open document is kept before it is stopped |
| `MaxDebugSessions` | 1 | debug sessions per remote session. A second `dap.start` stops the first, as the local UI does. |
| `CodeRate` | 40 requests per second, burst 40 | `lsp.*`, `run.configs` and `dap.*` requests per session (token bucket). Past it: `CodeBusy`. |
| `MaxCompletionItems` | 1,000 | items per completion. Past it the list is cut and `incomplete` is set. |
| `MaxLocations` | 1,000 | locations of a definition or references; past it, `truncated` |
| `MaxDiagnostics` | 1,000 | diagnostics per document; past it they are cut |
| `MaxEdits` | 10,000 edits, and `MaxEdit` bytes of new text | a formatting answer; past either, `CodeTooLarge` |
| `MaxHover` | 64 KiB | hover text, cut at a UTF-8 boundary |
| `MaxCodeText` | 4 KiB per string, 16 KiB for completion documentation | labels, details, messages, previews, variable values, frame names. Each is cut. |
| `MaxFrames` | 200 | frames of one stack |
| `MaxVariables` | 1,000 | variables of one request; past it, `truncated` |
| `MaxExpression` | 4 KiB | an `evaluate` expression |
| `MaxBreakpointFiles` | 1,000 files with 1,000 lines each | the breakpoints of `dap.start` and `dap.setBreakpoints` |
| `DiagnosticsEvery` | 200 ms | `lsp.diagnostics` per document, merged (the latest wins) |
| `MaxOutputRate` | 1 MiB per second, in chunks of at most 64 KiB | debug output per session. Past it the output is dropped, with one "[Flint: output cut on <machine>, more than 1 MiB/s]" line per second. |
| `MaxDebugEvents` | 200 per second | other `dap.event`s per session. Past it they are dropped and the session is stopped with "the debug adapter on <machine> sent too many events". |
| `CodeWait` | 15 s; 60 s for references | each request. This matches `lspTimeout` and `lspWorkspaceTimeout` locally. |
| `DebugStartWait` | 10 minutes | `dap.start`, which covers the configuration's `before` step and Delve's build (`beforeTimeout`) |

Stage (a)'s limits still apply: 1 MiB per message, 4 requests in flight per session and 4 sessions per daemon. Every stage (c) request takes one of the 4 places, and `$/cancelRequest` cancels it. On the desktop, the long calls share one budget of 2 of the 4 places (`DaemonLink`'s `long` semaphore): interactive calls (approve, allow) and stage (c) requests together never hold more than 2, so a save or a read always has room. The cost: two long stage (c) calls (a `dap.start` can take 10 minutes) make an approval wait for a place. Stage (c) methods are never interactive. The daemon sends no `ui.confirm` from them, and the desktop answers no to one that arrives while only stage (c) calls are in flight. That is stage (a)'s question binding, unchanged.

### Path translation

`remotecode.Rel(folder, abs string) (string, bool)` is pure and table-tested. It is the only way a path from a language server or a debug adapter reaches the wire. It:
1. Takes the path from a `file://` URI (`lsp.URIToPath`), or from an absolute DAP `source.path`. Any other scheme (`jdt://`, `untitled:`, `http:`), a relative path, or a path with NUL is refused.
2. Cleans it lexically and requires it to be inside the folder (`pathcmp.Within`), and not the folder itself.
3. Resolves symbolic links (`filepath.EvalSymlinks`, with the folder resolved the same way) and requires the result to be inside the resolved folder. A link out of the folder is refused, as it is in stage (b).
4. Makes the path relative with slashes and requires `remoteproto.CheckPath` to pass. That refuses `.git` anywhere, control and bidi characters, Windows forms and over-long paths.

A refused location is dropped and counted in `outside`. A refused frame keeps its name and line and loses its path. Location previews are computed by the session's manager only for the locations that remain, so no line of a file outside the folder crosses the wire.

In the other direction, `remotecode.Abs(folder, path)` checks `CheckPath` and joins the path to the folder. The server gets `file://` of that path. The document need not exist yet on disk: a new buffer is not in this stage, but a deleted file's tab may still be open.

## The daemon side

- **`internal/remotecode`** (new, no imports from package main, tested on Linux and macOS) serves the stage (c) methods for one session. Its `Config` has:
  - the session's folders;
  - `Notify func(method string, params any)`, which sends a notification on the session's connection;
  - `Languages func() Languages`: a factory for a fresh language manager. `Languages` is an interface that `*lsp.Manager` satisfies: `Open`, `Change`, `Saved`, `Close`, `Completion`, `Hover`, `Definition`, `References`, `Format`, `StopUnused`, `Shutdown`, `OnDiagnostics` and `OnStatus`;
  - `Debugger`, an interface: `Configs(folder) (runconfig list, error)` and `Start(ctx, folder, id, configID, bps, events) (DebugSession, error)`. `DebugSession` is the subset of `*dap.Session` the methods use;
  - a `Clock`, for tests.

  `remotecode` does the following:
  - **Path translation** (`Rel`, `Abs`).
  - **Document tracking.** It tracks this session's open documents (path, language, open time) within `MaxCodeDocs` and `MaxCodeServers`. A close starts the `ServerIdle` timer, and then `StopUnused` stops the servers that have no document.
  - **Rate limiting** (`CodeRate`).
  - **Diagnostics.** It merges diagnostics per document every `DiagnosticsEvery`, and drops those of files this session has not opened.
  - **Status.** It translates `lsp.Status` (root to folder) and passes the remote's message through.
  - **Bounding and cleaning every result.** Strings are cut at UTF-8 boundaries. Text that the desktop shows as text (messages, previews, variable values) has its control characters removed, but newlines and tabs are kept.
  - **Debug sessions.** It keeps the session's one debug session by the desktop's id, rebuilds the events from typed fields, limits output and events, and numbers events (`seq`).
  - **Cancellation.** Every method's `ctx` is the JSON-RPC request's, so `$/cancelRequest` from the desktop cancels the server's request. `internal/lsp` already sends `$/cancelRequest` to the server.
  - **Close.** `Close()` stops the debug session (disconnect, then kill the process group), sends a last `dap.event ended`, and calls `Shutdown` on the language manager.
- **`internal/lsp`**:
  - `Manager` gains `StopUnused()`, which stops the servers that have no open document. It uses the stopping path that `Reconfigure` uses, so `Shutdown` waits for them.
  - `Completion`, `Hover`, `Definition`, `References` and `Format` are used as they already are on `Manager`. The `Languages` interface is their subset.
  - `withPreviews` takes a filter, so previews are read only for the locations that remain.
  - Nothing else changes. Trust, `commandFor`, the three tiers of languages, crash restarts and `workspace/configuration` are as they are.
- **`internal/dap`**: no protocol change. `runInTerminal` stays refused in `conn.answer`. `Manager` is already per instance with its own `Events`.
- **`debug_adapters.go` / `api_debug.go`** (package main, both builds): the start of a configuration moves out of `DebugAPI.Start` into one function, `a.debugConfig(ctx, mgr *dap.Manager, out func(category, text string), id, root string, cfg runconfig.Config, bps)`.
  - `DebugAPI.Start` calls it with the app's manager and `debugEvents`, so local behaviour is unchanged and the local tests pass as they are.
  - The remote path calls it with the session's manager and the session's output. First it checks `a.debugTrusted(root, cfg.Name, adapter)` for every adapter.
  - `runBefore` writes to `out` instead of `d.app.debugEvents`.
- **`internal/remotesession`**:
  - `Config` gains `Code func(notify func(string, any)) CodeService`. A nil value serves no stage (c) method and lists none in hello.
  - The session makes its `CodeService` after hello, routes `remoteproto.CodeMethods` to it after strict decoding (unknown fields are refused) and the folder and path checks, and calls its `Close` in `Session.Close`.
  - It logs each call with the method, the result kind (`ok`, `refused`, `busy`, `too large`, `error`) and the time. It never logs texts, paths, expressions or values. Debug starts and ends are logged with the adapter and the exit.
- **`remote_headless.go`**: `remoteOptions` passes `Code`, which builds `remotecode.New` with these pieces:
  - `Languages`: a `lsp.NewManager()` with `Trusted: a.runTrusted` and `Config` from the daemon's current settings;
  - `Debugger`: `runconfig.Load` plus `RunAPI.detect` for `Configs`, and `a.debugConfig` for `Start`, with a `dap.NewManager` for the session.

  `remoteServesCode` (like `remoteServesFiles`) lets tests stand for an older daemon.

## The desktop side

- **`internal/remote`**:
  - `DaemonLink` gains `HasLanguages()` and `HasDebug()` from hello's `methods`.
  - It gains a `code` semaphore of 2, taken before a slot by every stage (c) `Request`, as `interactive` is.
  - It routes notifications. `lsp.diagnostics` and `lsp.status` go to an `OnLanguage` handler. `dap.event` goes to the handler registered for that session id (`RegisterDebug(id, fn)`, removed at `ended`). A notification for an unknown session, or one that fails to decode, is dropped.
  - It keeps its own bounds whatever the remote sends: at most `MaxDebugEvents` per second per session (more ends the session on the desktop and sends `dap.stop`), and `MaxOutputRate`.
  - When the link drops it gives every registered debug session `ended` with the connection reason, and every language handler a `disconnected` status.
- **`remoteproto`'s decoders** (`code.go`) check every reply and notification:
  - every `path` passes `CheckPath`;
  - ranges have non-negative lines and characters, and a range ends at or after its start;
  - severities are 1 to 4, and states and categories come from the known lists;
  - counts are within the limits above, and strings within their bounds;
  - ids are positive integers within int32.

  A reply that does not decode is stage (a)'s "answered something this Flint does not understand". A notification that does not decode is dropped and logged as a kind, never with its contents.
- **`api_remote_workspace_code.go`** (package main) adds narrow bindings to `RemoteWorkspaceAPI`. Each binding checks `machine` against the settings, `folder` against hello, `path` with `CheckPath`, and sizes and positions. It builds its params in Go. Results come back as the local types (`lsp.CompletionList`, `[]lsp.Location` and the others) with every `Path` replaced by the `flint-remote://` address, built in Go by `remoteAddress(machine, folder, path)`, the same encoding as `lib/remoteUri.ts`, with a test that the two agree.
  - **Language features:** `LSPOpen(machine, folder, path, text) RemoteLSPStatus`, `LSPChange`, `LSPSaved`, `LSPClose`, `LSPCompletion(machine, folder, path, line, character)`, `LSPHover`, `LSPDefinition`, `LSPReferences` and `LSPFormat(machine, folder, path, tabSize, insertSpaces)`.
  - **Diagnostics and status** arrive as the frontend events `remote:diagnostics` (`{uri, diagnostics}`) and `remote:lspStatus` (`{machine, folder, language, state, message}`).
    - Remote diagnostics never go to `lsp:diagnostics` or `mcpSources.Diagnostics`, so a local agent's `get_diagnostics` and the local Problems panel never see the remote's text.
    - A status's `message` is the remote's sentence, cleaned and bounded, prefixed by "On <machine>:".
  - **Debugging:**
    - `RunConfigs(machine, folder) RemoteRunConfigs`;
    - `DebugStart(id, machine, folder, configID, breakpoints Breakpoints)`. The `Breakpoints` keys are `flint-remote://` addresses. Only those of this machine and folder are sent, as relative paths; the others are ignored;
    - `DebugStop(id)`, `DebugSetBreakpoints(id, uri, bps)`, `DebugStep(id, action, thread)`, `DebugThreads`, `DebugStack`, `DebugScopes`, `DebugVariables`, `DebugEvaluate(id, expr, frame)` and `DebugExceptionInfo`.

    The binding keeps `id → {machine, folder}` (the frontend's UUID, checked against the id pattern), so a later call cannot be pointed at another machine. `dap.event`s are emitted as the existing `debug:event` through `debugEvents`, so output merging and ordering are the local ones. Paths in a `breakpoint` event and in frames become `flint-remote://` addresses.
  - The local bindings are unchanged and still refuse a `flint-remote:` path (`localPath`, stage (b)). So `LSPAPI.*` and `DebugAPI.*` can never start anything locally for a remote document.
- **Logs**: the method, the machine, the result kind and the debug adapter's name. Never texts, paths, expressions, values or output.

## Frontend

- **`lib/editorKinds.ts`** gains two features, `remoteLsp` and `remoteBreakpoints`. `remote-file` gets exactly these two, and `file` gets neither. Local `lsp` and `run` stay impossible for a remote tab, as the existing test checks.
- **`lib/lsp.ts`**: `lspExtension(root, path, hooks)` becomes `lspExtension(client, hooks)`. `client` is a small `LspClient` with `open`, `change`, `saved`, `close`, `completion`, `hover`, `definition`, `references`, `format`, `navigate(location)`, and optional methods for the rest (rename, code actions, signature help, symbols, implementation, type definition, organize imports).
  - `localLspClient(root, path)` wraps the `LSPAPI` bindings and has every method, so local behaviour is unchanged.
  - `remoteLspClient(address)` in `features/remoteworkspace/remoteLsp.ts` wraps the `RemoteWorkspaceAPI` bindings and has only the stage (c) methods.
  - Keys, menu items and the completion source of a method the client lacks are not added, so a remote tab shows no rename or code action entries.
  - `navigate` opens a remote location with `openRemoteFile`, and only when `toAddress(uri)` parses and names the same machine. Otherwise it does nothing.
  - Diagnostics for a remote tab come from `remote:diagnostics`, through a small map in `features/remoteworkspace/diagnostics.ts`. It is bounded to the open remote documents and cleared when a document closes.
- **`RemoteFileView.tsx`** adds the client and the breakpoint gutter when `tabHas('remote-file', …)` allows it, the link has the methods, and the remote said `served`. It sends `close` when the tab closes, and opens the document again on `remote:changed` after a reconnect.
- **Debugging.**
  - `store/debug.ts` calls a `DebugBackend` instead of `DebugAPI` directly. `DebugBackend` has `Stop`, `SetBreakpoints`, `Step`, `Threads`, `StackTrace`, `Scopes`, `Variables`, `Evaluate` and `ExceptionInfo`. The session record gains `remote?: {machine, folder}`, which picks the backend: `DebugAPI`, or `remoteDebugBackend` over the `RemoteWorkspaceAPI` bindings.
  - `lib/debugTargets.ts` (pure, `node:test`):
    - `breakpointsFor(map, target)`: a local session gets the local paths, and a remote session gets the URIs of its machine and folder;
    - `sourceOpener(path)`: `openRemoteFile` for a remote URI, `openFile` for an absolute local path, and nothing for anything else;
    - `syncTarget(path, session)`: whether a toggled breakpoint goes to the running session.
  - **Fix with agent** and **Ask agent** are not offered on a remote stop in this stage. They would put remote text in a local agent's draft.
  - `lib/debugFiles.ts`'s `builtinDebugger` decides which remote files get the gutter. Extension debuggers are not consulted for a remote file.
- **The Remote panel** gains **Run and Debug** (`RemoteRun.tsx`): the configurations from `RunConfigs`, the Debug button, a disabled row with `why`, and the older-daemon notice. The panel reads the list again when it is shown and on Refresh.
- **The status bar** shows `remote:lspStatus` for the active remote tab.
- **Rendering.** Hover, completion documentation, diagnostics, variable values and console output are text nodes or CodeMirror text, as they are locally. Hover is plain text (`stripFences`). Nothing from the remote is rendered as HTML or followed as a link.

## Security

The threat model of (a) and (b) holds. These are the points stage (c) adds.

- **A hostile language server or debug adapter on the remote cannot reach the desktop.**
  - It speaks only to the daemon's `internal/lsp` and `internal/dap` clients. Only typed, rebuilt, bounded fields reach the wire, and the desktop decodes them again with its own bounds.
  - Its URIs go through `Rel`, so a location or frame outside the folder, behind a link out of it, or inside `.git` is dropped. It never becomes a path on the desktop: the desktop builds `flint-remote://` addresses only for the request's own machine and folder, and opens them only through the remote file tab.
  - Its reverse requests stay on the remote. `workspace/applyEdit` is refused, `runInTerminal` is refused, and js-debug's `startDebugging` is handled by `internal/dap` on the daemon. `workspace/configuration` is answered from the remote's settings. No request of a server or adapter ever reaches the desktop.
  - A flood is bounded: diagnostics are merged per document, output and events are rate-limited on both sides, every list and string is cut, and every message is within 1 MiB.
- **Nothing executes locally.** Remote documents never reach `LSPAPI` or `DebugAPI` (the stage (b) `localPath` refusals stay and are tested again). The remote bindings start no process on the desktop. They only send requests over the link.
- **The desktop cannot reach outside the folders on the remote.**
  - Documents and breakpoints are relative paths checked on both sides.
  - The only programs started are those of the remote's settings, extensions and `PATH`. The only configurations debugged are those the daemon reads itself, named by id.
  - No method takes a command, a server, an adapter, a launch configuration or an argument.
  - `dap.evaluate` runs an expression in the program being debugged. That is what the debugger is for, and it is no more than the user can do in a terminal debugger on the machine. It needs a debug session, which needs a trusted folder.
- **The remote decides trust.**
  - Code-running servers start only in folders trusted on the remote (`a.runTrusted`), and every debug start checks `a.debugTrusted`.
  - No desktop setting, trust, extension or server choice is sent or consulted.
  - Refusals show the remote's own sentence, cleaned and bounded, prefixed by the machine.
- **Lifetimes are bounded.** Servers stop `ServerIdle` after their last document closes, and everything stops when the session closes: a dropped link, the desktop's disconnect, or the bridge ending. A debugged program does not outlive its session.
- **What the bindings newly allow.** Script injected in the web view could already read and write files in the folders on the remote (stage (b)). Stage (c) lets it also start the remote's own language servers on those files, and debug the remote's own run configurations in a trusted folder. Debugging runs code, as stage (a)'s workflow runs already can. It cannot choose what runs.
- **The limit of `ViaSSH` from stage (a) applies unchanged.** A process of the same user on the machine that can ssh in can open a session and start servers or debug sessions. It can already run those programs directly.
- **No new listener, port or secret.** js-debug's loopback listener is the adapter's own, on the remote, as it is locally ([debugging.md](debugging.md#security)). The daemon must run as an unprivileged user (stage (a)), so servers and adapters do too.

## Tests

No test needs a real language server or debug adapter. The fakes are the test binary re-executed, as `internal/dap/adapter_test.go` and the `internal/lsp` tests do.

- **`internal/remoteproto`** (tables):
  - The decoders refuse a location path with `..`, `.git` or a control character, a reversed or negative range, an unknown severity, state or output category, oversized lists and strings, and a frame id outside int32.
  - `CodeMethods` in hello: present, absent and partial (`HasLanguages` and `HasDebug`).
- **`internal/remotecode`**, the relay with a fake LSP server and a fake DAP adapter on the remote side. It uses the real `lsp.Manager` and `dap.Manager` with a fake server that is the test binary, registered as a custom language for the test, and a fake adapter on stdio. It is driven through `remotecode`'s methods as `remotesession` calls them:
  - **Translation.**
    - `Rel` and `Abs` as a table: inside the folder; the folder itself; `../x`; a `file://` URI outside; a link to outside; a link inside; `.git/config`; `jdt://` and `untitled:`; a NUL; a percent-encoded `..`; a Windows path.
    - The fake server answers a definition with one location in the folder, one in `/etc`, one behind a link out and one in `.git`. Only the first comes back, with `outside: 3`, and no preview of the others was read: the fake file outside is unreadable, and the test would fail on an error.
  - **Bounded messages.**
    - A fake completion of 5,000 items comes back as 1,000 with `incomplete`.
    - A 1 MiB hover is cut to `MaxHover`.
    - A formatting answer over `MaxEdits` is `CodeTooLarge`.
    - 5,000 diagnostics are cut to `MaxDiagnostics`.
    - A burst of 100 `publishDiagnostics` for one document makes at most two notifications within 200 ms (injected clock), the last one's content winning.
    - Diagnostics of a file that is not open are dropped.
    - A document over `MaxEdit` is refused.
    - The 33rd document and the 5th server are `CodeBusy`.
    - The 41st request in a second is `CodeBusy`.
  - **Cancellation.** A slow fake hover is cancelled through the request's context: the fake server receives `$/cancelRequest`, and the method returns at once.
  - **Shutdown on close.**
    - Closing the last document stops the server after `ServerIdle` (injected clock), and the fake process is gone.
    - `Close()` stops every server and the debug session, and leaves no process: the process group is checked, as `dap`'s tests do.
  - **Trust.** With `Trusted` false, a built-in Python spec (fake `basedpyright-langserver` on `PATH`) and a custom server are not started. `lsp.open` returns the status with the trust reason, and the fake records no start. A Go spec (fake `gopls`) starts.
  - **Debug.**
    - Against a fake stdio adapter: `dap.start` with a breakpoint on a relative path sends the absolute path to the adapter.
    - The fake stops, and `dap.event stopped` arrives.
    - `dap.stack` returns one frame in the folder with its relative path and one outside with no path.
    - `dap.variables` and `dap.evaluate` answer.
    - `dap.step continue` makes `terminated`.
    - An event with extra fields reaches the desktop with only the typed ones. An unknown event is dropped.
    - An output flood is cut to `MaxOutputRate` with the note.
    - The adapter's `runInTerminal` is refused, and the fake records the refusal.
- **`internal/remotesession`** (over `net.Pipe`):
  - The stage (c) methods are refused before hello, for a folder not in hello and with unknown fields.
  - With `Code` nil, hello lists none of them and they are "not found".
  - They count toward the 4 in flight.
  - The daemon never sends `ui.confirm` from them.
  - `Session.Close` calls the service's `Close`.
- **`internal/remote`** (fake daemon):
  - Stage (c) requests hold at most 2 slots, so an `fs.write` goes through while two references calls wait.
  - `dap.event`s are routed by session, and an unknown session's are dropped.
  - A flood of events ends the session on the desktop.
  - A dropped link gives the registered sessions `ended`.
  - A `ui.confirm` during only stage (c) calls is answered no without a dialog.
- **Package main** (`api_remote_workspace_code_test.go`):
  - Every binding refuses an unconfigured machine, a folder not in hello, a bad path, oversized text or an expression before anything is sent.
  - Paths come back as `flint-remote://` addresses that `lib/remoteUri.ts`'s Go twin parses.
  - `DebugStart` sends only the breakpoints of its machine and folder.
  - A debug id of another machine is refused.
  - Remote diagnostics never reach `mcpSources.Diagnostics`.
- **End to end** (package main, headless tag, `make test-headless`, the rig of stages (a) and (b): the real daemon side, the fake ssh running the test binary as the bridge, the real `DaemonLink` and `RemoteWorkspaceAPI`).
  - **Unprivileged.** As in `remote_files_e2e_test.go`: as root, the round trip runs in a copy of the test binary as uid and gid 65534, with its temporary folders handed to that user. Where that is not possible the test is skipped with the reason, never passed silently. The daemon's root refusal is covered by stage (a)'s case.
  - **Language server.** The daemon's settings define a custom language served by the fake server, in a trusted folder.
    - `LSPOpen` is `served`.
    - `LSPCompletion`, `LSPHover` and `LSPDefinition` return the fake's answers, with the definition as a `flint-remote://` address of the folder. The fake's out-of-folder location is dropped.
    - `LSPFormat` returns the edits.
    - A `remote:diagnostics` event arrives with the address.
    - `Disconnect` leaves no fake server process on the daemon side.
  - **Trust refusal.** In an untrusted folder, `LSPOpen` of a file of the custom language is `served` with the `restricted` state. Its status carries the remote's Restricted Mode reason, prefixed by the machine, and the fake server never started. `DebugStart` of a debugpy configuration is refused with the remote's Restricted Mode sentence, and the fake interpreter never started.
  - **A remote debug session.** The daemon's `debug.python` is a fake interpreter that runs the fake adapter for `-m debugpy.adapter`. The folder is trusted and has a `python` configuration in `.flint/run.json`.
    - `RunConfigs` lists it as `debugpy`.
    - `DebugStart` with a breakpoint on `app.py` starts it.
    - `debug:event stopped` arrives.
    - `DebugStack` shows `app.py` as a remote address at the breakpoint's line.
    - `DebugScopes` and `DebugVariables` return the fake's variables.
    - `DebugStep continue` makes `terminated`, then `ended`.
    - A second run is stopped by `Disconnect`: `ended` arrives with the connection reason, and no adapter process is left.
  - **Nothing local.** Through all of the above, the desktop side's `a.lsp` has no document and no server, `a.debugs` has no session, and a recording fake for every local server and adapter name on the desktop's `PATH` records no start.
  - **Older daemon.** With `remoteServesCode` off, `Open` works, and the code bindings say "too old".
- **Frontend** (`node:test`):
  - `lib/editorKinds.ts` gives `remote-file` only `remoteLsp` and `remoteBreakpoints`, and `file` neither.
  - `lib/debugTargets.ts`: `breakpointsFor` never mixes local and remote, `sourceOpener` refuses a malformed or foreign URI, and `syncTarget` works as described above.
  - The local `lspExtension` still offers every feature with `localLspClient`, and a client without rename offers no rename.
- **Smoke** (`scripts/headless-smoke.sh`): unchanged. The daemon still holds no TCP socket.

## Documentation

- This document. [remote-workspaces.md](remote-workspaces.md)'s stage list points here for (c). The "Not yet" lists of [remote-workspaces.md](remote-workspaces.md) and [remote-workspaces-files.md](remote-workspaces-files.md) lose stage (c). [debugging.md](debugging.md)'s "Not yet" item "remote debugging" points here. [languages.md](languages.md) gets one sentence: a remote file's server is chosen by the remote, with these same rules.
- `docs/ARCHITECTURE.md`:
  - "Remote workspaces" under Security gets the typed relay, `Rel`, the per-session managers, the trust checks and the limits;
  - the project layout gets `internal/remotecode`.
- `docs/FEATURES.md`:
  - the "Remote workspaces" entry gets language features in remote files, Run and Debug from remote run configurations, breakpoints, Restricted Mode on the machine, what is not relayed, and the limits;
  - the "Out of scope" lines of "Remote workspaces" and "Remote terminals" are updated;
  - the Debugger entry says remote configurations debug on the machine.
- `site/how-to/work-on-a-remote-machine.md`:
  - new sections "Language features in remote files" (which server runs, trust, what is not there yet) and "Debug on the machine" (configurations, breakpoints, what stops when the connection drops, adapters installed on the machine);
  - its intro and "What is not remote yet" are updated.
- `site/guides/run-debug-test.md`: a pointer to remote debugging.
- `site/why-flint.md`: the remote point becomes "You edit files on a remote machine over SSH, or edit together in real time. From the desktop app you can [work in a remote machine's folder](how-to/work-on-a-remote-machine.md): browse, edit, search and commit its files with the machine's own language servers, debug its run configurations there, and drive its workflow runs, agent tasks and agent chats, with gates approved in your window. But renaming and code actions, debugging without a run configuration, and running without the debugger are not remote yet, and there is no real-time collaboration."

## Steps

Each step keeps `make test`, `make test-headless` and `make lint` green.

1. `remoteproto/code.go`: the methods, types, limits, `CodeBusy` and the decoders.
2. `internal/lsp`: `StopUnused` and the preview filter. `debug_adapters.go`: `a.debugConfig` factored out of `DebugAPI.Start`, with the local tests unchanged.
3. `internal/remotecode` with its tests: translation, the language relay and the debug relay.
4. `remotesession`'s `Code` and the `remote_headless.go` wiring.
5. `DaemonLink`'s `code` semaphore, notification routing and `Has*`. `api_remote_workspace_code.go`. The end-to-end tests.
6. Frontend: `lib/editorKinds.ts`, the `LspClient` split in `lib/lsp.ts`, `remoteLsp.ts` and the diagnostics map, `RemoteFileView`'s client and gutter, `DebugBackend` and `lib/debugTargets.ts`, the Run and Debug section, and the status item.
7. Bindings regenerated. Docs.

## As built

Differences between the text above and the code, found while building:

- **The `Languages` factory** takes a `Hooks` value (`Diagnostics`, `Status`, `PreviewAllowed`) and returns the manager, instead of `OnDiagnostics` and `OnStatus` being methods of the interface. The preview filter is a field of `lsp.Manager`, `PreviewAllowed`, not a parameter of `withPreviews`. `Languages` also has `Retrust(root)`, which `lsp.open` calls for the first document of a server, so a folder trusted on the machine since a server was held back starts it when the file is opened again. `lsp.status` maps a Restricted Mode refusal to its own state, `restricted`, by the manager's message.
- **`remotecode` owns the `dap.Manager`.** `Debugger.Start(ctx, mgr, req)` starts the configuration in the service's manager; the interface has no `DebugSession` type (the methods use `*dap.Session` through `Manager.Get`). Events come to the service as the manager's `dap.Events`.
- **`remotesession.CodeService`** is `Serves`, `Call` and `Close`. Strict decoding, the folder check and the shape checks are in `remotecode.Call` (it is given `inFolder`), not in `remotesession`. A service lists each half of the methods in hello (language servers, debugging) only if it serves all of it.
- **The rate limit does not count** `lsp.change`, `lsp.saved`, `lsp.close` and `dap.stop`: a dropped one would leave the document or the session out of step. They are still bounded by the four in flight and the message size.
- **`LSPDefinition` and `LSPReferences`** return `RemoteLocations` (`locations`, `outside`, `truncated`) instead of `[]lsp.Location`, so the editor can say that every result was outside the folder. `RemoteWorkspaceInfo` gained `languages` and `debug`.
- **Refusals** of every stage (c) method are shown as `remote-refused: On <machine>: <the machine's sentence>`.
- **The note for cut output** reads "[Flint: output cut on the machine, more than 1 MiB/s]": the daemon does not know the machine's name on the desktop.
- **The desktop's own `ended`** carries a reason (`dropped`, `closed`, `flood`) that the binding turns into the sentence with the machine's name. The binding prints it to the console as an `important` line.
- **Remote breakpoints are not saved with the session** yet: they live in the debug store for the run of the app (`parseBreakpoints` still accepts only absolute local paths).
- **Debug start line.** The binding writes "Starting on <machine>…" to the console before the start; the adapter's name is on the Debug tab through the frontend's `debugStartLine`.
- **Per-session managers** register the extension-languages restart hook of `internal/lsp`; `Shutdown` removes it and clears the manager's documents, so a closed session leaves nothing in the daemon.
- **Untrusted folder, `lsp.open`.** It returns `served: true` with the `restricted` state and the remote's reason (so the editor shows the reason and the document is closed normally); no server starts.
- **Closing a tab during its open**: the desktop's client waits for the open, then closes the document if it was served; edits typed meanwhile are sent after it.
- **Tests**: the fake language server and debug adapter are `internal/remotecode/codetest`, a package only test binaries link; each test binary calls `codetest.MaybeRun` first. The end-to-end tests start them through small scripts (`FLINT_FAKE_LSP=1 exec <test binary>`), so one test binary can be both.

## Not yet

- **More language features remotely:**
  - rename, code actions and organize imports, and server-initiated edits. These need multi-file edits with stage (b)'s version checks;
  - signature help, document and workspace symbols, implementation and type definition;
  - semantic tokens and inlay hints, which Flint has nowhere yet.
- **Opening library sources outside the folder** (the standard library, the module cache, `site-packages`) read-only, for go to definition and stack frames.
- **Diagnostics of files that are not open**, the Problems panel and "Fix with agent" for remote files.
- **Debug File, the test gutter's ⇧-click and Debug Tests in File** for remote files, **extension debuggers** on the remote, and **attaching** to a running process.
- **Run without the debugger** for a remote configuration, which needs a remote run console, and editing a remote `.flint/run.json` through a form.
- **Fix with agent / Ask agent** on a remote stop. These need a remote chat's draft rather than a local one.
- **A debug session that survives a reconnect.** Today the program is stopped when the session closes.
- **Conditional breakpoints and logpoints**, as locally.
- **Sharing one language server** between sessions on the same folder.
- Everything in the "Not yet" lists of stages (a) and (b) that this stage does not name.
