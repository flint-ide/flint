# Contributing to Flint

Thanks for your interest in Flint. This document explains how to propose changes and what a pull request needs before it can be merged.

By participating you agree to follow the [Code of Conduct](CODE_OF_CONDUCT.md).

Read [docs/PRINCIPLES.md](docs/PRINCIPLES.md) first: minimal dependencies, simplicity, extensibility, AI-first and configurability decide what gets merged. A pull request that trades one of them away says so and why.

## Proposing changes

- **Bugs**: open an issue, ideally with **Help ▸ Report an Issue…** in Flint, which fills in versions and a redacted log tail. Include steps to reproduce.
- **Small fixes** (typos, obvious bugs, small improvements): open a pull request directly.
- **Big features or architectural changes**: open an issue first and describe the problem and the approach. Flint deliberately stays small and fast, so agreeing on scope before you write code saves everyone time.
- **Security vulnerabilities**: do not open a public issue. Follow [SECURITY.md](SECURITY.md).

## Development setup

See [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md) for requirements, building, tests and the native UI. [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) explains how the code is organized.

## Branches and commits

- Branch from `main`. Use a short descriptive name, for example `feat/http-client` or `fix/terminal-resize`.
- Use [Conventional Commits](https://www.conventionalcommits.org/):

  ```
  <type>: <description>

  <optional body explaining why>
  ```

  Types: `feat`, `fix`, `refactor`, `docs`, `test`, `chore`, `perf`, `ci`.
- Keep commits focused. A pull request should do one thing.

## Tests

Every change in behavior needs tests.

- **Go**: table-driven tests next to the code (`*_test.go`). Run `make test` (it uses `-race`). Database code that talks to a real server goes behind the `integration` build tag (`make test-db-up && make test-integration`).
- **The window** (`nativeui/`, its own module): test an area without a window, with `shell/shelltest`, a fake `Backend` and the events it takes, and widget behaviour through `input.Router` where it matters (`cd nativeui && go test -race ./...`, also in `make test`). The rules and the checklist are in [docs/design/native-ui.md](docs/design/native-ui.md#how-to-port-an-area).
- Tests must not touch the network or your real configuration. Use `FLINT_CONFIG_DIR` for a temporary config directory, fakes on `PATH` for external CLIs, and local fakes for network APIs (see the fake GitHub in `internal/github/githubtest`).

## Code style

- Go is formatted with `gofmt` and must pass `go vet` (`make lint`).
- Prefer small, focused files and functions. Organize by feature, not by type.
- Comments explain why, not what. Give new Go packages and exported identifiers a doc comment.
- Heavy work (diffs, matching, parsing) belongs in Go; the UI renders results.
- Nothing blocks the window's frame loop: backend calls from the UI go through `shell.Go` (docs/design/native-ui.md).
- If you change a Go service (`api_*.go`) or a type it returns, update the areas that call it: their `Backend` interface (`nativeui/<area>`) and adapter (`gio_<area>.go`).
- Update [docs/FEATURES.md](docs/FEATURES.md) and [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) when you add or change a feature or a stored file.

## Security rules for contributors

Flint opens untrusted repositories and renders untrusted content. Keep these rules in mind (the threat model is in [ARCHITECTURE.md](docs/ARCHITECTURE.md#security-model)):

- **Validate anything passed to a CLI.** Names that come from the UI or from command output (containers, contexts, namespaces, branches, profiles) must be checked against a strict pattern before they reach `exec.Command`.
- **Never pass user strings as flags.** Put user values where they cannot be parsed as options (after `--`, as a validated positional argument, or through stdin). Never build a shell command line from user input.
- **No secrets in logs.** Anything that may contain credentials, tokens or personal paths goes through `internal/redact` before it reaches the log, a bug report, or an agent prompt. Database passwords belong in the Keychain only.
- **No raw HTML rendering.** Markdown is drawn by Flint's own renderer (`nativeui/markdown`) without raw HTML, and nothing renders HTML or runs scripts from content.
- **Keep the APIs narrow.** Expose specific operations (for example "rename this path inside a workspace root") instead of general ones (for example "run this command"), and validate arguments in Go.
- **Respect Restricted Mode.** Anything that could execute project code (language servers, hooks, project-level agent settings, auto-started terminals) must check workspace trust.

## Pull request checklist

Before you request a review:

- [ ] The change is focused and the description explains what and why
- [ ] `make test` passes
- [ ] `make lint` passes (and `make vuln` if you changed dependencies)
- [ ] New behavior has tests
- [ ] The areas that call a changed Go service are updated (`Backend`, `gio_<area>.go`)
- [ ] User-visible changes are documented in `docs/FEATURES.md`
- [ ] The description's **Release notes** section says what users will notice, for them (or "none"); it becomes the release notes (see "Release process" in [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md#release-process))
- [ ] The security rules above are followed
- [ ] Commits follow Conventional Commits

## Sign-off

A Developer Certificate of Origin (DCO) sign-off is not required. By submitting a pull request you agree that your contribution is licensed under the project's [MIT License](LICENSE).
