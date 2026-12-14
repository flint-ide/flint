# Extension views without webviews: toolbars, banners and richer trees instead of HTML pages

Status: design, nothing built. It changes the level-2 contract ([extensions.md](extensions.md), "Level 2"; reference [site/extensions/protocol.md](../../site/extensions/protocol.md)); where this text and the reference disagree once it is built, fix one of them in the same pull request.

## Problem and decision

A `webview` panel or tab view is one self-contained HTML file of the extension, loaded by the web frontend as the `srcdoc` of a sandboxed `<iframe>` and talking to its process through `window.flint` (protocol.md, "Webviews"; extensions.md, "Webviews"). The native UI under study ([nativeui/README.md](../../nativeui/README.md)) is built with Gio, and Gio has no webview on Linux: the core has none, and the only plugin (`gio-plugins/webviewer`) ignores Linux and FreeBSD ([spikes/gio/VERDICT.md](../../spikes/gio/VERDICT.md), "Webview"; [spikes/gio/platform/REPORT.md](../../spikes/gio/platform/REPORT.md), "Webview"). `nativeui/extviews` therefore draws a placeholder for every webview (`newWebviewPlaceholder`, `extviews/message.go`, with a TODO naming exactly this choice). The README's "Open for the morning" offered two ways out: a platform webview per OS outside Gio, or a contract change. **The maintainer decided: webviews are replaced by a contract change**, so that what extensions show today as their own HTML can be described as data and drawn by both renderers, the web frontend (`frontend/src/features/extensions`) and `nativeui/extviews`. This document is that change: what uses webviews, what the declarative views lack for those uses, the smallest set of additions that closes the gap, and how webviews are retired.

## Inventory

Every manifest in `/home/user/extensions` (flint-ide/extensions) and `examples/extensions` was read. Only two extensions declare a `webview` view; every other one with a panel uses `tree` (`aws`, `docker`, `stats`, `examples/extensions/stats`) or has no panel (the language and theme extensions, `examples/extensions/hello`, `todos`).

| Extension | View | What it does | Interactions used | Gap in today's declarative views |
|---|---|---|---|---|
| `flint.kubernetes` 0.2.1 (flint-ide/extensions `kubernetes/`) | panel `flint.kubernetes.panel`, `ui/panel.html` built from `webview/*.tsx` with `@flint-ide/ui` | Context and namespace pickers that don't touch the kubeconfig's current context; ★ make current; EKS credential status with Refresh / Log In; Apps view (each app with health dot, source tag, problem lines, ingresses, services, workloads with rollout badge, pods with status, ✦ AI button) and Resources view (collapsible Workloads / Pods / Services / Jobs with counts); a text filter; row context menus (logs, shell per container, describe, port forward per port, rollout status/history/restart/undo, scale ±1 and to 0, delete pod, flux reconcile); confirmations; toasts; polling every `refreshSeconds` while visible | `flint.request` → `webview/request` methods `settings`, `state`, `saveState`, `contexts`, `namespaces`, `overview`, `restart`, `undo`, `scale`, `deletePod`, `useContext`, `shell`, `diagnose`, `logs`, `exec`, `describe`, `portForward`, `rolloutStatus`, `rolloutHistory`, `reconcile`, `awsProfile`, `awsLogin`, `awsRefresh` (`requests.go`, `aws.go`); `webview/post` messages `refresh`, `settings`, `visible`, `aws` (`main.go`, `aws.go`, `webview/bridge.ts`); `flint.showMessage`; the page's own confirm dialog (`Confirm.tsx`); `document.visibilitychange` and `window` focus (`store.ts`). Process side: `window/openTerminal`, `agent/ask` | No controls above a view (select with search, segmented choice, text field, buttons); no notice line with buttons above content (AWS status, auth error with a fix, "not shown (no access)"); tree children only by one `view/resolve { parent }` per node, never inline and never open at first; no colour per item (health dot) and no status pill; tooltips lose line breaks (`cleanText` turns `\n` into a space, `host/views.go`); menu entries have no separator or danger mark; no button on a row (✦ AI); no filter; no double-click (logs) |
| `example.notes` (`examples/extensions/notes`) | panel `example.notes.list`, `ui/list.html` | The notes, a click opens the note's tab, **+ New**, reloads when told a note changed | `flint.request` `list`, `open`, `new`; `flint.onMessage` (`webview/post { changed }` from `main.go`); `flint.showMessage` | A button in the panel's header (today only a `message` view has buttons) |
| `example.notes` | tab view `example.notes.note` (`restore: true`), `ui/note.html` | Title field and a full-height monospace text area; ⌘S saves; unsaved dot; the tab title follows the note's | `flint.request` `get`, `save`; `flint.key`; `flint.setDirty`, `flint.setTitle`; process: `window/openTab`, `webview/post` to the list | A form tab has no unsaved state, no save shortcut and can't change its tab's title; a text field holds at most 4,096 characters (`maxFieldLength`, `host/richviews.go`; protocol.md, "Form views") |

