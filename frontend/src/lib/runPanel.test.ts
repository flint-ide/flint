import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { afterClose, shownRunKey } from './runPanel'

describe('shownRunKey', () => {
  it('keeps the wanted session while it exists, else falls back to the first', () => {
    assert.equal(shownRunKey(['a', 'b'], 'b'), 'b')
    assert.equal(shownRunKey(['a', 'b'], 'x'), 'a')
    assert.equal(shownRunKey(['a', 'b'], null), 'a')
    assert.equal(shownRunKey([], 'a'), null)
  })
})

describe('afterClose', () => {
  it('shows the next session, or the previous one when the last was closed', () => {
    assert.equal(afterClose(['a', 'b', 'c'], 'b', 'b'), 'c')
    assert.equal(afterClose(['a', 'b', 'c'], 'c', 'c'), 'b')
  })
  it('leaves the shown session alone when another one closes', () => {
    assert.equal(afterClose(['a', 'b', 'c'], 'a', 'c'), 'c')
  })
  it('is null when the last session closes', () => {
    assert.equal(afterClose(['a'], 'a', 'a'), null)
  })
})
