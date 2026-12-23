# Languages: four built in, the rest from extensions, and any server the user configures

Status: design for version 1. This document is the contract for the implementation; where the code and this text disagree, fix one of them in the same pull request.

## Decision

Flint's core has language servers for **Go, TypeScript/JavaScript, Python and Rust** and no others. Every other language comes from an **extension**: the official repository [flint-ide/extensions](https://github.com/flint-ide/extensions) already provides C and C++, Java, Ruby, PHP and more as data-only extensions, each with its grammar, language server, test runner and debugger. Three things make that work without the core growing a language table:

1. **Flint suggests the right extension** when a file's type is served by nothing (*Suggesting an extension*).
2. **Any other server can be set in Settings** (*Custom language servers*), for a language no extension covers or a server the user prefers to an extension's.
3. **The editor treats an extension's language like a built-in one**: it opens an LSP document for every file whose language has a server (*Frontend*).

### Why not more built-ins

Built-in specs for more languages are deliberately not added: a built-in always wins over an extension for its file types and ids, so each one would silently disable the extension of the same language (its server, grammar, test runner and debugger), and it would move the core towards a maintained list of toolchains, each with its own trust reasoning, which is what the extension repository is for.

## Problem

For a file type outside the four built-in languages Flint has two answers:

- An installed extension that contributes the language (`internal/lsp/external.go`).
- Nothing. The status bar says *"Flint has no language server for this file type"*, and the user doesn't know that an extension exists.

Reading the code found three bugs that stood in the way, and the fixes stay:

1. **The built-in file types were listed in seven places.** In Go: `languageIDs`, `displayNames`, `builtinLabels` and `needsTrust`. In the frontend: `LSP_EXTENSIONS` in `lib/lsp.ts`, `LANG_BY_EXT` in `components/layout/StatusBar.tsx`, `builtinLanguages` in `lib/extensionTools.ts`, and `LABELS` in `components/settings/LanguageServersSection.tsx`. Principle 3 says that adding a language should mean adding one unit. With four languages the single table is still the right shape: one `serverSpec` each, everything else derived.
2. **The editor never opened a document for an extension's language.** `FileView.tsx` attached the LSP client only when `lspSupported(path)` was true, and that checked the hard-coded `LSP_EXTENSIONS`. An extension's server therefore started only when something else asked Go about the file. A custom server would have had the same bug.
3. **`extensionTools.fileLanguage`** decided a file's language from its own copy of the built-in table, which could disagree with Go.

## What the user sees

### Built-in languages

| Language (id) | File types | Servers, in the order tried | Trusted folders only |
|---|---|---|---|
| Go (`go`) | `.go` | `gopls` | no |
| TypeScript and JavaScript (`typescript`) | `.ts` `.tsx` `.mts` `.cts` `.js` `.jsx` `.mjs` `.cjs` | `vtsls --stdio`, `typescript-language-server --stdio` | no |
| Python (`python`) | `.py` `.pyi` | `basedpyright-langserver --stdio`, `pyright-langserver --stdio`, `pylsp` | yes: the server runs the folder's interpreter |
| Rust (`rust`) | `.rs` | `rust-analyzer` | yes: build scripts and proc macros |

This is exactly what Flint did before, including trust and install hints. The server of each can be changed in Settings ▸ Language Servers (`languageServers`).

### Suggesting an extension

When a file is opened whose type no built-in, custom or installed extension language serves, the language server item in the status bar offers the extension of the default catalog that adds it:

> Install the C and C++ extension (flint.cpp) for completion and go to definition

Clicking it opens that extension's card in **Settings ▸ Extensions**. Its **Install…** button is the normal install flow with its native confirmation and permission list. **Nothing is installed silently, and the suggestion is never an install.**

The lookup reads only what is already on this machine, and never makes a request:

- the clone of the extensions repository (`catalog.Cached`: it neither clones nor fetches, and ignores a clone made from another URL), and
- the verified index cache, if the index was fetched before (`indexStore.current`). Its entries list the language file types (`languages` in an index entry, filled in by `flint-extindex` from the manifest; an index built before that field lists none).

Without either, or when no listed extension has a language for the file's extension or name, the message stays generic: *"Flint has no language server for this file type, so there's no completion or go to definition here. Install an extension that adds one (Settings ▸ Extensions ▸ Repository), or add a server in Settings ▸ Language Servers ▸ Custom language servers"*.

