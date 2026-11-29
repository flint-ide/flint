import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { changedKeys, conflictText, isSettingsConflict, isSettingsInvalid, notAppliedText, problemText, restartText, restartToast } from './settingsFile'

describe('problemText', () => {
  const cases: { name: string; p: Parameters<typeof problemText>[0]; want: string }[] = [
    { name: 'syntax', p: { key: '', line: 12, column: 5, message: "invalid character '}'" }, want: "line 12, column 5: invalid character '}'" },
    { name: 'key', p: { key: 'editor.fontSize', line: 0, column: 0, message: 'expected a whole number, found a string' }, want: 'editor.fontSize: expected a whole number, found a string' },
    { name: 'no key', p: { key: '', line: 0, column: 0, message: 'settings.json is larger than 1 MiB' }, want: 'settings.json is larger than 1 MiB' },
  ]
  for (const c of cases) it(c.name, () => assert.equal(problemText(c.p), c.want))
  it('sentence', () =>
    assert.equal(
      notAppliedText({ key: 'theme', line: 0, column: 0, message: 'unknown theme "x"' }),
      'settings.json was not applied: theme: unknown theme "x". Flint keeps the previous settings.',
    ))
})

describe('refusals', () => {
  const cases = [
    { msg: 'settings-changed: settings.json was changed outside Flint', conflict: true, invalid: false },
    { msg: 'settings-invalid: settings.json has a problem; fix the file first: theme: x', conflict: false, invalid: true },
    { msg: 'editor: font size 40 out of range', conflict: false, invalid: false },
  ]
  for (const c of cases) {
    it(c.msg, () => {
      assert.equal(isSettingsConflict(c.msg), c.conflict)
      assert.equal(isSettingsInvalid(c.msg), c.invalid)
    })
  }
  it('names the keys', () => {
    assert.match(conflictText(['editor', 'theme']), /your change to editor, theme was not saved/)
    assert.match(conflictText([]), /so your change was not saved/)
  })
})

describe('changedKeys', () => {
  const cases: { name: string; a: Record<string, unknown>; b: Record<string, unknown>; want: string[] }[] = [
    { name: 'equal', a: { theme: 'dark', editor: { fontSize: 13 } }, b: { theme: 'dark', editor: { fontSize: 13 } }, want: [] },
    { name: 'scalar', a: { theme: 'dark' }, b: { theme: 'light' }, want: ['theme'] },
    { name: 'nested', a: { editor: { fontSize: 13, font: 'x' } }, b: { editor: { fontSize: 14, font: 'x' } }, want: ['editor'] },
    { name: 'array', a: { watchExclude: ['a'] }, b: { watchExclude: ['a', 'b'] }, want: ['watchExclude'] },
    { name: 'array vs object', a: { x: [] }, b: { x: {} }, want: ['x'] },
    { name: 'section added', a: { theme: 'dark' }, b: { theme: 'dark', workflows: { sandboxWritable: ['/tmp'] } }, want: ['workflows'] },
    { name: 'sorted', a: { z: 1, a: 1 }, b: { z: 2, a: 2 }, want: ['a', 'z'] },
  ]
  for (const c of cases) it(c.name, () => assert.deepEqual(changedKeys(c.a, c.b), c.want))
})

describe('restart notes', () => {
  const restart = [
    { key: 'sessions.background', when: 'after restart' },
    { key: 'watchExclude', when: 'when a folder is opened again' },
  ]
  it('field note', () => {
    assert.equal(restartText(restart, 'sessions.background'), 'Takes effect after restart')
    assert.equal(restartText(restart, 'watchExclude'), 'Takes effect when a folder is opened again')
    assert.equal(restartText(restart, 'theme'), '')
  })
  it('toast', () => assert.equal(restartToast(restart.slice(0, 1)), 'sessions.background takes effect after restart.'))
})
