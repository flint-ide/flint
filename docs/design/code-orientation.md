# Orientation in code

Status: built.

## Why

Reading code means moving between functions, and two questions come back all the time: "what am I in?" and "where was I?". A file's path in the status bar answers neither. The first needs the type and the function around the cursor and around the top of the editor; the second needs the places one has been to, by the name one remembers them by, which is the function and not the file.

## How

- **One outline.** `lib/outline.ts` holds a file's functions, types and members in a tree and answers what is around a position, what is next to an item and which function comes next. Breadcrumbs, sticky headers, Next / Previous Function and the trail ask only it.
- **Two sources.** A language server's document symbols, and rules over CodeMirror's syntax tree for the languages whose grammar Flint ships with rules for (`lib/outlineTree.ts`). The tree is there at once, in an untrusted folder too; the server's answer replaces it. Both become the same items, so a server that starts late changes little on screen.
- **Never while typing.** The outline moves with the text through the edits and is read again 700 ms after the last key, only in a tab that is shown. A long file's tree is finished in slices of 8 ms, and only when no server has answered by then.
- **Sticky headers are drawn by the browser.** One element of the scroller sticks to its corner, so scrolling never waits for a script; which lines it holds is worked out in the editor's measure phase from line heights, so folded lines and hints count as they are drawn. Their colors are the text's own. The editor is told what they cover, so the cursor doesn't end up below them.
- **The trail is a list of functions.** A place is the names around it and the cursor's place inside, so it survives edits above it, by an agent and on disk too. A visit is a jump (both ends) or an edit left standing for a second. Moving the cursor, switching tabs and stepping through functions are not visits. It lives beside Back and Forward in the editor store, and follows renamed and deleted files as they do.

## Choices

- Breadcrumbs and sticky headers are on by default: they add one line and nothing that asks for attention.
- The breadcrumbs name the file but not its folder, which the status bar shows.
- `⌥⇟` / `⌥⇞`, not IntelliJ's `⌥↓` / `⌃↓`: those move lines here and open Mission Control on macOS. `⌘E` and `⌥Home` are IntelliJ's keys for recent files and the navigation bar.
- The trail is not saved. What one looked at yesterday is rarely the question, and the file list, history and session already bring back the place.

## Left out

- Sticky headers in diffs: two sides scroll together there, lines are aligned across them and unchanged parts are folded, so a covered line would hide part of a change.
- The trail for files of a remote machine.
- Blocks (`if`, `for`) as headers: they take room from the text for less.