Rules of the lookup (`lsp.SuggestExtension`, table-tested):

- A file that a built-in, custom or installed extension language serves gets no suggestion, even if that language has no server (the language is installed; another extension would not help).
- An exact file name beats a file extension. Extensions match without regard to case. A dot file such as `.c` has no extension.
- The first offer that lists the type wins; the repository's entries come before the index's.
- Only languages with a server are offered (the message promises completion and go to definition).
- Extensions that are already installed, enabled or not, are not offered; the offers are cached for a minute.

### Custom language servers

**Settings ▸ Language Servers** has a section, **Custom language servers**, below the built-in languages. It works like *Custom agents (ACP)*: it lists the configured entries and has **Add**. Each entry has:

- **Language**: an id (`elixir`), used for the status bar and the server's process.
- **Name**: how messages name it (`Elixir`). Empty uses the id with a capital letter.
- **Extensions**: one per line, with the dot (`.ex`, `.exs`).
- **File names**: one per line, exact names (`mix.lock`).
- **Command**: a bare name looked up on the login `PATH` (`elixir-ls`) or an absolute path.
- **Arguments**: one per line (`--stdio`).
- **Remove**.

Every field is checked by Go as it is typed, through the same check that Save runs. An invalid entry shows its error under the field. A note, not an error, shows when an entry is partly or wholly not used: *".ts is served by Flint's own TypeScript and JavaScript server; set that server in TypeScript and JavaScript above"*, or *"Replaces the Ruby language from the extension acme.ruby"*.

A custom server starts only in trusted folders, always, like a server from an extension. In an untrusted folder its message is *"Restricted Mode: a language server set in Settings may run the folder's code…"*. When its command is not found, the message names the Settings section and the command.

Adding, changing or removing an entry restarts that language's servers for the open files, without a restart of Flint. A file already open in a tab gets the LSP client as soon as the entry is saved.

```json
"customLanguageServers": [
  { "language": "elixir", "label": "Elixir", "extensions": [".ex", ".exs"], "filenames": ["mix.lock"], "command": "elixir-ls", "args": [] }
]
```

`customLanguageServers` is a top-level list next to `customAgents`. `languageServers` keeps configuring the four built-in languages' servers, so each server has one place to change it.

## Which language wins

A file's language is decided in Go (`languageFor`, `LanguageOf`) in three tiers. The first tier that claims the file wins. Within a tier, an exact file name beats an extension.

1. **Flint's own four languages.** They win for their ids and file types. A custom entry or extension that names one of them is ignored for it, and Settings shows a note for a custom entry. The built-ins carry security knowledge a generic entry doesn't: typescript-language-server is pinned to its own TypeScript, and Rust and Python have a trust reason.
2. **Custom servers from settings.json.** They win over extensions, for the same language id and file types. The user wrote the entry; an extension's server is a default someone else chose. An extension language whose id a custom entry takes is left out entirely.
3. **Extensions.** Between extensions the first listed wins.

