# Session size: a large project session is shortened to fit, never lost

Status: design for version 1. This document is the contract for the implementation; where the code and this text disagree, fix one of them in the same pull request.

## Problem

The project session (open tabs, terminals, agent chats; [ARCHITECTURE.md, Where Flint stores data](../ARCHITECTURE.md#where-flint-stores-data)) is captured by the frontend (`store/session.ts`, `capture`), sent as JSON to `SessionAPI.Save` (`api_session.go`), redacted, and written by `restore.Store.Save` (`internal/restore/restore.go`). `Store.Save` refuses a document larger than `restore.MaxSize` (4 MiB).

While building Flint with Flint ([discovery, item 5](../discovery/2026-11-29-dogfooding.md)), a dozen agent chats were open and every save failed with `restore: session is … bytes, limit is …`. The failure was logged every few seconds and tabs and chats silently stopped being saved: a restart would have brought back a session that was hours old.

Four things cause this:

1. **Nothing bounds the total.** Each part is trimmed on its own, but the sum is not:
   - A chat keeps its last 200 items (`CHAT_ITEMS`). A tool call's input and output are cut at 8,000 characters each (`TEXT_LIMIT`). A diff is kept up to 40,000 characters (`DIFF_LIMIT`), with no limit on how many a call has. Assistant, thought and user text is not cut at all.
   - A terminal keeps its last 400 lines (`SCROLLBACK_LINES`).
   
   A busy agent chat is mostly tool calls: file reads and command output near 8 KB each, edits with diffs. 200 such items come to roughly 0.5–2 MB, against roughly 20–80 KB for a terminal. A dozen chats is well over 4 MiB. Chat transcripts are what makes a session large. The test below measures this on a synthetic session.
2. **Go makes the document bigger than the frontend measured.** `redactJSONStrings` re-encodes with `json.Marshal`, which escapes `<`, `>` and `&` as `<` etc. (6 bytes for 1). Code in diffs and tool output is full of them. The frontend also counts UTF-16 code units, not bytes.
3. **A refused save returns an error, and Wails logs every error a bound method returns** (`transport_http.go`, `httpError`). The debounced autosave runs at least every 10 s while agents stream. So the log line repeats while the toast is shown only once.
4. **Nothing tells the user** that later saves are failing, apart from that one toast.

The old file is never overwritten by a refused save: `Store.Save` checks before it writes, and `config.WriteFileAtomic` renames a complete temporary file. That stays true and gets a test.

## What the user sees

- Nothing, in almost every case. A session that would pass the limit is saved shortened. Every open tab is kept: file tabs, terminals, chats and extension tabs, with each chat's draft, agent, model and folder. Only *replay* is shortened: older transcript items of chats and terminal scrollback. Agents keep their own history and resume from it (`claude --resume`, codex `thread/resume`), so a shortened chat continues where it was.
- While Flint runs, chats and terminals show everything as before. Fitting changes only what is written to disk.
- After a restart, a chat whose transcript was shortened to fit shows one line above its first item. When older items were left out: *Earlier messages were not kept here, to keep the saved session under 4 MB; claude still remembers them.* When every item was kept but long text was cut and diffs left out: *Long messages and tool output were cut and diffs left out here, to keep the saved session under 4 MB; claude still has them.* This is the one loss a user would notice (scrolling up in a chat they were using). Shortened terminal scrollback gets no note: it is already shown dimmed as "earlier output".
- If even the shortest form does not fit (hundreds of tabs, or huge drafts), nothing is written, the last saved session stays on disk, and one toast says: *Open tabs are no longer being saved: the session is 4.6 MB even after shortening chats (limit 4 MB). The last saved session is kept.* It is shown again only after a save has succeeded in between. A save that fails for another reason (an error) has its own toast, also once until a save succeeds, so neither hides the other.
- The log gets one line when shortening starts for a project (`session: /…/project shortened to fit 4 MB: 3 chats, 5 terminals`), and one line when a session cannot be saved. Neither repeats on every save.

## How it is built

### Where: the frontend serializer, with Go as the hard bound

Fitting happens in the frontend, in `frontend/src/lib/sessionSnapshot.ts`. That is where the snapshot's shape is defined and where `trimChat` already lives. It knows which tab is active, which chats are settled (hidden) or dormant (not resumed since the restart), and what an item is. Go treats the payload as opaque and keeps it that way. `restore.MaxSize` stays the hard bound, checked in Go on the bytes actually written.

### Size and budget

- `SESSION_LIMIT = 4 << 20` in `sessionSnapshot.ts` mirrors `restore.MaxSize`. A Go source test reads the TypeScript file and checks that the two are equal, so neither can change alone.
- The frontend fits to `SESSION_BUDGET = SESSION_LIMIT - 256 KiB`. The margin covers redaction (a replaced secret can be a few bytes longer: `bearer 12345678` → `bearer [redacted]`).
- Sizes are UTF-8 bytes (`utf8Length`, the helper `lib/settings.ts` already has; exported from `sessionSnapshot.ts` as a loop over the string, so measuring allocates nothing and no shortcut is needed).
- Go encodes the redacted document with `json.Encoder` and `SetEscapeHTML(false)`, without the trailing newline. Apart from redaction, the bytes Go writes are then no larger than the bytes the frontend measured. This removes cause 2.

### `fitSnapshot`: the deterministic order

```ts
/** What fitting removed; absent when nothing was. */
export interface Fitted { chats: number; terminals: number }

/** Returns snap shortened to at most budget bytes of JSON, or the shortest form when that is still over. */
export function fitSnapshot(snap: Snapshot, budget: number, dormant?: ReadonlySet<string>): { snap: Snapshot; size: number; fitted?: Fitted }
```

Dormancy is not part of the snapshot, so `capture` passes the ids of the dormant chats in `dormant`.

The function is pure and does not mutate `snap`. It adds up the size of the document from its parts: the rest of the document once, and each tab (`tabSize`). A chat tab is measured as its frame plus its transcript, and the transcript's size is cached per `ChatState` in a `WeakMap` (states are immutable, and `trimChat` and the levels below are cached per state too), so an autosave stringifies only the transcripts that changed since the last one. It re-measures only the tab it has just changed. The whole document is stringified once, at the end, and that string is returned as `json` for `saveSession` to send; it is not made when the size is over the `limit` argument (it would not be sent). So an autosave costs one stringify of the document plus the changed chats, whether or not the session is over the limit. It goes through these steps in order and stops as soon as the total is within the budget:

| Step | What | Applied to |
| --- | --- | --- |
| 1 | terminal scrollback cut to its last 100 lines | every terminal, in tab order |
| 2 | chat level 1: last 50 items; text, tool input and output cut at 2,000 characters; no diffs | chats one by one, in chat order (below) |
| 3 | chat level 2: last 10 items; text cut at 500 characters; no diffs | chats one by one, in chat order |
| 4 | terminal scrollback dropped (`output: ''`; directory, title, env and resume command kept) | every terminal, in tab order |
| 5 | chat level 3: no items (plan, totals and draft kept) | chats one by one, in chat order |

**Chat order** goes from the chats whose replay matters least to the one that matters most:

1. settled (hidden) chats,
2. dormant chats (restored and not used since),
3. other chats,
4. the active tab's chat, last.

Ties keep tab order. "Oldest first" would need a last-activity time that the snapshot does not have. Settled and dormant are what Flint knows about inactivity, and they need no new state.

Never changed by fitting: which tabs there are, their order, the active index, drafts, file tabs, diffs and history tabs, scratchpads, extension tab data (already capped at 64 KiB), breakpoints, run selections, attached roots. A chat item that is kept keeps its `type`, and an item's attachments are kept as paths (their `text` counts as text and is cut like it).

The levels are applied to the already trimmed chat (`trimChat`). They are cached per `ChatState` and level in a `WeakMap`, like `trimChat`, so a session that stays over the limit costs little on each autosave.

- A chat changed by steps 2, 3 or 5 gets `shortened` on its `SavedChat`: `'messages'` when items were left out (now, or in an earlier save: it keeps that value), `'details'` when every item was kept and only long text was cut and diffs dropped. The note says which.
- `fitted` counts the chats and terminals changed. The returned snapshot carries it as a top-level `fitted` field, so the saved file itself shows that it was shortened.
- When step 5 is done and the total is still over the budget, the function returns that shortest form with its size. The caller decides not to send it.

### The flag on the chat

- `SavedChat.shortened?: 'messages' | 'details'` and the same on `ChatSession`. Both are optional, so older snapshots are unchanged and `SNAPSHOT_VERSION` stays 1.
- `agentChat.restore` copies the flag along with the rest of the saved chat (any other value reads as `'messages'`).
- `capture` writes `shortened: s.shortened` back, so the note survives later saves and restarts until the chat is closed.
- `ChatItems.tsx` (or the chat view above it) draws the note when `shortened` is set: one muted line before the first item, not a chat item. It is never sent to the agent and never counted as a message.
- A chat that is only cut by the ordinary trim (`trimChat`, 200 items) does not get the flag. That behaviour is unchanged.

### `saveSession`

```ts
await save(root, () => capture(root))   // capture: fitSnapshot(snap, SESSION_BUDGET, dormant, SESSION_LIMIT)
```

The send path is `sessionSaver` in `lib/sessionSave.ts` (tested without the stores and bindings):

- When the fitted session is over `SESSION_LIMIT` (no `json`), Go is not called: the toast above is shown once, and reported once to the log (`DiagnosticsAPI.LogFrontend('session', …)`, already rate-limited). The next change tries again.
- Between the budget and the limit it is sent: Go decides after redaction, and the toast never quotes a limit the frontend applied on its own.
- A `json` equal to the last one written, or to the last one Go refused as too large, is not sent again (a refused 4 MB document would otherwise be resent, parsed and redacted on every autosave).
- "Too large" and "could not save" (an error) are two flags, each toast shown once until a save succeeds.

### `SessionAPI.Save`

```go
// SessionSaveResult says whether the session was written; a session over the limit is not an error.
type SessionSaveResult struct {
	Saved bool `json:"saved"`
	Size  int  `json:"size"`  // bytes after redaction
	Limit int  `json:"limit"` // restore.MaxSize
}

func (s *SessionAPI) Save(root, data string) (SessionSaveResult, error)
```

- The data is parsed once. The top-level `fitted` object is read (two small integers, nothing else), every string is redacted, and the result is encoded without HTML escaping.
- **Over `restore.MaxSize` after redaction:** the call returns `Saved: false` with the size and **no error**. So Wails does not log it, and the file on disk stays as it was. `SessionAPI` logs `session: <root> not saved: <size> bytes, limit <limit>; the last saved session is kept` once per root, until a save of that root succeeds. With the frontend's budget this should not happen. It is the hard bound behind a frontend bug.
- **Written, and `fitted` is present** while the previous save of that root (in this run) had none: log `session: <root> shortened to fit 4 MB: <chats> chats, <terminals> terminals` once. A save without `fitted` resets this, so shortening that stops and starts again is logged again.
- **Other errors** (root not absolute, invalid JSON, disk) stay errors, as today.
- The per-root flags live in a small mutex-guarded map on `SessionAPI` (`noted map[string]noteState`). `Forget` drops the entry.
- `restore.Store.Save` still refuses over `MaxSize` before writing. It also writes its wrapper without HTML escaping: `json.Marshal` escaped `<>&` inside the `json.RawMessage` too. Its error is what `SessionAPI` turns into `Saved: false`, matched with a sentinel `restore.ErrTooLarge` (wrapped by `errors.Is`), not by its text.
- The frontend treats `Saved: false` like a frontend-detected overflow: the toast once, using the sizes from the result, and that JSON is not sent again.
- Bindings are regenerated (`wails3 task bindings`) for the new return type.

### Settings and stored files

- No new setting. `restore.MaxSize` is a resource limit that protects the user's disk and the start-up time, and it stays a constant (principle 5: security limits stay constants). The fit steps are internal choices, not preferences.
- The session file gains two optional fields: top-level `fitted` and per chat `shortened`. Both are ignored by older Flint versions, which read the snapshot field by field.

## Security

- Redaction is unchanged and still runs in Go on every string before the file is written. Fitting only removes text, so it can't expose anything that redaction would have caught.
- Turning off HTML escaping in the session encoder is safe. The file is read only by `parseSnapshot` with `JSON.parse` and never inserted as HTML. `json.Valid` still checks the input.
- Go reads only `fitted.chats` and `fitted.terminals`, as integers, for a log line. The payload stays opaque otherwise. The log line names the project root, which the log's home-path redaction shortens, and never any content.
- The file stays `0600` and is written atomically. A refused save never truncates or replaces it (tested).
- `MaxSize` still bounds what a misbehaving or compromised frontend can make Go write.

## Tests

- **`frontend/src/lib/sessionSnapshot.test.ts`, `fitSnapshot`** (table-driven, synthetic sessions built by a helper: N chats of M tool-call items with 8 KB outputs and diffs full of `<>&`, T terminals of 400 lines):
  - **Measurement:** a dozen busy chats and four terminals as `capture` would save them today (after `trimChat`) are over `SESSION_LIMIT`. The test prints the per-kind byte share to the test log (chats ≫ terminals) and asserts that chats are the larger share.
  - A session under the budget comes back identical (same object), with no `fitted`.
  - Cases, each checking the resulting size ≤ budget and exactly which tabs changed:
    - only terminals cut (step 1 is enough);
    - settled chats cut before dormant ones, dormant before live ones, the active chat last;
    - level 2 is reached only after every chat has level 1;
    - terminal output dropped before any chat goes to level 3.
  - Never changed: tab count, order, kinds, active index, drafts, file, diff, scratch and contrib tabs, breakpoints, roots.
  - `shortened` is set exactly on the chats changed by steps 2, 3 and 5 (`'messages'` or `'details'`), and `fitted` counts match.
  - An unchanged transcript is not stringified again (`JSON.stringify` counted), and `json` is the snapshot's JSON.
  - Determinism: the same input gives byte-identical JSON twice. The input is not mutated (deep-frozen input).
  - A session that cannot fit (many tabs with large drafts) returns its shortest form with a size over the budget.
  - Multi-byte text (CJK, emoji) is measured in UTF-8 bytes, not characters.
- **`internal/restore`:** `MaxSize` errors wrap `ErrTooLarge`. A refused save leaves the previous file byte-identical (save a good session, then one over the limit, then `Load` returns the good one).
- **`api_session_test.go`** (table-driven):
  - over the limit after redaction → `Saved: false`, no error, file unchanged;
  - a document whose `<>&` would pass the limit with HTML escaping is saved, and stays within `MaxSize`;
  - redaction still applied;
  - the "shortened" and "not saved" log lines appear once over repeated saves (log captured with `log.SetOutput`), again after a reset;
  - `Forget` clears the state;
  - a source test checks that `SESSION_LIMIT` in `sessionSnapshot.ts` equals `restore.MaxSize`.
- **`lib/sessionSave.test.ts`** (table-driven over sequences of autosaves): a session over the limit is never sent and its toast appears once; one between budget and limit is sent; a JSON Go refused is not resent but a changed one is; "too large" and "could not save" are each told once and do not hide each other; both are told again after a successful save.
- **Store wiring** (`store/session.ts` only connects the stores and bindings to the above): manual check with a synthetic large session in the dev build. The note shows in a shortened chat after restart.

## Documentation

- `docs/ARCHITECTURE.md`:
  - the session row of "Where Flint stores data": *max 4 MB; a larger session is shortened to fit (scrollback and older chat items first), never refused silently*;
  - the "Agent conversations" bullet below it, with a link here.
- `docs/FEATURES.md`: under the session bullets, a line saying that when the saved session would pass 4 MB, older chat transcript items and terminal scrollback are kept shorter (open tabs are never dropped), and that a shortened chat says so after a restart.

## Not yet

- **A per-chat last-activity time** to order "oldest first" within each group. Settled and dormant are a good enough proxy for now.
- **Showing the full transcript again** after a restart by reading the agent's own history (Claude Code's project files, codex threads). That is the real fix for a shortened replay, and a separate feature.
- **Storing transcripts outside the session file** (one file per chat, loaded lazily). This would lift the limit instead of fitting under it. It means a new storage format and its cleanup, which is not needed to stop losing sessions.
- **Compressing the session file.** It would hide the problem without bounding it, and makes the file unreadable when debugging.
- **A setting for the limit or the fit steps.** Nobody has asked for one, and the limit is a resource bound.
- **Fitting other per-project files** (workflow state, agent tasks). They have not been seen near any limit.