Not users, but relevant:

- **The design's table is out of date.** extensions.md, "Separate packages", says `flint.docker` and `flint.aws` show webview panels; their manifests declare `tree` panels (`docker/flint-extension.json`, `aws/flint-extension.json`), and Docker already asks before destructive actions with `window/showMessageRequest` (`docker/actions.go`) and reloads with `view/refresh` (`docker/main.go`). They show that a tree with actions and a native question cover a resource panel; Kubernetes needs more because of its pickers, its two views and its status lines.
- **`flint.database` is planned with webviews and not built.** extensions.md ("Webviews", "Separate packages", step 3) plans a connections tree and an SQL console tab (editor with completions, editable result grid, EXPLAIN) as webviews; the feature is still the level-1 module `internal/features/database`. Nothing in this proposal draws an SQL console (see Open questions).
- **The tooling around webviews:** `cmd/flint-webview` bundles a TSX page with `@flint-ide/ui` into one file (protocol.md, "Building a page with Flint's components"); the extensions repository's CI rebuilds `kubernetes/ui/panel.html` with it (`.github/workflows/ci.yml`); `cmd/flint-extcheck` reads each webview file and sends a `webview/request`; `host/webview_conformance_test.go` drives `examples/extensions/notes`; the install dialog says "Shows its own UI in Flint" (`host/install.go`).

## What the contract has today

For reference, from protocol.md and the code: panels may be `tree`, `list`, `table`, `form`, `chart` or `webview`, tab views `table`, `form`, `chart` or `webview` (`manifest/views.go`: `PanelViews`, `TabViewKinds`); `view/resolve` answers a view model (5 s); items have `id`, `label`, `description`, `tooltip`, `icon`, `hasChildren`, `actions` (≤ 10, `{ id, label }`) and `command` (`host/views.go`); `view/action { view, key?, item, action }` reports a menu entry or a message's button; `view/refresh { view, key? }` makes Flint resolve again, keeping the nodes the user expanded (`ExtensionPanel.tsx`, `extviews/panel.go`); `view/visible` tells the extension what is on screen; `window/showMessage`, `window/showMessageRequest`, `window/openTab`, `window/openTerminal` and `agent/ask` are available to any extension. Everything in a view model is cleaned by Go before either renderer sees it (`cleanView`, `cleanResolved`), and an extension never sets a colour.

## Proposed contract additions

