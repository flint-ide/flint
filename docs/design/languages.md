# Languages: more built-in language servers, and any server the user configures

Status: design for version 1. This document is the contract for the implementation; where the code and this text disagree, fix one of them in the same pull request.

## Problem

Flint ships server specs for four languages: Go, TypeScript/JavaScript, Python and Rust (`internal/lsp/languages.go`, `specs`). For any other file type it has two answers:

- Install an extension that contributes the language (`internal/lsp/external.go`). Only a few extensions exist.
- Nothing. The status bar says *"Flint has no language server for this file type"*.

[Why Flint](../../site/why-flint.md) lists this under *When Flint isn't the right choice (yet)*: *"Your language isn't Go, TypeScript/JavaScript, Python or Rust. Other languages get editing and search, but no language server out of the box."* Most of the common languages have a language server that is one program on `PATH`. Flint only needs a spec for each, and a way for the user to name a server Flint doesn't know.

Reading the code turned up four more problems. Version 1 must fix them, because the feature depends on them:

1. **The built-in file types are listed in seven places.** In Go: `languageIDs`, `displayNames`, `builtinLabels` and `needsTrust`. In the frontend: `LSP_EXTENSIONS` in `lib/lsp.ts`, `LANG_BY_EXT` in `components/layout/StatusBar.tsx`, `builtinLanguages` in `lib/extensionTools.ts`, and `LABELS` in `components/settings/LanguageServersSection.tsx`. Adding twelve languages to all of them goes against principle 3 ("adding a language should mean adding one unit").
2. **The editor never opens a document for an extension's language.** `FileView.tsx` attaches the LSP client only when `lspSupported(path)` is true. That function checks the hard-coded `LSP_EXTENSIONS`. As a result, an extension's server starts only when something else asks Go about the file. A custom server would have the same bug.
3. **Rust files are not highlighted.** `lib/language.ts` has no `rs` entry, although `@codemirror/legacy-modes` (already a dependency) ships a Rust mode.
4. **`extensionTools.fileLanguage`** decides a file's language from its own copy of the built-in table. Once more languages are built in, it would hand `.rb` to an extension's debugger lookup while Go calls the file Flint's Ruby.

## What the user sees

### More languages out of the box

Opening a file of one of these languages starts its server in the background, as for Go today:

| Language (id) | File types | Servers, in the order tried | Install hint | Trusted folders only |
|---|---|---|---|---|
| C and C++ (`cpp`) | `.c` `.h` (languageId `c`); `.cc` `.cpp` `.cxx` `.hh` `.hpp` `.hxx` (`cpp`) | `clangd` | `brew install llvm   (or apt install clangd)` | no |
| Java (`java`) | `.java` | `jdtls` | `brew install jdtls   (or download from download.eclipse.org/jdtls)` | yes: imports run the Gradle or Maven build |
| C# (`csharp`) | `.cs` | `csharp-ls`, `OmniSharp -lsp` | `dotnet tool install --global csharp-ls` | yes: MSBuild evaluates the project files |
| Kotlin (`kotlin`) | `.kt` `.kts` | `kotlin-lsp --stdio`, `kotlin-language-server` | `brew install JetBrains/utils/kotlin-lsp   (or kotlin-language-server)` | yes: runs the Gradle build |
| Swift (`swift`) | `.swift` | `sourcekit-lsp` | `comes with Xcode and the Swift toolchain (swift.org/install)` | yes: SwiftPM runs `Package.swift` |
| Ruby (`ruby`) | `.rb` `.rake` `.gemspec` `.ru`; `Gemfile`, `Rakefile` | `ruby-lsp`, `solargraph stdio` | `gem install ruby-lsp` | yes: Bundler loads the folder's `Gemfile` |
| PHP (`php`) | `.php` | `intelephense --stdio`, `phpactor language-server` | `npm i -g intelephense   (or install phpactor)` | yes: phpactor runs tools named by the folder's `.phpactor.json` |
| Zig (`zig`) | `.zig` `.zon` | `zls` | `brew install zls   (or see zigtools.org)` | yes: runs the folder's `build.zig` |
| Lua (`lua`) | `.lua` | `lua-language-server` | `brew install lua-language-server` | yes: loads plugins named by the folder's `.luarc.json` |
| Bash (`bash`) | `.sh` `.bash`; `.bashrc`, `.bash_profile`, `.bash_aliases` (languageId `shellscript`) | `bash-language-server start` | `npm i -g bash-language-server` | no |
| YAML (`yaml`) | `.yaml` `.yml` | `yaml-language-server --stdio` | `npm i -g yaml-language-server` | yes: downloads the schemas the folder's files name |
| TOML (`toml`) | `.toml` | `taplo lsp stdio` | `cargo install taplo-cli --locked --features lsp   (or brew install taplo)` | yes: downloads the schemas the folder's files name |

