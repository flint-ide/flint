import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import {
  SESSION_BUDGET,
  SESSION_LIMIT,
  chatAtLevel,
  chatsNeedSave,
  fileInSession,
  fitSnapshot,
  inside,
  parseSnapshot,
  tabSize,
  trimChat,
  utf8Length,
  type AutosavedChat,
  type SavedTab,
  type Snapshot,
} from './sessionSnapshot'
import type { ChatItem, ChatState } from './agentReducer'

describe('inside', () => {
  it('matches the root and paths under it, not siblings with the same prefix', () => {
    assert.equal(inside('/p/app', '/p/app'), true)
    assert.equal(inside('/p/app/src/main.go', '/p/app'), true)
    assert.equal(inside('/p/app/x', '/p/app/'), true)
    assert.equal(inside('/p/application/x', '/p/app'), false)
    assert.equal(inside('/elsewhere', '/p/app'), false)
  })
})

describe('fileInSession', () => {
  it('keeps an external file in the session that opened it', () => {
    assert.equal(fileInSession('/notes/a.md', '/p/app', ['/p/app']), true)
    assert.equal(fileInSession('/notes/a.md', '/p/app', ['/p/other']), false)
    assert.equal(fileInSession('/p/shared/a.go', '/p/other', ['/p/app', '/p/shared']), true)
  })

  it('keeps standalone files in the session without a project', () => {
    assert.equal(fileInSession('/notes/a.md', '', []), true)
    assert.equal(fileInSession('/notes/a.md', '/p/app', []), false)
  })
})

describe('parseSnapshot', () => {
  it('accepts what Flint wrote and drops unknown tabs', () => {
    const snap = parseSnapshot(JSON.stringify({ version: 1, active: 1, tabs: [{ kind: 'file', path: '/p/a' }, { kind: 'weird' }, null] }))
    assert.deepEqual(snap, { version: 1, active: 1, tabs: [{ kind: 'file', path: '/p/a' }] })
  })

  it('keeps the settled flag of a chat tab, and reads a snapshot without it', () => {
    const chat = { id: 'c', agent: 'claude', cwd: '/p', draft: '', chat: { items: [], plan: [], busy: false } }
    const snap = parseSnapshot(JSON.stringify({ version: 1, active: 0, tabs: [{ kind: 'chat', title: 'a', chat, settled: true }, { kind: 'chat', title: 'b', chat }] }))
    assert.deepEqual(snap?.tabs.map((t) => (t.kind === 'chat' ? t.settled : null)), [true, undefined])
  })

  it('rejects empty, broken and foreign documents', () => {
    assert.equal(parseSnapshot(''), null)
    assert.equal(parseSnapshot('{'), null)
    assert.equal(parseSnapshot('null'), null)
    assert.equal(parseSnapshot(JSON.stringify({ version: 99, active: 0, tabs: [] })), null)
    assert.equal(parseSnapshot(JSON.stringify({ version: 1, active: 0, tabs: {} })), null)
  })

  it('keeps the selected run configuration, ignoring bad values', () => {
    assert.equal(parseSnapshot(JSON.stringify({ version: 1, active: 0, tabs: [], runConfig: 'server' }))?.runConfig, 'server')
    assert.equal(parseSnapshot(JSON.stringify({ version: 1, active: 0, tabs: [], runConfig: 7 }))?.runConfig, undefined)
  })

  it('keeps the selected run configuration of each workspace folder, ignoring bad entries', () => {
    const runConfigs = { '/w/api': 'server', '/w/web': 'detected:npm:dev', rel: 'x', '/w/docs': '', '/w/x': 3 }
    const snap = parseSnapshot(JSON.stringify({ version: 1, active: 0, tabs: [], runConfigs }))
    assert.deepEqual(snap?.runConfigs, { '/w/api': 'server', '/w/web': 'detected:npm:dev' })
    assert.equal('runConfigs' in (parseSnapshot(JSON.stringify({ version: 1, active: 0, tabs: [], runConfigs: ['/w'] })) ?? {}), false)
  })

  it('keeps history tabs and revision diffs', () => {
    const tabs = [
      { kind: 'history', path: '/p/a' },
      { kind: 'diff', path: '/p/a', basePath: '/p/a', repoRoot: '/p', title: 'Δ a', baseRev: 'x^', rev: 'x' },
    ]
    assert.deepEqual(parseSnapshot(JSON.stringify({ version: 1, active: 0, tabs }))?.tabs, tabs)
  })

  it('defaults a bad active index to none', () => {
    assert.equal(parseSnapshot(JSON.stringify({ version: 1, active: 'x', tabs: [] }))?.active, -1)
  })

  it('keeps attached folders, dropping anything that is not an absolute path', () => {
    const snap = parseSnapshot(JSON.stringify({ version: 1, active: -1, tabs: [], roots: ['/w/web', 3, 'rel', '/w/docs'] }))
    assert.deepEqual(snap?.roots, ['/w/web', '/w/docs'])
    // A one-folder session (written before workspaces existed) has no roots at all.
    assert.equal('roots' in (parseSnapshot(JSON.stringify({ version: 1, active: -1, tabs: [] })) ?? {}), false)
  })
})

