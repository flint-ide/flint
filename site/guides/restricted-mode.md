# Restricted Mode

Restricted Mode lets you open, read and search a folder you don't fully trust yet, without Flint running any of its code on its own. This guide explains what is restricted and why, how to trust and revoke a folder, and which protections apply everywhere.

## Why it exists

A downloaded archive or a fresh clone can carry configuration that runs programs: Git hooks, shell prompt hooks, language server build scripts, agent hooks. In a normal IDE, simply opening such a folder can run that code. Restricted Mode makes sure nothing in the folder runs until you decide you trust it.

## When it applies

A folder you open for the first time is untrusted. A **Restricted Mode** banner appears above the tabs with a **Trust Folder** button. Closing the banner with ✕ only hides it; the folder stays restricted.

Trust covers the folder and all its subfolders. With several folders in the window, each one is trusted separately.

A worktree you create from the branch widget is a new folder and starts untrusted, even when its repository is trusted. The worktree of an [agent task](ai-agents.md#agent-tasks-agents-in-parallel) is the exception: it is trusted when the checkout the task started from is trusted.

## What is restricted

In an untrusted folder, Flint:

| Feature | In Restricted Mode | Why |
|---|---|---|
| Terminal | Doesn't open one automatically (you can still open one yourself) | Shell prompts run `git status` and version-manager hooks that read the folder |
| Rust language server | Doesn't start | rust-analyzer runs build scripts, proc macros and tools from `.cargo/config` |
| Python language servers | Don't start | They run the virtualenv interpreter the folder points at |
| Java, C#, Kotlin, Swift, Zig and Ruby language servers | Don't start | They run the folder's build (Gradle, Maven, MSBuild, SwiftPM, `build.zig`) or load its Gemfile |
| PHP and Lua language servers | Don't start | They run tools or load plugins that the folder's `.phpactor.json` or `.luarc.json` names |
| YAML and TOML language servers | Don't start | They download the schemas that the folder's files name |
| Agents (chat and commit messages) | Run without the folder's agent settings and hooks, and without your extra agent arguments from Settings | Claude Code gets `--setting-sources user`, because its non-interactive mode skips its own trust prompt; an argument such as `--mcp-config` with a relative path would load the folder's files |
| Flint's MCP server for agents | Agent chats don't get it; a chat's token stops working when trust is revoked | Instructions planted in the folder could steer the agent into reading your terminals or cluster through it without a prompt ([details](ai-agents.md#what-agents-can-see-in-flint)) |
| Custom ACP agents | Don't start; Flint asks you to trust the folder | Flint can't tell an arbitrary agent to ignore the folder's configuration (its settings, MCP servers, hooks) |
| Repository agent definitions (`.flint/agents`) | Not loaded at all; Settings ▸ Agents says how many files were ignored. Personal definitions still load | The instructions and model would steer an agent with text from a repository you haven't trusted ([details](ai-agents.md#trust-and-names)) |
| Repository prompts (`.flint/prompts`) | Listed as "untrusted repo"; can't replace a built-in or personal prompt | A repository could otherwise swap the text behind `/review` for instructions you didn't write ([details](ai-agents.md#prompts-in-restricted-mode)) |
| Projects | **Delegate** is refused for a repository whose checkout is in the folder, and says to trust it first. A project whose own folder is untrusted is marked, left out of `get_project`, and Delegate shows you its item and asks before sending it, and so does an item that starts by itself when its dependencies are done; its agents get only what that question showed. Agents can't plan into it (`add_project_item`, Plan with Agent…). A folder you clone with **Clone…** into an untrusted folder is untrusted until you trust it; cloned into a trusted folder it is trusted at once (trust covers subfolders), which Flint says in its question, and refuses for a project whose own folder is untrusted. Reading a project is not restricted | Delegate starts an agent in the checkout (for `together: true`, in every worktree of the group), and an item's text becomes the agent's instructions ([details](projects.md#projects-and-restricted-mode)) |
| Custom language servers and servers set in Settings | A custom server, or a server Flint doesn't know, doesn't start; extra arguments are left out | Flint can't tell what another server runs |
| Language servers, debuggers and test runners from extensions | Don't start; **Debug File** and **Run Tests in File** say to trust the folder | They are programs Flint doesn't know, and debuggers and test runners run the folder's code |
| Git | Runs without hooks, even on commit and push | Hooks are programs from the repository |

Everything else works: browsing, editing, `⌘P`, search, diffs, blame, the Go, TypeScript, C / C++ and Bash language servers, and the Markdown preview.

## Trusting a folder

Do one of these:

- Click **Trust Folder** in the banner.
- Run "Trust Folder" from the command palette (`⇧⌘P`).

The language servers that were held back start right away, and if the folder has no terminal yet, Flint opens one in the folder.

> **Tip:** Trust a folder when you trust its authors, not just because you want a feature. If you only need to read the code, staying in Restricted Mode costs you little.

## Revoking trust

Run "Revoke Folder Trust (Restricted Mode)" from the command palette. Restricted Mode is back on for that folder.

Trusted folders are remembered in `state.json` in Flint's data folder (see [Files and data](../reference/files-and-data.md)).

## Protections that always apply

These apply whether or not you trust the folder:

- **Git filters.** Flint's own background Git calls (status, blame, diff) never run clean/smudge filters, textconv drivers or fsmonitor defined by the repository. Filters from your global Git configuration, such as Git LFS, still work.
- **TypeScript.** typescript-language-server starts only when it can use its own TypeScript, never the folder's `node_modules/typescript`. vtsls uses its bundled TypeScript.
- **HTTP client.** A `.http` request can send body files (`< file`) only from inside the open folders.
- **Markdown preview.** Remote images aren't loaded until you click **Load remote images**, so no tracking pixels. Raw HTML and `javascript:` links are dropped.
- **Databases.** TLS connections verify the server certificate and host name. "Don't verify certificate (insecure)" is an explicit opt-out per connection.
- **Terminal sessions.** Credentials are removed from terminal output before a session is saved.

## Related

- [Onboard to a new repository](../use-cases/onboard-to-a-new-repository.md)
- [Privacy and security](../reference/privacy-and-security.md)