A missing server works as today. The status bar shows ⚠, and its message is *"completion and go to definition for Ruby need a language server, and none is installed. Install one with: gem install ruby-lsp — then reopen the file"*. In an untrusted folder, a language in the last column shows the Restricted Mode message with its reason, as Rust and Python do today.

Bash runs without trust, like Go and TypeScript. C/C++ needs trust: clangd runs no compiler unless `--query-driver` allows one, and Flint never passes that flag, but it takes compile flags from the folder's `compile_commands.json` and `.clangd`, and a flag such as `-fplugin` or `-Xclang -load` could load code. bash-language-server parses the files and may run the user's own `shellcheck`. Anything that may run the folder's code, or fetch what the folder names, needs trust. That includes a server choice made in a project file (phpactor) and network fetches (the YAML and TOML schema catalogs).

**Highlighting.** The editor highlights these files with modes from `@codemirror/legacy-modes`, which Flint already depends on: `clike` (`c`, `cpp`, `java`, `csharp`, `kotlin`), `ruby`, `lua`, `swift`, and also `rust` (fixing the gap above). Shell, YAML and TOML are highlighted already. PHP and Zig get a server but no highlighting: `@codemirror/legacy-modes` has no mode for either, and `@codemirror/lang-php` would be a new npm dependency. Their files get a minimal language with only the comment syntax (`//` and `/* */`, plus `#` for PHP), so *Toggle Comment* works. This is the same fallback an extension language without a grammar gets.

**Not built in (left out).** These are listed in *Not yet* with the reason for each: Objective-C, Scala (Metals needs coursier), Elixir, Haskell, OCaml, Dart, Terraform, Dockerfile, JSON, HTML/CSS, SQL, Markdown, Vue/Svelte. The user can add any of them as a custom server (below).

### Custom language servers

**Settings ▸ Language Servers** gets a section, **Custom language servers**, below the built-in languages. It works like *Custom agents (ACP)*. It lists the configured entries and has **Add**. Each entry has these fields:

- **Language**: an id (`elixir`), the name used for the status bar and the server's process.
- **Name**: how messages name it (`Elixir`). Empty uses the id with a capital letter.
- **Extensions**: one per line, with the dot (`.ex`, `.exs`).
- **File names**: one per line, exact names (`mix.lock`).
- **Command**: a bare name looked up on the login `PATH` (`elixir-ls`) or an absolute path.
- **Arguments**: one per line (`--stdio`).
- **Remove**.

Every field is checked by Go as it is typed, through the same check that Save runs. An invalid entry shows its error under the field (*"command: path "bin/els" must be absolute (or a bare command name)"*). A note, not an error, shows when an entry is partly or wholly not used:

- *".ts is served by Flint's own TypeScript and JavaScript server; set that server in TypeScript and JavaScript above"*: a file type or language id that Flint serves itself.
- *"Replaces the Ruby language from the extension acme.ruby"*: the custom entry wins over an extension.

