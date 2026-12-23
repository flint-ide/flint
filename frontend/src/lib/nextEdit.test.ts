import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { Text } from '@codemirror/state'
import { advanceEdit, distance, nearestEdit, predictedEdits, predictionWindow, shouldPredict, wordChanges, type NextEdit } from './nextEdit'

const doc = (s: string) => Text.of(s.split('\n'))
const cursor = [{ from: 3, to: 3 }]

function run(text: string, answer: string, previous: string | null = null, at = 0) {
  const d = doc(text)
  const w = predictionWindow(d, at)!
  const edits = predictedEdits(d, w, answer, previous === null ? null : doc(previous))
  let out = text
  for (const c of edits.flatMap((e) => e.changes).reverse()) out = out.slice(0, c.from) + c.insert + out.slice(c.to)
  return { edits, out }
}

describe('shouldPredict', () => {
  it('asks after edits made by hand', () => {
    for (const ev of ['input', 'input.type', 'input.type.compose', 'input.paste', 'input.complete', 'delete.backward', 'delete.line', 'move.line']) {
      assert.equal(shouldPredict(cursor, ev), true, ev)
    }
  })
  it('does not ask after undo, reloads or an agent, nor with a selection or several cursors', () => {
    for (const ev of ['undo', 'redo', 'external', 'input.inlineEdit', undefined]) assert.equal(shouldPredict(cursor, ev), false, String(ev))
    assert.equal(shouldPredict([{ from: 1, to: 3 }], 'input.type'), false)
    assert.equal(shouldPredict([...cursor, { from: 5, to: 5 }], 'input.type'), false)
  })
})

describe('predictionWindow', () => {
  it('takes whole lines around the cursor and is bounded', () => {
    const text = Array.from({ length: 500 }, (_, i) => `const value${i} = compute(${i})`).join('\n')
    const d = doc(text)
    const pos = d.line(250).from + 5
    const w = predictionWindow(d, pos)!
    assert.equal(w.before + w.head + w.tail + w.after, text.slice(w.from - w.before.length, w.to + w.after.length))
    assert.equal(w.from + w.head.length, pos)
    assert.ok(w.before.endsWith('\n') && w.after.startsWith('\n'))
    assert.ok(w.to - w.from > 800 && w.to - w.from < 1100, String(w.to - w.from))
    assert.ok(w.before.length + w.after.length < 500)
    assert.ok(Math.abs(d.lineAt(w.from).number + d.lineAt(w.to).number - 500) <= 1)
  })
  it('uses the room at one side for the other', () => {
    const d = doc(Array.from({ length: 100 }, () => 'x'.repeat(30)).join('\n'))
    assert.ok(d.lineAt(predictionWindow(d, 0)!.to).number > 30)
  })
  it('takes a small file whole and refuses an endless line', () => {
    assert.deepEqual(predictionWindow(doc('ab\nc'), 1), { from: 0, to: 4, before: '', head: 'a', tail: 'b\nc', after: '' })
    assert.equal(predictionWindow(doc('x'.repeat(5000)), 10), null)
  })
})

