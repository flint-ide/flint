# Dev containers

A project with a [`devcontainer.json`](https://containers.dev) describes a container with the tools it needs. Flint can start that container and run the project's terminals, run configurations, tests and language servers in it. Your files, the editor, Git and your agents stay on your computer.

## Requirements

- macOS or Linux.
- Docker with a running engine (Docker Desktop, Colima, OrbStack or a plain daemon).
- The official [Dev Container CLI](https://github.com/devcontainers/cli):

  ```sh
  npm install -g @devcontainers/cli
  ```

Flint has no replacement for the CLI: it is what understands features, Compose files and lifecycle commands. **Help ▸ Check Tools…** shows whether it was found. When a program is not on your `PATH`, or you use `podman`, set it in **Settings ▸ Dev Containers**.

## Start the container

1. Open the folder that has `.devcontainer/devcontainer.json`, `.devcontainer.json` or `.devcontainer/<name>/devcontainer.json`, and [trust it](restricted-mode.md).
2. Click **Dev container** in the status bar and choose **Start** (with several configurations there is one entry for each). The command palette has **Start Dev Container**.
3. Read the question and answer it. It lists what the configuration runs on your computer, what the container is made from, the options that weaken its isolation and the variables it reads from your environment.

The output is in the run panel; **Stop** there cancels the start. When the container is ready, the status bar shows its name.

Flint never starts a container by itself. It asks the same question again when the configuration, or a file it is made from, has changed since you last said yes.

> **Note:** An image and a feature can bring options that no file of the repository shows. Once the container runs, hover its name in the status bar: Flint names there what it has beyond a usual container, such as privileged mode or the Docker socket.

## What runs in it

| | Where |
|---|---|
| Run configurations and tests, with coverage | In the container. The first line of the output says so. A path in the output opens the file on your computer. pytest runs with the project's `.venv` or `venv` when it works in the container, else with the container's `python3`. |
| Language servers | In the container. A server that isn't installed there runs on your computer; hover it in the status bar to see which one is used. |
| **New Terminal in Container** | In the container. |
| **New Terminal** | On your computer, where `git push` and your agents are signed in. |
| Agents, agent tasks, workflows, Git | On your computer. The `run_tests` and `run_configuration` [tools](ai-agents.md#letting-agents-act-in-flint) of an agent run where the buttons do: in the container. |
| Debugger and profiler | On your computer; the debug console says so. |

If the project folder is not mounted from your computer (it is in a Docker volume, or Docker runs on another machine), only terminals run in the container. The status bar says why.

## Rebuild and stop

The status bar's menu has **Rebuild…**, which replaces the container with a new one, and **Stop**. When the configuration changed since the container was made, the menu says so next to **Rebuild…**; what only the old container holds is lost then.

Quitting Flint leaves the container running. When you open the folder again and it still runs, Flint uses it.

`flint devcontainer status`, `start`, `rebuild` and `stop` do the same from a terminal ([command line](../reference/cli.md#dev-containers)). `status` also prints the command that opens a shell in the container from any terminal.

## Limits

- Not supported yet: debugging and profiling in the container, `forwardPorts` (ports the configuration publishes work), and `customizations.vscode`.
- Go to Definition doesn't open files that exist only in the container, such as its standard library.
- Not available on Windows.

## Troubleshooting

- **Git says "dubious ownership" in the container**, and `go build` fails with *error obtaining VCS status*: the container's user is not the owner of the files. Run `git config --global --add safe.directory <folder>` in a terminal in the container, or in a `postCreateCommand`.
- **The start fails**: read the output in the run panel. **Fix with agent** there gives it to an agent.

## Related

- [Run, debug and test](run-debug-test.md)
- [Restricted Mode](restricted-mode.md)
- [Privacy and security](../reference/privacy-and-security.md)