A custom server starts only in trusted folders, always, like a server from an extension. In an untrusted folder its message is *"Restricted Mode: a language server set in Settings may run the folder's code. To get completion and go to definition for Elixir, run Trust Folder …"*. When its command is not found, the message is *"the Elixir language server set in Settings ▸ Language Servers ▸ Custom language servers (`elixir-ls`) wasn't found. Install it or fix the command there, then reopen the file"*.

A file type Flint has no server for now ends its message with *"Add a server in Settings ▸ Language Servers ▸ Custom language servers, or install an extension that adds one"*.

Adding, changing or removing an entry restarts that language's servers for the open files, without a restart of Flint. A file already open in a tab gets the LSP client as soon as the entry is saved (see *Frontend*).

**Built-in languages in Settings.** With sixteen built-in languages, each language in *Settings ▸ Language Servers* becomes one row: its name, the **Enabled** switch and a disclosure (`<details>`) holding **Server**, **Extra arguments** and **Reset**. The disclosure is open when the language has non-default settings. The name comes from Go (`LanguageInfo.Label`), not from a frontend table.

### settings.json

```json
"customLanguageServers": [
  {
    "language": "elixir",
    "label": "Elixir",
    "extensions": [".ex", ".exs"],
    "filenames": ["mix.lock"],
    "command": "elixir-ls",
    "args": []
  }
]
```

The key is `customLanguageServers`, a top-level list next to `customAgents`, rather than the `lsp.servers` the issue suggested. It sits beside `languageServers`, which keeps configuring the built-in languages' servers. A built-in language is still configured only there (`languageServers.ruby.command`), so each server has one place to change it.

## Which language wins

A file's language is decided in Go (`languageFor`, `LanguageOf`) in three tiers. The first tier that claims the file wins. Within a tier, an exact file name beats an extension.

1. **Flint's own languages.** They always win, for their language ids and for their file types. A custom entry or extension that names a built-in id or file type is ignored for that id or file type, and Settings shows a note. The built-ins carry security knowledge that a generic entry doesn't: typescript-language-server is pinned to its own TypeScript, and each built-in has its own trust reason. To change a built-in's server, the user sets `languageServers.<id>.command`, which already exists. That gives one way to do it.
2. **Custom servers from settings.json.** They win over extensions, for the same language id and for the same file types. The user wrote the entry, so it is the user's explicit choice. An extension's server is a default someone else chose. An extension language whose id a custom entry takes is left out entirely, as an extension that names a built-in id is today.
3. **Extensions.** Between extensions, the first one listed wins (unchanged).

A collision with a built-in is a note, not a validation error, on purpose. A later Flint may add a built-in for a language a user configured themselves (for example `elixir`). If the collision were an error, that upgrade would turn the user's settings.json invalid, and every Save would be refused until they edited the file. As a note, the built-in quietly takes over, and Settings says so.

A conflict *within* the list is an error, because it is the user's own mistake and has no sensible winner: two entries with the same language id, or the same extension or file name in two entries.

Extensions that already contribute one of the new built-in languages (`ruby`, for example) yield to Flint's from now on, as they already do for Go. Their debuggers and test runners keep working, because they refer to the language by id, and the built-in ids are the usual ones (`ruby`, `java`, `csharp`, …). Two built-ins serve several ids with one server: C and C++ (`cpp`) and Bash (`bash`). For tools a file's language is its LSP languageId there (`c`, `cpp`, `shellscript`), so an extension that contributes `c` or `shellscript` keeps its debugger, test runner and decorations; `ToolByID` on the spec says so, and `lsp.LanguageOf` and the frontend's `toolLanguage` apply it. A user who preferred the extension's server sets `languageServers.ruby.command` to it. The documentation and the release notes say so.

## How it is built

### `internal/lsp`: one spec per language

`serverSpec` becomes the one unit that describes a built-in language. The separate maps are derived from it:

