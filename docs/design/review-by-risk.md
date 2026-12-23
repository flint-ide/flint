# Review by risk

Status: built for the changes of agent tasks.

## Why

A person reviews more code than they write, and an agent's change is listed by file name. The files where a person is needed stand between renames and formatting. The list should start with them, and say why.

## How

- **Go decides, once.** `risk.Order` takes the texts of the changed files before and after, and their coverage, and returns the files in order with section, reasons and changed blocks. The panel, the diff and `flint task diff` show that answer.
- **Fixed rules, no model.** The same change always gives the same order, and each reason names a fact: "no test ran lines 8–9", "changes exported total", "touches CI and builds". The most pressing reason decides the section: not run by tests, changed API, sensitive, large. More kinds of reasons come before fewer.
- **Changed and removed exports only.** A new export breaks nobody. Go's `internal/` and `main` packages export nothing to others. Declarations are compared as text without a type checker, so an unusual one can be missed; when the comparison gives up, the file says so.
- **Asked for on demand.** The order needs both texts of each file, so it is read only while a task's change list is open: at most 512 KiB per side and 16 MiB in all. The counts of all tasks stay as cheap as they were. A newer request cancels the one before.

## What the agent can't do

The agent wrote the change, and may have read these rules.

- "Generated" counts only when the name or header was there before the change. A new file is never mechanical.
- Only formatting changed when the tokens are the same (Go, JSON), or the lines are but for spaces around them (JavaScript, TypeScript, CSS, Java, C#; in Python only after them). A file where that could change a string over several lines is an ordinary change.
- Whether a file is binary is read from its bytes, not from `.gitattributes`.
- Coverage counts for exactly the text the tests ran. An edit afterwards makes it unknown.
- Nothing disappears: every section shows its count, every file is in exactly one, and the plain file order is one click away.

The agent can still write a test that runs a line without checking anything. "Tests ran this line" is all that is claimed.

## Left out

- Pull request views: they have patches, not whole texts, and no coverage of that code.
- Moving blocks inside a diff: a diff out of order is hard to read, so its places are listed instead.
- Blocks moved between files, and API changes that only a type checker sees.
- A score. A number would need explaining; a reason doesn't.