A collision with a built-in is a note, not a validation error, on purpose: a later Flint may add a built-in for a language a user configured themselves, and an error would make their settings.json invalid on upgrade. A conflict *within* the list is an error (the user's own mistake): two entries with the same id, or the same extension or file name in two entries.

## How it is built

### `internal/lsp`: one spec per built-in language

`serverSpec` is the one unit that describes a built-in language:

```go
type serverSpec struct {
	Language   string            // "python"
	Label      string            // "Python": messages, Settings, LanguageOf
	Extensions map[string]string // lower-case extension with the dot → LSP languageId
	Candidates [][]string
	Install    string
	Trust      string            // why the server needs a trusted folder; "" runs it anywhere
}
```

`specs` has four entries. `builtinByExt` is derived from it once, and a test checks that no extension is claimed twice and that exactly `go` and `typescript` run without trust (a reviewed decision, as before). `Languages()` returns `LanguageInfo{Language, Label, Servers, NeedsTrust, Install}`, so Settings takes its names from Go. The label of TypeScript is *"TypeScript and JavaScript"* everywhere.

A tool-language mapping (`ToolByID`: tools refer to a file by its LSP languageId rather than the server language) existed only for C and Bash. With four built-ins each file's tool language is its server language, so `ToolByID`, `toolLanguage` and `FileType.toolLanguages` are removed.

### `internal/lsp`: custom languages next to extension languages

The registry in `external.go` keeps two raw lists, `custom` and `extensions`, and the effective table built from them (`langs`, `byExt`, `byFilename`). `SetCustomLanguages` and `SetExtensionLanguages` each replace their list and call one `rebuild()`, which applies the tier rules and restarts the languages whose entry changed. A custom entry is an `ExtensionLanguage` with an unexported `custom` flag; its candidate is the one command line, and its source is `"settings"`.

`SetCustomLanguages` drops an entry whose program contains `/` but is not absolute (defense in depth: settings already refuses it). `CustomNotes(list)` returns the note per entry for Settings.

### `internal/lsp`: the suggestion

`suggest.go` holds `ExtensionOffer{ID, Name, Extensions, Filenames}`, `SetOfferSource(func() []ExtensionOffer)` (the source must not use the network), `SuggestExtension(path, offers)`, `OfferMessage` and `Explain(path) Status`. `Status` gets `Extension` and `ExtensionName` (empty when there is no offer). `Manager.Open` answers a file with no language with the same status. `LSPAPI.Explain(path)` is bound for the status bar, because the editor attaches no client to a file with no server.

`internal/features/extensions/offers.go` wires the source: `catalogOffers` turns the cached manifests (`catalog.Cached`) and the cached index into offers, and `offerSource` caches them for a minute and drops installed extensions. `module.go` sets it with `lsp.SetOfferSource`.

### The manager

In `commandFor`, the trust decision depends on the tier:

```go
switch {
case builtin:    reason = spec.Trust; gated = reason != ""
case l.custom:   reason, gated = customServerReason, true
default:         reason, gated = extensionTrustReason, true // extension
}
```

A non-default `languageServers` command for a built-in still counts as custom. A custom language's not-installed message names the Settings section and the command. `KnownLanguage` and `ChangedLanguageServers` cover only the four built-ins.

### `internal/settings`: `customLanguageServers`

`customlanguages.go` follows `customagents.go`. `CheckCustomLanguageServer` checks one entry: the id (`^[a-z][a-z0-9-]*$`, at most 32), the label (at most 64, no control characters), the optional `languageId`, at least one and at most 32 file types together (extensions `^\.[A-Za-z0-9][A-Za-z0-9_+-]{0,15}$`, file names without `/`), the command (`agent.CheckPath`: no leading `-`, no control characters, a bare name or an absolute path) and the arguments (`lsp.CheckArgs`). `validateCustomLanguageServers` adds the limit of 16 entries and uniqueness, and goes into the `Validate` table under `customLanguageServers`, so a bad hand edit is reported in the Settings banner and a bad Save is refused. `normalizeCustomLanguageServers` is the forgiving startup path: it drops a broken or repeated entry whole. `Settings.CustomLanguages()` converts the entries for `lsp.SetCustomLanguages`.

### App wiring

At startup the app calls `lsp.SetCustomLanguages(s.CustomLanguages())`; a saved change of `customLanguageServers` calls it again. `SettingsAPI.CheckCustomLanguageServers` returns `{error, note}` per entry and runs nothing. `LSPAPI.FileTypes()` returns the effective table (`{language, label, extensions, filenames, server, builtin}`: built-ins first, then custom, then extension languages), and `LSPAPI.Explain(path)` the status of a file with no language server.

### Frontend

- **`lib/fileTypes.ts`** holds the table from `LSPAPI.FileTypes()` with Go's precedence. `store/lsp.ts` loads it at startup, on `settings:changed` and when extensions change, and counts loads in `fileTypesVersion`.
- **`lib/lsp.ts`**: `lspSupported(path)` is `fileTypeFor(path)?.server === true`. **`FileView.tsx`** depends on `fileTypesVersion`, so an open tab attaches its client when an extension or a custom entry appears. **`lib/extensionTools.ts`**: `fileLanguage` uses `fileTypeFor`.
- **`lib/lspSuggestion.ts`** turns the answer of `Explain` into the item's text, tooltip (the message) and action; `store/extensionFocus.ts` opens Settings ▸ Extensions and scrolls the extension's card into view and outlines it. **`StatusBar.tsx`**: a file with no language server asks `Explain`; with an offer the item reads *Get C and C++* and its click opens the card. With no offer nothing is shown, as before.
- **`components/settings`**: the built-in rows use `info.label`; a new `CustomLanguageServersSection.tsx` with `lib/customLanguageServers.ts`, as for custom agents.
- **`lib/language.ts`** is as before, plus `rs` (a Rust mode that `@codemirror/legacy-modes` ships). Other languages are highlighted by their extension's grammar.

### Settings and stored files

One new key in `settings.json`, `customLanguageServers` (default `[]`). The index entry gains an optional `languages` list. No stored file or state is added.

## What the editor draws from a server

Inlay hints, semantic colors and code lenses are answers nobody asked for by hand: the editor wants them for the lines it shows, again after every edit and scroll. They have to be there without ever being in the way of typing, scrolling, start-up or a large file, so all three take one path. They work for built-in, custom and extension servers alike, because they depend only on what the server says it can do.

- **Go: `Manager.draw`** (`internal/lsp/draw.go`) runs such a request. A newer one of the same kind, an edit and closing the document cancel it, on the server too (`$/cancelRequest`). "Content modified" is asked once more after 200 ms. No server, no such capability and a cancelled request are nothing to report, so nothing pops up while scrolling.
- **Frontend: `lib/lspDraw.ts`** has one view plugin, used once per kind. It asks 350 ms after the last keystroke and 80 ms after the last scroll, for the viewport and 100 lines around it, and only when those lines aren't drawn yet and the tab is shown. An answer for a text that has changed since is dropped. What is drawn moves with the text until the next answer.
- **Capabilities come and go.** `client/registerCapability` and `unregisterCapability` are honored for every feature Flint has (`capabilities.go`), and tell the editor to ask again, as `workspace/…/refresh` and a restarted server do. An editor whose server has nothing to offer stops asking until then.
- **Ids, not objects.** What a later request needs back (a hint to resolve, a lens's command, a function of a call hierarchy) stays in Go under an id, like code actions. A new list replaces the ids of the one before it.
- **Bounds**: 2,000 hints, 20,000 tokens and 100 lenses per answer; 5,000 lenses and 2 million numbers of tokens kept per open document; 5,000 functions per call hierarchy.

Decisions per feature:

- **Inlay hints are off by default**, as they put text into the lines. Servers send few or none unless told to, so Flint's specs hold the settings that turn them on (`serverSpec.Settings`, which answers `workspace/configuration`, and typescript-language-server's `preferences`). With the setting off nothing is asked, so those settings cost nothing.
- **Semantic colors are on by default** and use the theme's `--syn-*` colors: a theme needs nothing new, and a file looks the same before and after its server is up, except where the grammar guessed wrong. Variables, parameters, operators and unknown types keep the grammar's color. Token modifiers (`readonly`, `deprecated`) are not used, because no theme variable stands for them.
- **Code lenses are on by default, after their line** instead of on a line of their own above it, which would move the text whenever an answer comes. The protocol lists them for a whole document; only the visible ones are resolved.
- **The call hierarchy** opens in a dialog in the look of Find Usages, the closest thing Flint has to it. A level is asked for when it is opened. vtsls leaves out the `data` of an item below the first level and then fails on it, so Flint passes on the parent's (`withDataOf`).

**A lens's command runs only through `workspace/executeCommand`, only by its id, and only if the server lists it as its own** in `executeCommandProvider`. The edits it causes are collected and applied like a code action's. A command that is meant for the editor is never guessed: Flint knows `editor.action.showReferences` (the usages list) and leaves the others out, which also keeps rust-analyzer's *Run* next to Flint's own ▶ away. A lens without a command is text. Because a lens can run the project's code (gopls: `go generate`), running one is refused in Restricted Mode, also for the servers that start there. The server's next message after a run is shown as its result; its other messages are still dropped.

## Security

- **No shell.** A custom server starts with `exec.Command(argv[0], argv[1:]…)`, as every server does.
- **The command can't be read as a flag or a project file.** `agent.CheckPath` refuses a leading `-`, control characters, surrounding spaces and relative paths. `SetCustomLanguages` repeats the relative-path refusal.
- **Trusted folders only.** Every custom server is gated by `customServerReason`, whatever its command, like an extension's server. Retrust starts held-back servers like any other.
- **Built-in trust is as before**: Python and Rust are gated, Go and TypeScript are not.
- **Built-ins can't be replaced from a project.** `customLanguageServers` lives only in the user's `settings.json`.
- **The suggestion installs nothing and asks nothing of the network.** It reads the local clone and the local verified index cache, shows a text, and opens a card. The install is the extension host's, with its confirmation and permissions. The index's `languages` are only for matching and sit inside the signed document; a malicious entry could at most name another extension, which still needs the user's confirmation.
- **Bounded input.** The limits above cover the entry count, the file types, lengths and arguments; an index entry has at most 20 languages of 50 file types each; `catalog.Cached` reads at most `MaxEntries` folders.
- **No new dependency.**

## Tests

Go tests are table-driven and need no real server (`lookPath` is injected).

- **`internal/lsp/languages_test.go`**: complete specs, no duplicate extension, exactly four built-ins, only `go` and `typescript` without trust, `languageFor` for every built-in file type, none of the extension languages' types is built in, first candidate wins.
- **`internal/lsp/external_test.go`**: the three tiers (a custom `go` or `rust` is ignored, a custom `.ts` is ignored and its other types kept, a custom `elixir` wins over an extension's, a custom file name beats an extension's extension, an extension's `.rs` is ignored, an extension may serve `.c`), restarts on change, `CustomNotes`, `FileTypes` order.
- **`internal/lsp/trust_test.go`**: a custom server is gated even when its command is `gopls`; Rust and Python are held back with their reasons; Go and TypeScript start untrusted; not-installed messages; `Retrust`.
- **`internal/lsp/suggest_test.go`**: file extension and exact file name, case, dot files, order of offers, built-in, custom and installed languages win (also an installed language without a server), no cache means no offer, the exact message, `Explain` and `Open` agree.
- **`internal/features/extensions/offers_test.go`**: offers from manifests and index (repository first, languages with a server only, lower-case extensions), installed extensions left out, the cache expiry, nothing cached.
- **`internal/extensions/catalog`**: `Cached` reads only the clone on disk, never clones, and ignores a clone of another URL. **`internal/extensions/index`**: `languages` parse, limits, and `EntryOf`.
- **`internal/settings/customlanguages_test.go`**: the checks, limits, normalization, the `Validate` key, `CustomLanguages()` and `Clone`.
- **Frontend** (`node:test`): `lib/fileTypes.test.ts` (precedence, case, no server, empty table), `lib/lspSuggestion.test.ts` (the message and action from a status, the generic message gives none), `lib/customLanguageServers.test.ts`, `lib/extensionTools.test.ts`, settings coercion.

## Documentation

`docs/FEATURES.md`, the languages guide (`site/guides/editor-and-navigation.md`), `site/guides/settings.md`, `site/reference/settings.md`, `site/reference/troubleshooting.md`, `site/guides/restricted-mode.md`, `site/extensions/write-an-extension.md`, `docs/ARCHITECTURE.md`, the README's language list and *When Flint isn't the right choice (yet)* in `site/why-flint.md` say: four languages in the core, the rest as extensions from the catalog, Flint suggests the right one, and any other server can be set in Settings.

A remote file's server is chosen by the remote, with these same rules: the daemon on the machine uses its own `languageServers`, `customLanguageServers` and extensions, and starts a code-running server only in a folder trusted there ([remote-workspaces-code.md](remote-workspaces-code.md)).

## Not yet

- **Hints, semantic colors, code lenses and the call hierarchy in remote file tabs.** The remote client doesn't relay them (see [remote-workspaces-code.md](remote-workspaces-code.md)), so those tabs have no key, menu entry or request for them.
- **References lenses for TypeScript.** Both servers have them off by default and Flint leaves them so: counting references for every member of a file is work for every edit.
- **Actions on a hint** (go to a type from its label, insert the type) and token modifiers.
- **Suggestions from the network.** The lookup is cached-only on purpose. A user who has never opened Settings ▸ Extensions ▸ Repository (and has no index cache) gets the generic message.
- **The tool check** (*Help ▸ Check Tools*, `internal/tools`) lists only the four built-in servers.
- **Per-entry on/off, extra arguments and environment** for custom servers. An entry is turned off by removing it.
- **Initialization options and `workspace/configuration`** for custom servers, so one that needs a setting for its hints shows none.
- **Project-level language servers** (in `.flint/`). They would be project code choosing a program to run, and need their own trust design.
- **`flint` commands** to list language servers and their state.
- **Renaming `ExtensionLanguage`** to a name that covers custom languages too.