```go
type serverSpec struct {
	Language string            // "ruby"
	Label    string            // "Ruby": messages, Settings, LanguageOf
	// Extensions map a lower-case extension with the dot to the LSP languageId.
	Extensions map[string]string
	// Filenames map an exact file name to the LSP languageId.
	Filenames  map[string]string
	Candidates [][]string
	Install    string
	// Trust is why the server needs a trusted folder; "" runs it anywhere.
	Trust string
}
```

- `specs` gains the twelve entries in the table above, one literal each, in `languages.go`. The Go, TypeScript, Python and Rust entries move their extensions, labels and trust reasons into the struct.
- `languageIDs`, `displayNames`, `builtinLabels` and `needsTrust` are deleted. Two indexes, `builtinByExt` and `builtinByFilename`, are built once from `specs`, as package-level variables initialized by a small function. A test checks that no file type is claimed twice.
- The labels `displayNames` and `builtinLabels` disagreed on (*"TypeScript and JavaScript"* and *"TypeScript/JavaScript"*) become one label, *"TypeScript and JavaScript"*. Tests that quote the old text change with it.
- `Languages()` returns, per built-in, `LanguageInfo{Language, Label, Servers, NeedsTrust, Install}`. `Label` is new.
- `resolveCommand` is unchanged. It is a candidate list tried in order through the injectable `lookPath`, and the new specs only add data to it.

### `internal/lsp`: custom languages next to extension languages

The registry in `external.go` keeps two raw lists, `custom` and `extensions`. It also keeps the effective table built from them: `langs`, `byExt` and `byFilename`.

```go
// CustomLanguage is a language server the user added in settings.json
// ("customLanguageServers"). Command is already validated (settings).
type CustomLanguage struct {
	Language, LanguageID, Label string
	Extensions, Filenames      []string
	Command                    []string // program, then arguments
}

func SetCustomLanguages(list []CustomLanguage)
```

- `SetCustomLanguages` and `SetExtensionLanguages` each replace their own list and call one `rebuild()`. `rebuild` applies the tier rules above. It adds custom entries first, skipping built-in ids and file types, and then extension entries, skipping built-in and custom ids and file types. It computes the changed languages against the previous table and calls the restart hooks, as `SetExtensionLanguages` does today. Because custom entries shadow extension ones, a change to either list can restart a language of the other tier.
- In the effective table, a custom entry is an `ExtensionLanguage` with an unexported `custom bool` set. Its `Candidates` hold the one command line `[Command…]` and its `Source` is `"settings"`. `sameLanguage` also compares `custom`. The lookups (`extensionLanguageFor`, `extensionLanguage`, `LanguageOf`, `displayName`, `specFor`) work unchanged. The type's doc comment says that it covers languages from extensions and from settings. Renaming it is left for later, to avoid churn in `internal/features/extensions`.
- `CustomNotes(list []CustomLanguage) []string` returns, per entry, the note for Settings: which ids or file types a built-in takes, and which extension language it replaces (read from the current extension list). It contains no validation, which stays in `internal/settings`.
- **Defense in depth.** `SetCustomLanguages` drops an entry whose program contains `/` but is not absolute. Settings has already refused such an entry. This check keeps a caller that skipped validation from running a file of the project.

### `internal/lsp`: the manager

In `commandFor`, the trust decision and the not-installed message depend on the tier:

```go
switch {
case builtin:          reason = spec.Trust; gated = reason != ""
case l.custom:         reason, gated = customServerReason, true
default:               reason, gated = extensionTrustReason, true // extension
}
```

The existing rule that a non-default `languageServers` command for a built-in counts as custom stays. A custom language's not-installed message names the Settings section and the command, as quoted above, instead of saying *"install the one its extension names"*. `Open`'s message for a file type without a server names the custom section.

`languageServers` (`KnownLanguage`, `ChangedLanguageServers`) still covers only the built-ins, which now means sixteen languages. A custom language is turned off by removing its entry.

