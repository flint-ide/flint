import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { attachesAsImage, fitWithin, pastedImages, scaledNote, sniffImage, thumbWidth, withoutImageMarks } from './chatImages'

const bytes = (s: string) => Uint8Array.from(s, (c) => c.charCodeAt(0))

describe('sniffImage', () => {
  it('goes by the content', () => {
    for (const [head, want] of [
      ['\x89PNG\r\n\x1a\n....', 'image/png'],
      ['\xff\xd8\xff\xe0........', 'image/jpeg'],
      ['GIF89a......', 'image/gif'],
      ['GIF87a......', 'image/gif'],
      ['RIFF....WEBPVP8 ', 'image/webp'],
      ['RIFF....WAVEfmt ', null],
      ['<svg xmlns="', null],
      ['BM..........', null],
      ['', null],
    ] as const)
      assert.equal(sniffImage(bytes(head)), want, head)
  })
})

describe('attachesAsImage', () => {
  it('takes the four formats only', () => {
    assert.ok(['/a/x.png', 'x.JPG', 'x.jpeg', 'x.gif', 'C:\\x.webp'].every(attachesAsImage))
    assert.ok(!['x.svg', 'x.bmp', 'x.ico', 'png', '/a.png/readme', ''].some(attachesAsImage))
  })
})

describe('fitWithin', () => {
  it('keeps the shape and never enlarges', () => {
    assert.deepEqual(fitWithin(4000, 3000, 2000), { width: 2000, height: 1500 })
    assert.deepEqual(fitWithin(300, 6000, 2000), { width: 100, height: 2000 })
    assert.deepEqual(fitWithin(800, 600, 2000), { width: 800, height: 600 })
    assert.deepEqual(fitWithin(90000, 1, 2000), { width: 2000, height: 1 })
  })
})

describe('scaledNote', () => {
  const a = { width: 4000, height: 3000 }
  it('says what was lost', () => {
    assert.equal(scaledNote('a.png', a, { width: 2000, height: 1500 }, true), 'a.png was scaled down from 4000 × 3000 to 2000 × 1500.')
    assert.equal(scaledNote('a.png', a, a, true), 'a.png was compressed to fit in a message.')
    assert.equal(scaledNote('a.png', a, a, false), '')
  })
})

describe('pastedImages', () => {
  const shot = { name: 'image.png', type: 'image/png' }
  const doc = { name: 'a.pdf', type: 'application/pdf' }
  it('takes the pictures of a paste without text', () => assert.deepEqual(pastedImages([shot, doc], ''), [shot]))
  it('leaves text with a picture of itself to the text box', () => assert.deepEqual(pastedImages([shot], 'a\tb\n1\t2'), []))
  it('takes a file copied with its name', () => {
    assert.deepEqual(pastedImages([shot], 'image.png'), [shot])
    assert.deepEqual(pastedImages([shot], '/home/me/image.png'), [shot])
  })
  it('has nothing to take from text alone', () => assert.deepEqual(pastedImages([], 'hello'), []))
})

describe('withoutImageMarks', () => {
  it('drops only the marks', () => {
    assert.equal(withoutImageMarks('a [image]\n[image]\nb'), 'a [image]\nb')
    assert.equal(withoutImageMarks('[image]'), '')
    assert.equal(withoutImageMarks(undefined), '')
  })
})

describe('thumbWidth', () => {
  it('follows the shape within bounds', () => {
    assert.equal(thumbWidth({ width: 200, height: 100 }), 192)
    assert.equal(thumbWidth({ width: 5000, height: 100 }), 220)
    assert.equal(thumbWidth({ width: 10, height: 900 }), 48)
    assert.equal(thumbWidth({ width: 0, height: 0 }), 96)
  })
})
