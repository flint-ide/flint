import assert from 'node:assert/strict'
import { it } from 'node:test'
import {
  MAX_EDIT, MAX_SEARCH_RESULTS, binaryNotice, commitState, conflictDecision, reportedFromStat, emptyTree, finishSearch, groupByFile, groupChanges, isNotConnected,
  commitPaths, mergeBatch, newSearch, readOnlyNotice, saveFailure, saveOutcome, searchNote, setListing, stillChanged, toggleGroup, toggleIncluded, visibleRows,
  type GitFile, type Match,
} from './remoteFiles'

it('conflictDecision', () => {
  const v1 = 'sha256:1', v2 = 'sha256:2'
  const at = (version: string) => ({ state: 'version', version }) as const
  assert.equal(conflictDecision(v1, at(v1), true), 'same')
  assert.equal(conflictDecision(v1, at(v1), false), 'same')
  assert.equal(conflictDecision(v1, at(v2), false), 'reload')
  assert.equal(conflictDecision(v1, at(v2), true), 'ask')
  assert.equal(conflictDecision(v1, { state: 'missing' }, true), 'gone')
  assert.equal(conflictDecision(v1, { state: 'unavailable' }, false), 'unavailable')
})

it('reportedFromStat tells a large file or a directory from a version', () => {
  assert.deepEqual(reportedFromStat({ kind: 'file', version: 'sha256:1' }), { state: 'version', version: 'sha256:1' })
  assert.deepEqual(reportedFromStat({ kind: 'file' }), { state: 'unavailable' })
  assert.deepEqual(reportedFromStat({ kind: 'dir', version: '' }), { state: 'unavailable' })
})

it('saveOutcome reads the prefixes of the bindings', () => {
  assert.deepEqual(saveOutcome('remote-changed: sha256:abc'), { kind: 'conflict', version: 'sha256:abc' })
  assert.deepEqual(saveOutcome('Error: remote-not-connected: Not connected to Box'), { kind: 'not-connected', text: 'Not connected to Box' })
  assert.equal(saveOutcome('remote-too-large: the file is more').kind, 'too-large')
  assert.equal(saveOutcome('remote-refused: write: outside the folder').kind, 'refused')
  assert.equal(saveOutcome('remote-too-old: Flint on Box is too old').kind, 'too-old')
  assert.deepEqual(saveOutcome('boom'), { kind: 'other', text: 'boom' })
  assert.equal(isNotConnected('remote-not-connected: x'), true)
  assert.equal(isNotConnected('remote-changed: x'), false)
})

it('saveFailure names the machine and keeps the edits', () => {
  assert.match(saveFailure({ kind: 'not-connected', text: '' }, 'Box'), /Not connected to Box: your edits are kept in this tab/)
  assert.match(saveFailure({ kind: 'conflict', version: 'v' }, 'Box'), /Changed on Box since you opened it/)
  assert.match(saveFailure({ kind: 'refused', text: 'read-only' }, 'Box'), /Box refused the save: read-only/)
})

it('notices', () => {
  assert.match(readOnlyNotice(900 * 1024, 'Box'), /Read-only: 900\.0 KiB is more than a remote workspace can edit \(512\.0 KiB\)/)
  assert.match(binaryNotice('Box'), /Binary or non-UTF-8 file on Box: not shown/)
})

it('the tree lists directories first and is bounded', () => {
  let t = emptyTree()
  t = setListing(t, '', [
    { name: 'b.txt', kind: 'file', size: 1 }, { name: 'z', kind: 'dir', size: 0 }, { name: 'a', kind: 'dir', size: 0 },
    { name: 'link', kind: 'outside', size: 0 }, { name: 'pipe', kind: 'other', size: 0 },
  ])
  t = { ...t, expanded: { a: true } }
  t = setListing(t, 'a', [{ name: 'inner.go', kind: 'file', size: 2 }])
  const rows = visibleRows(t)
  assert.deepEqual(rows.map((r) => [r.path, r.depth]), [['a', 0], ['a/inner.go', 1], ['z', 0], ['b.txt', 0], ['link', 0], ['pipe', 0]])
  assert.equal(rows.find((r) => r.name === 'link')?.disabled, true)
  assert.equal(rows.find((r) => r.name === 'link')?.reason, 'outside the folder')
  assert.equal(rows.find((r) => r.name === 'b.txt')?.disabled, false)

  let big = emptyTree()
  for (let i = 0; i < 10; i++) big = setListing(big, `d${i}`, [], 4)
  assert.equal(Object.keys(big.dirs).length, 4)
  assert.deepEqual(big.order, ['d6', 'd7', 'd8', 'd9'])
  // The root listing is kept as long as there is another to drop.
  let withRoot = setListing(emptyTree(), '', [], 3)
  for (let i = 0; i < 6; i++) withRoot = setListing(withRoot, `d${i}`, [], 3)
  assert.ok('d5' in withRoot.dirs && 'd0' in withRoot.dirs === false)
})

