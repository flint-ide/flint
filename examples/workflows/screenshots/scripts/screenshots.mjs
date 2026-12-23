// Takes the screenshots that Flint shows at the approval step
// (.flint/workflows/screenshots.md), with the project's own Playwright.
import { spawn } from 'node:child_process'
import { chromium } from 'playwright' // or from '@playwright/test', whichever the project has

// Yours to change: how the app is started, where it answers, and what to look at.
// The files are the ones the workflow names in `artifacts`.
const SERVER = ['node', 'scripts/serve.mjs'] // for example ['npm', 'run', 'dev']
const ADDRESS = 'http://127.0.0.1:4173'
const SHOTS = [
  { file: 'shots/desktop.png', path: '/', width: 1280, height: 800 },
  { file: 'shots/phone.png', path: '/', width: 390, height: 844 },
]

const windows = process.platform === 'win32'
// A process group of its own, so that what `npm run` started ends with it.
const server = spawn(SERVER[0], SERVER.slice(1), { stdio: 'inherit', detached: !windows, shell: windows })
let ended = false
server.on('error', (err) => { ended = true; console.error(err.message) })
server.on('exit', () => { ended = true })

try {
  await answers(ADDRESS)
  const browser = await chromium.launch()
  for (const { file, path, width, height } of SHOTS) {
    const page = await browser.newPage({ viewport: { width, height } })
    page.on('pageerror', (err) => {
      console.error(`${path}: ${err.message}`)
      process.exitCode = 1 // a page that throws is not ready to be approved
    })
    const response = await page.goto(ADDRESS + path, { waitUntil: 'load' })
    if (!response?.ok()) throw new Error(`${path} answered ${response?.status()}`)
    await page.screenshot({ path: file, animations: 'disabled' })
    await page.close()
    console.log(`${file}: ${path} at ${width} x ${height}`)
  }
  await browser.close()
} catch (err) {
  console.error(err.message)
  process.exitCode = 1
} finally {
  if (!ended) windows ? server.kill() : process.kill(-server.pid)
}

/** Waits until the app answers, for at most 60 seconds. */
async function answers(url) {
  for (const until = Date.now() + 60_000; Date.now() < until; await new Promise((r) => setTimeout(r, 200))) {
    if (ended) throw new Error(`${SERVER.join(' ')} ended before it answered`)
    if (await fetch(url).then(() => true, () => false)) return
  }
  throw new Error(`nothing answers on ${url}`)
}
