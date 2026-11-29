import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import {
  actionsEnabled,
  chatAcceptsMessages,
  coerceTabData,
  emptyTranscript,
  errorTitle,
  folderRows,
  machinesWithTabs,
  machinesWithoutTabs,
  mergeTranscript,
  readTranscript,
  QUESTION_BUTTONS,
  readAll,
  readsFor,
  remoteTabKey,
  runActions,
  runStateLabel,
  showsInstallSteps,
  taskStoppable,
  workspaceBanner,
  workspaceLine,
  workspaceTitle,
  capTranscript,
  mergeReads,
  readCoalescer,
  MAX_TRANSCRIPT_CHARS,
  MAX_TRANSCRIPT_ITEMS,
  type ChatEventsReply,
  type Reads,
  type WorkspaceStatus,
} from './remoteWorkspace'
import type { AgentEvent } from './agentReducer'

const status = (over: Partial<WorkspaceStatus> = {}): WorkspaceStatus => ({
  id: 'box', name: 'Build box', state: 'connected', kind: '', error: '', stderr: '', attempt: 0, retryInSeconds: 0, version: '1.2.3', ...over,
})

describe('workspaceBanner', () => {
  const table: [string, WorkspaceStatus | undefined, string | null, boolean][] = [
    ['connected: none', status(), null, false],
    ['never connected (a restored tab)', undefined, 'Not connected', false],
    ['idle', status({ state: 'idle' }), 'Not connected', false],
    ['closed', status({ state: 'closed' }), 'Not connected', false],
    ['connecting', status({ state: 'connecting' }), 'connecting…', false],
    ['reconnecting in 4 s', status({ state: 'reconnecting', retryInSeconds: 4 }), 'reconnecting in 4 s…', false],
    ['reconnecting with the loss', status({ state: 'reconnecting', error: 'connection lost' }), 'reconnecting… (connection lost)', false],
    ['failed with ssh message', status({ state: 'failed', error: 'ssh could not connect: Permission denied (publickey).' }), 'connection failed: ssh could not connect: Permission denied (publickey).', true],
    ['failed without a message', status({ state: 'failed' }), 'connection failed: unknown error', true],
  ]
  for (const [name, st, text, retry] of table) {
    it(name, () => {
      const b = workspaceBanner(st)
      if (text === null) return assert.equal(b, null)
      assert.equal(b?.text, text)
      assert.equal(b?.retry, retry)
    })
  }
  it('has a tone per state', () => {
    assert.equal(workspaceBanner(status({ state: 'failed' }))?.tone, 'error')
    assert.equal(workspaceBanner(status({ state: 'connecting' }))?.tone, 'busy')
    assert.equal(workspaceBanner(undefined)?.tone, 'quiet')
  })
})

describe('actions are disabled unless connected: nothing is queued', () => {
  for (const state of ['idle', 'connecting', 'reconnecting', 'failed', 'closed'] as const) {
    it(state, () => assert.equal(actionsEnabled(status({ state })), false))
  }
  it('connected', () => assert.equal(actionsEnabled(status()), true))
  it('unknown', () => assert.equal(actionsEnabled(undefined), false))
})

describe('workspaceLine for the status item', () => {
  it('says what needs attention only', () => {
    assert.equal(workspaceLine(status()), '')
    assert.equal(workspaceLine(undefined), '')
    assert.equal(workspaceLine(status({ state: 'connecting' })), 'Build box: connecting…')
    assert.equal(workspaceLine(status({ state: 'reconnecting', retryInSeconds: 4 })), 'Build box: reconnecting in 4 s…')
    assert.equal(workspaceLine(status({ state: 'failed', error: 'no daemon' })), 'Build box: connection failed: no daemon')
  })
})

describe('error sentences by kind', () => {
  const kinds = ['ssh', 'no-daemon', 'too-old', 'refused', 'protocol', 'other', '']
  it('every kind has a title and they differ', () => {
    const titles = kinds.map(errorTitle)
    assert.equal(new Set(titles.slice(0, 6)).size, 6)
    assert.equal(errorTitle('something new'), errorTitle('other'))
  })
  it('the install steps help where an install or a start is missing', () => {
    assert.deepEqual(kinds.filter(showsInstallSteps), ['no-daemon', 'too-old', 'refused'])
  })
})

describe('folderRows', () => {
  it('shows trust, and the remote Restricted Mode text', () => {
    const rows = folderRows([{ path: '/srv/api', name: 'api', trusted: true }, { path: '/srv/web/', name: '', trusted: false }], 'Build box')
    assert.deepEqual(rows.map((r) => [r.name, r.detail, r.trusted]), [['api', 'trusted', true], ['web', 'Restricted Mode on Build box', false]])
  })
})