const m = (path: string, line = 1): Match => ({ path, line, text: 'x', ranges: [] })

it('search batches are merged by id and bounded', () => {
  let s = newSearch('s1')
  s = mergeBatch(s, 's1', [m('a'), m('b')])
  s = mergeBatch(s, 'old', [m('zzz')])
  assert.equal(s.matches.length, 2)
  s = mergeBatch(s, 's1', Array.from({ length: MAX_SEARCH_RESULTS + 50 }, (_, i) => m('c', i + 1)))
  assert.equal(s.matches.length, MAX_SEARCH_RESULTS)
  assert.equal(s.capped, true)
  s = mergeBatch(s, 's1', [m('more')])
  assert.equal(s.matches.length, MAX_SEARCH_RESULTS)
  s = finishSearch(s, 'other', null, 'x')
  assert.equal(s.done, false)
  s = finishSearch(s, 's1', { matches: 2000, files: 3, truncated: true, engine: 'ripgrep' }, '')
  assert.equal(s.done, true)
  assert.match(searchNote(s), /First 2,000 matches/)
  assert.equal(mergeBatch(s, 's1', [m('late')]).matches.length, MAX_SEARCH_RESULTS)
})

it('search notes', () => {
  assert.equal(searchNote({ ...newSearch('a'), done: true, summary: { matches: 0, files: 0, truncated: false, engine: 'x' } }), 'No results')
  assert.equal(searchNote({ ...newSearch('a'), done: true, error: 'cancelled' }), 'cancelled')
  const s = finishSearch(mergeBatch(newSearch('a'), 'a', [m('a'), m('b'), m('a', 2)]), 'a', { matches: 3, files: 2, truncated: false, engine: 'x' }, '')
  assert.equal(searchNote(s), '3 matches in 2 files')
})

it('groupByFile keeps first-seen order', () => {
  assert.deepEqual(groupByFile([m('b'), m('a'), m('b', 2)]).map((g) => [g.path, g.matches.length]), [['b', 2], ['a', 1]])
})

const f = (path: string, kind: string): GitFile => ({ path, origPath: '', kind, index: '.', worktree: 'M' })

it('changes are grouped like the Commit panel', () => {
  const files = [f('a', 'modified'), f('b', 'untracked'), f('c', 'conflicted'), f('d', 'deleted')]
  const groups = groupChanges(files)
  assert.deepEqual(groups.map((g) => [g.id, g.files.map((x) => x.path)]), [['conflicts', ['c']], ['changes', ['a', 'd']], ['untracked', ['b']]])
  assert.deepEqual(groupChanges([f('a', 'modified')]).map((g) => g.id), ['changes'])
  assert.deepEqual(groupChanges([]), [])
})

it('inclusion', () => {
  const g = groupChanges([f('a', 'modified'), f('d', 'deleted')])[0]
  assert.deepEqual(toggleIncluded([], 'a'), ['a'])
  assert.deepEqual(toggleIncluded(['a', 'b'], 'a'), ['b'])
  assert.deepEqual(toggleGroup(['x'], g), ['x', 'a', 'd'])
  assert.deepEqual(toggleGroup(['x', 'a', 'd'], g), ['x'])
  assert.deepEqual(toggleGroup(['a'], g), ['a', 'd'])
  assert.deepEqual(stillChanged(['a', 'gone'], [f('a', 'modified')]), ['a'])
})

it('commit is off in Restricted Mode, with the reason', () => {
  const off = commitState(false, 'Box', 'msg', 2)
  assert.equal(off.enabled, false)
  assert.match(off.reason, /Restricted Mode on Box: commit is off/)
  assert.equal(commitState(true, 'Box', 'msg', 0).enabled, false)
  assert.equal(commitState(true, 'Box', '  ', 1).enabled, false)
  assert.equal(commitState(true, 'Box', 'msg', 1).enabled, true)
  assert.ok(MAX_EDIT === 524288)
})

it('commitPaths adds the old path of a renamed file', () => {
  const files = [{ ...f('new', 'renamed'), origPath: 'old' }, f('b', 'modified')]
  assert.deepEqual(commitPaths(['new', 'b'], files), ['new', 'old', 'b'])
  assert.deepEqual(commitPaths(['b'], files), ['b'])
  assert.deepEqual(commitPaths(['gone'], files), ['gone'])
})
