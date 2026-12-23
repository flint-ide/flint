import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import {
  coerceIssueSettings,
  emptyFields,
  firstSource,
  importSummary,
  issueHint,
  issueQuery,
  proposedNote,
  refreshSummary,
  rowHint,
  selectable,
  toggleAll,
  toggleIssue,
  watchNote,
  type IssueRowInfo,
} from './issues'

const row = (number: number, importedAs = ''): IssueRowInfo => ({
  number, ref: `acme/api#${number}`, title: `Issue ${number}`, state: 'open', labels: [], author: 'alice', updated: '', excerpt: '', importedAs,
})

describe('issueQuery', () => {
  const cases: { name: string; fields: Partial<ReturnType<typeof emptyFields>>; error: string; labels?: string[] }[] = [
    { name: 'labels split and trimmed', fields: { labels: ' bug, area/checkout ,, ' }, error: '', labels: ['bug', 'area/checkout'] },
    { name: 'no repository', fields: { repo: '' }, error: 'Choose a repository.' },
    { name: 'too many labels', fields: { labels: 'a,b,c,d,e,f,g,h,i,j,k' }, error: 'At most 10 labels.' },
    { name: 'quote', fields: { milestone: 'v1"' }, error: 'Labels and the milestone cannot contain a quote.' },
    { name: 'long label', fields: { labels: 'x'.repeat(101) }, error: 'A label or milestone has at most 100 characters.' },
    { name: 'none assignee', fields: { assignee: 'none' }, error: '' },
    { name: 'bad assignee', fields: { assignee: 'a b' }, error: 'The assignee is a GitHub login, or none.' },
    { name: 'long search', fields: { search: 's'.repeat(257) }, error: 'The search has at most 256 characters.' },
  ]
  for (const c of cases) {
    it(c.name, () => {
      const { query, error } = issueQuery({ ...emptyFields('api'), ...c.fields })
      assert.equal(error, c.error)
      if (c.labels) assert.deepEqual(query.labels, c.labels)
    })
  }
  it('passes the state and trims the values', () => {
    const { query } = issueQuery({ ...emptyFields('api'), state: 'all', milestone: ' v1 ', search: ' crash ' })
    assert.deepEqual(query, { repo: 'api', state: 'all', labels: [], milestone: 'v1', assignee: '', search: 'crash' })
  })
})

describe('selection', () => {
  it('never ticks an imported issue, nor more than max', () => {
    assert.equal(selectable(row(1, 'rate-limit')), false)
    assert.deepEqual(toggleIssue([], row(1, 'rate-limit'), 5), [])
    assert.deepEqual(toggleIssue([2], row(3), 2), [2, 3])
    assert.deepEqual(toggleIssue([2, 3], row(4), 2), [2, 3])
    assert.deepEqual(toggleIssue([2, 3], row(2), 2), [3])
  })
  it('selects all that can be, then none', () => {
    const rows = [row(1, 'x'), row(2), row(3), row(4)]
    assert.deepEqual(toggleAll([], rows, 2), [2, 3])
    assert.deepEqual(toggleAll([2, 3, 4], rows, 10), [])
    assert.deepEqual(toggleAll([], [row(1, 'x')], 10), [])
  })
  it('picks the first repository that can be imported', () => {
    assert.equal(firstSource([{ repo: 'lab', space: '', problem: 'not on github.com' }, { repo: 'api', space: 'acme/api', problem: '' }]), 'api')
    assert.equal(firstSource([]), '')
  })
})

