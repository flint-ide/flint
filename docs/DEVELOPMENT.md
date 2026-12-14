# Developing Flint

This guide covers building, running and testing Flint from source. For how the code is organized see [ARCHITECTURE.md](ARCHITECTURE.md); for contribution rules see [CONTRIBUTING.md](../CONTRIBUTING.md).

## Requirements

- macOS 12 or later, or Linux (x86_64 or arm64) with Gio's headers (see [Building on Linux](#building-on-linux))
- Go 1.27.4+
- macOS: Xcode Command Line Tools (`xcode-select --install`), needed for cgo
- [Task](https://taskfile.dev) for the packages in `Taskfile.yml` (the app bundle, the Linux archive, `flint.exe`, the headless host):

  ```bash
  go install github.com/go-task/task/v3/cmd/task@v3.40.1
  ```

  The Makefile expects it at `$(go env GOPATH)/bin/task`; override with `make TASK=/path/to/task …`.

Optional tools, used by the features that need them:

- `ripgrep` (`brew install ripgrep`): fast search and `⌘P`; without it a slower Go fallback is used
- `dlv` (`go install github.com/go-delve/delve/cmd/dlv@latest`): the debugger
- language servers (`gopls`, `rust-analyzer`, `vtsls` or `typescript-language-server`, `basedpyright` or `pyright`)
- `claude` and/or `codex`: the agent chat
- Docker: database integration tests

## First setup

```bash
git clone https://github.com/flint-ide/flint.git
cd flint
go run . .      # Flint on the checkout itself
```

There is no frontend to install or build: the window is Go ([The native UI](#the-native-ui)).

## Make targets

```bash
make build      # build/bin/flint.app (task package, Taskfile.yml)
make headless   # build/bin/flint-headless: flint daemon, no window, static (Linux, Go only)
make install    # copy to /Applications and install the `flint` command in ~/.local/bin
make test       # Go (race) over internal/ and the native UI module (nativeui/)
make test-headless  # the headless build's tests (CGO_ENABLED=0, no -race)
make lint       # go vet (both modules) + gofmt check
make vet-windows  # go vet and the build for windows/amd64 and arm64, and the Windows package list
make vuln       # govulncheck over both modules
flint .         # open the current directory (after make install)
```

The Makefile sets `GOPROXY` to `https://proxy.golang.org,direct` unless you already have one set.

Use `FLINT_CONFIG_DIR` to keep a development build's state separate from your installed Flint. A Flint with a different `FLINT_CONFIG_DIR` is also a separate single instance. There is no live reload: rebuild and start again (`go run . <folder>`).

## The native UI

Flint's window is drawn with [Gio](https://gioui.org) (`gioui.org` v0.10.3): package main's `gio_*.go` files (the host, `gio_main.go`, and one adapter per area) and the widgets and areas in `nativeui/`, a Go module of its own (`nativeui/go.mod`, `replace flint/nativeui => ./nativeui`). The architecture, the rules every area follows (a narrow `Backend`, events on the shell's bus, nothing blocking the frame loop, tests without a window) and the areas table are in [design/native-ui.md](design/native-ui.md); the widgets are in [nativeui/README.md](../nativeui/README.md); the seam between the backend and the window is [design/ui-host.md](design/ui-host.md).

- **Calls.** The window calls the APIs of `App.services()` in-process; an area declares only the methods it calls, and its adapter `gio_<area>.go` converts types. A change to an API's method or type is a compile error in the adapter, not a stale binding.
- **Checks.** `go vet ./...` and `go test -race ./...` at the root (the `gio_*_test.go` tests need no window: `go test -race -run TestGio .`), and the same in `nativeui/`.
- **Looking at it.** Under Xvfb with throwaway directories, as in [design/native-ui.md](design/native-ui.md#how-to-port-an-area) (step 6); `FLINT_GIO_DEBUG=1` logs events nobody handles.
- **Icons** are Lucide's (`nativeui/widgets/icons`, ISC): `gen.mjs` regenerates `data.go` from the `lucide-react` npm package with Node, as its header says.

## Add a feature

A feature with a backend, settings, a tool, a panel or a Settings page is a feature module ([design](design/extensions.md)). Copy the closest existing one: `todo` (a service, a settings key holding a list, a panel, a Settings page) or `update` (a boolean key, a `state.json` key, a Start hook, a status bar item, a command). A feature that only needs commands, panels, settings, terminals or agent tools can be an extension instead, like Docker, Kubernetes and AWS Profiles in [flint-ide/extensions](https://github.com/flint-ide/extensions). The steps below use a made-up `gcp` feature.

**Go: `internal/features/gcp/`**

1. `api.go`: the service, a struct holding a `feature.Host`. Its exported methods are what the window calls. Reach the app only through the host: `h.Context()`, `h.Settings()`, `h.Roots()`, `h.Emit(...)`.
2. `settings.go` (if it has settings): the value type with JSON tags and `var Section = &settings.Section[Settings]{Key: "gcp", Default: …, Normalize: …, Check: …}`. Read it with `Section.Get(h.Settings())`. The key must be new; a test refuses built-in keys.
3. `module.go`: `var Module = feature.Module{ID: "gcp", Settings: …, Tools: …, New: func(h feature.Host) feature.Instance { … }}`. Return the service as a plain value, `Services: []any{api}`; the module imports no UI. Start background work in `Start`, never in `New`, and stop it in `Close`.
4. Tests against `featuretest.New(t.Context())`, a fake host.
5. One line in `features.go`: `gcp.Module,`.

**The window: `nativeui/gcp/` and `gio_gcp.go`**

An area of the native window, as [design/native-ui.md](design/native-ui.md#how-to-port-an-area) describes: a package `nativeui/gcp` with a narrow `Backend` interface (the API's methods it calls), its panels, tabs, commands, status items and Settings page (`settings.AddPage`) registered in `Install(s, b)`, and tests without a window (`shell/shelltest`); then an adapter `gio_gcp.go` in package main that finds the API (`gioService[*gcp.API]`), registers the area (`registerGioArea`) and decodes the events it takes (`gioEvent`), plus `gio_gcp_test.go`. `order` places a panel on the activity bar and a page in Settings (Flint's pages use 10, 20 … 160).

**Docs and checks**

1. For each settings key, add `site/reference/_settings/<key>.md`. Its first line is the key's row in the Keys table, and the rest is its section. Links are relative to `site/reference/settings.md`.
2. Run `go test ./...` and `cd nativeui && go test -race ./...`. `features_test.go` fails when a key has no reference file; `registerFeatures` fails at startup on a duplicate id.

## Building the app

```bash
make build
```

This runs `task package`:

1. `build`: `go build -trimpath` into `build/bin/flint`;
2. assemble `build/bin/flint.app` with `build/darwin/Info.plist` and the committed `build/darwin/icons.icns`, clear extended attributes and sign it ad hoc (`codesign --sign -`).

The build targets macOS 12 (`MACOSX_DEPLOYMENT_TARGET=12.0`) with cgo enabled (Gio uses AppKit and Metal through cgo on macOS). `build/darwin/icons.icns` is made from `build/appicon.png`: when the icon changes, run `task icons:darwin` on a Mac (it uses `sips` and `iconutil`) and commit the result.

`make install` copies the app to `/Applications` and installs `scripts/flint` as `~/.local/bin/flint`. `flint [folder]` opens a folder (default: the current one); a running Flint takes it over and comes to the front. `flint --install-extension <folder>` asks Flint to install an extension from a folder (same confirmation as in the app).

### The headless host (remote machines)

`cmd/flint-host` is Flint without a window or cgo: the background session host and its ssh relay, for machines you open terminals on over ssh ([Remote terminals](FEATURES.md#remote-terminals)). It builds anywhere for linux and darwin on amd64 and arm64:

```bash
task host:package                                  # this machine's OS and architecture
task host:package HOST_OS=linux HOST_ARCH=arm64    # any of linux/darwin x amd64/arm64
task host:package:all VERSION=vX.Y.Z               # all four
```

Each produces `build/bin/flint-host-<os>-<arch>.tar.gz` (one file, the binary, named `flint`) and a `.sha256` file next to it. `flint --version` prints `flint <version> host-protocol <n>`, which the machine Check in Settings reads. The binary hosts terminals only: agent calls fail with "agents are not available on this host" (the agent drivers live in package main). On macOS the no-cgo build cannot read a shell's live working directory, so the remote tab's folder follows only what the shell last reported. `go test ./cmd/flint-host` cross-compiles the four targets with `CGO_ENABLED=0`, checks that the import graph has no window system (Gio, nativeui) and runs the built binary as a relay.

No release publishes these archives yet; the install instructions in Settings ▸ Machines say so. See "Release process" below for what a release would add.

## Building on Linux

The window is Gio over X11 or Wayland, drawn with OpenGL ES through EGL, linked with cgo. The headers are the packages Gio's own CI installs (`.builds/linux.yml` in the `gioui.org` module); on Debian and Ubuntu:

```bash
sudo apt install build-essential pkg-config libwayland-dev libx11-dev libx11-xcb-dev \
  libxkbcommon-dev libxkbcommon-x11-dev libegl1-mesa-dev libgles2-mesa-dev libffi-dev \
  libxcursor-dev libxfixes-dev libvulkan-dev
go install github.com/go-task/task/v3/cmd/task@v3.40.1
task build            # build/bin/flint
task package:linux    # build/bin/flint-dev-linux-<arch>.tar.gz
build/bin/flint .
```

The libraries the binary links (`ldd build/bin/flint`) are libEGL, libwayland-client, libwayland-cursor, libwayland-egl, libX11, libX11-xcb, libxkbcommon, libxkbcommon-x11, libXcursor and libXfixes; at run time Gio also loads an OpenGL ES library (`libGLESv2.so.2`, Mesa's or the GPU vendor's), and on Wayland it falls back to Vulkan (`libvulkan.so.1`) when EGL fails. On Debian and Ubuntu those are `libegl1 libgles2 libwayland-client0 libwayland-cursor0 libwayland-egl1 libx11-6 libx11-xcb1 libxkbcommon0 libxkbcommon-x11-0 libxcursor1 libxfixes3`, usually installed with a desktop. For other distributions, use the package names that Gio's install documentation (https://gioui.org/doc/install) gives for these headers.

`package:linux` packs a prefix layout: `bin/flint`, `share/applications/io.github.flint_ide.flint.desktop` and the icon in `share/icons/hicolor/512x512/apps`. Its build sets Gio's application id (`-X gioui.org/app.ID=io.github.flint_ide.flint`: the Wayland app_id and the X11 class), so desktops show the window under the launcher's name and icon. `tar -xzf build/bin/flint-dev-linux-amd64.tar.gz -C ~/.local` installs it for the current user (the launcher appears in the desktop's app list; `~/.local/bin` must be on `PATH`). The binary is the `flint` command: a second `flint <folder>` hands the folder to the running Flint, as on macOS.

`make headless` builds the headless binary (`build/bin/flint-headless`, see [ARCHITECTURE.md](ARCHITECTURE.md#headless-build)) with Go alone: no C compiler or headers. Its tests need the tag and no cgo, so `make test` (which uses `-race`, and so cgo) does not run them: `make test-headless` runs the whole root package and the daemon's packages (`internal/console`, `internal/daemon`, `internal/cli/...`) with `CGO_ENABLED=0 go test -tags headless`, without `-race`; and `scripts/headless-smoke.sh` builds it and drives a real daemon.

`make test` works as on macOS; `make build` and `make install` build the macOS app bundle, so use the tasks above.

### From macOS, in Docker

`build/linux/Dockerfile` is a Linux environment with Go, Gio's headers, Task and Xvfb:

```bash
docker build -t flint-linux build/linux
docker run --rm -v "$PWD:/src" -w /src flint-linux sh -c '
  go vet ./... && go test ./... && (cd nativeui && go test ./...) &&
  task package:linux'
```

To see the window, start it under Xvfb in the same container and take a screenshot of the virtual display:

```bash
Xvfb :99 -screen 0 1440x920x24 & export DISPLAY=:99
FLINT_CONFIG_DIR=/tmp/flint dbus-run-session -- build/bin/flint /src &
sleep 20; xwd -root -silent | convert xwd:- png:/src/build/bin/screen.png
```

Run the tests as a user who is not root. The sandbox's launch tests run where the kernel has Landlock (Docker's default seccomp profile allows it) and skip with the reason elsewhere. Remove the image when you are done (`docker rmi flint-linux`).

## Building on Windows

Windows is a preview ([design/windows.md](design/windows.md)). You need Go and Task; Gio needs no cgo on Windows, so no C compiler. From the checkout, in Git Bash or PowerShell:

```bash
task package:windows    # build\bin\flint.exe (-H windowsgui, unsigned) and flint.com (the command for terminals)
```

`flint.exe` has no icon, version information or manifest yet: the Wails CLI's `generate syso` made them, and its replacement (Gio's `gogio -target windows` embeds an icon and a manifest) is not set up yet.

`go vet ./...` and `go build .` work there like anywhere. From macOS or Linux, `make vet-windows` cross-compiles (`GOOS=windows`, amd64 and arm64) so a Unix-only call in an untagged file is found without a Windows machine; the Linux CI job runs it too.

CI's Windows job tests only the packages marked `test` in `.github/windows-packages.txt`; every other package is `skip` with a stage and a reason, as a whole package, never a single test. `scripts/windows-packages.sh check` fails when a package is missing from the file or gone, so **a new package must be classified in the pull request that adds it**: `test` if its tests are pure Go (no `sh` fakes, PTYs, Unix sockets, signals or Unix file modes), otherwise `skip <package> <stage a-d or -> <why>`. A Unix-only test goes in a `_unix_test.go` file (or `//go:build unix`); code that needs `syscall` goes behind `internal/osfile` or `internal/proctree` rather than into feature code.

### Testing terminals, pipes and shells on Windows

Code that talks to the system (`internal/conpty`, `internal/winpipe`, the Windows halves of `terminal` and `hostmode`) is tested on `windows-latest` only; its pure parts (the environment block, the pipe's descriptor string, the peer check, shell detection and quoting, program names, the foreground rule, the pipe-name hash) build everywhere and have table tests that run on every system, with the system as a parameter (`defaultShell(sys)`, `programNameFor(goos, args)`, `sockAddr(goos, …)`, `checkDescriptor`). Two patterns to follow:

- **Helper mode.** A test that needs a program in a console re-runs its own test binary: `TestMain` looks at an environment variable (`FLINT_CONPTY_HELPER=echo`, `…=closemarker`, `…=tree`) and plays that program instead of running the tests, so no `.cmd` file, PowerShell script or installed tool is needed (see `internal/conpty/conpty_windows_test.go`).
- **A per-system shell for tests.** A test about Flint's logic, not about Unix, takes its shell from a small file per system (`shell_unix_test.go` / `shell_windows_test.go`: `/bin/sh -c` or `cmd.exe /d /c`), and a test that is about Unix (it signals a group, asserts mode bits, opens `/dev/ptmx`) lives in a `_unix_test.go` file.

### Platform code

What differs per system is listed in [ARCHITECTURE.md](ARCHITECTURE.md#platforms). In short: a `_darwin.go` / `_linux.go` / `_other.go` file per system for anything that needs cgo or a system service, `runtime.GOOS` in small pure functions otherwise, and the window's own platform code in `nativeui/platform` and `gio_platform_*.go`. Shortcuts are written with `Mod` (⌘ on macOS, Ctrl elsewhere; `nativeui/shell/keymap.go`) and shown with the shell's key hints; never put a ⌘ glyph in UI text. Go tests of Linux code run in the Linux CI job (or the Docker recipe above); the shell's tests take the platform as a parameter (`shelltest.New(t, mac)`).

## Tests

```bash
make test                                  # Go (race): internal/ and nativeui/
make test-db-up && make test-integration   # Postgres + ClickHouse in Docker
make test-db-down
```

- `make test-go`: `go test ./internal/... -race -cover`. The root package (`go test -race .`) holds the app's tests and the window's (`gio_*_test.go`, no window needed).
- `make test-ui`: `go test -race ./...` in `nativeui/`, the window's widgets and areas, tested without a window (`shell/shelltest`).
- `make test-headless`: `CGO_ENABLED=0 go test -tags headless` over the root package and the daemon's packages. No `-race`: the race detector needs cgo, and with cgo the headless build stops at its guard (`headless_guard.go`).
- `make test-integration`: Go tests with the `integration` build tag against throwaway Postgres 16 and ClickHouse 24.8 containers started by `make test-db-up`. Ports default to 55432 (Postgres) and 58123 (ClickHouse HTTP, the only ClickHouse port Flint uses) and can be changed with `PG_PORT` and `CH_HTTP_PORT`. The ClickHouse tests read `FLINT_TEST_CH_HTTP`. They cover exact 64-bit and Decimal values, per-console sessions, cancellation (checked in `system.processes`) and errors in the middle of a stream.
- GitHub tests use `internal/github/githubtest`, a fake GitHub (REST, GraphQL, device flow and a separate host for redirected job logs) on a loopback `httptest` server, so they never contact GitHub. Account tests use a fake keyring, never the real Keychain.

## Benchmark

`go run ./cmd/bench -flint build/bin/flint.app` measures time to the first window and memory after 30 s idle for Flint, VS Code, Zed and Cursor (those installed), each with a fresh profile, on the Go source tree. It opens editor windows, so quit those editors first and leave the machine idle. The method, the latest results and the caveats are in [BENCHMARK.md](BENCHMARK.md); update the README table from it. The published results were measured with the web-view window that Flint had before its native one.

## Lint

```bash
make lint       # go vet ./... in both modules and gofmt -l (fails on unformatted files)
make vuln       # govulncheck (pinned version, via go run) over both modules
```

CI (`.github/workflows/ci.yml`) runs on every pull request and on pushes to `main`. The macOS job runs gofmt, go vet, `go test -race ./...`, the build and govulncheck. The Linux jobs (Ubuntu 24.04, x86_64 and arm64, with Gio's headers) run go vet, the Windows cross-compile and package list (x86_64), `go test -race ./...` and `task package:linux`. The Windows job tests the portable packages and builds `flint.exe`. The headless job (Ubuntu, with no window system headers, `CGO_ENABLED=0`) vets and builds `-tags headless` for amd64 and arm64, runs its tests (`make test-headless`'s command: the whole root package and the daemon's packages) and `scripts/headless-smoke.sh`. The nativeui job runs gofmt, go vet and `go test -race ./...` in `nativeui/`. CodeQL (`.github/workflows/codeql.yml`) analyzes the Go code and the docs site's JavaScript.

## Release process

Releases are made by `.github/workflows/release.yml` and published straight to the [Releases](https://github.com/flint-ide/flint/releases) page. A release starts in one of three ways:

- **Automatically after a merge to `main`.** When CI passes on a push to `main`, `go run ./cmd/nextversion` works out the next version from the [Conventional Commits](https://www.conventionalcommits.org/) since the last `vX.Y.Z` tag: `feat` → minor, `fix`/`perf` → patch, `type!:` or a `BREAKING CHANGE:` footer → major (minor before 1.0). Merge commits are skipped; the commits they bring in count. With only `chore`, `docs`, `ci`, `refactor`, `test` and the like, nothing is released. If a newer commit has landed on `main` meanwhile, its own run releases both.
- **By hand:** Actions ▸ Release ▸ Run workflow on `main`, with bump `auto`, `patch`, `minor` or `major` (or `gh workflow run release.yml -f bump=minor`).
- **By pushing a tag:** `git tag vX.Y.Z && git push origin vX.Y.Z`.

To see which version the next release would get: `go run ./cmd/nextversion` (it prints nothing when nothing would be released).

The workflow then:

1. Runs the tests and builds a universal (Apple silicon + Intel) `Flint.app` with `task package:universal VERSION=vX.Y.Z`, packed as `.zip` and `.dmg` (signed and notarized when the Apple secrets below are set).
2. Builds the Linux archives on x86_64 and arm64 with `task package:linux VERSION=vX.Y.Z` (`Flint-vX.Y.Z-linux-amd64.tar.gz`, `Flint-vX.Y.Z-linux-arm64.tar.gz`), and cross-compiles the headless build for both on one runner (`Flint-headless-vX.Y.Z-linux-amd64.tar.gz`, `-arm64.tar.gz`, each `flint-headless-vX.Y.Z-linux-<arch>/bin/flint` and `LICENSE`) after its tests and smoke test.
3. Writes `SHA256SUMS.txt`, attests build provenance for every file, creates the tag (unless it was pushed) and publishes the release with the notes described below, marked as the latest.
4. Runs the `homebrew` job (on macOS), which also runs when someone publishes a release by hand: it downloads the release's `.zip`, checks it against `SHA256SUMS.txt`, checks that the app is notarized (a valid signature and a stapled ticket: `codesign --verify` and `xcrun stapler validate`), renders `packaging/homebrew/flint.rb` with the version and SHA-256, and pushes it to the tap as `Casks/flint.rb`. Prereleases, tags that aren't `vX.Y.Z` and releases that aren't notarized are skipped with a notice: an ad-hoc signed app installed by Homebrew would be blocked by Gatekeeper. The tap token is passed to the push step only.

### Release notes

The body of a release is written by `cmd/releasenotes` from the pull requests merged since the release before. It is what users read on the Releases page, and Flint's "What's New" tab (`internal/update`) is made from the same text, so the notes are written for users, in each pull request:

- The pull request template has a **Release notes** section: what users will notice, written for them (what it does, how to find it, anything that changed behaviour or needs action), in Markdown. "none", or nothing, for changes users don't see. Several parts get `###` headings; what users must do or know when they update goes under a `### Upgrade notes` heading. Edit the section before the release if a pull request's description changed since; it is read when the release is made.
- The release body has these sections, each left out when empty:
  - **Highlights**: for each pull request with notes, a heading made from its title (without the Conventional Commits type, first letter capitalised), the section's text with its headings moved below that heading, and a link to the pull request.
  - **Upgrade notes**: the `### Upgrade notes` parts, each with its pull request.
  - **All changes**: one line per change, "Title by @author in <pull request>", under Breaking changes (`type!:` or a `BREAKING CHANGE:` footer in the title or any of its commits), Features, Fixes, Performance and Other changes (a title without a type takes the type of its commits). Commits that reached `main` without a pull request are listed by themselves, with their short hash. `chore`, `docs`, `ci`, `test`, `refactor`, `build`, `style` and dependency updates are only counted, in one line. Pull requests with highlights are listed here too: Flint's "What's New" tab lists only these lines (`*` items under these headings), so list items from the pull requests' own text are written with `+`, which GitHub renders the same.
  - **Full Changelog**: the compare link to the release before (for the first release, its commits).
- Descriptions are untrusted text, so they can't change the structure of the release: HTML comments (the template's) are removed, other HTML is shown as text, `@mentions` become code (nobody is notified; the author in each list line is mentioned, as in GitHub's generated notes), headings are moved below the entry's own, an unclosed code fence is closed, and the sizes are bounded (10,000 bytes of notes per pull request, 120,000 for the whole body; GitHub's limit is 125,000 characters). What doesn't fit is left out with a line that says so.

The command reads git itself and never the network. `.github/scripts/release-notes.sh` asks it which pull requests the range has (by their merge commits, "Merge pull request #N from …", or a squashed commit's "(#N)"), fetches them with `gh api`, and runs it with them. The job `plan` of the Release workflow runs it with `pull-requests: read`; if anything fails there, the release is still published, with GitHub's generated notes, and the step summaries of `plan` and `publish` say so.

To see the notes of a range locally, write the pull requests as a JSON array (`gh pr view N --json number,title,body,author` objects) and run:

```bash
go run ./cmd/releasenotes -version v0.7.0 -to v0.7.0 -list-prs          # the pull requests: 83
go run ./cmd/releasenotes -version v0.7.0 -to v0.7.0 -prs prs.json      # the body
```

To rewrite the notes of a published release, for example one made before this or with generated notes after a failure, or after editing a pull request's Release notes section: Actions ▸ **Release notes** ▸ Run workflow with the tag (or `gh workflow run release-notes.yml -f tag=v0.7.0`). It writes the notes the same way and replaces the release's body; only that job has `contents: write`, and the notes are in its step summary.

### Homebrew tap: one-time setup

The `homebrew` job does nothing (it logs a notice) until this is done. It also needs notarized releases, so the Apple signing secrets listed above must be set first.

1. Create a public repository for the tap. Homebrew requires the name to start with `homebrew-`; the default is `flint-ide/homebrew-tap`, which users install from with `brew install --cask flint-ide/tap/flint`.
2. Create a fine-grained personal access token with access to that repository only and the **Contents: Read and write** permission.
3. In this repository's **Settings ▸ Secrets and variables ▸ Actions**, add the token as the secret `HOMEBREW_TAP_TOKEN`.
4. If the tap has another name, add the repository variable `HOMEBREW_TAP` (`owner/homebrew-name`) and update the `brew install` command in `site/installation.md`.
5. Publish a release (or re-run the `homebrew` job of the last release's workflow run) and check that `Casks/flint.rb` appears in the tap, then remove the "not published yet" note from `site/installation.md`.

To check the cask locally after a release: `brew install --cask flint-ide/tap/flint`, `brew audit --cask --online flint-ide/tap/flint` and `brew uninstall --zap --cask flint`.

A release that also ships the headless host would add to the workflow: `task host:package:all VERSION=vX.Y.Z` on any runner (no cgo), the four `flint-host-<os>-<arch>.tar.gz` files and their `.sha256` lines in `SHA256SUMS.txt`, attestation for them, and the same files uploaded to the release. The install steps in Settings ▸ Machines already name those files.

The version is embedded with `-ldflags -X main.version=…` and written into `Info.plist`; local builds report `dev`. To build a universal app locally, run `task package:universal`.

Signing and notarization are optional. They run only when the Apple secrets are configured in the repository (`MACOS_CERTIFICATE`, `MACOS_CERTIFICATE_PASSWORD`, `MACOS_SIGNING_IDENTITY`, `APPLE_ID`, `APPLE_TEAM_ID`, `APPLE_APP_PASSWORD`). Without them the app is ad-hoc signed, and users have to right-click it and choose Open on first launch.

## Logs while developing

Flint writes its log to `~/Library/Logs/Flint/flint.log` on macOS and `~/.local/state/flint/flint.log` on Linux (Help ▸ Show Logs in Finder / File Manager). Go panics and the window's own errors are logged there too. Use `internal/redact` for anything that might contain secrets or personal paths before it reaches the log.

## User documentation site

The user guide lives in `site/` as Markdown: one file per page, the sidebar in `site/_nav.md` (`## Section` and `- [Title](page.md)` lines). `cmd/docsite` renders it with goldmark (no other dependencies) and fails on pages missing from the nav and on broken links or anchors.

Screenshots and the README's tour GIF live in `site/images/` (copied to the site as they are; a missing image fails the build). Take them from a clean checkout (`go run . <folder>`, under Xvfb on Linux as in [The native UI](#the-native-ui)) with a throwaway `FLINT_CONFIG_DIR`, a `KUBECONFIG` that points only at a local cluster and empty AWS config files, so no real account, cluster or path ends up in a picture.

```bash
make docs                                   # build into _site/ and preview at http://localhost:8090
go run ./cmd/docsite -src site -out _site   # build only
```

`.github/workflows/pages.yml` builds the site on pull requests that touch it and publishes it to GitHub Pages from `main` (repository Settings ▸ Pages ▸ Source: GitHub Actions). While the repository is private it only builds it: Pages needs a public repository on the free plan.