describe('trimChat', () => {
  it('keeps recent items, cuts long outputs and drops big diffs', () => {
    const long = 'x'.repeat(25_000)
    const chat: ChatState = {
      busy: true,
      plan: [],
      items: [
        ...Array.from({ length: 250 }, (_, i) => ({ type: 'assistant' as const, text: `m${i}` })),
        {
          type: 'tool',
          call: {
            id: 't1',
            output: long,
            diffs: [
              { path: '/p/small', oldText: 'a', newText: 'b' },
              { path: '/p/big', oldText: long, newText: long },
            ],
          },
        },
      ],
    }
    const out = trimChat(chat)
    assert.equal(out.busy, false)
    assert.equal(out.items.length, 200)
    assert.deepEqual(out.items[0], { type: 'assistant', text: 'm51' })
    const tool = out.items[199]
    if (tool.type !== 'tool') throw new Error('expected tool item')
    assert.ok(tool.call.output!.length < 8_010)
    assert.deepEqual(tool.call.diffs!.map((d) => d.path), ['/p/small'])
    assert.equal(chat.items.length, 251) // input untouched
  })
})

describe('trimChat cache', () => {
  it('returns the same trimmed copy for the same chat', () => {
    const chat: ChatState = { busy: false, plan: [], items: [{ type: 'assistant', text: 'hi' }] }
    assert.equal(trimChat(chat), trimChat(chat))
    assert.notEqual(trimChat({ ...chat }), trimChat(chat))
  })
})

describe('chatsNeedSave', () => {
  const session = (chat: Partial<ChatState> = {}, rest: Partial<AutosavedChat> = {}): AutosavedChat => ({
    chat: { busy: true, plan: [], items: [{ type: 'assistant', text: 'a' }], ...chat },
    draft: '',
    ...rest,
  })

  it('ignores text streaming into the last item', () => {
    const a = session()
    const b = session({ items: [{ type: 'assistant', text: 'ab' }] })
    assert.equal(chatsNeedSave({ s: a }, { s: b }), false)
    assert.equal(chatsNeedSave({ s: a }, { s: a }), false)
  })

  it('saves for opened or closed chats and structural changes', () => {
    const a = session()
    assert.equal(chatsNeedSave({}, { s: a }), true)
    assert.equal(chatsNeedSave({ s: a }, {}), true)
    assert.equal(chatsNeedSave({ s: a }, { t: a }), true)
    assert.equal(chatsNeedSave({ s: a }, { s: session({ busy: false }) }), true)
    assert.equal(chatsNeedSave({ s: a }, { s: session({ items: [...a.chat.items, { type: 'error', text: 'x' }] }) }), true)
    assert.equal(chatsNeedSave({ s: a }, { s: session({ totals: { inputTokens: 1, outputTokens: 0, costUsd: 0, contextTokens: 0, contextWindow: 0 } }) }), true)
    assert.equal(chatsNeedSave({ s: a }, { s: session({}, { draft: 'hi' }) }), true)
    assert.equal(chatsNeedSave({ s: a }, { s: session({}, { dormant: true }) }), true)
  })
})