describe('tab data and titles', () => {
  it('coerces what a session saved', () => {
    assert.deepEqual(coerceTabData({ machine: 'box', folder: '/srv/api' }), { machine: 'box', folder: '/srv/api' })
    assert.deepEqual(coerceTabData({ machine: 'box' }), { machine: 'box', folder: '' })
    assert.deepEqual(coerceTabData({}), { machine: '', folder: '' })
    assert.equal(coerceTabData({ folder: '/x' }), null)
    assert.equal(coerceTabData('x'), null)
    assert.equal(coerceTabData(null), null)
    assert.equal(coerceTabData([1]), null)
  })
  it('titles are "<machine> ▸ <folder name>"', () => {
    assert.equal(workspaceTitle('Build box', '/srv/api'), 'Build box ▸ api')
    assert.equal(workspaceTitle('Build box', '/srv/api/'), 'Build box ▸ api')
    assert.equal(workspaceTitle('Build box', ''), 'Build box ▸ folders')
    assert.equal(workspaceTitle('', ''), 'Open Remote Workspace')
  })
  it('the key tells two workspaces apart', () => {
    assert.notEqual(remoteTabKey('a', 'b/c'), remoteTabKey('a/b', 'c'))
    assert.equal(remoteTabKey('a', 'b'), remoteTabKey('a', 'b'))
  })
})

describe('readsFor: which reads a remote:changed triggers', () => {
  it('reads what changed and nothing else', () => {
    assert.deepEqual(readsFor({ runs: true }, '', 0), { runs: true, tasks: false, chats: false, questions: false, transcript: false })
    assert.deepEqual(readsFor({ tasks: true, questions: true }, '', 0), { runs: false, tasks: true, chats: false, questions: true, transcript: false })
    assert.deepEqual(readsFor({ chats: true }, '', 0), { runs: false, tasks: false, chats: true, questions: false, transcript: false })
  })
  it('reads the open chat only when it has events past those shown', () => {
    assert.equal(readsFor({ chatSeqs: { c1: 5 } }, 'c1', 3).transcript, true)
    assert.equal(readsFor({ chatSeqs: { c1: 3 } }, 'c1', 3).transcript, false)
    assert.equal(readsFor({ chatSeqs: { c2: 9 } }, 'c1', 3).transcript, false)
    assert.equal(readsFor({ chatSeqs: { c1: 5 } }, '', 0).transcript, false)
  })
  it("reads the list of chats for any chat's new events (their state shows there)", () => {
    assert.equal(readsFor({ chatSeqs: { c2: 9 } }, 'c1', 3).chats, true)
    assert.equal(readsFor({ chatSeqs: {} }, 'c1', 3).chats, false)
  })
  it('reads the transcript when the list overflowed (chats without numbers)', () => {
    assert.equal(readsFor({ chats: true }, 'c1', 3).transcript, true)
  })
  it('reads everything after a reconnect', () => {
    assert.deepEqual(readAll(), { runs: true, tasks: true, chats: true, questions: true, transcript: true })
  })
})

