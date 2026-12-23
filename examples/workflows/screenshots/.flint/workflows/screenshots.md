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