describe('parseSnapshot: extension tabs', () => {
  it('keeps tab views with a key and drops malformed ones', () => {
    const raw = JSON.stringify({
      version: 1,
      active: 0,
      tabs: [
        { kind: 'contrib', view: 'flint.database.console', key: 'c1', title: 'Prod', data: { sql: 'select 1' } },
        { kind: 'contrib', view: 'flint.database.console', key: '', title: 'no key' },
        { kind: 'contrib', view: 'not an id', key: 'k', title: 'x' },
        // The board of the Projects feature before it was renamed (never released): reopened as the new kind
        // when its data is valid, dropped when it is not.
        { kind: 'contrib', view: 'backlog.board', key: '/p/plan', title: 'Backlog: Acme', data: { folder: '/p/plan' } },
        { kind: 'contrib', view: 'backlog.board', key: 'x', title: 'Backlog: Bad', data: { folder: 'relative' } },
        { kind: 'contrib', view: 'backlog.board', key: 'y', title: 'Backlog: None' },
        { kind: 'contrib', view: 'projects.board', key: '/p/new', title: 'Project: New', data: { folder: '/p/new' } },
      ],
    })
    const snap = parseSnapshot(raw)
    assert.deepEqual(snap?.tabs, [
      { kind: 'contrib', view: 'flint.database.console', key: 'c1', title: 'Prod', data: { sql: 'select 1' } },
      { kind: 'contrib', view: 'projects.board', key: '/p/plan', title: 'Project: Acme', data: { folder: '/p/plan' } },
      { kind: 'contrib', view: 'projects.board', key: '/p/new', title: 'Project: New', data: { folder: '/p/new' } },
    ])
  })
})


// ── fitSnapshot: synthetic sessions ──

/** A busy agent turn: tool calls with long output and a diff full of <>&, and assistant text. */
function busyItems(n: number, output: number): ChatItem[] {
  return Array.from({ length: n }, (_, i): ChatItem =>
    i % 2
      ? { type: 'assistant', text: `Step ${i}: ${'done. '.repeat(50)}` }
      : {
          type: 'tool',
          call: {
            id: `t${i}`,
            title: `Read file ${i}`,
            status: 'completed',
            input: `{"path":"/p/app/src/file${i}.ts"}`,
            output: `${i}:${'if (a < b && c > d) { x() }\n'.repeat(output / 28)}`,
            diffs: [{ path: `/p/app/src/file${i}.ts`, oldText: '<div>&amp;</div>\n'.repeat(60), newText: '<span>&lt;</span>\n'.repeat(60) }],
          },
        },
  )
}

const terminal = (id: string, lines: number): SavedTab => ({
  kind: 'terminal',
  id,
  title: id,
  cwd: '/p/app',
  output: Array.from({ length: lines }, (_, i) => `${id} ${i}: make <target> && echo ok`).join('\n'),
})

const chatTab = (id: string, items: ChatItem[], extra: { settled?: boolean } = {}): SavedTab => ({
  kind: 'chat',
  title: id,
  chat: { id, agent: 'claude', cwd: '/p/app', draft: `draft of ${id}`, chat: trimChat({ items, plan: [{ content: 'plan', status: 'pending' }], busy: false }) },
  ...extra,
})

/** Tabs fitting must never touch, around the ones it may. */
function session(middle: SavedTab[], active: number): Snapshot {
  return {
    version: 1,
    active: active + 2,
    tabs: [
      { kind: 'file', path: '/p/app/a.ts', line: 3, col: 1 },
      { kind: 'scratch', scratchId: 's1', scratchKind: 'sql', title: 'Query' },
      ...middle,
      { kind: 'diff', path: '/p/app/a.ts', basePath: '/p/app/a.ts', repoRoot: '/p/app', title: 'Δ a.ts' },
      { kind: 'contrib', view: 'flint.database.console', key: 'c1', title: 'Prod', data: { sql: 'select 1 <> 2' } },
    ],
    roots: ['/p/lib'],
    runConfigs: { '/p/app': 'server' },
    breakpoints: { '/p/app/a.ts': [3, 9] },
  }
}

function deepFreeze<T>(v: T): T {
  if (typeof v === 'object' && v !== null && !Object.isFrozen(v)) {
    Object.freeze(v)
    for (const x of Object.values(v)) deepFreeze(x)
  }
  return v
}

const bytes = (v: unknown) => new TextEncoder().encode(JSON.stringify(v)).length