### `internal/settings`: `customLanguageServers`

A new file, `customlanguages.go`, follows `customagents.go`:

```go
type CustomLanguageServer struct {
	Language   string   `json:"language"`
	Label      string   `json:"label"`
	LanguageID string   `json:"languageId"` // empty: Language
	Extensions []string `json:"extensions"`
	Filenames  []string `json:"filenames"`
	Command    string   `json:"command"`
	Args       []string `json:"args"`
}
```

- `CheckCustomLanguageServer(c)` checks one entry:
  - `language` matches `^[a-z][a-z0-9-]*$` and is at most 32 characters.
  - `label` is at most 64 characters, trimmed, with no control characters.
  - `languageId` is empty or matches `^[a-z][a-z0-9.+-]*$`, at most 32.
  - There is at least one extension or file name, and at most 32 of them together.
  - Each extension matches `^\.[A-Za-z0-9][A-Za-z0-9_+-]{0,15}$`. Extensions are matched without regard to case.
  - Each file name matches `^[A-Za-z0-9._+-]{1,64}$` and is not `.` or `..`, so it has no `/`.
  - `command` is not empty and passes `agent.CheckPath`: no leading `-`, no control characters or surrounding spaces, a bare name or an absolute path, never a relative path.
  - `args` passes `lsp.CheckArgs`: at most 32, each non-empty, single-line and bounded.
- `validateCustomLanguageServers(list)` checks at most 16 entries, each entry, unique language ids, and that no extension (compared in lower case) or file name appears in two entries. It goes into the `Validate` table under the key `customLanguageServers`, after `languageServers`. An invalid hand edit of settings.json is therefore reported in the Settings banner with its key, as [settings-reload](settings-reload.md) describes, and a Save from the Settings tab is refused with the same sentence.
- `normalizeCustomLanguageServers` is the forgiving startup path. It keeps the valid entries up to the limit, drops a broken entry whole (half an entry could start the wrong command), and drops a later entry that repeats an id or file type.
- `Settings.CustomLanguages() []lsp.CustomLanguage` converts the entries for `lsp.SetCustomLanguages`. It fills in a default `LanguageID` and `Label` and lower-cases the extensions. `Clone` deep-copies the list.
- Collisions with built-in languages are *not* checked here, for the upgrade reason given above.

### App wiring (`app.go`, `api_settings.go`, `api_lsp.go`)

- At startup, after settings are loaded, the app calls `lsp.SetCustomLanguages(s.CustomLanguages())`. No server is running yet, so nothing restarts.
- In `applySettings`, when `!reflect.DeepEqual(prev.CustomLanguageServers, saved.CustomLanguageServers)`, the app calls `lsp.SetCustomLanguages`. The registry restarts what changed.
- `SettingsAPI.CheckCustomLanguageServers(list) []CustomLanguageCheck` returns `{error, note}` per entry, in list order. The list-level errors (the limit, a repeated id or file type) are given on the later entry. The binding is narrow and runs nothing: no `lookPath`, no process.
- `LSPAPI.FileTypes() []lsp.FileType` returns the effective table for the frontend: `{language, label, extensions, filenames, server}`, built-ins first, then custom, then extension languages. `server` is false for an extension language without a server.

### Frontend

