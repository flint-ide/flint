// CodeMirror 6 baseline in Chromium under Xvfb (software GL), same machine.
// Latency = keydown event timestamp -> first task after the next rAF (an
// approximation of "frame committed"; Chromium does not expose presentation).
const {chromium} = require('playwright')
const fs = require('fs')
const path = require('path')
const [,, file, mode] = process.argv
;(async () => {
  const browser = await chromium.launch({headless: false, args: ['--window-size=1920,1080', '--window-position=0,0']})
  const page = await browser.newPage({viewport: {width: 1920, height: 1080}})
  await page.goto('file://' + path.join(__dirname, 'index.html'))
  const text = fs.readFileSync(file, 'utf8')
  const res = {mode}
  if (mode === 'open') res.open = await page.evaluate(t => window.bench.open(t), text)
  else {
    await page.evaluate(t => window.bench.open(t), text)
    if (mode.startsWith('type') || mode === 'cursors') {
      await page.evaluate(([w, n]) => window.bench.place(w, n), [mode === 'type-end' ? 'end' : 'mid', mode === 'cursors' ? 100 : 1])
      await page.waitForTimeout(300)
      await page.evaluate(() => window.bench.lat())
      const word = 'x := foo(bar, 42) // typed '
      for (let i = 0; i < 150; i++) { await page.keyboard.press(word[i % word.length] === ' ' ? 'Space' : word[i % word.length]); await page.waitForTimeout(25 + Math.random() * 15) }
      await page.waitForTimeout(200)
      res.samples = await page.evaluate(() => window.bench.lat())
    } else if (mode.startsWith('scroll')) {
      res.samples = await page.evaluate(s => window.bench.scroll(s, 300), mode === 'scroll-page' ? 'page' : 'wheel')
    }
  }
  console.log('CMRESULT ' + JSON.stringify(res))
  await browser.close()
})()
