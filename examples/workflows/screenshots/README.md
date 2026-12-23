# Screenshots at the approval

A workflow that takes screenshots of a web app with the project's own Playwright and shows them where you approve the run. How to put it into your project: [Get screenshots at the approval](../../../site/how-to/screenshots-at-the-approval.md).

| File | What it is |
|---|---|
| `.flint/workflows/screenshots.md` | The workflow: an agent, the script, your approval |
| `.flint/run.json` | The run configuration `screenshots` that the script step names |
| `scripts/screenshots.mjs` | Starts the app, takes the screenshots, stops the app |
| `scripts/serve.mjs`, `app/` | A page to try it on; your project has its own app |

To try it, copy the folder, make it a git repository with one commit, run `npm install` (and `npx playwright install chromium` if Playwright has no browser yet), then `node scripts/screenshots.mjs`. The pictures are in `shots/`.