describe('mergeTranscript', () => {
  const ev = (seq: number, text: string, kind = 'message_chunk'): AgentEvent => ({ sessionId: 'c1', seq, kind, text })
  const reply = (events: AgentEvent[], over: Partial<ChatEventsReply> = {}): ChatEventsReply => ({
    events, last: events.at(-1)?.seq ?? 0, reset: false, more: false, earlier: false, ...over,
  })
  const texts = (t: { chat: { items: { type: string; text?: string }[] } }) => t.chat.items.filter((i) => i.type === 'assistant').map((i) => i.text)

  it('adds events after what is shown', () => {
    const a = mergeTranscript(emptyTranscript, reply([ev(1, 'one '), ev(2, 'two')]))
    assert.deepEqual(texts(a), ['one two'])
    assert.equal(a.last, 2)
    const b = mergeTranscript(a, reply([ev(3, ' three')]))
    assert.deepEqual(texts(b), ['one two three'])
    assert.equal(b.last, 3)
  })
  it('never shows an event twice, whatever overlaps (after a reconnect)', () => {
    const a = mergeTranscript(emptyTranscript, reply([ev(1, 'a'), ev(2, 'b')]))
    const again = mergeTranscript(a, reply([ev(1, 'a'), ev(2, 'b'), ev(3, 'c')]))
    assert.deepEqual(texts(again), ['abc'])
    assert.equal(mergeTranscript(a, reply([ev(1, 'a'), ev(2, 'b')])), a)
    assert.equal(mergeTranscript(a, reply([])), a)
  })
  it('puts events in order', () => {
    assert.deepEqual(texts(mergeTranscript(emptyTranscript, reply([ev(2, 'b'), ev(1, 'a')]))), ['ab'])
  })
  it('a reset replaces what is shown (a daemon that restarted)', () => {
    const a = mergeTranscript(emptyTranscript, reply([ev(1, 'old'), ev(2, ' text'), ev(3, ' more')]))
    const r = mergeTranscript(a, reply([ev(1, 'new')], { reset: true, earlier: true }))
    assert.deepEqual(texts(r), ['new'])
    assert.equal(r.last, 1)
    assert.equal(r.earlier, true)
  })
  it('a reset that is also cut continues from the last event received', () => {
    const r = mergeTranscript(emptyTranscript, reply([ev(5, 'a'), ev(6, 'b')], { reset: true, more: true, last: 90, earlier: true }))
    assert.equal(r.last, 6)
  })
  it('reads on while the machine cuts the reply', async () => {
    const asked: number[] = []
    const pages: Record<number, ChatEventsReply> = {
      0: reply([ev(1, 'a'), ev(2, 'b')], { more: true, last: 4 }),
      2: reply([ev(3, 'c'), ev(4, 'd')], { last: 4 }),
    }
    const t = await readTranscript(emptyTranscript, async (after) => { asked.push(after); return pages[after] })
    assert.deepEqual(asked, [0, 2])
    assert.deepEqual(texts(t), ['abcd'])
    assert.equal(t.last, 4)
  })
  it('reads on after a cut reset without skipping events', async () => {
    const pages: Record<number, ChatEventsReply> = {
      9: reply([ev(5, 'a'), ev(6, 'b')], { reset: true, more: true, last: 8, earlier: true }),
      6: reply([ev(7, 'c'), ev(8, 'd')], { last: 8 }),
    }
    const prev = { ...emptyTranscript, last: 9 }
    const t = await readTranscript(prev, async (after) => pages[after])
    assert.deepEqual(texts(t), ['abcd'])
    assert.equal(t.earlier, true)
  })
  it('stops when a cut read brings nothing new', async () => {
    let n = 0
    await readTranscript(emptyTranscript, async () => { n++; return reply([], { more: true }) })
    assert.equal(n, 1)
  })
  it('keeps the note about earlier messages', () => {
    const a = mergeTranscript(emptyTranscript, reply([ev(1, 'a')], { earlier: true }))
    assert.equal(mergeTranscript(a, reply([ev(2, 'b')])).earlier, true)
  })
})

describe('a remote transcript shows the messages typed on the machine', () => {
  it('turns a user_message without an origin into a message, and keeps the order', () => {
    const events: AgentEvent[] = [
      { sessionId: 'c1', seq: 1, kind: 'user_message', text: 'Fix the test' },
      { sessionId: 'c1', seq: 2, kind: 'message_chunk', text: 'On it' },
      { sessionId: 'c1', seq: 3, kind: 'user_message', text: 'From another chat', origin: { sessionId: 'c2', agent: 'claude' } },
    ]
    const t = mergeTranscript(emptyTranscript, { events, last: 3, reset: false, more: false, earlier: false })
    assert.deepEqual(t.chat.items.map((i) => i.type), ['user', 'assistant', 'user'])
    assert.equal((t.chat.items[0] as { text: string }).text, 'Fix the test')
    assert.equal((t.chat.items[2] as { from?: string }).from !== undefined, true)
  })
})

describe('buttons and labels', () => {
  it('a run offers what the machine says is possible', () => {
    assert.deepEqual(runActions(['approve', 'sendBack', 'stop']), { approve: true, retry: false, sendBack: true, stop: true })
    assert.deepEqual(runActions(['retry', 'skip', 'remove']), { approve: false, retry: true, sendBack: false, stop: false })
    assert.deepEqual(runActions([]), { approve: false, retry: false, sendBack: false, stop: false })
  })
  it('run states read like the local panel', () => {
    assert.equal(runStateLabel('waiting'), 'Waiting for you')
    assert.equal(runStateLabel('mystery'), 'mystery')
  })
  it('only working or waiting tasks can be stopped', () => {
    assert.deepEqual(['queued', 'idle', 'working', 'waiting', 'finished', 'failed'].filter(taskStoppable), ['working', 'waiting'])
  })
  it('a chat takes messages when open and not working or waiting', () => {
    assert.equal(chatAcceptsMessages(true, 'idle'), true)
    assert.equal(chatAcceptsMessages(true, 'working'), false)
    assert.equal(chatAcceptsMessages(true, 'waiting'), false)
    assert.equal(chatAcceptsMessages(false, 'idle'), false)
  })
  it('a question offers Allow once and Deny only', () => {
    assert.deepEqual([...QUESTION_BUTTONS], ['Allow once…', 'Deny'])
  })
})