- **`lib/fileTypes.ts`** (new, pure, tested) holds the cached table from `LSPAPI.FileTypes()`. It exposes `setFileTypes(list)` and `fileTypeFor(path) → { language, label, server } | undefined`, with the same precedence as Go: file name before extension, and the list order is the tier order. `store/lsp.ts` loads the table at startup and again on `settings:changed`. `features/extensions/store.ts` calls the same reload where it calls `setExtensionLanguages`. The store keeps a `fileTypesVersion` counter.
- **`lib/lsp.ts`**: `lspSupported(path)` becomes `fileTypeFor(path)?.server === true`, and `LSP_EXTENSIONS` is deleted. This also fixes the extension-language bug from the Problem section.
- **`FileView.tsx`**: the `lsp` memo also depends on `fileTypesVersion`, so a tab that is already open attaches the client once a matching custom server is saved.
- **`StatusBar.tsx`**: `LspWidget` looks up the file's language and label through `fileTypeFor`, and `LANG_BY_EXT` is deleted.
- **`lib/extensionTools.ts`**: `fileLanguage(path)` uses `fileTypeFor(path)?.language`, and `builtinLanguages` is deleted. `builtinDebug` and `builtinTests` are unchanged.
- **`lib/language.ts`**: new `byExtension` entries load `@codemirror/legacy-modes` modes:
  - `c` and `h` load `clike.c`.
  - `cc`, `cpp`, `cxx`, `hh`, `hpp` and `hxx` load `clike.cpp`.
  - `java` loads `clike.java`, `cs` loads `clike.csharp`, and `kt` and `kts` load `clike.kotlin`.
  - `rb`, `rake`, `gemspec` and `ru` load `ruby`; so do the `byName` entries `Gemfile` and `Rakefile`.
  - `lua` loads `lua`, `swift` loads `swift`, and `rs` loads `rust`.
  - `php`, `zig` and `zon` get the comments-only fallback (shared with `extensionLanguage`, which is moved into a small exported helper).
  - `.bashrc`, `.bash_profile` and `.bash_aliases` are added to `byName` as `shell`.
- **`components/settings/LanguageServersSection.tsx`**: the built-in rows use `info.label` and go into a `<details>` (as described above), and `LABELS` is deleted. A new `CustomLanguageServersSection.tsx` follows `CustomAgentsSection.tsx`, with its pure helpers in `lib/customLanguageServers.ts`: `EMPTY_CUSTOM_SERVER`, `withEntry`, `withoutEntry`, and `parseLines` / `formatLines` for the one-per-line fields. It checks through `SettingsAPI.CheckCustomLanguageServers` and shows the error and the note of each entry under it.
- **`lib/settings.ts`**: `customLanguageServers` in the type, an empty default, and a `coerceCustomLanguageServers` helper for untrusted JSON, as for `customAgents`.

### Settings and stored files

There is one new key in `settings.json`, `customLanguageServers` (above). Its default is `[]`. No new stored file is added, and no state.

### Command line

There are no new commands. Settings are files that the user and agents can edit (principle 4), and `flint` has no language-server commands today. *Not yet* records that this is still missing.

## Security

- **No shell.** A custom server starts with `exec.Command(argv[0], argv[1:]…)`, as every server does (`startServer`). The command and arguments are never joined into a command line.
- **The command can't be read as a flag or a project file.** `agent.CheckPath` refuses a leading `-`, control characters, surrounding spaces and relative paths. A relative path would resolve in the folder root, which is the server's working directory, and run the project's file. A bare name is looked up on the login `PATH` after `shellenv.Wait()`. `SetCustomLanguages` repeats the relative-path refusal.
- **Trusted folders only.** Every custom server is gated by `customServerReason`, whatever its command. Flint can't know what another program runs, which is the same rule as for extension servers (`extensionTrustReason`) and as for a non-default `languageServers` command. Retrust starts held-back custom servers like any other (`Manager.Retrust` looks only at `ErrRestricted`).
- **Built-in trust is per language.** Every new built-in whose server may run the folder's code, run a tool the folder names, or fetch what the folder names has a `Trust` reason. Only `cpp` and `bash` run without trust, for the reasons given above. A test pins the exact set of languages that run without trust, so adding a language to it is a reviewed decision.
- **Built-ins can't be replaced from a project.** `customLanguageServers` lives only in the user's `settings.json`, never in the repository. Built-in ids and file types can't be taken over by a custom entry or an extension.
- **Bounded input.** The limits above cover the entry count, the number of file types, the lengths and the argument count. The check binding runs nothing.
- **No new dependency.** The highlighting uses `@codemirror/legacy-modes`, which Flint already has. Nothing is added to `package.json` or `go.mod`.

