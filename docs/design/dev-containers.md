# Dev containers

Status: implemented, first version. Where the code and this text disagree, fix one of them in the same pull request.

A repository with a [`devcontainer.json`](https://containers.dev) says which container its tools live in. Until now such a project opened in Flint like any other folder: the terminal, the run configurations, the tests and the language servers used whatever was installed on the computer, or failed. Now Flint offers the container, starts it when the user says so, and runs the project's tools in it.

## The choice: files on the host, tools in the container

Two designs fit what Flint already has.

**(a) The files stay where they are.** `devcontainer up` mounts the project folder in the container. Flint keeps the folder open as always (editor, git, search, watcher, agents) and starts the *tools* with `docker exec`.

**(b) Flint's headless daemon runs in the container** and the folder is opened as a [remote workspace](remote-workspaces.md).

| | (a) `docker exec` | (b) daemon in the container |
|---|---|---|
| Editor, git, search, history, reviews, agent tasks | Unchanged | The remote workspace's smaller set: read-only diffs, no gutter, no databases, no HTTP client |
| What must be in the container | Nothing of Flint's | A Linux build of Flint for its architecture and libc, installed and updated by Flint, plus the agents' CLIs and their sign-ins |
| Secrets that enter the container | None | The agents' credentials, or agents that cannot run |
| File events, saving | As now | Over the link |
| Paths | Two names for one file: a mapping is needed | One name |
| A network channel | None | The ssh link, or a second transport over `docker exec -i` |
| A project that is not mounted (a volume, a remote Docker) | Terminals only | Works |

**Flint does (a).** The files are the same files, so everything but the tools keeps working untouched, nothing of the user's enters the container, and what has to be built is a list of processes started another way and one path mapping. (b) buys the last row of the table at the price of putting a daemon and credentials in a container a repository describes. If a project without a mount turns out to matter, (b) can come later on the remote workspaces' link; nothing here is in its way.

VS Code does (b) with its own server. It can, because its server is the whole back end; Flint's headless build is not one for the desktop's panels.

### The official CLI is required

Flint drives [`@devcontainers/cli`](https://github.com/devcontainers/cli) (`devcontainer up`), as it drives `git` or `docker` ([principle 1](../PRINCIPLES.md#1-as-few-dependencies-as-possible)). There is **no plain `docker run` fallback**. Features, Compose, lifecycle commands, variable substitution, user id mapping and image metadata are what makes a `devcontainer.json` work; a second implementation that knows a third of them would start containers that look right and are not. Without the CLI, Flint says so and shows `npm install -g @devcontainers/cli`.

After `up`, Flint talks to `docker` (or `podman`) directly. `devcontainer exec` reads the configuration again and starts Node for every command (about 0.6 s against 0.08 s for `docker exec`), too slow for a run button. What it adds, the user's environment, is asked of it once: after a start Flint runs `devcontainer exec … env -0` and gives the result to every `docker exec`. So `remoteEnv` and the `PATH` a shell profile sets (nvm, rbenv, pyenv) are there.

## What the user sees

- **An offer, nothing more.** In a folder with a configuration the status bar has a muted *Dev container*. No banner, no notification, and nothing starts by itself, not even a `docker ps`.
- **A click opens the menu**: *Start*, and with several configurations one entry for each. While it is running: *New Terminal in Container*, *Rebuild…*, *Stop*, *Show Output*. The command palette has the same.
- **The first start asks** (next section). Then a tab in the run panel shows the CLI's output, and Stop there cancels it. A failure has the panel's *Fix with agent*.
- **While it runs**, run configurations and tests run in the container, their tab says so in its first line, and the language servers restart in it. *New Terminal* stays a shell on the computer, because that is where `git push`, `claude` and `codex` are signed in; a shell in the container is one entry away.
- **The configuration changed** since the container was made: the menu says so next to *Rebuild…*. Flint does not rebuild by itself.
- **Quitting Flint leaves the container running**, as closing a terminal window does. When the folder is opened again and Flint knows a container it started there, it asks Docker whether it still runs and uses it again. A container that is not running is not started. One that stops while Flint uses it is noticed at the next run, which says so once and does not quietly run on the computer instead; from then on the tools are the computer's again.

`flint devcontainer status`, `start`, `rebuild` and `stop` do the same from a terminal. `status` also prints the `docker exec` line that opens a shell, for use outside Flint.

## Security

`devcontainer.json` is code from the repository. `initializeCommand` runs **on the computer**, and the rest can take the container's walls down (`--privileged`, a mount of `/` or of the Docker socket, which is root on the computer).

1. **Restricted Mode.** In a folder that is not trusted nothing here runs, and a container that runs is not used. Checked in Go on every call.
2. **Consent, in a native dialog.** Before the first start Flint shows, read from the files and never from the web view:
   - each `initializeCommand`, under *Runs on this computer*;
   - the image, Dockerfile or Compose files, and the features;
   - every option that weakens the isolation: `privileged`, `capAdd`, `securityOpt`, `mounts` and `workspaceMount` with a folder of the computer, the Docker socket, all `runArgs`, published ports; for Compose files the same words, found by a plain scan (*mentions*), because Flint has no YAML parser and `docker compose config` may fetch what a file includes;
   - the names of the environment variables it reads with `${localEnv:…}`;
   - which folder is mounted when it is not the project's (the CLI mounts the whole git repository of a subfolder).

   Cancel is the default button. An image and a feature can bring options of their own that no file of the repository shows. The dialog says that, and once the container runs the status names what it really has (privileged, added capabilities, the Docker socket), read from `docker inspect`.
3. **It asks again when what matters changed.** The yes is kept in `state.json` with a fingerprint: a hash over the configuration without comments and layout, everything else in its folder, the Dockerfile and Compose files it names (with the project's files those take in), and the files of the project its `initializeCommand` names. A pull, a branch or an agent that changes any of them brings the question back, and the dialog says that it changed. The fingerprint is taken again after the yes, so what was read is what is started. What the CLI reads a moment later is not locked: a process that can write to a trusted project can already do more than that.
4. **Nothing of Flint's goes in.** The CLI gets a short list of variables (`PATH`, `HOME`, locale, proxy, `DOCKER_*`, `SSH_AUTH_SOCK`) and the ones the dialog named. `FLINT_*` is never passed, even when the file asks. `docker exec` passes nothing of the computer's environment.
5. **What comes back is untrusted.** The container id, user and folder in the CLI's answer are checked against strict patterns before they reach a command line. The container's variables go to `docker exec` in a `0600` file, never into the environment of the `docker` program: a container could name `LD_PRELOAD`. The file is deleted when the container stops and when Flint quits. A path from a language server is mapped only when it is inside the project; a file elsewhere in the container is never opened as the file of the same name on the computer.
6. **Agents cannot start it.** `flint devcontainer start`, `rebuild` and `stop` refuse every agent.

### Agents and the script sandbox

They stay on the computer, as before. An agent's chat, an agent task and a workflow's script steps do not run in the container: an agent in there would need its sign-in in there, and the script sandbox is the operating system's (Landlock, `sandbox-exec`), which a `docker exec` would step around, since the process it starts is the Docker daemon's child. Agent tasks also work in worktrees, which are other folders than the one mounted.

One thing follows by itself: `run_configuration` and `run_tests`, the tools an agent calls with the user's yes, do what the panel's buttons do, so in a folder with a running container they run there. That is the useful half: the agent edits on the host and tests in the container.

## How it works

`internal/devcontainer` is the engine: find and read configurations, the review for the dialog, the fingerprint, the CLI's command lines and answer, and `Container`, which turns a command into a `docker exec`. `internal/features/devcontainer` is the feature module: state, consent, the bound API, the `flint` commands. `dev_containers.go` in the main package puts the container in the way of runs and tests.

- **Is the project really there?** After a start Flint reads the mounts (`docker inspect`) and compares the configuration file through both paths. Only a bind mount that shows the same file counts. Otherwise (a named volume, a Docker on another machine) the container is usable for terminals, and runs, tests and language servers stay on the host; the status says why.
- **Runs.** The configuration is resolved for a POSIX system (`sh -c`, `/tmp`, `python3`), its working directory, arguments and variables get the container's paths, and the process is `docker exec`, with a terminal when the run has one.
- **Stopping.** Ending the `docker exec` program does not end what it started. Every process Flint starts in a container carries a `FLINT_EXEC` variable with a random value; stopping signals every process in the container that has it, interrupt first and kill after the usual grace. No file is written and a grandchild that left its group is found too.
- **Tests.** The plan is made on the host, from the same files. Paths in the test runner's output are turned back before Flint parses them, so failures lead to the file. The small programs Flint runs jest, vitest and pytest with are copied to the container's `/tmp`. Coverage writes its report there; Flint reads it back and removes it. For pytest Flint asks the container for the interpreter: the project's `.venv` or `venv` when it works there, else `python3`; the one chosen in Settings is this computer's. The tests of a worktree a confined agent wrote run in the sandbox, never in the container.
- **Language servers.** `internal/lsp` can start a folder's servers in another place: a lookup, a command and a mapping of `file:` URIs in both directions, applied to the messages in one place (`conn`). A server the container does not have runs on the host as before, and its status says so. Definitions outside the project (the standard library in the container) are left out, as for a remote workspace.
- **Links.** A path of the container in a terminal or a run opens the file on the host.

## Left out

- **Debugging** in the container. `dlv`, `debugpy` and `js-debug` listen on a port of the container, which Flint cannot reach unless the project publishes it. Debug runs on the computer, and its console says so while a container is in use. A bridge over `docker exec -i` is the likely way.
- **Port forwarding** (`forwardPorts`). Ports published by the configuration (`appPort`, `runArgs`, Compose) work; Flint opens none.
- **Profiling** in the container, and tests run by an extension's test runner with files of its own.
- **Files outside the project**: read-only tabs for the container's standard library.
- **Editor settings and extensions** under `customizations.vscode`, dotfiles, and Git credentials in the container: git is used on the host.
- **Windows.** The paths of both sides differ in more than a prefix, and none of it could be tried. The feature says so there.