describe('summaries', () => {
  it('says what an import created and skipped', () => {
    const s = importSummary({ created: [{ ref: 'acme/api#1', id: 'a', title: 'A', path: '/p' }], skipped: [{ ref: 'acme/api#2', reason: 'already in the project as b' }], notes: [] })
    assert.equal(s.text, 'Created 1 item\nacme/api#2: already in the project as b')
    assert.equal(s.tone, 'info')
    assert.equal(importSummary({ created: [], skipped: [{ ref: 'r', reason: 'x' }], notes: [] }).tone, 'error')
  })
  it('says what a refresh did', () => {
    const s = refreshSummary({
      checked: 3, updated: [{ id: 'a', ref: 'acme/api#1', changes: ['title'] }], conflicts: [{ id: 'b', ref: 'acme/api#2', issueTitle: 'New' }],
      notes: ['acme/api#3 was reopened on GitHub'], errors: [],
    })
    assert.equal(s.text, 'Checked 3 linked items: 1 updated, 1 conflict, 1 note.')
    assert.deepEqual(s.details, ['a (acme/api#1): title from the issue', 'b (acme/api#2): the issue\'s title is now "New"; the item keeps its own', 'acme/api#3 was reopened on GitHub'])
    assert.equal(refreshSummary({ checked: 0, updated: [], conflicts: [], notes: [], errors: [] }).text, 'No items are linked to issues.')
  })
  it('shows issue text only as tooltip text', () => {
    assert.equal(rowHint({ ...row(1), labels: ['bug'], excerpt: '<b>x</b>' }), 'acme/api#1 by alice\nlabels: bug\n\n<b>x</b>')
    assert.equal(issueHint({ ref: 'a/b#1', tracker: 'GitHub', state: 'open', problem: '', conflict: 'New', report: false, proposed: '', outside: '' }),
      'Open a/b#1 on GitHub (open at the last refresh). Its title and text came from the tracker.\nThe issue\'s title is now "New": Use Issue Title takes it.')
    assert.equal(issueHint({ ref: 'a/b#1', tracker: 'GitHub', state: '', problem: 'nope', conflict: '', report: false, proposed: '', outside: '' }), 'a/b#1: nope')
    assert.match(issueHint({ ref: 'a/b#1', tracker: 'GitHub', state: '', problem: '', conflict: '', report: false, proposed: 'the label "agent", set by alice', outside: '' }),
      /\nFlint proposed it: the label "agent", set by alice\.$/)
  })
})

describe('proposedNote', () => {
  it('says where a proposed item comes from, and nothing for an imported one', () => {
    const issue = { ref: 'a/b#1', tracker: 'GitHub', state: 'open', problem: '', conflict: '', report: false, proposed: '', outside: '' }
    assert.equal(proposedNote(issue), '')
    assert.equal(proposedNote({ ...issue, proposed: 'the label "agent"' }), 'Proposed from GitHub issue a/b#1')
    assert.equal(proposedNote({ ...issue, proposed: 'x', outside: 'mallory, who wrote the issue, is not a collaborator' }),
      'Proposed from GitHub issue a/b#1 · mallory, who wrote the issue, is not a collaborator')
  })
})

describe('watchNote', () => {
  const watch = { repo: 'api', label: 'agent', checked: '', problem: '' }
  it('says when Flint looks, or why it could not', () => {
    assert.deepEqual(watchNote(undefined, 15), { text: '', problem: false })
    assert.equal(watchNote(watch, 15).text, 'Looks for “agent” every 15 minutes.')
    assert.match(watchNote({ ...watch, checked: '2026-01-01T10:00:00Z' }, 60).text, /every hour, last at \S+/)
    assert.match(watchNote(watch, 120).text, /every 2 hours/)
    assert.deepEqual(watchNote({ ...watch, problem: 'sign in' }, 15), { text: 'sign in', problem: true })
  })
})

describe('coerceIssueSettings', () => {
  it('falls back to the defaults', () => {
    assert.deepEqual(coerceIssueSettings(null), { writeBack: false, maxResults: 50, watchMinutes: 15 })
    assert.deepEqual(coerceIssueSettings({ writeBack: 'yes', maxResults: 500 }), { writeBack: false, maxResults: 50, watchMinutes: 15 })
    assert.deepEqual(coerceIssueSettings({ writeBack: true, maxResults: 20, watchMinutes: 60 }), { writeBack: true, maxResults: 20, watchMinutes: 60 })
    assert.equal(coerceIssueSettings({ watchMinutes: 1 }).watchMinutes, 15)
  })
})
