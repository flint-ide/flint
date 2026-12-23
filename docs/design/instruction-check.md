# Do the agent instructions still fit the code?

`CLAUDE.md` and `AGENTS.md` are written once and read by an agent in every session. When a folder is renamed or a make target goes, nobody notices: the agent looks for `docs/old.md`, doesn't find it, and searches or guesses. Flint can tell, because it can look the names up.

## What is checked

`internal/instructions` reads the instruction files: `CLAUDE.md`, `CLAUDE.local.md`, `AGENTS.md` and `AGENTS.override.md` in any folder, and the Markdown files in `.claude/rules` and `.flint/agents`.

| In the text | Reported when |
|---|---|
| A path in a code span (`docs/guide.md`, `cmd/tool/`) | Neither the repository's top nor the file's folder has it, and no file anywhere in the repository ends with it |
| A Markdown link, or an `@docs/x.md` import | The same places don't have it |
| `make x`, `npm run x` (also pnpm, yarn, bun), `npm test`, `task x`, `wails3 task x` | No Makefile, package.json or Taskfile in the repository has the name |
| `go run ./cmd/x`, `go test ./internal/x/...`, `./scripts/x.sh`, `bash scripts/x.sh` | As for a path |

Commands are read in code spans and in shell blocks (`bash`, `sh`, `zsh`, `console` …). Nothing is run, and no model is asked. It is only reading, so it works in Restricted Mode.

## Only facts

A wrong warning in a file nobody else checks costs more than a missed one. So Flint says nothing about:

- a path whose first folder isn't in the repository: `origin/main`, `application/json`, a path of another repository;
- two words with a slash and no extension (`docs/rename-things` may be a branch). `docs/rename-things/` and `./docs/rename-things` are paths;
- globs, placeholders (`<name>`, `docs/foo.md`, `your-page.md`), absolute paths, `~` and `..` in a code span;
- a name in a package: `internal/redact.Leak`, `internal/redact/Leak`;
- what git ignores: a build makes it;
- a sentence that speaks of examples, or of something created, removed or renamed;
- a folder that is there and empty (a submodule that isn't checked out), and links out of the repository;
- `make`, `npm` and `task` names when there is no such file, or one that includes others or has pattern rules;
- `task x` in a file that also has another program's `task` (`gh task list`).

Measured on 2026-12-23 with the 41 instruction files of 23 repositories at hand (Go modules that ship theirs, and Flint's extensions): 209 paths, links and commands, 8 findings, 0.4 seconds together. All 8 name something the folder really doesn't have; some of it may be in the repository but not in the published module. Before the rules for branches, packages and other programs' `task` were added, most of what the check said about Flint's own documentation was wrong.

## Where it shows

- **In the editor**: a warning under the name, through the [decoration sets](extensions.md) that extensions use too. Checked when the file opens and when it was saved or changed on disk, never while typing.
- **Settings ▸ Agent Context ▸ Instruction files**, and "Check Agent Instructions" in the palette: all files of the open folders.
- `flint file instructions [<path>] [--json]`. It reads only, so agents may use it.

**✦ Ask agent** puts the findings in the draft of the folder's chat. Flint changes nothing itself.

Opening a folder checks nothing. A check lists the repository's files at most once (`rg --files`, up to 200,000; a larger repository isn't checked) and only when a name isn't where the text says. A file is read up to 512 KB and has at most 200 findings, and a check of a repository ends after 20 seconds.

## Left out

- **Whether the instructions are right.** That needs judgment, so it is a question for an agent.
- **A missing runner file** ("there is no Makefile"): CMake and others make one.
- **Files of other tools** (`.cursorrules`, `copilot-instructions.md`): Flint doesn't start those agents.
- **A mark that goes away when the missing file is created.** It goes at the next save or when the file is opened again.
