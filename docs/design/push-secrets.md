# Secrets in what an agent committed

An agent that needs a token to get something running sometimes writes it into a file and commits it. A review of the final state doesn't show it when a later commit took it out again, but the push publishes every commit. A push can't be taken back, so Flint looks before it.

## What is checked

`push_check.go` reads the lines that the outgoing commits add, commit by commit (`git.Repo.AddedLines`), with `redact.Leak`.

| Push | Commits checked |
|---|---|
| **Create PR**, `flint task pr` | All that the push of the task's branch would publish (`git.Repo.Outgoing`: on no branch of the remote, as far as the last fetch knows), the user's own included |
| **Create pull requests…**, `flint run pr` | The same, for each repository |
| **Push** and **Commit and Push** in an agent task's worktree | The same |
| **Push** and **Commit and Push** in a workspace folder | Those [agent blame](agent-blame.md) has on record as an agent's |

Not checked: a `git push` in a terminal, by the user or by an agent. Flint doesn't run it.

One check reads at most 1,000 commits and 32 MB of diff, and 20 seconds. Before a pull request the question says when that was not enough or the check failed. A plain push goes on then, and the failure is logged.

## The question

A finding is told by file, line, commit and kind, never by its value. Before a pull request it stands at the top of the question Flint asks anyway; a plain push asks only when something was found. **Cancel** is the default. **Push Anyway** goes on: the user knows a made-up value when they see one. **✦ Ask Agent** cancels and puts a request in the draft of the task's chat: take the secret out, rewrite the commits that aren't pushed yet, repeat nothing. The question says that a secret pushed before has to be revoked.

If the branch gets new commits while the question is open, nothing is pushed.

## Few false alarms

`redact.Secrets` takes out too much on purpose. A question on every push about a fixture would teach the user to click through it, so `redact.Leak` is narrow:

- **Tokens with their issuer's shape** (AWS, GitHub, GitLab, npm, Slack, Stripe, Google, model providers), in any file, with the length the issuer uses.
- **Private keys**, signed tokens (JWT) and passwords in a URL to another computer, outside tests, examples and documentation.
- **A random-looking value** (16 characters or more, letters and digits, high entropy) as a quoted literal given to a name like `client_secret`, or in an environment file.

Left out: values that say they are made up (`EXAMPLE`, `changeme`), typed ones (`0123456789`, `A1b2C3d4`), lock files, `.env.example`. So a weak password (`summer2026`) is not found. The check is a net under the review, not a guarantee.

Measured on 2026-12-23:

| Text | Lines | `HasSecretValue` | `Leak` |
|---|---|---|---|
| This repository's last 418 commits (each compared with its parents) | 109,134 | 49 lines in 25 commits | 0 |
| The whole tree at the 27 commits where the clone's history begins | 9,374,880 | not run | 0 |
| Go's standard library and Go modules (`golang.org/x`, Google, pgx, Wails…) | 12.9 million | not run | 6 lines, 3 different: a test key in Go's `crypto/x509`, a temporary AWS key id in a test, a public search key |
| The AWS SDK for Go | 6.1 million | not run | 2, both in API examples |
| `node_modules` of the frontend and of the test tools | 3.6 million | not run | 0 |
| Python's packages on the build machine | 446,938 | not run | 4, all in documentation inside packages |

It never found a real secret there, because there was none to find: what it recognises is covered by `internal/redact/leak_test.go`.

## Left out

- **Asking the issuer whether a token works.** That sends the secret somewhere.
- **A list of findings to ignore.** With numbers like these, Push Anyway is enough.
- **Rewriting the commits for the user.** The agent or the user does it, with git.