## Tests

Go tests are table-driven, next to the code. None needs a real server: `lookPath` is injected, or a fake server is put on `PATH` (`gopls_test.go` shows how).

- **`internal/lsp/languages_test.go`**:
  - `resolveCommand` for every new spec. With `lookPath` finding only the second candidate (`OmniSharp`, `kotlin-language-server`, `solargraph`, `phpactor`), the result is its absolute path plus its own arguments (`-lsp`, `stdio`, `language-server`). With nothing installed, the result is `!ok`.
  - Every spec has a label, at least one candidate and an install hint.
  - No extension or file name is claimed by two specs.
  - `languageFor` returns the right language and languageId for every built-in file type: `.h` gives `cpp`/`c`, `Gemfile` gives `ruby`/`ruby`, `.sh` gives `bash`/`shellscript`, and matching is case-insensitive (`.CPP`).
  - The set of languages without `Trust` is exactly `{go, typescript, cpp, bash}`.
- **`internal/lsp/external_test.go`** (merging), a table over the built-in, custom and extension lists:
  - A custom entry naming `go` is ignored.
  - A custom `.ts` is ignored and its other file types are kept.
  - A custom `ruby` is ignored now that Ruby is built in.
  - A custom `elixir` wins over an extension's `elixir`, and the extension language is left out.
  - A custom `.ex` wins over an extension's `.ex` with another id.
  - A custom file name beats an extension's extension.
  - An extension's `.rb` is ignored.
  - Removing a custom entry brings the shadowed extension language back.
  - The restart hook receives exactly the changed languages, including a shadowed extension language when a custom entry appears or goes away.
  - `CustomNotes` returns the right note for each entry.
- **`internal/lsp/trust_test.go`** (the trust rule):
  - A custom server in an untrusted root gives `ErrRestricted` with `customServerReason`, even when its command is a known server's name (`gopls`).
  - In a trusted root it gives the custom argv with its arguments.
  - A custom server not found gives `ErrNotInstalled` with a message naming the Settings section and the command.
  - `Retrust` starts a held-back custom server.
  - The new gated built-ins (`java`, `ruby`, `yaml`, …) are held back with their reason.
  - `cpp` and `bash` start untrusted.
- **`internal/settings/customlanguages_test.go`**:
  - `CheckCustomLanguageServer` refuses: an empty or bad id; a bad label; no file types; a bad extension (`ex`, `.a/b`, `.` plus 17 characters); a file name with `/` or `..`; an empty command; `-x`; `bin/els`; `./els`; a command with a newline or surrounding spaces; and bad arguments (empty, multi-line, 33 of them).
  - It accepts a bare name, an absolute path and a mixed-case extension.
  - `validateCustomLanguageServers` refuses 17 entries, a repeated id, and `.ex` in two entries (also as `.EX`).
  - `normalizeCustomLanguageServers` drops broken and repeated entries whole and keeps the rest in order.
  - The `Validate` table reports `customLanguageServers` as the key.
  - `CustomLanguages()` fills in the defaults and lower-cases the extensions.
  - `Clone` doesn't share slices.
  - `Parse` of a file with an invalid entry gives a `Problem` with the key.
- **App**: saving a changed `customLanguageServers` calls `lsp.SetCustomLanguages` and restarts that language's server. A test with a fake server on `PATH` shows that the old process stops and a new one starts for the open document.
- **Frontend** (`node:test`):
  - `lib/fileTypes.test.ts`: precedence (a file name before an extension, list order), case-insensitivity, `server: false` for an extension language without a server, and an empty table.
  - `lib/customLanguageServers.test.ts`: `withEntry`, `withoutEntry`, `parseLines` and `formatLines`.
  - `lib/settings` coercion of `customLanguageServers`: wrong types are dropped, and the default is `[]`.
  - `lib/language` has a test that every new extension resolves to a loader (it checks the map, without importing the modes).