describe('fitSnapshot', () => {
  it('measures a busy session: over the limit as saved today, chat transcripts are most of it', () => {
    const tabs = [
      ...Array.from({ length: 12 }, (_, i) => chatTab(`c${i}`, busyItems(260, 8_000))),
      ...Array.from({ length: 4 }, (_, i) => terminal(`term${i}`, 400)),
    ]
    const snap = session(tabs, 0)
    const total = bytes(snap)
    const chats = bytes(tabs.filter((t) => t.kind === 'chat'))
    const terms = bytes(tabs.filter((t) => t.kind === 'terminal'))
    const mb = (n: number) => `${(n / (1 << 20)).toFixed(2)} MB`
    console.log(`busy session: ${mb(total)}; 12 chats ${mb(chats)} (${Math.round((100 * chats) / total)}%), 4 terminals ${mb(terms)} (${Math.round((100 * terms) / total)}%)`)
    assert.ok(total > SESSION_LIMIT, `synthetic session is only ${total} bytes`)
    assert.ok(chats > 10 * terms)

    const out = fitSnapshot(snap, SESSION_BUDGET)
    assert.ok(out.size <= SESSION_BUDGET)
    assert.equal(out.size, bytes(out.snap))
    assert.equal(out.snap.tabs.length, snap.tabs.length)
    assert.deepEqual(out.fitted, out.snap.fitted)
  })

  it('returns a session under the budget as it is', () => {
    const snap = session([terminal('a', 400), chatTab('c', busyItems(20, 3_000))], 0)
    const out = fitSnapshot(snap, bytes(snap))
    assert.equal(out.snap, snap)
    assert.equal(out.size, bytes(snap))
    assert.equal(out.json, JSON.stringify(snap))
    assert.equal(out.fitted, undefined)
    assert.equal('fitted' in out.snap, false)
  })

  // Tabs: terminal A, live chat c1, settled chat c2, terminal B, dormant chat c3, active chat c4.
  const middle: SavedTab[] = [
    terminal('A', 400),
    chatTab('c1', busyItems(70, 3_000)),
    chatTab('c2', busyItems(70, 3_000), { settled: true }),
    terminal('B', 400),
    chatTab('c3', busyItems(70, 3_000)),
    chatTab('c4', busyItems(70, 3_000)),
  ]
  const ordered = deepFreeze(session(middle, 5))
  const dormant = new Set(['c3'])
  type Level = Record<string, number> // tab id → 0 unchanged; terminal 1: 100 lines, 2: none; chat 1–3: LEVELS
  // The order fitting must follow, one tab at a time.
  const steps: [string, number][] = [
    ['A', 1], ['B', 1],
    ['c2', 1], ['c3', 1], ['c1', 1], ['c4', 1],
    ['c2', 2], ['c3', 2], ['c1', 2], ['c4', 2],
    ['A', 2], ['B', 2],
    ['c2', 3], ['c3', 3], ['c1', 3], ['c4', 3],
  ]
  /** The snapshot fitting should give at a set of levels, built independently of fitSnapshot. */
  function expected(level: Level): Snapshot {
    let terms = 0
    let chats = 0
    const tabs = ordered.tabs.map((t): SavedTab => {
      if (t.kind === 'terminal' && level[t.id!]) {
        terms++
        return { ...t, output: level[t.id!] === 1 ? t.output.split('\n').slice(-100).join('\n') : '' }
      }
      if (t.kind === 'chat' && level[t.chat.id]) {
        chats++
        const chat = chatAtLevel(t.chat.chat, level[t.chat.id] - 1)
        return { ...t, chat: { ...t.chat, chat, shortened: chat.items.length < t.chat.chat.items.length ? 'messages' : 'details' } }
      }
      return t
    })
    return terms || chats ? { ...ordered, tabs, fitted: { chats, terminals: terms } } : ordered
  }
  const states: Level[] = [{}]
  for (const [id, l] of steps) states.push({ ...states[states.length - 1], [id]: l })
  const sizes = states.map((l) => bytes(expected(l)))

  it('each step makes the session smaller', () => {
    for (let k = 1; k < sizes.length; k++) assert.ok(sizes[k] < sizes[k - 1], `step ${k} (${steps[k - 1]}) does not shrink`)
  })

  for (let k = 1; k < states.length; k++) {
    const [id, l] = steps[k - 1]
    it(`step ${k}: ${id} to level ${l}, and nothing after it`, () => {
      const at = fitSnapshot(ordered, sizes[k], dormant)
      assert.deepEqual(at.snap, expected(states[k]))
      assert.equal(at.size, sizes[k])
      assert.equal(at.size, bytes(at.snap))
      assert.equal(at.json, JSON.stringify(at.snap))
      assert.deepEqual(at.fitted, at.snap.fitted)
      if (k < states.length - 1) assert.deepEqual(fitSnapshot(ordered, sizes[k] - 1, dormant).snap, expected(states[k + 1]))
    })
  }

  it('never changes which tabs there are, their order, drafts or other kinds', () => {
    const out = fitSnapshot(ordered, 0, dormant)
    assert.equal(out.snap.active, ordered.active)
    assert.deepEqual(
      out.snap.tabs.map((t) => [t.kind, t.kind === 'chat' ? t.chat.draft : t.kind === 'terminal' ? t.cwd : t]),
      ordered.tabs.map((t) => [t.kind, t.kind === 'chat' ? t.chat.draft : t.kind === 'terminal' ? t.cwd : t]),
    )
    for (const k of ['roots', 'runConfigs', 'breakpoints'] as const) assert.deepEqual(out.snap[k], ordered[k])
    for (const t of out.snap.tabs) if (t.kind === 'chat') assert.deepEqual(t.chat.chat.plan, [{ content: 'plan', status: 'pending' }])
  })

  it('is deterministic and leaves its input alone', () => {
    const before = JSON.stringify(ordered)
    const a = JSON.stringify(fitSnapshot(ordered, sizes[7], dormant).snap)
    const b = JSON.stringify(fitSnapshot(ordered, sizes[7], dormant).snap)
    assert.equal(a, b)
    assert.equal(JSON.stringify(ordered), before)
  })

  it('returns the shortest form when even that does not fit', () => {
    const drafts = session(
      Array.from({ length: 30 }, (_, i): SavedTab => {
        const t = chatTab(`d${i}`, busyItems(20, 1_000))
        return t.kind === 'chat' ? { ...t, chat: { ...t.chat, draft: 'a long draft '.repeat(1_000) } } : t
      }),
      0,
    )
    const out = fitSnapshot(drafts, 200_000)
    assert.ok(out.size > 200_000)
    assert.equal(out.size, bytes(out.snap))
    assert.equal(out.json, undefined) // over the limit: not stringified, it would not be sent
    assert.deepEqual(out.fitted, { chats: 30, terminals: 0 })
    for (const t of out.snap.tabs) if (t.kind === 'chat') assert.deepEqual([t.chat.chat.items.length, t.chat.shortened, t.chat.draft.length], [0, 'messages', 13_000])
    // Between the budget and the limit it is stringified: Go decides.
    assert.equal(fitSnapshot(drafts, 200_000, new Set(), out.size).json, JSON.stringify(out.snap))
  })

  // A chat whose items all stay at level 1 (≤ 50) but whose text is cut: "details", not "messages".
  const long: ChatItem[] = [{ type: 'user', text: 'go', attachments: [] }, { type: 'assistant', text: 'x'.repeat(30_000) }]
  for (const [name, before, want] of [
    ['only text cut', undefined, 'details'],
    ['only text cut, items left out in an earlier save', 'messages', 'messages'],
    ['only text cut, text cut before', 'details', 'details'],
  ] as const) {
    it(`marks a chat: ${name}`, () => {
      const t = chatTab('c', long)
      const tab: SavedTab = t.kind === 'chat' && before ? { ...t, chat: { ...t.chat, shortened: before } } : t
      const snap = session([tab], 0)
      const out = fitSnapshot(snap, bytes(snap) - 1)
      const c = out.snap.tabs[2]
      assert.ok(c.kind === 'chat')
      assert.equal(c.chat.chat.items.length, 2)
      assert.equal(c.chat.shortened, want)
    })
  }

  it('measures each transcript once: an unchanged chat is not stringified again', () => {
    const chats = Array.from({ length: 6 }, (_, i) => chatTab(`m${i}`, busyItems(80, 3_000)))
    const snap = () => session(chats.map((t) => ({ ...t })), 0) // new tab objects, as capture makes them
    const stringify = JSON.stringify
    let transcripts = 0
    let calls = 0
    JSON.stringify = ((v: unknown, ...rest: []) => {
      calls++
      if (typeof v === 'object' && v !== null && 'items' in v) transcripts++
      return stringify(v, ...rest)
    }) as typeof JSON.stringify
    try {
      fitSnapshot(snap(), 1 << 30) // under the budget: measured, stringified once
      transcripts = 0
      calls = 0
      const out = fitSnapshot(snap(), 1 << 30)
      assert.equal(transcripts, 0)
      assert.equal(calls, 2 + snap().tabs.length) // the rest, each tab's frame, the whole once
      assert.equal(out.json, stringify(out.snap))
      transcripts = 0
      const over = snap()
      fitSnapshot(over, bytes(over) - 1) // over: one chat shortened, measured once
      assert.equal(transcripts, 1)
    } finally {
      JSON.stringify = stringify
    }
  })

  it('measures a chat tab like its JSON', () => {
    const t = chatTab('s', busyItems(10, 500), { settled: true })
    assert.equal(tabSize(t), bytes(t))
  })

  it('measures UTF-8 bytes, not characters', () => {
    for (const [s, n] of [['a', 1], ['é', 2], ['中', 3], ['😀', 4], ['a中😀é', 10], ['\ud800', 3]] as const) assert.equal(utf8Length(s), n, s)
    const cjk: Snapshot = { version: 1, active: -1, tabs: [{ kind: 'terminal', title: 't', cwd: '/p', output: '終端出力の行\n'.repeat(400) }] }
    const chars = JSON.stringify(cjk).length
    const out = fitSnapshot(cjk, chars + 10) // fits in characters, not in bytes
    assert.equal(out.fitted?.terminals, 1)
    assert.ok(out.size <= chars + 10)
    assert.equal(out.size, bytes(out.snap))
  })
})

