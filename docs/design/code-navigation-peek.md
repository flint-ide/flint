# Code navigation: Peek, and one key for declarations and usages

Status: version 1. This document describes the behavior; where the code and this text disagree, fix one of them in the same pull request.

Two additions to navigation with a language server:

- **Peek** shows a definition, usages or implementations under the current line, in an editor that can be edited, without leaving the file.
- **Go to Declaration** does what is useful where the cursor is: from a use it goes to the declaration, from the declaration to its usages.

"Peek" here is always about code. Looking into an agent's chat from the dashboard has the same word (`AgentPeek`) and nothing else in common; the code calls this one `CodePeek`, and its commands name what they show (*Peek Definition*).

## One key

`⌘B`, `F12` and `⌘`-click ask the server for the definition of the name at the cursor. The answer decides (`declarationTargets`, `lib/declaration.ts`):

1. **The cursor is not in the definition**: go there. Several definitions are listed.
2. **The cursor is in the definition itself**: its usages. One is gone to directly, several are listed, and with none Flint says "No usages found for <name>".
3. **It is the declaration of an interface or of one of its methods, or a class's method**: its implementations are listed above its usages. They are never jumped to while hiding the usages, so a single implementation without a usage is a list of one.

"In the definition" compares the range the server gave with the position it was asked about, in the same document. Nothing is guessed from the text or the grammar.

Implementations are asked for only where the server's outline says that something can be implemented: an interface, or a member of an interface or class. gopls also answers the request for a concrete type, with the interfaces it satisfies, and those would be listed as its implementations.

A server without a capability narrows this, and never breaks it. Without usages there is only the definition, without implementations or an outline only the usages. Go refuses the two requests a server didn't announce (`definitionProvider`, `referencesProvider`), like the others.

The dedicated commands (Find Usages, Go to Implementation, Go to Type Declaration) work as before; Find Usages lists even a single usage. There is no setting for the old behavior: it was to stay where one is.

## The peek

| | macOS | Elsewhere |
|---|---|---|
| Peek Definition (the rules above) | `⌥F12`, `⌥Space` | `Alt+F12` |
| Peek Usages | `⇧⌥F12` | `Shift+Alt+F12` |
| Peek Implementations | `⇧⌘F12` | `Ctrl+Shift+F12` |

These are VS Code's keys, and IntelliJ's `⌥Space` on macOS. (Elsewhere `Alt+Space` opens the window's menu.)

One place is shown as code. Several have a list beside the code, or above it in an editor narrower than 620 px, grouped by file; `↑` `↓` show one, `↵` opens it in a tab, `Tab` goes to the code. At most 500 are listed, and Find Usages has them all.

Inside the peek the same keys go on from there: the next place replaces the shown one and joins the path in the header. The names in the path, the arrow and Back's shortcut (`⌘[`) go back, to the cursor's old position. At most 50 steps are kept. `⌘↵` opens the place in a tab, at the cursor; `⌘S` saves the file; `Esc` closes the peek and leaves the cursor and the scrolling of the editor around it as they were. An `Esc` that something in the code wants (completion, find, Vim's insert mode) goes there first.

A second peek replaces the first.

### One text, not a copy

The peeked file is an **ordinary file tab that is not drawn** (`addHidden`, `store/editor.ts`). Its view does what it does for every tab: loading and limits, saving, conflicts with the disk, the language server's document. The peek shows a **second editor of that tab's text** (`lib/sharedDocument.ts`): every change in one is applied to the other in the same step. So:

- a file that is already open shows its unsaved text, and an edit in the peek is an edit in its tab;
- a file that isn't open gets a drawn tab with the first edit, because unsaved text always has a tab to see it in;
- a file that was only read leaves nothing behind when the peek closes: not in the tab strip, the restored session, or what an agent is told about open tabs;
- a peek into the same file is a second editor of the text around it.

The second editor sends nothing about the document to the server. Its requests go through the first one's client, after that one's pending edits. When both show the same file, only the first asks for inlay hints, code lenses and semantic colors: the server's answers belong to one visible range per document.

The peek's undo knows what was typed since it opened. The tab's undo knows everything.

### In the editor around it

`lib/peekFrame.ts` puts an empty block under the line and lays the peek over it, inside the scroller but outside the text. It scrolls with the code, its fields are nothing CodeMirror could take for its own, and it lives on while its line is scrolled out of sight. Folding the line away closes it. An editor nobody peeked in carries none of this, and the peek's code is loaded on first use.

Editor commands from the palette and the menu act on the editor that has the focus, the peek's too (`commandView`). Commands that hand the file's selection to an agent (`⌘I`, `⌘L`) act on the tab's own editor.

### Remote files

In a remote file tab the peek shows files of the same folder on the same machine, in remote file tabs. The wire has no implementations and no outline, so Go to Declaration on a declaration gives its usages only.

## Not done

- Vim's `:w` and `:q` inside the peek: they say that only file and scratchpad editors can save or close. `⌘S` and `Esc` do it.
- The places of a list are those of the moment it was asked for. Editing lines above one doesn't move it.
- The peek has the height it opens with (45% of the editor, between 170 and 420 px).
