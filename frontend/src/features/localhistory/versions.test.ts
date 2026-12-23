import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { below, causeLabel, coercePath, firstToShow, timeLabel, versionTooltip, type Version } from './versions'
import { coerceLocalHistory, DEFAULTS } from './settings'

const version = (v: Partial<Version>): Version => ({ id: 'x', time: 0, seen: 0, path: '/p/a', hash: 'h', size: 3, cause: { kind: 'outside' }, ...v }) as Version

describe('local history', () => {
  it('says what made a version, and no more than Flint saw', () => {
    const label = (cause: Version['cause'], deleted = false) => {
      const l = causeLabel({ cause, deleted })
      return l.detail ? `${l.text} · ${l.detail}` : l.text
    }
    assert.equal(label({ kind: 'you', what: 'save' }), 'You saved it')
    assert.equal(label({ kind: 'you', what: 'restore' }), 'You restored it')
    assert.equal(label({ kind: 'agent', agent: 'Claude', title: 'Fix the parser' }), 'Claude edited it · Fix the parser')
    assert.equal(label({ kind: 'agent', agent: 'Claude' }, true), 'Claude deleted the file')
    assert.equal(label({ kind: 'before', what: 'commit' }), 'Last commit')
    assert.equal(label({ kind: 'outside' }), 'Changed outside Flint')
    assert.equal(label({ kind: 'outside', agent: 'Codex' }), 'Changed outside Flint · while Codex was working')
    assert.equal(label({ kind: 'outside', what: 'away' }, true), 'Deleted outside Flint · while Flint was not watching')
    assert.equal(label({ kind: 'something new' }), 'Changed outside Flint')
  })

  it('shows short times', () => {
    const now = new Date(2026, 11, 23, 18, 0).getTime()
    assert.equal(timeLabel(new Date(2026, 11, 23, 9, 5).getTime(), now), '09:05')
    assert.equal(timeLabel(new Date(2026, 11, 21, 9, 5).getTime(), now), 'Dec 21, 09:05')
    assert.equal(timeLabel(new Date(2025, 0, 2, 9, 5).getTime(), now), 'Jan 2 2025, 09:05')
  })

  it('starts with the newest version that differs from the file', () => {
    const list = [version({ hash: 'b' }), version({ hash: 'b' }), version({ hash: 'a' })]
    assert.equal(firstToShow(list, true), 2)
    assert.equal(firstToShow(list.slice(0, 2), true), 0)
    assert.equal(firstToShow([version({ deleted: true, hash: undefined }), ...list], false), 1)
    assert.equal(firstToShow([], true), 0)
  })

  it('names the earlier path only when it differs', () => {
    assert.equal(versionTooltip(version({}), '/p/a').split('\n').length, 2)
    assert.match(versionTooltip(version({}), '/p/b'), /then \/p\/a$/)
    assert.equal(versionTooltip(version({ deleted: true }), '/p/a').split('\n').length, 1)
  })

  it('reads tab data and settings of any shape', () => {
    assert.equal(coercePath({ path: '/p/a' }), '/p/a')
    assert.equal(coercePath(null), '')
    assert.equal(below('/p', '/p/x/a'), 'x/a')
    assert.equal(below('/p', '/pq/a'), '/pq/a')
    assert.deepEqual(coerceLocalHistory(null), DEFAULTS)
    assert.deepEqual(coerceLocalHistory({ enabled: false, days: 0, maxTotalMB: 20 }), { ...DEFAULTS, enabled: false, maxTotalMB: 20 })
  })
})
