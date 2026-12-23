# Call paths, and questions about code for agents and the command line

Status: implemented. Where the code and this text disagree, fix one of them in the same pull request.

## Problem

The [call hierarchy](languages.md) shows one level at a time. "How does `StartTests` reach `LoadLCOV`?" means opening branch after branch, and the tree ends at the first call through an interface. Agents in a Flint chat answer such questions with grep, although the language server that knows the answer already runs next to them, and `flint` could not ask at all.

## What the user sees

- **Find Call Path…** (`⌥⇧⌘H`, the editor's menu, the palette, and *Find path…* in an open call hierarchy) starts at the function at the cursor. The other end is picked by a symbol search; *reaches…* / *is reached from…* turns the question around. The answer has the look of the call hierarchy: each row goes to its call, chains that start the same share those rows, and "may call" marks a step that is decided when the program runs.
- **✦ Explain with agent** puts the chain and the code of its functions (at most 12 functions, 80 lines each) in the chat draft through `askAgent`: redacted, never sent by itself.
- **Agents** get two read-only tools, `query_code` and `find_call_path`, and **the command line** gets `flint code definition|usages|implementations|callers|calls|symbols|path`, all through the same functions (`internal/codenav`).

## The search

`codenav.FindPath` asks for the calls of the start and the callers of the end, always on the side with fewer open functions, level by level, so the shortest chain comes first. When both sides meet it finishes that level, and one more if that costs at most 50 functions, and answers with up to three chains. Every function is asked about once in each direction.

| Bound | Value |
|---|---|
| Functions looked at | 2,000 |
| Requests to the server | 5,000, four at a time |
| Time | 45 s, after the server started |
| Files a search has open at the server | 40, the one unused for longest is closed first |

**Interfaces.** A call hierarchy ends at an interface's method. The search asks `textDocument/implementation` there and goes on through each implementation inside the folder; from the other end it asks which interface methods a method implements, where the server says so. Such a step is "may call": which implementation runs, or whether that one ever does, is not known.

**When nothing is found** the answer says so and what it does know, never that there is no way:

- a function that is *used as a value* near the start (`handlers = { print: writeLine }`), with the place: who calls it from there can't be told;
- which functions with no known caller do reach the end;
- a limit that was reached, a server that has no call hierarchy, or no server at all.

**What a chain does not prove.** The servers name the declared function around a call. In Flint's own code, `lcovOf` returns a closure that calls `LoadLCOV`; gopls says `lcovOf` calls it, although the closure runs later. A chain is a way through the code, not a trace of a run. "Explain with agent" exists for the rest.

## Files that no editor has open

Servers answer about open documents. `lsp.Reader` opens a file at the server while it is looked at (`didOpen` with what is on disk) and closes it afterwards; a file an editor has open keeps the editor's text and version. A server that runs only for Readers is *quiet*: it sends the window no status, problems or messages and may apply no edits, and it stops after ten minutes without a question. When an editor opens a file of that language, the server becomes an ordinary one. At most three quiet servers run at a time.

Dev containers need nothing of their own: the Reader sits above `internal/lsp/place.go`, which translates paths, so answers name this computer's files.

## Who may ask

A language server can run the folder's code (TypeScript plugins, build scripts, macros), and it runs outside every sandbox. An agent or a script must not be able to use one as a way out, so the rules are stricter than for a person who opens a file:

| Case | Answer |
|---|---|
| The folder isn't trusted | Refused: Restricted Mode |
| The folder is, or is inside, the worktree of a confined agent (`sandboxedWorktree`) | Refused: a confined agent wrote it |
| The asking chat is confined, in any folder | Refused, and the tools are not offered |
| A chat of this folder is confined (the workspace sandbox) | Only a server that already runs is asked; none is started |
| Go, TypeScript/JavaScript with Flint's own server choice | A server may be started |
| Python, Rust, a server from the settings or an extension: `trust.go` gives a reason why it runs code, or Flint can't know | Only when it already runs, because someone opened a file |
| A file outside the caller's folder, also through a link, or in a confined agent's worktree inside it | Refused as an input, left out of an answer |

They are checked on every call, not only when a chat starts. Each refusal says why and, for agents, to search the files instead. `flint code` is a reading command, so like `flint file show` it asks nobody and doesn't look at who calls: an unconfined agent may ask about any trusted folder open in Flint, whose files it can read anyway. A confined agent can't call it, because the sandbox closes the folder with the command line's socket and token.

The editor's own Find Call Path uses the servers the editor uses, under the rules that hold for opening a file.

## Tools for agents

Every tool costs context in every chat, so there are two and not seven, and a chat is offered them only when a language server could answer about its folder. A symbol is `Name`, `Type.Name`, `file.go:Name` or `file.go:120` (the function around the line); a model doesn't count columns well. A name that fits several declarations answers with the candidates instead of a guess. An answer line is `path:line`, the enclosing function and the code; 40 lines unless asked for more (at most 200), and a cut answer says how many there are.

They count as reads (`agentsession.MCPReadTools`): they show only the chat's own folder, which the agent may read anyway. The switch is Settings ▸ Agent Context ▸ **Code** (`mcpServer.tools.code`), on by default.

## Left out

- **Interfaces declared outside the folder.** `io.Writer.Write` has hundreds of implementations and every chain would go through it.
- **Paths across open folders or languages**, for example from TypeScript through a binding into Go: no server knows them.
- **Following function values.** That needs data flow analysis; the answer names the place where the trail ends.
- **Remote file tabs**, like the call hierarchy.
- **Questions from a confined agent**, until a language server can run inside its sandbox.
