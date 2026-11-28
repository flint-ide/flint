// Parallel groups, conditions and artifacts (Go: keys.go, group.go, artifacts.go): how the views word and lay them out.
import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { flowLayout, rowWidth } from './flowLayout'
import { columnLinkState, logKind, stepLook } from './stepLook'
import {
  actionHint, artifactRows, artifactsLabel, conditionLabel, failedInGroup, flowColumns, orderedActions, sizeText, stepBadge,
  type RunInfo, type StepInfo,
} from './workflows'

const step = (over: Partial<StepInfo> = {}): StepInfo => ({
  id: 's', title: 'Step', kind: 'agent', agent: '', run: '', onFail: '', text: '', state: 'pending', attempts: 0, chat: '', runTab: '', output: '',
  skipped: false, takenBy: '', ...over,
})

const GROUPED = [
  step({ id: 'plan', title: 'Plan', state: 'done' }),
  step({ id: 'test', title: 'Test', kind: 'script', parallel: 'checks', state: 'failed' }),
  step({ id: 'lint', title: 'Lint', kind: 'script', parallel: 'checks', state: 'done' }),
  step({ id: 'review', title: 'Review', kind: 'review', parallel: 'checks', state: 'failed' }),
  step({ id: 'docs', title: 'Docs', kind: 'review', if: 'changed docs/**' }),
  step({ id: 'approve', title: 'Approve', kind: 'gate' }),
]

describe('flowColumns', () => {
  it('puts the steps of a group in one column and every other step in its own', () => {
    assert.deepEqual(flowColumns(GROUPED), [
      { start: 0, end: 1, group: '' },
      { start: 1, end: 4, group: 'checks' },
      { start: 4, end: 5, group: '' },
      { start: 5, end: 6, group: '' },
    ])
  })

  it('keeps steps without the key (an older run, a listing) one column each', () => {
    const plain = [step(), step(), step()]
    assert.equal(flowColumns(plain).length, 3)
    assert.deepEqual(flowColumns([]), [])
  })

  it('separates two groups that follow each other', () => {
    const two = [step({ parallel: 'a' }), step({ parallel: 'a' }), step({ parallel: 'b' }), step({ parallel: 'b' })]
    assert.deepEqual(flowColumns(two).map((c) => [c.start, c.end, c.group]), [[0, 2, 'a'], [2, 4, 'b']])
  })

  it('makes the layout count columns: six steps in four columns fit where six would scroll', () => {
    const width = rowWidth(4)
    assert.equal(flowLayout(width, flowColumns(GROUPED).length).overflow, false)
    assert.equal(flowLayout(width, GROUPED.length).overflow, true)
  })
})

describe('card notes', () => {
  it('words a condition and the files a step must leave', () => {
    assert.equal(conditionLabel(step({ if: 'changed docs/**, *.md' })), 'if changed docs/**, *.md')
    assert.equal(conditionLabel(step({ if: 'Test continued' })), 'if Test continued')
    assert.equal(conditionLabel(step()), '')
    assert.equal(artifactsLabel(step({ artifacts: ['PLAN.md'] })), 'leaves PLAN.md')
    assert.equal(artifactsLabel(step({ artifacts: ['PLAN.md', 'a', 'b'] })), 'leaves PLAN.md +2')
    assert.equal(artifactsLabel(step({ artifacts: [] })), '')
    assert.equal(artifactsLabel(step()), '')
  })

  it('shows sizes', () => {
    assert.equal(sizeText(820), '820 B')
    assert.equal(sizeText(12_698), '12.4 KiB')
    assert.equal(sizeText(3_250_000), '3.1 MiB')
  })

  it('lists each declared file with what the step left of it', () => {
    const kept = { path: 'PLAN.md', size: 8, kept: true, note: '' }
    assert.deepEqual(artifactRows(step({ artifacts: ['PLAN.md', 'r.xml'], kept: [kept] })), [
      { path: 'PLAN.md', left: kept },
      { path: 'r.xml', left: null },
    ])
  })
})

describe('a step its condition left out', () => {
  it('is skipped, in grey, and counts as passed for the connector', () => {
    const notRun = step({ state: 'done', notRun: true, output: 'no changed file matches docs/**' })
    assert.deepEqual(stepBadge(notRun), { label: 'Skipped', tone: 'grey' })
    const look = stepLook({ state: 'running', current: 5, queued: false, hold: null }, 4, notRun)
    assert.equal(look.status, 'skipped')
    assert.equal(look.label, 'Skipped')
    assert.equal(logKind('Skipped Docs review: no changed file matches docs/**'), 'skip')
  })

  it('is not "Skipped" when it is taken again after a send-back', () => {
    assert.equal(stepBadge(step({ state: 'pending', notRun: false }))?.label, 'Not started')
  })
})

describe('a group in a run', () => {
  const run = (over: Partial<RunInfo> = {}): Pick<RunInfo, 'steps' | 'current'> => ({ steps: GROUPED, current: 1, ...over })

  it('names its failed steps', () => {
    assert.deepEqual(failedInGroup(run()), ['Test', 'Review'])
    assert.deepEqual(failedInGroup(run({ current: 0 })), [])
    assert.deepEqual(failedInGroup(run({ current: 9 })), [])
  })

  it('says that Continue anyway and Retry take every failed step', () => {
    const [retry, skip] = orderedActions(['retry', 'skip'])
    assert.equal(actionHint(skip, run()), 'Pass the failed steps Test, Review and go on')
    assert.equal(actionHint(retry, run()), 'Take the failed steps Test, Review again')
    assert.equal(actionHint(skip, run({ current: 0 })), skip.hint)
  })

  it('draws the connector after a group travelled only once every step passed', () => {
    const looks = (s: string[]) => s.map((status) => ({ status: status as 'done' }))
    assert.equal(columnLinkState(looks(['done', 'skipped', 'done']), 0, 3), 'done')
    assert.equal(columnLinkState(looks(['done', 'failed', 'done']), 0, 3), 'todo')
    assert.equal(columnLinkState(looks(['none', 'none']), 0, 2), 'plain')
  })
})
