# Get screenshots at the approval

You asked an agent for a change you can see. This recipe makes Flint open your web app on the agent's code, take screenshots of it and put them in front of you when the run asks for your approval. It uses the [Playwright](https://playwright.dev) your project already has. Flint downloads nothing: no browser and no package.

You need a project whose dependencies include `playwright` or `@playwright/test`, with its browser installed on this computer (`npx playwright install chromium`, once).

The complete recipe with a small page to try it on is [`examples/workflows/screenshots`](https://github.com/flint-ide/flint/tree/main/examples/workflows/screenshots) in Flint's repository.

## 1. Add the workflow

Save this as `.flint/workflows/screenshots.md` in your project:

```markdown
---
description: Change the interface, take screenshots of it and show them at the approval
---

## Implement

Do what the task asks, and nothing more. If `node_modules` is missing in this folder, install the project's dependencies first. If the change shows on a page or in a state that `scripts/screenshots.mjs` does not visit, change its list so that the screenshots show it, and keep the file names. Commit your work, but not the screenshots.

## Screenshots
type: script
run: screenshots
artifacts: shots/desktop.png, shots/phone.png
on-fail: Implement

Starts the app and takes its screenshots with the project's own Playwright.

## Approve
type: gate

Look at the screenshots and the diff. Approve to finish, or send the run back to Implement and say what looks wrong.
```

## 2. Add the script

Copy [`scripts/screenshots.mjs`](https://github.com/flint-ide/flint/blob/main/examples/workflows/screenshots/scripts/screenshots.mjs) into your project and change the three constants at its top:

```js
const SERVER = ['npm', 'run', 'dev']
const ADDRESS = 'http://127.0.0.1:5173'
const SHOTS = [
  { file: 'shots/desktop.png', path: '/settings', width: 1280, height: 800 },
  { file: 'shots/phone.png', path: '/settings', width: 390, height: 844 },
]
```

- `SERVER` starts your app. The script starts it itself because a script step has a network of its own: on Linux it cannot reach a server you have running.
- `ADDRESS` is where the app answers. Let the server listen on `127.0.0.1`.
- `SHOTS` are the pictures. Their files are the ones the workflow names in `artifacts`: at most 8, each up to 1 MiB (**`workflows.artifactMaxKiB`**).

The step fails, and the work goes back to the agent with the reason, when the app does not start, a page answers with an error, or a page throws an exception.

## 3. Name the script

Add a [run configuration](../guides/run-debug-test.md#run-configurations) called `screenshots` to `.flint/run.json`:

```json
{
  "version": 1,
  "configurations": [
    { "id": "screenshots", "name": "screenshots", "type": "command", "command": "node scripts/screenshots.mjs" }
  ]
}
```

Add `shots/` to `.gitignore`, so that no agent commits the pictures. Try the script once in a terminal with `node scripts/screenshots.mjs`. Then commit these files: a run uses what is committed when it starts.

## 4. Run it

Choose **Run Workflow…**, pick `screenshots`, and describe the change with a list of what must hold:

```markdown
Rename the button of the settings page.

## Acceptance criteria
- The button says "Save changes"
- It fits on a phone
```

The agent does the work and says which picture shows which criterion. When the run waits at **Approve**, the pictures are in the rows of the criteria, small; click one to see it large. Without acceptance criteria you find them in the detail of the step **Screenshots**. A picture is marked **Out of date** when the code changed after it was taken.

Flint knows which step took a picture and on which code. Whether it looks right is for you to say: **Send back…** returns the work with your note.

## When it does not work

- **`Cannot find package 'playwright'`**: the agent works in a folder of its own, a git worktree, where `node_modules` starts out missing. The first step tells the agent to install the dependencies there. If your project uses `@playwright/test`, change the script's `import`.
- **`Executable doesn't exist`**: this version of Playwright has no browser on this computer yet. Run `npx playwright install chromium` in a terminal.
- **`nothing answers on …`**: the server listens elsewhere, or needs something outside the step's [sandbox](../guides/workflows.md#the-sandbox), such as a database on your computer. Set **Network in the sandbox** to **Full network** under **Settings ▸ Workflows** if it does.

See also [Workflows](../guides/workflows.md#see-a-screenshot-at-the-approval), and [Work with agents](work-with-agents.md) for sending an agent a screenshot of your own.
