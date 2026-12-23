import { createStore } from '../lib/store'
import * as CoverageAPI from '../../bindings/flint/coverageapi'
import type { CoverageSummary } from '../../bindings/flint/models'
import { testrun } from '../wails/models'
import { errorMessage } from '../api/backend'
import { askAgent } from '../lib/askAgent'
import { coverableTests, coverageLang, uncoveredPrompt, type CoverageLang } from '../lib/coverage'
import type { TestRequest } from '../lib/runTree'
import { rootFor } from './activeRoot'
import { showToast } from './dialog'
import { runTests, type RunExit } from './run'

// Test coverage (Go, jest, vitest, pytest): a test run in the Tests tab that also says
// which lines ran. Go keeps each project's latest report (CoverageAPI); editors and diffs ask it for their lines
// (lib/coverageGutter.ts), so marks stay right after edits. Not part of session restore.

interface CoverageState {
  /** Totals of the last run with coverage; null: none, or cleared. */
  summary: CoverageSummary | null
}

export const useCoverage = createStore<CoverageState>(() => ({ summary: null }))

/** Runs tests in the Tests tab with coverage, then marks the lines they ran. loaded: their report was read. */
export async function coverTests(req: TestRequest, loaded?: () => void): Promise<void> {
  let id = ''
  await runTests(req, {
    start: (runId) => {
      id = runId
      return CoverageAPI.StartTests(runId, testrun.Request.createFrom(req))
    },
    onExit: (exit) => void loadCoverage(id, exit).then((ok) => ok && loaded?.()),
    again: () => coverTests(req),
  })
}

async function loadCoverage(id: string, exit: RunExit | null): Promise<boolean> {
  if (!exit || exit.stopped || exit.error) {
    void CoverageAPI.Discard(id).catch(() => undefined)
    return false
  }
  try {
    useCoverage.setState({ summary: await CoverageAPI.Load(id) })
    return true
  } catch {
    showToast('No coverage was written (did the tests start?)', 'error')
    return false
  }
}

export async function clearCoverage(): Promise<void> {
  await CoverageAPI.Clear()
  useCoverage.setState({ summary: null })
}

const dirname = (p: string) => p.slice(0, Math.max(p.lastIndexOf('/'), 1))

export function coverTestAt(path: string, name: string): Promise<void> {
  const lang = coverableTests(path)
  return lang ? coverTests({ lang, dirs: [dirname(path)], file: lang === 'js' ? path : undefined, tests: [name] }) : Promise.resolve()
}

export function coverTestsInFile(path: string): Promise<void> {
  const lang = coverableTests(path)
  return lang ? coverTests({ lang, dirs: [dirname(path)], file: path }) : Promise.resolve()
}

/** Every test of the Go package, package.json or Python project path belongs to. */
export function coverTestsInPackage(path: string): Promise<void> {
  const lang = coverageLang(path)
  return lang ? coverTests({ lang, dirs: [dirname(path)] }) : Promise.resolve()
}

/**
 * Runs the tests of what changed in repo's work tree since base ('': HEAD): of the
 * project of file, the changed file someone looks at, or of each one with changes,
 * one after the other. A run that fails to start or is stopped ends it.
 */
export async function coverChanges(repo: string, base = '', file = ''): Promise<void> {
  let runs: TestRequest[]
  try {
    runs = (await CoverageAPI.Changed(repo, base, file)).map((r) => ({ lang: r.lang as CoverageLang, dirs: r.dirs ?? [], related: r.related ?? undefined }))
  } catch (err) {
    return showToast(`Coverage: ${errorMessage(err)}`, 'error')
  }
  const next = async (): Promise<void> => {
    const req = runs.shift()
    if (req) await coverTests(req, () => void next())
  }
  await next()
}

/** Asks the agent for tests of a file's changed lines that no test ran (draft, or sent right away). */
export async function testUncoveredWithAgent(path: string, lines: number[], send = false): Promise<void> {
  const root = rootFor(path)
  await askAgent({ prompt: uncoveredPrompt(path, root, lines), attachments: [{ path }], send, root })
}
