import type { Since } from '../../bindings/flint/internal/away/models'
import { timeAgo } from './prReview'
import { formatCost, formatTokens } from './usage'

export type { Since }

const count = (n: number, one: string, many = `${one}s`): string => `${n} ${n === 1 ? one : many}`

function testsText(t: Since['tests']): string {
  if (t.runs === 0) return ''
  const named = t.names?.length ? ` (${t.names.join(', ')})` : ''
  const how = t.failed ? `failed${named}` : 'passed'
  return t.runs === 1 ? `a test run ${how}` : `${t.runs} test runs, the last one ${how}`
}

function stepsText(steps: Since['steps']): string[] {
  const names = (failed: boolean) => (steps ?? []).filter((s) => s.failed === failed).map((s) => s.title).join(', ')
  const done = names(false)
  const failed = names(true)
  return [done && `done: ${done}`, failed && `failed: ${failed}`].filter(Boolean)
}

/** What happened, in the order it matters: what waits for the user, what was done, what it cost. */
export function sinceText(s: Since): string {
  const lines = s.added + s.deleted > 0 ? ` +${s.added} −${s.deleted}` : ''
  const cost = s.costUsd > 0 ? `${s.estimated ? '~' : ''}${formatCost(s.costUsd)}` : s.tokens > 0 ? `${formatTokens(s.tokens)} tokens` : ''
  return [
    s.questions > 0 && `${count(s.questions, 'question')} waiting for you`,
    ...stepsText(s.steps),
    s.turns > 0 && count(s.turns, 'turn'),
    s.fileCount > 0 && `${count(s.fileCount, 'file')} changed${lines}`,
    testsText(s.tests),
    cost,
  ]
    .filter(Boolean)
    .join(' · ')
}

/** The line's start: "Since you last looked, 12m ago". */
export const sinceLabel = (s: Since, now = Date.now()): string => `Since you last looked, ${timeAgo(new Date(s.from).toISOString(), now)}`

/** The files, and what the numbers do not say. */
export function sinceHint(s: Since): string {
  const files = (s.files ?? []).map((f) => (f.counted ? `${f.path} +${f.added} −${f.deleted}` : f.path))
  const more = s.fileCount - files.length
  if (more > 0) files.push(`…and ${count(more, 'more file')}`)
  return [
    ...files,
    files.length > 0 && 'Files that changed in the folder, whoever changed them.',
    s.uncounted && 'Some lines are not counted: a binary or large file, or many files.',
    'Counted by Flint; no agent was asked.',
  ]
    .filter(Boolean)
    .join('\n')
}

/** What the user looks at: a tab, while Flint is in front. */
export interface Looks {
  /** The user looks at tab now ('' for nothing). */
  look: (tab: string) => void
}

/** Tabs passed on the way to another one are not left: leaving takes this long. */
export const LEAVE_AFTER_MS = 3000

/** Calls left when the user has not looked at a tab for LEAVE_AFTER_MS, and back when they look at a tab again (also at one that was not left here: the page may have been reloaded meanwhile). */
export function createLooks(on: { left: (tab: string) => void; back: (tab: string) => void }, timers: { set: (fn: () => void, ms: number) => unknown; clear: (t: unknown) => void }): Looks {
  let tab = ''
  const leaving = new Map<string, unknown>()
  return {
    look(next) {
      if (next === tab) return
      const prev = tab
      tab = next
      if (prev) {
        leaving.set(prev, timers.set(() => {
          leaving.delete(prev)
          on.left(prev)
        }, LEAVE_AFTER_MS))
      }
      if (!next) return
      if (leaving.has(next)) {
        timers.clear(leaving.get(next))
        leaving.delete(next)
      } else on.back(next)
    },
  }
}