describe('predictedEdits', () => {
  const code = 'function add(a, b) {\n  const total = a + b\n  return total\n}'

  it('changes whole words in place, one edit per place', () => {
    const { edits, out } = run(code, code.replaceAll('total', 'sum'))
    assert.deepEqual(edits, [
      { block: false, changes: [{ from: 29, to: 34, insert: 'sum' }, { from: 52, to: 57, insert: 'sum' }] },
    ])
    assert.equal(out, code.replaceAll('total', 'sum'))
  })
  it('separates edits with unchanged lines between them', () => {
    const { edits } = run(code, code.replace('add', 'plus').replace('}', '} // add'))
    assert.deepEqual(edits.map((e) => e.changes), [[{ from: 9, to: 12, insert: 'plus' }], [{ from: code.length, to: code.length, insert: ' // add' }]])
  })
  it('inserts lines under the line above', () => {
    const answer = code.replace('\n  return', '\n  log(total)\n  return')
    const { edits, out } = run(code, answer)
    assert.deepEqual(edits, [{ block: false, changes: [{ from: 42, to: 42, insert: '\n  log(total)' }] }])
    assert.equal(out, answer)
    assert.equal(run(code, '// sums\n' + code).out, '// sums\n' + code)
  })
  it('deletes lines with their line break', () => {
    for (const answer of [code.replace('\n  const total = a + b', ''), 'a']) {
      assert.equal(run(answer === 'a' ? 'a\nb' : code, answer).out, answer)
    }
  })
  it('shows lines that became more or fewer lines as a block', () => {
    const answer = code.replace('  return total', '  if (!total) throw new Error()\n  return Math.abs(total)')
    const { edits, out } = run(code, answer)
    assert.equal(edits.length, 1)
    assert.equal(edits[0].block, true)
    assert.equal(out, answer)
  })
  it('continues a line in place when the rest is only added', () => {
    const { edits, out } = run('call(\ndone', 'call(a,\n  b)\ndone', null, 5)
    assert.deepEqual(edits, [{ block: false, changes: [{ from: 5, to: 5, insert: 'a,\n  b)' }] }])
    assert.equal(out, 'call(a,\n  b)\ndone')
  })

  it('drops answers that change nothing', () => {
    assert.deepEqual(run(code, code).edits, [])
    assert.deepEqual(run(code, code + '\n').edits, [])
    assert.deepEqual(run(code, code.replace('\n  return', '  \n\n  return')).edits, [])
  })
  it('drops answers that are not an edit of the lines', () => {
    for (const answer of ['', '\n\n', 'I am a language model.', 'function add(a, b) {', code.replace('add', 'a\u0007dd')]) {
      assert.deepEqual(run(code, answer).edits, [], JSON.stringify(answer))
    }
  })
  it('never proposes to undo the latest edit', () => {
    const before = code.replace('total\n}', 'sum\n}')
    assert.deepEqual(run(code, before, before).edits, [])
    // Together with a real edit, only that one is left.
    const { edits } = run(code, before.replace('function', 'export function'), before)
    assert.deepEqual(edits.map((e) => e.changes[0].insert), ['export '])
  })
  it('cuts lines that repeat what follows the window', () => {
    const lines = Array.from({ length: 200 }, (_, i) => `const value${i} = compute(${i})`)
    const d = doc(lines.join('\n'))
    const w = predictionWindow(d, 0)!
    const last = d.lineAt(w.to).number
    const answer = lines.slice(0, last + 2).join('\n')
    assert.deepEqual(predictedEdits(d, w, answer, null), [])
    assert.equal(predictedEdits(d, w, answer.replace('value0', 'first'), null).length, 1)
  })
})

describe('wordChanges', () => {
  for (const [a, b, want] of [
    ['x = userName', 'x = userNick', [{ from: 4, to: 12, insert: 'userNick' }]],
    ['foo(a)', 'foo(a, b)', [{ from: 5, to: 5, insert: ', b' }]],
    ['a + b', 'a - b', [{ from: 2, to: 3, insert: '-' }]],
    ['return x', 'return abs(x)', [{ from: 7, to: 7, insert: 'abs(' }, { from: 8, to: 8, insert: ')' }]],
    ['id', 'userid', [{ from: 0, to: 0, insert: 'user' }]],
    ['same', 'same', []],
  ] as const) {
    it(`${a} → ${b}`, () => assert.deepEqual(wordChanges(a, b), want))
  }
})

describe('taking edits', () => {
  const d = doc('1\n2\n3\n4\n5\n6\n7')
  const at = (line: number): NextEdit => ({ block: false, changes: [{ from: d.line(line).from, to: d.line(line).to, insert: 'x' }] })

  it('goes to the nearest one, below first', () => {
    assert.equal(nearestEdit(d, [at(1), at(5), at(7)], d.line(4).from), 1)
    assert.equal(nearestEdit(d, [at(2), at(6)], d.line(4).from), 1)
    assert.equal(nearestEdit(d, [at(3), at(7)], d.line(4).from), 0)
    assert.equal(nearestEdit(d, [], 0), -1)
  })
  it('counts the lines to an edit', () => {
    assert.deepEqual([1, 4, 5, 7].map((l) => distance(d, at(5), d.line(l).from)), [4, 1, 0, 2])
  })
  it('keeps the rest while its text is typed', () => {
    const e: NextEdit = { block: false, changes: [{ from: 3, to: 3, insert: 'abc' }] }
    assert.deepEqual(advanceEdit(e, 3, 'a')!.changes, [{ from: 4, to: 4, insert: 'bc' }])
    assert.equal(advanceEdit(e, 3, 'abc'), null)
    assert.equal(advanceEdit(e, 3, 'x'), null)
    assert.equal(advanceEdit(e, 2, 'a'), null)
    assert.equal(advanceEdit(at(5), d.line(5).from, 'x'), null)
  })
})
