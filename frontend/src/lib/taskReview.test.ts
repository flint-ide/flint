import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { markLabel, reviewLabel, reviewProgress } from './taskReview'

const changes = (reviewed: string[] | null, count = 3) => ({ count, files: [{ path: 'a' }, { path: 'b' }, { path: 'c' }], reviewed })

describe('reviewProgress', () => {
  it('counts the reviewed files that are listed, of every changed file', () => {
    assert.deepEqual(reviewProgress(changes(['a', 'c'])), { done: 2, total: 3 })
    assert.deepEqual(reviewProgress(changes(['a', 'gone'], 7)), { done: 1, total: 7 })
    assert.deepEqual(reviewProgress(changes(null)), { done: 0, total: 3 })
    assert.deepEqual(reviewProgress(undefined), { done: 0, total: 0 })
  })
})

describe('reviewLabel', () => {
  it('shows once a file is marked, or while the list is open', () => {
    assert.equal(reviewLabel(changes(['a', 'b']), false), '2/3 reviewed')
    assert.equal(reviewLabel(changes([]), false), '')
    assert.equal(reviewLabel(changes([]), true), '0/3 reviewed')
  })

  it('says nothing without changes', () => {
    assert.equal(reviewLabel(changes([], 0), true), '')
    assert.equal(reviewLabel(undefined, true), '')
  })
})

describe('markLabel', () => {
  it('names the file and the menu action', () => {
    assert.deepEqual(markLabel('src/a.go', false), { control: 'Reviewed by you: src/a.go', menu: 'Mark reviewed' })
    assert.equal(markLabel('src/a.go', true).menu, 'Unmark reviewed')
  })
})
