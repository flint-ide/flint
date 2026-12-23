import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { headingAt, headingLines, isImage, isMarkdown, previewScroll, resolveRelative } from './previewFiles'

describe('preview files', () => {
  it('recognizes images and Markdown', () => {
    assert.ok(isImage('/p/logo.PNG') && isImage('/p/a.svg') && !isImage('/p/a.ts'))
    assert.ok(isMarkdown('/p/README.md') && !isMarkdown('/p/md.go'))
  })

  it('resolves relative references against the file', () => {
    assert.equal(resolveRelative('/p/docs/a.md', 'img/x.png'), '/p/docs/img/x.png')
    assert.equal(resolveRelative('/p/docs/a.md', '../README.md#top'), '/p/README.md')
    assert.equal(resolveRelative('/p/docs/a.md', './my%20file.md'), '/p/docs/my file.md')
    for (const ref of ['https://x.dev', '#anchor', 'mailto:a@b', '//cdn.x/y.png', '']) assert.equal(resolveRelative('/p/a.md', ref), null)
  })

  it('finds heading lines outside code fences', () => {
    const src = ['# One', 'text', '```', '# not a heading', '```', 'Two', '===', '', '## Three', '- item', '---'].join('\n')
    assert.deepEqual(headingLines(src), [1, 6, 9])
  })

  it('maps a line to the heading above it', () => {
    assert.equal(headingAt([1, 6, 9], 7), 1)
    assert.equal(headingAt([3, 6], 1), -1)
    assert.equal(headingAt([1, 6, 9], 20), 2)
  })
})

describe('previewScroll', () => {
  const headings = [1, 11, 31]
  const tops = [20, 200, 1000]
  const cases: [string, number, number][] = [
    ['the top of the file is the top of the preview', 1, 0],
    ['a heading lines up with its rendering', 11, 200],
    ['the middle of a section is the middle of its text', 21, 600],
    ['the last section runs to the end', 36, 1500],
    ['a line past the end stays at the end', 99, 2000],
  ]
  for (const [name, line, want] of cases) it(name, () => assert.equal(previewScroll(headings, tops, line, 40, 2000), want))
  it('a file without headings follows evenly', () => assert.equal(previewScroll([], [], 51, 100, 1000), 500))
  it('lines above the first heading scroll towards it', () => assert.equal(previewScroll([11], [100], 6, 20, 500), 50))
  it('a heading the rendering lacks is left out', () => assert.equal(previewScroll([1, 11], [0], 11, 20, 1000), 500))
})