describe('machines with tabs', () => {
  const tab = (machine: string, folder = '') => ({ kind: 'contrib', view: 'remote-workspace', data: { machine, folder } })
  it('lists the machines of remote workspace tabs only', () => {
    const got = machinesWithTabs([tab('a'), tab('a', '/x'), tab('b', '/y'), tab(''), { kind: 'editor' }, { kind: 'contrib', view: 'other', data: { machine: 'c', folder: '' } }])
    assert.deepEqual([...got].sort(), ['a', 'b'])
  })
  it('finds the machines whose last tab closed', () => {
    assert.deepEqual(machinesWithoutTabs(new Set(['a', 'b']), new Set(['b'])), ['a'])
    assert.deepEqual(machinesWithoutTabs(new Set(['a']), new Set(['a', 'b'])), [])
    assert.deepEqual(machinesWithoutTabs(new Set(), new Set(['a'])), [])
  })
})

describe('read coalescing', () => {
  const only = (over: Partial<Reads>): Reads => ({ runs: false, tasks: false, chats: false, questions: false, transcript: false, ...over })
  const tick = () => new Promise((r) => setTimeout(r, 0))

  it('runs one read set at a time and merges a burst into one more', async () => {
    const ran: Reads[] = []
    let inFlight = 0
    let maxInFlight = 0
    const gates: (() => void)[] = []
    const request = readCoalescer(async (r) => {
      ran.push(r)
      inFlight++
      maxInFlight = Math.max(maxInFlight, inFlight)
      await new Promise<void>((resolve) => gates.push(resolve))
      inFlight--
    })
    const first = request(only({ runs: true }))
    const burst = Array.from({ length: 100 }, (_, i) => request(only(i % 2 ? { tasks: true } : { transcript: true })))
    await tick()
    assert.equal(ran.length, 1)
    gates.shift()!()
    await first
    await tick()
    assert.equal(ran.length, 2)
    assert.deepEqual(ran[1], only({ tasks: true, transcript: true }))
    gates.shift()!()
    await Promise.all(burst)
    assert.equal(ran.length, 2)
    assert.equal(maxInFlight, 1)
  })

  it('a failed read does not stop the next', async () => {
    let n = 0
    const request = readCoalescer(async () => {
      n++
      if (n === 1) throw new Error('down')
    })
    await Promise.all([request(only({ runs: true })), request(only({ chats: true }))])
    await request(only({ runs: true }))
    assert.equal(n, 3)
  })

  it('a request for nothing reads nothing', async () => {
    let n = 0
    await readCoalescer(async () => void n++)(only({}))
    assert.equal(n, 0)
  })

  it('mergeReads wants each read either wants', () => {
    assert.deepEqual(mergeReads(only({ runs: true }), only({ questions: true })), only({ runs: true, questions: true }))
  })
})

describe('the kept transcript', () => {
  const msg = (seq: number, text: string): AgentEvent => ({ sessionId: 'c1', seq, kind: 'user_message', text })
  const reply = (events: AgentEvent[], over: Partial<ChatEventsReply> = {}): ChatEventsReply => ({
    events, last: events.at(-1)?.seq ?? 0, reset: false, more: false, earlier: false, ...over,
  })

  it('keeps the tail and says older entries were dropped', () => {
    const n = MAX_TRANSCRIPT_ITEMS + 50
    const t = mergeTranscript(emptyTranscript, reply(Array.from({ length: n }, (_, i) => msg(i + 1, `m${i + 1}`))))
    assert.equal(t.chat.items.length, MAX_TRANSCRIPT_ITEMS)
    assert.equal(t.cut, true)
    const last = t.chat.items.at(-1)
    assert.ok(last && last.type === 'user' && last.text === `m${n}`)
    assert.equal(t.last, n)
    // The note stays on later reads.
    assert.equal(mergeTranscript(t, reply([msg(n + 1, 'x')])).cut, true)
  })

  it('bounds the kept size', () => {
    const big = 'y'.repeat(1 << 20)
    const t = mergeTranscript(emptyTranscript, reply(Array.from({ length: 8 }, (_, i) => msg(i + 1, big))))
    const size = t.chat.items.reduce((n, it) => n + ('text' in it ? it.text.length : 0), 0)
    assert.ok(size <= MAX_TRANSCRIPT_CHARS, `kept ${size}`)
    assert.equal(t.cut, true)
  })

  it('a short transcript is not cut', () => {
    const t = mergeTranscript(emptyTranscript, reply([msg(1, 'a')]))
    assert.equal(t.cut, false)
    assert.equal(capTranscript(t), t)
  })

  it('a machine that keeps answering more is read a bounded number of times', async () => {
    let n = 0
    await readTranscript(emptyTranscript, async (after) => {
      n++
      return reply([msg(after + 1, 'z')], { more: true })
    })
    assert.equal(n, 16)
  })
})
