# Installation

This page covers downloading Flint, opening it for the first time, the `flint` command, the optional tools, updating and uninstalling.

## Requirements

- macOS 12 (Monterey) or later.
- An Apple silicon or Intel Mac. Release builds are universal, so the same download runs on both.

Flint also runs on Linux (x86_64 and arm64); see [Linux](#linux) below. On Windows 10 or 11 there is a [preview you build from source](#windows-preview). For servers, CI and containers there is a [headless build](#headless-servers-ci-containers) without a window.

## Download

1. Open the [Flint releases page](https://github.com/flint-ide/flint/releases).
2. Download the `.dmg` or the `.zip` of the latest release, together with `SHA256SUMS.txt`.
3. Open the `.dmg` (or unzip the `.zip`) and drag Flint to your Applications folder.

### Verify the checksum

Every release comes with SHA-256 checksums. To check your download, put it in the same folder as `SHA256SUMS.txt` and run:

```bash
cd ~/Downloads
shasum -a 256 -c SHA256SUMS.txt
```

The file you downloaded should be reported as `OK`. A line for the file you did not download (for example the `.zip` when you took the `.dmg`) reports that it is missing; you can ignore it.

## Homebrew

> **Note:** The Homebrew cask is not published yet. These commands will work once the `flint-ide/homebrew-tap` tap exists and a notarized release has been published after it (only notarized releases go to Homebrew); until then, use the download above.

```bash
brew install --cask flint-ide/tap/flint
```

Homebrew downloads the same universal `.zip` from the releases page and checks its SHA-256. To update, run `brew upgrade --cask flint`. Flint's own update check still tells you about new releases, but Flint never updates itself.

Homebrew only gets notarized releases, so the [first launch](#first-launch) warning below doesn't apply to a Homebrew install.

## Linux

Every release has Linux archives for x86_64 (`Flint-vX.Y.Z-linux-amd64.tar.gz`) and arm64 (`Flint-vX.Y.Z-linux-arm64.tar.gz`) on the [releases page](https://github.com/flint-ide/flint/releases), checked by the same `SHA256SUMS.txt`. Download the one for your machine and unpack it into `~/.local`:

```bash
tar -xzf Flint-vX.Y.Z-linux-amd64.tar.gz -C ~/.local
```

The system needs the graphics and windowing libraries Flint's window uses (see below; the development packages are only for building). You can also build Flint yourself, which takes a few minutes.

### What you need

- x86_64 or arm64, with X11 or Wayland and an OpenGL ES driver (EGL; Mesa's or your GPU vendor's). The window links libEGL, libwayland-client, libwayland-cursor, libwayland-egl, libX11, libX11-xcb, libxkbcommon, libxkbcommon-x11, libXcursor and libXfixes, and loads libGLESv2 (and, on Wayland when EGL fails, libvulkan). A desktop installation usually has them; on Debian and Ubuntu they are `libegl1 libgles2 libwayland-client0 libwayland-cursor0 libwayland-egl1 libx11-6 libx11-xcb1 libxkbcommon0 libxkbcommon-x11-0 libxcursor1 libxfixes3`. CI builds and tests on Ubuntu 24.04.
- To store database passwords and API keys: a Secret Service, which GNOME and KDE run already (GNOME Keyring, KWallet). Without one, saving a password fails with an error; nothing is written to disk instead.
- To build: Go 1.27.4 or later, [Task](https://taskfile.dev), a C compiler, `pkg-config` and the development packages. On Debian and Ubuntu:

  ```bash
  sudo apt install build-essential pkg-config libwayland-dev libx11-dev libx11-xcb-dev \
    libxkbcommon-dev libxkbcommon-x11-dev libegl1-mesa-dev libgles2-mesa-dev libffi-dev \
    libxcursor-dev libxfixes-dev libvulkan-dev
  go install github.com/go-task/task/v3/cmd/task@v3.40.1
  ```

  On other distributions, install the same headers under their names ([Gio's install documentation](https://gioui.org/doc/install) lists them).

### Build and install

```bash
git clone https://github.com/flint-ide/flint.git
cd flint
task package:linux
tar -xzf build/bin/flint-dev-linux-*.tar.gz -C ~/.local
```

This installs the `flint` command in `~/.local/bin`, a Flint launcher in your desktop's app list, and its icon. `flint .` opens the current folder; a running Flint takes the folder over, as on macOS.

### Differences from macOS

- **Shortcuts** use Ctrl where macOS uses ⌘ (`Ctrl+Shift+P` for the command palette, `Ctrl+P` to go to a file), and the app shows them that way. Run, Run Test at Cursor and Debug are `Shift+F10`, `Ctrl+Shift+F10` and `Shift+F9`. In a terminal, `Ctrl` with a letter goes to the shell (`Ctrl+C`, `Ctrl+R`, `Ctrl+W`…), copy and paste are `Ctrl+Shift+C` and `Ctrl+Shift+V`, and `Ctrl+J` still switches back to the editor.
- **The menu's items** are commands in the command palette (`Ctrl+Shift+P`), for example "File › Open Folder…".
- **Files** live in `~/.config/flint` (settings, sessions, connections) and `~/.local/state/flint` (the log). Deleted files go to the desktop's Trash and can be restored from the file manager.
- **Notifications** use the desktop's notifications; there is no badge count.

### Uninstall on Linux

Delete `~/.local/bin/flint`, `~/.local/share/applications/io.github.flint_ide.flint.desktop`, `~/.local/share/icons/hicolor/512x512/apps/io.github.flint_ide.flint.png`, and, to remove your data, `~/.config/flint` and `~/.local/state/flint`. Stored passwords are `flint-db` items in your keyring (Seahorse, KWalletManager); delete the connections in Flint first to remove them.

## Windows (preview)

Windows is a preview: you build it from source, it is not signed, and parts of Flint are missing. There is no installer and no release download yet.

**Requirements:** Windows 10 (1809 or later) or Windows 11 on x86_64 or arm64, [Git for Windows](https://git-scm.com/download/win), and to build: Go and [Task](https://taskfile.dev). No C compiler is needed.

**Build it** in a Git Bash or PowerShell window:

```bash
git clone https://github.com/flint-ide/flint.git
cd flint
go install github.com/go-task/task/v3/cmd/task@v3.40.1
task package:windows
```

This writes `build\bin\flint.exe` and `build\bin\flint.com`, the command for terminals. `flint.exe` has no icon of its own yet. Every CI run also uploads an unsigned `flint-windows-amd64-unsigned` build as an artifact of the run on GitHub (kept for 14 days); it is for testers, and you should trust it only as far as you trust a source build. Windows SmartScreen warns on the first launch because the file is not signed: choose **More info ▸ Run anyway** if you built it yourself or got it from your own CI run.

**What works:** the window, opening folders, the editor, search, Git (through Git for Windows), language servers, **terminals**, run configurations, tests and the debugger (their output is plain text without colours and takes no input), databases, the HTTP client, the project board and settings. Stored passwords are kept in the Windows Credential Manager, settings in `%AppData%\flint` and the log in `%LocalAppData%\Flint\Logs`. Most of this is the code that runs on macOS and Linux and is tested there; on Windows only the build and part of the tests run in CI, so expect rough edges.

**Terminals** work on Windows 10 (1809 or later) and 11, in a pseudo-console (ConPTY): colours, full-screen programs such as `vim` or `less`, resizing, Ctrl+C and input. New terminals start **PowerShell 7** (`pwsh`) when it is installed, else Windows PowerShell, else `cmd.exe`. To use another shell, for example Git Bash, set **Settings ▸ Terminal ▸ Shell** (`terminal.shell`, with `terminal.shellArgs`) to its path, `C:\Program Files\Git\bin\bash.exe`. Closing a tab hangs the shell up and, if it does not leave within about a second, ends everything the tab started. Tools you installed after Windows started are found: Flint reads the `PATH` from the registry when it starts. **Background terminals** (Settings ▸ Terminal) keep running when you close the window, as on macOS and Linux.

**Agents, workflows and extension programs** run on Windows **without a sandbox**, and only after you allow it. Open **Settings ▸ Windows ▸ Run without a sandbox**: there are three switches, all off, for **Agents** (chats, agent tasks, reviewers, commit messages, the agent steps of workflows), **Workflow script steps** and **Extension programs**. Until a switch is on, the feature tells you which one to turn on. Turning one on opens a dialog of Flint's own that says what is not protected: the program runs with all your rights, so it can read and change any file you can, run any program and reach any address on the network, and the sandbox settings (Agent tasks ▸ Sandbox, Only listed hosts and the like) are not enforced on this computer. Only the dialog's **Run without a sandbox** button turns it on, and it asks again each time you turn it on after turning it off; a value written into `settings.json` does nothing until you confirm it in Settings. A chat that runs this way shows **Not sandboxed (Windows)**. Workflow script steps still ask once per checkout, as they do when you switch the sandbox off on the other systems. You can install the agents as usual: **Claude Code** with its native installer (`claude.exe` in `%USERPROFILE%\.local\bin`; it needs Git for Windows) or with npm (`npm install -g @anthropic-ai/claude-code`), and **Codex** with npm (`npm install -g @openai/codex`); Flint finds `claude.exe`, `claude.cmd` and `codex.cmd` on your `PATH` and in npm's global folder (`%APPDATA%\npm`), and agents use the login and configuration you already have (`%USERPROFILE%\.claude`, `%USERPROFILE%\.codex`). A launcher script that is not npm's (a `.cmd` from another package manager) only works when Flint can pass it every argument safely; otherwise set the agent's path to its `.exe` in Settings ▸ Agents. Agent tasks keep their worktrees next to the repository (`<repo>.worktrees\<branch>`); paths longer than Windows' classic 260 characters are left to Git for Windows (`git config --global core.longpaths true`).

**The `flint` command** works in a Flint terminal tab through a named pipe that only you (and the system) can open: `flint workflow list`, `flint run approve …` and the other [commands](reference/cli.md). `flint.com` is the program a terminal runs for it; put the folder that holds `flint.exe` and `flint.com` (`build\bin`) on your `PATH`, and `flint .` opens the current folder in the app. Commands that only read work from any terminal; commands that change something are accepted from Flint's own terminal tabs only, because on Windows Flint cannot tell another terminal from a background program. The refusal says so.

**What is missing, and comes in later versions:**

- **A sandbox.** Flint has no sandbox for Windows yet; see "Agents, workflows and extension programs" above for what that means. **New Claude Terminal** and reopening the agent a terminal ran are still refused (start the agent in a chat, or type the command yourself).
- **Small differences in terminals:** a tab's folder does not follow `cd` (a restarted Flint reopens it where it started), agent CLIs in a tab show no working or waiting badge, a background job of PowerShell shows as the running command in the tab title, run configurations and tests still run with pipes, not in a terminal, and the debugger cannot debug JavaScript tests whose run goes through a project script (a `package.json` script): it says so, and tests run directly with Node can be debugged.
- **Move to Trash**, **Reveal in File Explorer** and **file watching** (the file tree refreshes when you ask it to).
- Installer, code signing, automatic updates and `winget`.

## Headless (servers, CI, containers)

The headless build runs Flint without a window, for the [command line](reference/cli.md) only: `flint daemon <folder>…` opens the folders and the `flint` commands talk to it (see [Run Flint headless](how-to/run-flint-headless.md)). It is one static binary for Linux, x86_64 or arm64, and needs no display or graphics libraries. Every release has `Flint-headless-vX.Y.Z-linux-amd64.tar.gz` and `Flint-headless-vX.Y.Z-linux-arm64.tar.gz`, checked by the same `SHA256SUMS.txt`:

```bash
tar -xzf Flint-headless-vX.Y.Z-linux-amd64.tar.gz
install -m 755 flint-headless-vX.Y.Z-linux-amd64/bin/flint ~/.local/bin/flint
```

To build it yourself you need Go only (no C compiler or headers): `make headless` (or `task headless`) writes `build/bin/flint-headless`.

What it needs on the machine: `git`, and the agent CLIs you use (`claude`, `codex`) installed and signed in as the user that runs the daemon.

## First launch

Release builds are notarized only when the project's signing keys are configured; otherwise they are ad-hoc signed and macOS may refuse to open the app the first time. If you see a warning that Flint cannot be opened:

1. In Finder, open Applications, right-click Flint and choose **Open**.
2. Confirm with **Open** in the dialog.

Alternatively, try to open Flint once, then go to **System Settings ▸ Privacy & Security**, scroll to the message about Flint and click **Open Anyway**.

You only need to do this once per installed version.

## The flint command

The `flint` command opens a folder in Flint from your terminal:

```bash
flint .              # open the current directory
flint ~/src/my-app   # open another folder
```

If Flint is already running, it takes the folder over and comes to the front instead of starting a second copy. Relative paths are resolved from the directory you run the command in.

`flint --install-extension <folder>` installs the [extension](guides/extensions.md#from-a-folder) in that folder. Flint opens, or the running Flint comes to the front, and shows the same confirmation as **Install Extension from Folder…**; nothing is installed without it.

`make install` (when you build from source) installs the command as `~/.local/bin/flint`. If you installed Flint from a release, you can install the same small script by hand: save [scripts/flint](https://github.com/flint-ide/flint/blob/main/scripts/flint) as `~/.local/bin/flint` and make it executable with `chmod +x ~/.local/bin/flint`. It expects Flint in `/Applications` or `~/Applications`.

> **Tip:** Make sure `~/.local/bin` is on your `PATH`.

## Recommended tools

Flint launches the tools already installed on your computer, with your login shell's `PATH`, so sign-ins and configuration work the same as in your terminal. Flint starts without any of them, but Git is the one you will almost certainly want; each of the others unlocks the features that need it.

### Check which tools you have

On the first launch Flint opens the **Tools** window. It lists every tool below with the version it found, or "Not installed", the feature it enables, and for a missing tool an install command with a **Copy** button. Paste the command into Terminal, then click **Recheck**. Open the window again at any time with **Help ▸ Check Tools…**, "Check Tools…" in the command palette (`⇧⌘P`), or **Check installed tools…** on the Welcome screen.

The check only runs each tool's version command, outside your folders, and installs nothing. A tool marked "Not working" is on your `PATH` but its version command failed; the window shows the error (for example, a `rust-analyzer` that rustup knows about but hasn't installed).

| Tool | What it unlocks |
|---|---|
| `ripgrep` (`brew install ripgrep`) | Fast Find in Files, the TODO list and `⌘P`. Without it, a slower built-in search is used. |
| `git` (`xcode-select --install`) | The Commit panel, diffs, blame, history, branches, stash and worktrees. |
| `claude` (`brew install --cask claude-code`) and/or `codex` (`brew install --cask codex`) | Agent chat, generated commit messages and conflict resolution. |
| `gopls` | Go language features (`go install golang.org/x/tools/gopls@latest`). |
| `rust-analyzer` | Rust language features (`rustup component add rust-analyzer`). |
| `vtsls` or `typescript-language-server` | TypeScript and JavaScript language features (`npm i -g @vtsls/language-server`, or `npm i -g typescript-language-server typescript`). |
| `basedpyright` or `pyright` | Python language features (`pipx install basedpyright`, or `npm i -g pyright`). |
| `dlv` (Delve) | The Go debugger (`go install github.com/go-delve/delve/cmd/dlv@latest`). |
| `debugpy` | The Python debugger, installed for your project's interpreter (`python -m pip install debugpy`, inside the virtualenv). |
| js-debug | The JavaScript and TypeScript debugger; set the path to its `dapDebugServer.js` in Settings ▸ Debugger (see [Run, debug and test](guides/run-debug-test.md#requirements)). |
| `node` (`brew install node`) | Language servers installed with `npm`, and js-debug. |

Installing an extension written in Go from Settings ▸ Extensions needs `go` (`brew install go`), since Flint builds it on your machine. The Docker, Kubernetes and AWS Profiles extensions need `docker`, `kubectl` and `aws` respectively; see [Docker](guides/docker.md), [Kubernetes](guides/kubernetes.md) and [AWS](guides/aws.md).

> **Note:** The Go debugger also needs macOS developer mode: run `sudo DevToolsSecurity -enable` once. On Linux, the install commands the Tools window shows are the Debian/Ubuntu (`apt`), npm or snap ones; use your distribution's packages where they differ.

## Updating

Flint doesn't update itself. Once a day it checks whether a newer release exists and, if so, shows a notice in the status bar; **Help ▸ Check for Updates…** checks right away (see [Update check](reference/privacy-and-security.md#update-check)). To update, download the latest release, quit Flint and replace the app in Applications. Your settings, sessions and connections are kept, because they live outside the app (see [Files and data](reference/files-and-data.md)).

## Uninstalling

1. Quit Flint and move it from Applications to the Trash.
2. If you installed the command, delete `~/.local/bin/flint`.
3. To remove your data as well, delete:
   - `~/Library/Application Support/flint` (settings, recent folders, sessions, scratchpads, database connections and query history);
   - `~/Library/Logs/Flint` (the log file).
4. Database passwords are stored in the macOS Keychain. Delete each connection in Flint before uninstalling to remove its password, or remove the `flint-db` items in Keychain Access.

If you installed Flint with Homebrew, `brew uninstall --cask flint` removes the app, and `brew uninstall --zap --cask flint` also removes the folders above and macOS's caches and preferences for Flint. Keychain items stay; remove them as described in step 4.

Files such as `.flint/run.json` and `.http` environment files stay in your repositories. Agent conversation histories belong to the agent CLIs (`~/.claude`, `~/.codex`) and are not removed.

## Building from source

On Windows, see [Windows (preview)](#windows-preview). On Linux, see [Build and install](#build-and-install). On macOS you need Go, the Xcode Command Line Tools and [Task](https://taskfile.dev) (`go install github.com/go-task/task/v3/cmd/task@v3.40.1`). Then:

```bash
git clone https://github.com/flint-ide/flint.git
cd flint
make install
```

`make install` builds the app, copies it to `/Applications` and installs the `flint` command in `~/.local/bin`. Exact versions and other build targets are described in [DEVELOPMENT.md](https://github.com/flint-ide/flint/blob/main/docs/DEVELOPMENT.md).

## Next steps

Take the [10-minute tour](first-steps.md).
