import { createStore } from '../lib/store'
import * as CoverageAPI from '../../bindings/flint/coverageapi'
import type { CoverageSummary } from '../../bindings/flint/models'
import { testrun } from '../wails/models'
import { errorMessage } from '../api/backend'
import { testLang } from '../lib/testFiles'
import { askAgent } from '../lib/askAgent'
import { uncoveredPrompt } from '../lib/coverage'
import type { TestRequest } from '../lib/runTree'
import { rootFor } from './activeRoot'
import { showToast } from './dialog'
import { runTests, type RunExit } from './run'

// Go test coverage: a test run with -coverprofile in the Tests tab. Go keeps the
// report of the latest one (CoverageAPI); editors and diffs ask it for their lines
// (lib/coverageGutter.ts), so marks stay right after edits. Not part of session restore.

interface CoverageState {
  /** Totals of the last run with coverage; null: none, or cleared. */
  summary: CoverageSummary | null
}

export const useCoverage = createStore<CoverageState>(() => ({ summary: null }))

/** Runs Go tests in the Tests tab with coverage, then marks the lines they ran. */
export async function coverTests(req: TestRequest): Promise<void> {
  if (req.lang !== 'go') return showToast('Coverage is supported for Go tests', 'error')
  let id = ''
  await runTests(req, {
    start: (runId) => {
      id = runId
      return CoverageAPI.StartTests(runId, testrun.Request.createFrom(req))
    },
    onExit: (exit) => void loadCoverage(id, exit),
    again: () => coverTests(req),
  })
}

async function loadCoverage(id: string, exit: RunExit | null): Promise<void> {
  if (!exit || exit.stopped || exit.error) return void CoverageAPI.Discard(id).catch(() => undefined)
  try {
    useCoverage.setState({ summary: await CoverageAPI.Load(id) })
  } catch {
    showToast('No coverage was written (did the tests build?)', 'error')
  }
}

export async function clearCoverage(): Promise<void> {
  await CoverageAPI.Clear()
  useCoverage.setState({ summary: null })
}

const dirname = (p: string) => p.slice(0, Math.max(p.lastIndexOf('/'), 1))

export function coverTestAt(path: string, name: string): Promise<void> {
  return coverTests({ lang: 'go', dirs: [dirname(path)], tests: [name] })
}

export function coverTestsInFile(path: string): Promise<void> {
  return coverTests({ lang: 'go', dirs: [dirname(path)], file: path })
}

/** Every test of the package path belongs to; path may be any of its Go files. */
export function coverTestsInPackage(path: string): Promise<void> {
  return coverTests({ lang: 'go', dirs: [dirname(path)] })
}

/** Runs the tests of the Go packages with changes in repo's work tree since base ('': HEAD). */
export async function coverChangedPackages(repo: string, base = ''): Promise<void> {
  let dirs: string[]
  try {
    dirs = (await CoverageAPI.ChangedPackages(repo, base)) ?? []
  } catch (err) {
    return showToast(`Coverage: ${errorMessage(err)}`, 'error')
  }
  await coverTests({ lang: 'go', dirs })
}

/** Asks the agent for tests of a file's changed lines that no test ran (draft, or sent right away). */
export async function testUncoveredWithAgent(path: string, lines: number[], send = false): Promise<void> {
  const root = rootFor(path)
  await askAgent({ prompt: uncoveredPrompt(path, root, lines), attachments: [{ path }], send, root })
}

export const isGoFile = (path: string | null | undefined): path is string => !!path && path.endsWith('.go')
/** Go test files run with coverage. */
export const coverable = (path: string | null | undefined): path is string => !!path && testLang(path) === 'go'