All additions are optional fields in view models and one optional parameter of `view/action`, so they stay within contract 1 (protocol.md, "Versioning": "new optional fields, new view kinds … announced in `initialize`'s `capabilities`"). **No manifest field is added**: panels and tab views keep their `view`, and everything new travels in the answer to `view/resolve`, which Go decodes and cleans as today. The only manifest-level change is that a build may refuse `webview` ([Deprecation](#deprecation-and-migration)).

Kubernetes needs A1–A5 and A8; the notes example needs A1, A6 and A7. Each addition is also useful beyond them (marked "general" with the reason).

### A1. Toolbar: controls above any declarative view

A row (or, in a narrow sidebar, rows) of controls between the panel's header and its content, for `tree`, `list`, `table`, `form` and `chart`, in panels and tabs. General: every "choose a scope, then see it" panel (cluster/namespace, connection/schema, account/region) needs this, and today has to fake it with a tree level or a form.

```json
{ "kind": "tree",
  "toolbar": [
    { "id": "context", "type": "select", "label": "Context", "value": "arn:aws:eks:eu-west-1:1234:cluster/prod",
      "options": [{ "value": "arn:aws:eks:eu-west-1:1234:cluster/prod", "label": "prod (1234)", "description": "current · aws:prod" },
                  { "value": "kind-dev", "label": "kind-dev" }] },
    { "id": "namespace", "type": "select", "label": "Namespace", "value": "default", "options": [ … ] },
    { "id": "use-current", "type": "button", "label": "Make this the kubeconfig's current context", "icon": "star" },
    { "id": "terminal", "type": "button", "label": "Terminal in this context and namespace", "icon": "terminal" },
    { "id": "view", "type": "choice", "label": "View", "value": "apps", "options": [{ "value": "apps", "label": "Apps" }, { "value": "resources", "label": "Resources" }] },
    { "id": "filter", "type": "filter", "label": "Filter" }
  ],
  "items": [ … ] }
```

| Field | Rules |
|---|---|
| `toolbar` | ≤ 8 controls, drawn in order; more are cut and the view says so |
| `id` | Required, unique in the toolbar, ≤ 64 characters |
| `type` | `select` (a menu; a search field appears when it has more than 10 options), `choice` (a segmented control, 2–5 options), `text` (a one-line field; Enter applies it), `button`, `filter`. An unknown type leaves the control out |
| `label` | Required, ≤ 100: the accessible name, the tooltip of a button, the placeholder of `text` and `filter` |
| `value` | `select`, `choice`, `text`: the current value (≤ 256 characters). A `select`/`choice` value that isn't an option shows no choice |
| `options` | `select`: ≤ 1,000, `choice`: ≤ 5; each `{ value (≤ 256, unique), label (≤ 100, default: value), description? (≤ 200) }` |
| `maxLength` | `text`: ≤ 256 (default 256) |
| `icon` | `button`: an icon name ([A8](#a8-icon-names)); without one, the label is the button |
| `disabled` | boolean |

What happens:

- **`select`, `choice`, `text`**: the user's choice is sent as `view/action { view, key?, item: "", action: <control id>, value: <new value> }` ([A5](#a5-viewaction-carries-a-value)). Flint shows the new value at once, and resolves the view again when the extension answers without an error, so the extension doesn't send `view/refresh` for it. An error answer is a toast (as for any `view/action` today) and the next resolve shows the extension's value. Flint sends only a value that is one of the options (`select`, `choice`) or within `maxLength` without control characters (`text`).
- **`button`**: `view/action { view, key?, item: "", action: <control id> }`, as a message's button does today; no resolve follows (the extension sends `view/refresh` when the click changed what is shown).
- **`filter`**: never sent to the extension. Flint filters what it shows, case-insensitively, on what it draws: a tree or list item's label, description and badge, a table's cell text. A tree item is shown when it or a descendant matches; the ancestors of a match are shown open. "Nothing matches." replaces an empty result; Escape clears the field. The filter text is kept across resolves of that panel or tab and is not saved. At most one `filter` per toolbar. In a `form` or `chart` a `filter` is left out.
- **Ids.** Control ids, banner action ids ([A2](#a2-banners-notices-with-buttons-above-the-content)) and a message's action ids all arrive as `view/action` with `item: ""`. Flint drops a control or banner action whose id repeats one already in the answer.

Renderers:

- **Web** (`ExtensionPanel.tsx` for trees and lists, `DeclarativeView.tsx` for the rest): a new `ViewToolbar.tsx` under the `PanelHeader`, from `@flint-ide/ui` components the Kubernetes page already uses (`webview/Pickers.tsx`: `Combobox` for `select`, `Segment` for `choice`, `Input` for `text` and `filter`, `IconButton` with `Tooltip` for `button`). Controls wrap onto as many rows as the width needs. The filter's matching is a pure function in `lib/viewFilter.ts` with tests.
- **Native** (`extviews`): `toolbar.go` lays the controls out in `Panel.Layout` between `header` and the body: `select` is a clickable that opens a `component.Menu` (as `menu.go` does) with a `widget.Editor` above the entries when there are more than 10; `choice` is a row of `widget.Clickable`s; `text` and `filter` are single-line `widget.Editor`s (`Submit: true`); `button` an icon button in a `component.TipArea`. The filter is `filtermodel.go`, a pure model tested like `tablemodel.go`, and must give the same results as `viewFilter.ts` (one shared table of cases in both test suites).

### A2. Banners: notices with buttons above the content

Up to 3 lines between the toolbar and the content, each with a severity, plain text and buttons. General: sign-in expired, partial results, "refreshing…", a warning that doesn't replace the whole view (a `message` view does, and loses the content).

```json
"banners": [
  { "severity": "error", "text": "You must be logged in to the server (Unauthorized)", "actions": [{ "id": "aws-refresh", "label": "Refresh AWS credentials (prod)" }] },
  { "severity": "info", "text": "AWS prod: refreshing…", "busy": true },
  { "severity": "info", "text": "Not shown (no access): jobs, ingresses" }
]
```

| Field | Rules |
|---|---|
| `banners` | ≤ 3; more are cut |
| `severity` | `info` (default), `ok`, `warning`, `error`: the colour, from the theme (as decorations and badges, protocol.md "Table views") |
| `text` | Required, ≤ 2,000, plain text; line breaks kept, other control characters removed |
| `actions` | ≤ 3, `{ id (≤ 64), label (≤ 60) }`; a click sends `view/action { item: "", action: id }` |
| `busy` | A spinner before the text |

Renderers: web, a `ViewBanners.tsx` of `Alert` and `AlertDescription` with link `Button`s (the components of `webview/Notices.tsx`); native, `banner.go`, a tinted box with `Look.Severity` (as table badges, `extviews/table.go`) and clickables.

### A3. Trees: inline children, first state, severity, badge, tooltips with line breaks

Items of a `tree` (and, where it makes sense, a `list`) gain:

| Field | Rules |
|---|---|
| `children` | Tree only. The item's children, inline, same item shape. An item with `children` is never resolved with `parent`; `hasChildren` without `children` stays lazy, as today. Depth ≤ 8 (deeper children are dropped and the view says so). **All items at all levels count towards the 5,000** of protocol.md, "view/resolve"; ids are unique across the whole answer |
| `expanded` | Tree only. Whether the node is open the first time Flint sees its id. After the user opens or closes it, the user's choice wins for the life of the panel, across resolves (as `ExtensionPanel.tsx` and `extviews/panel.go` already keep expanded ids) |
| `severity` | `info`, `ok`, `warning`, `error`: colours the item's icon. With `severity` and no `icon`, the icon is `dot` |
| `badge` | ≤ 40 characters, drawn right-aligned as a pill in the item's `severity` colour (neutral without one). Plain text |
| `tooltip` | Line breaks are kept (≤ 2,000 as today); other control characters are still removed |

Why each is general: inline children let a resolve that already has the whole answer (one `kubectl` overview, one Engine API list) send it in one message instead of one `view/resolve` per node, each with the 5 s limit; `expanded` lets "unhealthy first and open" be shown without the user digging; `severity`/`badge` are the tree's equivalent of a table's badge column, which exists; multi-line tooltips match decorations' `hover`, which keeps line breaks (protocol.md, "Editor decorations").

Renderers: web, `ExtensionPanel.tsx` builds rows from `children` instead of calling `API.Resolve`, passes `badge` and a coloured `icon` to `TreeRow` (which has `badge` and `actions` slots, `ui/src/TreeRow.tsx`); native, `items.go` gets the same (a pill like `tableView.badge`, the icon tinted with `Look.Severity`), and the expanded-ids logic of `panel.go` takes `expanded` as its default.

### A4. Actions: separators, danger, inline buttons

`actions` entries (items, table rows, the table's own) gain three optional fields:

| Field | Rules |
|---|---|
| `separator` | A line before this entry in the menu |
| `danger` | The entry is drawn as destructive (the web `Dropdown`'s `danger`, `components/ui/Dropdown.tsx`) |
| `inline` | Also shown as a small button on the row, on hover and keyboard focus; at most 2 per row (more stay in the menu only) |

`danger` only changes the drawing: Flint asks nothing. An extension that wants a confirmation asks with `window/showMessageRequest`, as Docker does. The limit of 10 entries stays (see Open questions). Renderers: web, `openContextMenu` entries with `danger` and separators, and `TreeRow`'s `actions` slot for inline ones; native, `menu.go` gains separators and a danger colour, `items.go` draws inline buttons.

### A5. `view/action` carries a value

```json
{ "jsonrpc": "2.0", "id": 9, "method": "view/action", "params": { "view": "flint.kubernetes.panel", "item": "", "action": "namespace", "value": "payments" } }
```

`value` is present only for a toolbar control with a value (A1): a string. Everything else about `view/action` is unchanged (answer `null`; an error is a toast). An extension that doesn't know the field ignores it (protocol.md, "Versioning": "Unknown fields are ignored"). `host.ViewAction` gains a `value` argument (≤ 256 characters, checked against the control Flint last drew, kept per view and key the way forms are, `formCache` in `host/richviews.go`).

### A6. Tab title from the view model

A view model for a tab may carry `"title"` (≤ 100, plain text); Flint sets the tab's title to it (the frontend's `retitleTab`, `store/editor.ts`). Today only `window/openTab` sets a title, and calling it again also focuses the tab and resets its state (`openContributed`). Ignored for panels.

### A7. Forms in tabs: unsaved state, Save, longer text

- **Unsaved dot.** In a tab, Flint marks a form's tab dirty while any value differs from the one it last drew, and clears it after an accepted submit (protocol.md, "form/submit"). Like a webview's `setDirty` today, it only draws the dot: closing a contributed tab doesn't ask (`requestCloseTab`, `EditorArea.tsx`, asks only for file and merge tabs).
- **Save submits.** A form with `"save": true` is submitted by Flint's Save shortcut (⌘S / Ctrl+S) while its tab is focused, as if its button were pressed.
- **Longer text.** A `multiline` field's `maxLength` may be up to 262,144 (256 KiB) instead of 4,096; all values of one submit stay within 1 MiB (`maxFormValues`). Single-line fields keep 4,096 (the settings schema's limit, `manifest/schema.go`).

Renderers: web, `ViewForm.tsx` and `formModel.ts` (compare with the initial values, Mod+S handler); native, `form.go`/`formmodel.go` (the same comparison, and the native host routes its Save key to the focused form).

### A8. Icon names

Item and toolbar icons are Flint's set (protocol.md, "contributes.panels": `files`, `search`, …, `puzzle`). Add `dot`, `star`, `plus`, `alert`, `sparkles`. Both renderers map them: web, `components/ui/icons.ts` (Lucide); native, `IconFor` in `extviews/look.go` (Material icons; `sparkles` has no faithful glyph there, so `exact` is false, as for `branch` today).

### A9. Capabilities

`initialize`'s `capabilities` gains `"viewFeatures": ["toolbar", "banners", "treeChildren", "itemBadges", "actionStyles", "actionValues", "tabTitle", "formSave"]` (one name per addition, so a later Flint can add more). An extension checks it and, on a Flint without a feature it needs, answers with a `message` view ("needs Flint x.y or newer"). `capabilities.views` gains `"webview"` in builds that draw webviews, and lacks it where they don't.

### Limits and errors, together

- New limits: 8 toolbar controls, 1,000 options per `select`, 5 per `choice`, values ≤ 256, 3 banners with 3 actions, tree depth 8, a badge ≤ 40, 2 inline actions per row, a multiline field ≤ 256 KiB. Existing limits are unchanged: 5,000 items in an answer (now counted across levels), 4 MiB per message, `view/resolve` 5 s, `view/action` 30 s.
- **No new error code.** As for every view model today, Flint cuts and drops instead of failing (protocol.md, "view/resolve": "Everything in a view model is checked and cut to its limits by Flint before it is drawn"), and `flint-extcheck` fails on anything it had to cut. A `view/action` value Flint refuses never reaches the extension; the user sees the control return to its value.

### Not proposed

- **`markdown`, `cards`, `stack`** (extensions.md, "Component catalog") are not needed by the inventory and stay refused.
- **Double-click / Enter on a tree item** (Kubernetes: logs on a pod, rollout status on a workload). An item's `command` runs on click today; Kubernetes moves these to the menu and inline buttons. See Open questions.
- **A per-row busy spinner.** The extension sets the row's `badge` to "restarting…" and sends `view/refresh`.
- **A "window focused" notification** (the Kubernetes page re-reads AWS credentials on focus). The panel's timer while visible re-reads them every 30 s already (`AWS_EVERY_MS`, `webview/store.ts`).
- **Colours, HTML, scripts.** Nothing here lets an extension set a colour or send markup.

## Deprecation and migration

### Contract version

`contract` is a major version, and a Flint supports exactly one (`manifest.Contract = 1`; `contractError`, `manifest/manifest.go`; protocol.md and extensions.md, "Versioning"). Raising it to 2 to remove webviews would make every contract-1 extension uninstallable, including the many data-only language and theme extensions that never used a webview. The proposal therefore **keeps contract 1** and treats `webview` like the other view kinds a given Flint may lack: protocol.md, "initialize", already says a Flint without `table`, `form` or `chart` refuses a manifest that declares one, and `checkDeclarative` refuses kinds a build doesn't draw. Whether removing a kind counts as additive is the maintainer's call (Open questions).

### What each build does

- **Wails build (today's desktop and server builds):** webviews keep working, unchanged, and are **deprecated**: protocol.md says so in "Webviews" and points at this document; `flint-extcheck` prints a warning for each webview (not a failure); Settings ▸ Extensions shows "uses a webview, which future versions of Flint won't show" on the extension's card.
- **Native build (Gio, if it goes ahead):** refuses webviews. The host gets an option (e.g. `host.Options.Webviews bool`, set by the Wails host only); without it, installing a manifest with a webview panel or tab view fails with "shows its own UI (a webview), which this build of Flint can't show", and an installed one is listed but not usable (`ext.usable()`), with the same sentence. `manifest.Load` itself stays build-independent, because `flint-extindex` and `flint-extcheck` use it. `capabilities.views` lacks `webview`. `extviews`' placeholder stays as the drawing of such a view if one is ever reached.
- **Headless:** draws nothing, so nothing changes.

### Timeline (a proposal, in releases rather than dates)

1. **Release N:** the additions (A1–A9) in Flint, both renderers, docs and checker; webviews deprecated in the docs and the checker's warnings.
2. **Right after N:** `flint.kubernetes` 0.3.0 and the converted notes example; the extensions repository stops needing `cmd/flint-webview`.
3. **Native build, whenever it ships:** refuses webviews from its first release.
4. **Wails build:** keeps webviews for at least two releases after N. Removing them there (and `cmd/flint-webview`, the bridge and `WebviewFrame.tsx`) is a separate decision.

### flint-ide/extensions: `kubernetes`

- **Manifest:** the panel becomes `"view": "tree"` (no `webview`); `version` 0.3.0 (a user-visible change, CLAUDE.md "Manifest"). Permissions, `run.env`, the setting and the agent tool are unchanged.
- **Process:** `view/resolve` builds the view model from what `requests.go` already computes: the toolbar from `contexts`, `namespaces` (a `text` control when listing namespaces is forbidden, as `NamespacePicker` falls back today), the ★ and terminal buttons, the Apps/Resources `choice` and a `filter`; banners for the AWS status (`awsProfile`, with Refresh / Log In actions), an auth error with its fix, and `partial`; items with inline `children` for apps (problems as `error`/`warning` child lines, ingresses, services, workloads, pods) or for the four Resources sections, `expanded` for unhealthy apps, `severity` and `badge` from the tones and badges `webview/kube.ts` computes today (moved to Go), multi-line tooltips. `view/action` replaces the page's `webview/request` methods: control changes (`context`, `namespace`, `view`) update and save `state.json` (`state.go`, unchanged on disk); buttons and row actions run what `requests.go` runs; restart, undo, delete and scale to 0 ask with `window/showMessageRequest` first (the texts of `webview/actions.ts`); results are toasts (`window/showMessage`). `view/visible` starts and stops a timer of `refreshSeconds` that sends `view/refresh`; `settings/changed` restarts it. Because `view/resolve` has 5 s and `kubectl` on a slow cluster can take longer, the process answers from its last overview with a busy banner and sends `view/refresh` when a fresh one arrives. The AWS refresh's end (`webview/post { type: "aws" }` today) becomes a toast plus `view/refresh`. A Flint without the `viewFeatures` it needs gets a message view.
- **Removed:** `webview/`, `ui/panel.html`, the page-rebuild step in `.github/workflows/ci.yml`, the README's "The panel's page" section; the README's table (Contract row: the Flint release with `viewFeatures`; it also says Version 0.2.0 while the manifest says 0.2.1) and "What it adds" are rewritten. The root README's row ("in its own webview") changes.
- **Behaviour that changes:** double-click shortcuts (logs, rollout status) become menu entries or inline buttons; "N more…" under an app's problems goes (all problems are child lines, filterable); confirmations are Flint's native question instead of the page's dialog; the context hint (`current · aws:…`) becomes the option's `description`.
- **Tests:** `main_test.go` covers `view/resolve` (toolbar, banners, children, cuts), each `view/action`, the refresh timer and the questions, with the fake kubectl; `-race` as today.

### Flint: `examples/extensions/notes`

- The list panel becomes `"view": "list"`: a click on an item runs its `command`, and every command is also a palette command (protocol.md, "contributes.commands"), so the example adds `example.notes.open` run with `args: { id }` (from the palette, without args, it answers an error). Plus a toolbar `button` **New**, and `view/refresh` instead of `webview/post`.
- The note tab becomes `"view": "form"`: fields `title` and `text` (`multiline`, `maxLength` 262,144), `"save": true`, `"title"` in the answer, `form/submit` saves and sends `view/refresh` for the list.
- The webview conformance test (`host/webview_conformance_test.go`) keeps testing webviews while the Wails build has them, so the current notes extension moves to `host/testdata` (e.g. `testdata/webviewext`) and the example becomes the declarative one, driven by the existing declarative conformance tests.
- protocol.md's "Webviews" stops pointing at `notes` as the example of webviews.

## Implementation plan

Each step is one pull request that leaves Flint shippable.

1. **Host model and cleaning.** `host.View` gains `Toolbar`, `Banners`, `Title`; `Item` gains `Children`, `Expanded`, `Severity`, `Badge`; `Action` gains `Separator`, `Danger`, `Inline`. `cleanView`/`cleanResolved` clean them with the limits above (items counted across levels, tooltips keep `\n`); `ViewAction` takes a value checked against the last drawn toolbar (a cache like `formCache`); `capabilities.viewFeatures`. Tests in `richviews_test.go` and against `testdata/testext`.
2. **Forms.** Multiline `maxLength` to 256 KiB, `save`, and the docs of A7. `richviews_test.go`, `formModel.test.ts`.
3. **Docs.** protocol.md: the new fields in "view/resolve", "Table views", "Form views", "view/action", "initialize"; the deprecation note in "Webviews"; extensions.md: "Component catalog" and the "Separate packages" table corrected (Docker and AWS are trees). Could be merged into steps 1–2; listed apart so the reference is reviewed on its own.
4. **Checker.** `cmd/flint-extcheck`: fail on cut toolbars, banners and children; send each value control its own current value back through `view/action` (never press buttons, which act); warn on webviews.
5. **Web renderer.** `ViewToolbar.tsx`, `ViewBanners.tsx`, `lib/viewFilter.ts` (with tests), inline children, badges, severity, inline and danger actions in `ExtensionPanel.tsx` and `DeclarativeView.tsx`; `retitleTab` from `title`; the form's dirty state and Save; icons in `icons.ts`. Possibly two pull requests (toolbar and banners; tree and actions).
6. **Native renderer.** `extviews`: `toolbar.go`, `banner.go`, `filtermodel.go` (sharing the filter cases with step 5), children and badges in `items.go`, `menu.go` separators and danger, form dirty and Save, `IconFor` additions; headless tests as for the other models, and the demo checked with the new notes example.
7. **Examples.** Convert `examples/extensions/notes`, move the webview version to `host/testdata`, adjust `webview_conformance_test.go`.
8. **Build gating.** `host.Options.Webviews`, the install and `usable()` refusal, `capabilities.views` with `webview` only where drawn, the deprecation line in Settings ▸ Extensions. Only the native host leaves it off.
9. **flint-ide/extensions.** `kubernetes` 0.3.0 as described, after Flint release N (its Contract row and pull request name that release, CLAUDE.md "Git"); then remove the webview step from CI.
10. **Later, separately:** removing webviews from the Wails build, `cmd/flint-webview` and the webview bridge.

## Open questions

1. **Contract version.** Is refusing `webview` in some builds (and later in all) acceptable within contract 1, as proposed, or is it a breaking change that needs contract 2? If 2, should Flint support contracts 1 and 2 at once for a while, since today it supports exactly one and every data-only extension declares 1?
2. **The Wails build's end date for webviews.** Keep them as long as the Wails build ships, or remove them after a fixed number of releases even there?
3. **`flint.database`.** It was planned as webviews (SQL console with completions, editable grid, EXPLAIN). Does it stay a level-1 module in core (drawn natively by Flint itself in each UI), or is a richer declarative kind (an editor tab, an editable table) wanted later? Nothing here covers it.
4. **Filter on the client or in the extension?** Proposed: Flint filters what it draws, like table sorting. An extension-side filter (a `text` control) would also search what isn't loaded, at the cost of a resolve per keystroke.
5. **A default action on tree items** (`"default": "<action id>"`, sent on double-click or Enter like a table row's `command`)? It would keep Kubernetes' double-click shortcuts, and let the notes list open a note without a palette command that makes no sense without arguments. Not proposed to keep the set small.
6. **More than 10 actions per row.** A pod with several containers and ports approaches the limit (logs, a shell per container, describe, a port forward per port, delete). Raise to 20, or add submenus?
7. **Resolve timeout.** `view/resolve` has 5 s; Kubernetes' overview used `webview/request` with 30 s. The proposal relies on the extension answering from a cache and refreshing; should a view be allowed a longer resolve instead?
8. **Old Flint, new extension.** The index has `contract` but no minimum Flint version (site/extensions/index-format.md), so Flint ≤ N−1 would be offered Kubernetes 0.3.0 and show its "needs Flint x.y" message. Is that acceptable, or should the index and manifest gain a minimum Flint version?
9. **Names.** `viewFeatures` and its entries, `save` on forms, `inline` on actions, the new icon names: proposals only.
10. **Form presentation in tabs.** The notes page used a monospace, full-height text area. Should a multiline field have `monospace` and a "fill the tab" option, or is the form's look fixed?
11. **`@flint-ide/ui`'s public role.** protocol.md presents the kit for webview pages. Once no extension builds pages, does the kit stay a published package, or only Flint's own frontend library?