## Documentation

- **`site/why-flint.md`**: the bullet becomes *"Your language has no language server Flint knows. Flint starts servers for Go, TypeScript/JavaScript, Python, Rust, C/C++, Java, C#, Kotlin, Swift, Ruby, PHP, Zig, Lua, Bash, YAML and TOML when they are installed, and you can add any other server in Settings; PHP and Zig get no syntax highlighting yet, and a language without a server gets editing and search only."*
- **`README.md`**: the *Language servers* line lists the languages instead of the four server names, and mentions custom servers.
- **`docs/FEATURES.md`**:
  - Under *Language servers (LSP)*: the language table in short form, custom language servers, and the precedence rule.
  - Under *Settings ▸ Language Servers*: the sixteen languages, the disclosure rows and the custom section.
  - Under *Restricted Mode*: the new gated languages.
- **`site/guides/editor-and-navigation.md`** (the languages guide): the server table gets all sixteen languages with their install hints. It gains a section, *A language Flint doesn't know*, with the settings.json example, the precedence rule in plain words, and the note that custom servers start only in trusted folders. The Restricted Mode note lists the gated languages.
- **`site/guides/settings.md`** (Language Servers) and **`site/reference/settings.md`**: the `customLanguageServers` key, its fields and its limits. The `languageServers` row lists the new languages' servers.
- **`site/guides/restricted-mode.md`**: rows for the new gated languages, and C/C++ and Bash added to *"Everything else works"*.
- **`site/reference/troubleshooting.md`**: the install table gains the new languages. The Restricted Mode step names them.
- **`site/extensions/write-an-extension.md`**: *"Flint's own languages … always win"* lists the sixteen languages, and says that a user's custom server also wins over an extension's.
- **`docs/ARCHITECTURE.md`**: the Restricted Mode paragraph says that the LSP manager refuses servers whose spec has a `Trust` reason, plus custom and extension servers, in untrusted roots.

## Not yet

- **More built-in languages.**
  - Scala (Metals is installed and launched through coursier, not as one program).
  - Elixir (elixir-ls ships as a script inside a release archive).
  - Haskell (`haskell-language-server-wrapper` downloads GHC-specific binaries).
  - OCaml, Dart, Terraform, Dockerfile, JSON, HTML/CSS, SQL, Markdown and Vue/Svelte: each is possible, but none was asked for. Some need a toolchain-specific launcher, and some would duplicate the editor's own support.
  - Objective-C (`.m` and `.mm` clash with MATLAB and Mercury files, and clangd needs a compile database for it).

  Each can be added as a custom server today.
- **Highlighting for PHP and Zig.** This needs a grammar. That could be a simple-mode grammar written in Flint, or `@codemirror/lang-php`, which is a new npm dependency and needs an issue first. Custom languages get no highlighting either, unless an extension contributes a grammar for the same file type.
- **The tool check** (*Help ▸ Check Tools*, `internal/tools`) still lists only the four original servers. Listing sixteen languages as "missing" for everyone would bury the tools that matter. A later version could list a language's server once a file of that language has been opened.
- **Per-entry on/off, extra arguments and environment** for custom servers. An entry is turned off by removing it. There is no environment field, as for custom agents: settings.json is plain text.
- **Initialization options and `workspace/configuration`** for custom and new built-in servers (for example, turning off yaml-language-server's schema store). Flint sends none today, and every server runs with its defaults.
- **Project-level language servers** (in `.flint/`). These would be project code choosing a program to run, and they need their own trust design.
- **`flint` commands** to list language servers and their state. Agents read settings.json and `get_diagnostics` today.
- **"Installed at …" in the custom section.** Settings doesn't run `lookPath` for a custom command, and the first file of the language shows whether it was found.
- **Renaming `ExtensionLanguage`** to a name that covers custom languages too.
