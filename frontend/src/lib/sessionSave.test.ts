import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { sessionSaver, type SaveResult } from './sessionSave'
import { SESSION_BUDGET, SESSION_LIMIT, fitSnapshot, trimChat, type Fit, type SavedTab, type Snapshot } from './sessionSnapshot'

/** A session of chats whose drafts (never shortened) add up to about mb megabytes, plus a tab that changes. */
function session(mb: number, n = 0): Snapshot {
  const tabs: SavedTab[] = Array.from({ length: 8 }, (_, i) => ({
    kind: 'chat',
    title: `c${i}`,
    chat: { id: `c${i}`, agent: 'claude', cwd: '/p', draft: 'x'.repeat(Math.round((mb * (1 << 20)) / 8)), chat: trimChat({ items: [], plan: [], busy: false }) },
  }))
  return { version: 1, active: 0, tabs: [...tabs, { kind: 'file', path: '/p/a.ts', line: n + 1 }] }
}

/** How the store fits a session before sending it (store/session.ts, capture). */
const fit = (snap: Snapshot) => async (): Promise<Fit> => fitSnapshot(snap, SESSION_BUDGET, new Set(), SESSION_LIMIT)

type Step = {
  /** The session at this autosave (MB of drafts, and a change), or an error thrown while capturing it. */
  mb?: number
  n?: number
  error?: string
  /** What Go answers: written, refused as too large, or fails. */
  go?: 'saved' | 'refused' | 'fails'
}
type Want = { sent: number; toasts: string[] }

const cases: { name: string; steps: Step[]; want: Want }[] = [
  {
    name: 'a session that fits is sent, an unchanged one is not sent again',
    steps: [{ mb: 1 }, { mb: 1 }, { mb: 1, n: 1 }],
    want: { sent: 2, toasts: [] },
  },
  {
    name: 'over the limit even shortened: never sent, the toast appears once',
    steps: [{ mb: 5 }, { mb: 5 }, { mb: 5, n: 1 }, { mb: 6 }],
    want: { sent: 0, toasts: ['too large: 5 MB (limit 4 MB) [logged]'] },
  },
  {
    name: 'between the budget and the limit: sent, Go decides',
    steps: [{ mb: 3.9, go: 'saved' }],
    want: { sent: 1, toasts: [] },
  },
  {
    name: 'refused by Go: the same JSON is not resent, a change is, the toast appears once',
    steps: [{ mb: 3.9, go: 'refused' }, { mb: 3.9, go: 'refused' }, { mb: 3.9, n: 1, go: 'refused' }],
    want: { sent: 2, toasts: ['too large: 4.1 MB (limit 4 MB) [logged]'] },
  },
  {
    name: 'told again after a save succeeded in between',
    steps: [{ mb: 5 }, { mb: 1 }, { mb: 5 }],
    want: { sent: 1, toasts: ['too large: 5 MB (limit 4 MB) [logged]', 'too large: 5 MB (limit 4 MB) [logged]'] },
  },
  {
    name: 'a failed save and a too large session are told separately, each once',
    steps: [{ mb: 1, go: 'fails' }, { mb: 5 }, { mb: 1, n: 1, go: 'fails' }, { error: 'no terminal' }, { mb: 5, n: 1 }],
    want: { sent: 2, toasts: ['failed: disk full', 'too large: 5 MB (limit 4 MB) [logged]'] },
  },
  {
    name: 'a failed save is told again after a save succeeded',
    steps: [{ mb: 1, go: 'fails' }, { mb: 1, n: 1 }, { mb: 1, n: 2, go: 'fails' }],
    want: { sent: 3, toasts: ['failed: disk full', 'failed: disk full'] },
  },
]

describe('sessionSaver', () => {
  for (const c of cases) {
    it(c.name, async () => {
      let sent = 0
      const toasts: string[] = []
      let answer: Step['go'] = 'saved'
      const save = sessionSaver({
        send: async (_root, json): Promise<SaveResult> => {
          sent++
          if (answer === 'fails') throw new Error('disk full')
          const size = new TextEncoder().encode(json).length
          // A refusal reports the size after redaction, a little larger.
          return answer === 'refused' ? { saved: false, size: size + (200 << 10), limit: SESSION_LIMIT } : { saved: true, size, limit: SESSION_LIMIT }
        },
        report: (text, log) => {
          const m = /session is (.*) even after shortening chats \(limit (.*)\)/.exec(text)
          toasts.push(m ? `too large: ${m[1]} (limit ${m[2]})${log ? ' [logged]' : ''}` : `failed: ${text.replace('Could not save open tabs: ', '')}${log ? ' [logged]' : ''}`)
        },
        limit: SESSION_LIMIT,
        describe: (err) => (err instanceof Error ? err.message : String(err)),
      })
      for (const s of c.steps) {
        answer = s.go ?? 'saved'
        await save('/p', s.error ? () => Promise.reject(new Error(s.error)) : fit(session(s.mb!, s.n)))
      }
      assert.deepEqual({ sent, toasts }, c.want)
    })
  }

  it('the sessions above are where the cases say', () => {
    assert.ok(fitSnapshot(session(1), SESSION_BUDGET).size <= SESSION_BUDGET)
    const between = fitSnapshot(session(3.9), SESSION_BUDGET, new Set(), SESSION_LIMIT)
    assert.ok(between.size > SESSION_BUDGET && between.size <= SESSION_LIMIT && between.json !== undefined)
    assert.equal(fitSnapshot(session(5), SESSION_BUDGET, new Set(), SESSION_LIMIT).json, undefined)
  })
})