describe('chatAtLevel', () => {
  const chat = trimChat({ busy: false, plan: [], items: busyItems(60, 3_000) })
  for (const [level, items, text] of [[0, 50, 2_000], [1, 10, 500], [2, 0, 0]] as const) {
    it(`level ${level}: last ${items} items, text cut at ${text}, no diffs`, () => {
      const out = chatAtLevel(chat, level)
      assert.equal(out.items.length, items)
      assert.equal(chatAtLevel(chat, level), out) // cached
      for (const it of out.items) {
        if (it.type === 'tool') {
          assert.ok(it.call.output!.length <= text + 2)
          assert.equal(it.call.diffs, undefined)
        } else if (it.type === 'assistant') assert.ok(it.text.length <= text + 2)
      }
      if (items) assert.equal(out.items[items - 1].type, chat.items[chat.items.length - 1].type)
    })
  }

  it('returns the chat itself when nothing would change', () => {
    const small = trimChat({ busy: false, plan: [], items: [{ type: 'assistant', text: 'hi' }, { type: 'end', stopReason: 'end_turn' }] })
    assert.equal(chatAtLevel(small, 0), small)
    assert.equal(chatAtLevel(small, 1), small)
    assert.notEqual(chatAtLevel(small, 2), small)
  })
})

describe('remote files in a session', () => {
  const snap = (tabs: unknown[]) => JSON.stringify({ version: 1, active: 0, tabs })

  it('keeps a remote file by its address only', () => {
    const good = { kind: 'remote-file', machine: 'box', folder: '/srv/app', path: 'src/main.go' }
    const parsed = parseSnapshot(snap([good]))
    assert.deepEqual(parsed?.tabs, [good])
  })

  it('drops a remote file whose address is not valid', () => {
    const bad = [
      { kind: 'remote-file', machine: 'box', folder: '/srv/app', path: '../etc/passwd' },
      { kind: 'remote-file', machine: 'box', folder: '/srv/app', path: '.git/config' },
      { kind: 'remote-file', machine: 'bad machine', folder: '/srv/app', path: 'a' },
      { kind: 'remote-file', machine: 'box', folder: 'relative', path: 'a' },
      { kind: 'remote-file', machine: 'box', folder: '/srv/app' },
      { kind: 'remote-file', machine: 'box', folder: '/srv/app', path: 'C:\\x' },
    ]
    assert.deepEqual(parseSnapshot(snap(bad))?.tabs, [])
  })
})
