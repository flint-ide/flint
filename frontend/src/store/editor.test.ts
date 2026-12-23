import { beforeEach, describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { commandView, fileTab, isPeeked, registerView, setFrontView, useEditor } from './editor'
import { useWorkspace } from './workspace'

const st = () => useEditor.getState()

beforeEach(() => useEditor.setState({ tabs: [], activeId: null, backStack: [], forwardStack: [], hidden: [] }))

describe('external file tabs', () => {
  it('records the workspace that opened the file', () => {
    const { root } = useWorkspace.getState()
    try {
      useWorkspace.setState({ root: '/p/app' })
      st().openFile('/notes/a.md')
      useWorkspace.setState({ root: '/p/other' })
      const tab = st().tabs[0]
      assert.equal(tab.kind === 'file' && tab.openedIn, '/p/app')
    } finally {
      useWorkspace.setState({ root })
    }
  })
})

describe('editor tabs history', () => {
  it('goes back from a file opened in the terminal to the terminal', () => {
    st().openTerminal('t1', 'zsh')
    st().openFile('/p/a.go', { line: 3, from: 0, to: 0 })
    assert.equal(st().activeId, 'file:/p/a.go')
    st().back()
    assert.equal(st().activeId, 'term:t1')
    st().forward()
    assert.equal(st().activeId, 'file:/p/a.go')
  })

  it('closing the active tab returns to the previously used one', () => {
    st().openTerminal('t1', 'zsh')
    st().openFile('/p/a.go')
    st().openFile('/p/b.go')
    st().setActive('term:t1')
    st().setActive('file:/p/b.go')
    st().closeTab('file:/p/b.go')
    assert.equal(st().activeId, 'term:t1')
  })

  it('skips closed tabs when going back and clears forward on navigation', () => {
    st().openTerminal('t1', 'zsh')
    st().openFile('/p/a.go')
    st().openFile('/p/b.go')
    st().closeTab('file:/p/a.go')
    st().back()
    assert.equal(st().activeId, 'term:t1')
    st().openFile('/p/c.go')
    assert.deepEqual(st().forwardStack, [])
  })

  it('reopening an existing chat or terminal just activates it', () => {
    st().openChat('s1', 'claude')
    st().openTerminal('t1', 'zsh')
    st().openChat('s1', 'claude')
    assert.equal((st().tabs.filter((t) => t.kind === 'chat')).length, 1)
    assert.equal(st().activeId, 'chat:s1')
  })

  it('restored tabs are appended in order without changing the active tab', () => {
    st().openFile('/p/a.go')
    st().addTab({ id: 'file:/p/b.go', kind: 'file', path: '/p/b.go', title: 'b.go', dirty: false })
    st().openTerminal('t1', 'zsh', true)
    st().openChat('s1', 'claude', true)
    st().addTab({ id: 'file:/p/a.go', kind: 'file', path: '/p/a.go', title: 'a.go', dirty: false })
    assert.deepEqual(st().tabs.map((t) => t.id), ['file:/p/a.go', 'file:/p/b.go', 'term:t1', 'chat:s1'])
    assert.equal(st().activeId, 'file:/p/a.go')
    assert.deepEqual(st().backStack, [])
  })
})

describe('revision diffs and history tabs', () => {
  const diff = { repoRoot: '/p', path: '/p/a.go', basePath: '/p/a.go', baseRev: 'abc1234^', rev: 'abc1234', baseLabel: 'abc1234^', label: 'abc1234' }

  it('opens one tab per revision pair, separate from the working-tree diff', () => {
    st().openDiff('/p', '/p/a.go')
    st().openRevisionDiff(diff)
    st().openRevisionDiff({ ...diff, baseRev: 'def5678^', rev: 'def5678', label: 'def5678' })
    st().openRevisionDiff(diff)
    assert.deepEqual(st().tabs.map((t) => t.id), ['diff:/p/a.go', 'diff:abc1234^..abc1234:/p/a.go', 'diff:def5678^..def5678:/p/a.go'])
    assert.equal(st().activeId, 'diff:abc1234^..abc1234:/p/a.go')
    const tab = st().tabs[1]
    assert.equal(tab.kind === 'diff' && tab.rev, 'abc1234')
    assert.equal(tab.title, 'Δ a.go @ abc1234')
  })

  it('titles a comparison with the working tree by its base', () => {
    st().openRevisionDiff({ repoRoot: '/p', path: '/p/a.go', basePath: '/p/old.go', baseRev: 'abc1234', baseLabel: 'abc1234' })
    assert.equal(st().tabs[0].title, 'Δ a.go vs abc1234')
    assert.equal(st().tabs[0].id, 'diff:abc1234..:/p/a.go')
  })

  it('reuses the history tab of a file', () => {
    st().openHistory('/p/a.go')
    st().openFile('/p/b.go')
    st().openHistory('/p/a.go')
    assert.deepEqual(st().tabs.map((t) => t.id), ['history:/p/a.go', 'file:/p/b.go'])
    assert.equal(st().activeId, 'history:/p/a.go')
    assert.equal(st().tabs[0].title, 'History: a.go')
  })

  it('does not notify for re-activating the active tab or an unchanged dirty flag', () => {
    st().openFile('/p/a.go')
    st().setDirty('file:/p/a.go', true)
    const before = st()
    let calls = 0
    const off = useEditor.subscribe(() => calls++)
    st().setActive('file:/p/a.go')
    st().setDirty('file:/p/a.go', true)
    st().setDirty('file:/p/missing.go', false)
    off()
    assert.equal(calls, 0)
    assert.equal(st(), before)
  })
})

describe('editor tabs follow the file tree', () => {
  it('moves file and diff tabs under a renamed folder, keeping history', () => {
    st().openFile('/p/src/a.go')
    st().openDiff('/p', '/p/src/b.go')
    st().openFile('/p/srcx/c.go')
    st().openFile('/p/src/a.go')
    st().renamePath('/p/src', '/p/lib')
    assert.deepEqual(st().tabs.map((t) => t.id), ['file:/p/lib/a.go', 'diff:/p/lib/b.go', 'file:/p/srcx/c.go'])
    const diff = st().tabs[1]
    assert.ok(diff.kind === 'diff' && diff.basePath === '/p/lib/b.go' && diff.title === 'Δ b.go')
    assert.equal(st().activeId, 'file:/p/lib/a.go')
    assert.deepEqual(st().backStack, ['file:/p/lib/a.go', 'diff:/p/lib/b.go', 'file:/p/srcx/c.go'])
  })

  it('moves history tabs and the working-tree side of a comparison, not committed revisions', () => {
    st().openHistory('/p/a.go')
    st().openRevisionDiff({ repoRoot: '/p', path: '/p/a.go', basePath: '/p/a.go', baseRev: 'abc1234', baseLabel: 'abc1234' })
    st().openRevisionDiff({ repoRoot: '/p', path: '/p/a.go', basePath: '/p/a.go', baseRev: 'abc1234^', rev: 'abc1234' })
    st().renamePath('/p/a.go', '/p/b.go')
    assert.deepEqual(st().tabs.map((t) => [t.id, t.title]), [
      ['history:/p/b.go', 'History: b.go'],
      ['diff:abc1234..:/p/b.go', 'Δ b.go vs abc1234'],
      ['diff:abc1234^..abc1234:/p/a.go', 'Δ a.go @ abc1234'],
    ])
    const compare = st().tabs[1]
    assert.ok(compare.kind === 'diff' && compare.basePath === '/p/a.go')
  })

  it('renames a single file tab and its title', () => {
    st().openFile('/p/a.go')
    st().renamePath('/p/a.go', '/p/main.go')
    assert.deepEqual(st().tabs.map((t) => [t.id, t.title]), [['file:/p/main.go', 'main.go']])
    assert.equal(st().activeId, 'file:/p/main.go')
  })

  it('closes tabs of deleted paths and returns to the previous tab', () => {
    st().openTerminal('t1', 'zsh')
    st().openFile('/p/keep.go')
    st().openFile('/p/src/a.go')
    st().openFile('/p/src/b.go')
    st().openHistory('/p/src/b.go')
    st().closePaths(['/p/src'])
    assert.deepEqual(st().tabs.map((t) => t.id), ['term:t1', 'file:/p/keep.go'])
    assert.equal(st().activeId, 'file:/p/keep.go')
  })
})

describe('contributed tabs', () => {
  it('opens one tab per view and key, replacing title and data when opened again', () => {
    st().openFile('/p/a.go')
    st().openContributed('acme.report', 'r1', 'Report 1', { rows: 1 })
    assert.equal(st().activeId, 'contrib:acme.report:r1')
    st().setActive('file:/p/a.go')
    st().openContributed('acme.report', 'r1', 'Report 1 (2)', { rows: 2 })
    const tabs = st().tabs.filter((t) => t.kind === 'contrib')
    assert.equal(tabs.length, 1)
    assert.deepEqual(tabs[0], { id: 'contrib:acme.report:r1', kind: 'contrib', view: 'acme.report', title: 'Report 1 (2)', data: { rows: 2 }, dirty: false })
    assert.equal(st().activeId, 'contrib:acme.report:r1')
  })
})

describe('settings tab', () => {
  const settingsTab = () => {
    const tab = st().tabs.find((t) => t.kind === 'settings')
    return tab?.kind === 'settings' ? tab : undefined
  }

  it('opens one Settings tab without asking for a page', () => {
    st().openSettings()
    st().openSettings()
    assert.equal(st().tabs.filter((t) => t.kind === 'settings').length, 1)
    assert.equal(st().activeId, 'settings')
    assert.equal(settingsTab()?.page, undefined)
  })

  it('asks for a page, and asks again with a new nonce when already open', () => {
    st().openFile('/p/a.go')
    st().openSettings('extensions')
    const first = settingsTab()?.page
    assert.equal(first?.id, 'extensions')
    st().setActive('file:/p/a.go')
    st().openSettings('extensions')
    const second = settingsTab()?.page
    assert.equal(st().activeId, 'settings')
    assert.equal(second?.id, 'extensions')
    assert.notEqual(first?.nonce, second?.nonce)
  })

  it('keeps the last page request when reopened without one', () => {
    st().openSettings('extensions')
    const asked = settingsTab()?.page
    st().openSettings()
    assert.deepEqual(settingsTab()?.page, asked)
  })
})

describe('hidden tabs', () => {
  const open3 = () => {
    st().openTerminal('t1', 'zsh')
    st().openFile('/p/a.go')
    st().openFile('/p/b.go')
  }

  it('hides the active tab and shows a neighbour that is drawn', () => {
    open3()
    st().setActive('file:/p/a.go')
    assert.equal(st().hideTab('file:/p/a.go'), true)
    assert.deepEqual(st().hidden, ['file:/p/a.go'])
    assert.equal(st().activeId, 'file:/p/b.go')
    assert.equal(st().tabs.length, 3) // still a tab: only not drawn
  })

  it('refuses to hide the only drawn tab', () => {
    st().openTerminal('t1', 'zsh')
    assert.equal(st().hideTab('term:t1'), false)
    assert.deepEqual(st().hidden, [])
  })

  it('shows a tab again without switching to it', () => {
    open3()
    st().hideTab('term:t1')
    st().showTab('term:t1')
    assert.deepEqual(st().hidden, [])
    assert.equal(st().activeId, 'file:/p/b.go')
  })

  it('activating a hidden tab shows it', () => {
    open3()
    st().hideTab('term:t1')
    st().setActive('term:t1')
    assert.deepEqual(st().hidden, [])
  })

  it('closing the active tab does not land on a hidden one', () => {
    open3()
    st().setActive('term:t1')
    st().setActive('file:/p/a.go')
    st().hideTab('term:t1')
    st().setActive('file:/p/b.go')
    st().closeTab('file:/p/b.go')
    assert.equal(st().activeId, 'file:/p/a.go')
  })

  it('forgets a hidden tab that closes, and going back skips hidden tabs', () => {
    open3()
    st().setActive('term:t1')
    st().setActive('file:/p/a.go')
    st().hideTab('term:t1')
    st().back()
    assert.notEqual(st().activeId, 'term:t1')
    st().closeTab('term:t1')
    assert.deepEqual(st().hidden, [])
  })
})

describe('cycling through tabs', () => {
  const open = () => {
    st().openFile('/p/a.go')
    st().openTerminal('t1', 'zsh')
    st().openFile('/p/b.go')
  }

  it('goes to the next and the previous tab in the strip, whatever their kind', () => {
    open()
    st().setActive('file:/p/a.go')
    st().cycleTab(1)
    assert.equal(st().activeId, 'term:t1')
    st().cycleTab(1)
    assert.equal(st().activeId, 'file:/p/b.go')
    st().cycleTab(-1)
    assert.equal(st().activeId, 'term:t1')
  })

  it('wraps around at both ends', () => {
    open()
    st().setActive('file:/p/b.go')
    st().cycleTab(1)
    assert.equal(st().activeId, 'file:/p/a.go')
    st().cycleTab(-1)
    assert.equal(st().activeId, 'file:/p/b.go')
  })

  it('skips tabs that are not drawn', () => {
    open()
    st().setActive('file:/p/a.go')
    st().hideTab('term:t1')
    st().cycleTab(1)
    assert.equal(st().activeId, 'file:/p/b.go')
    assert.deepEqual(st().hidden, ['term:t1'])
  })

  it('remembers the tab it left for Back', () => {
    open()
    st().setActive('file:/p/a.go')
    st().cycleTab(1)
    st().back()
    assert.equal(st().activeId, 'file:/p/a.go')
  })

  it('does nothing with one tab or none', () => {
    st().cycleTab(1)
    assert.equal(st().activeId, null)
    st().openFile('/p/a.go')
    st().cycleTab(-1)
    assert.equal(st().activeId, 'file:/p/a.go')
  })
})

describe('a tab that is only there for a peek', () => {
  const b = 'file:/p/b.go'
  beforeEach(() => {
    st().openFile('/p/a.go')
    st().addHidden(fileTab('/p/b.go'))
  })

  it('is not drawn and does not take the focus', () => {
    assert.deepEqual([st().activeId, st().hidden, st().tabs.map((t) => isPeeked(st().hidden, t))], ['file:/p/a.go', [b], [false, true]])
    st().addHidden(fileTab('/p/a.go'))
    assert.deepEqual(st().hidden, [b], 'an open file stays as it is')
  })

  it('is drawn once it has unsaved text, and stays so after saving', () => {
    st().setDirty(b, true)
    st().setDirty(b, false)
    assert.deepEqual([st().hidden, st().activeId], [[], 'file:/p/a.go'])
  })

  it('stays hidden when its file is renamed', () => {
    st().renamePath('/p/b.go', '/p/c.go')
    assert.deepEqual(st().hidden, ['file:/p/c.go'])
  })

  it('never takes the place of the last tab that is closed', () => {
    st().closeTab('file:/p/a.go')
    assert.deepEqual([st().tabs, st().activeId, st().hidden], [[], null, []])
  })

  it('gives the place to a tab the user opened', () => {
    st().openTerminal('t1', 'zsh', true)
    st().closeTab('file:/p/a.go')
    assert.equal(st().activeId, 'term:t1')
  })
})

describe('the editor a command acts on', () => {
  it("is the second one while it has the focus, in its own tab only", () => {
    const [own, second] = [{}, {}] as never[]
    st().openFile('/p/a.go')
    const off = registerView('file:/p/a.go', own)
    setFrontView({ view: second, tabId: 'file:/p/a.go' })
    assert.equal(commandView(), second)
    st().openFile('/p/b.go')
    assert.equal(commandView(), undefined)
    st().openFile('/p/a.go')
    setFrontView(null)
    assert.equal(commandView(), own)
    off()
  })
})
