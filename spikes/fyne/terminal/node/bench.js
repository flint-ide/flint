// xterm.js 6.0.0 + addon-webgl 0.19.0 baseline in headless Chromium.
// Measures time from the first term.write until the write callback of the last chunk
// (everything parsed). No pty round trip. Data is generated before timing starts.
// usage: node bench.js [runs] [webgl=1|0]
const http = require('http'), fs = require('fs'), path = require('path')
const { chromium } = require('playwright')
const runs = +(process.argv[2] || 5), webgl = (process.argv[3] || '1') === '1'
const FILE = process.env.FILE || '/tmp/claude-0/s/089423011416/scratchpad/50mb.txt'
const html = `<!doctype html><html><body style="margin:0"><div id=t style="width:1200px;height:700px"></div>
<link rel=stylesheet href="/node_modules/@xterm/xterm/css/xterm.css">
<script src="/node_modules/@xterm/xterm/lib/xterm.js"></script>
<script src="/node_modules/@xterm/addon-webgl/lib/addon-webgl.js"></script>
<script>
window.setup = (useGL) => {
  const term = new Terminal({cols:149, rows:43, scrollback:10000, allowProposedApi:true})
  term.open(document.getElementById('t'))
  let gl = false
  if (useGL) { const a = new WebglAddon.WebglAddon(); term.loadAddon(a); gl = true }
  window.term = term
  return gl
}
window.SEQN = 2000000
window.run = async (kind, chunks) => {
  term.reset()
  let data
  if (kind === 'seq') { // seq 1 SEQN through a pty: "N\\r\\n"
    data = []; let buf = []
    for (let i = 1; i <= SEQN; i++) { buf.push(i); if (buf.length === 8000) { data.push(buf.join('\\r\\n') + '\\r\\n'); buf = [] } }
    if (buf.length) data.push(buf.join('\\r\\n') + '\\r\\n')
  } else data = chunks
  const t0 = performance.now()
  // flow control like a real consumer: at most 16 chunks (~1 MB) in flight, xterm discards past 50 MB pending
  await new Promise(res => { let i = 0, done = 0; const pump = () => { while (i < data.length && i - done < 16) { term.write(data[i++], () => { done++; if (done === data.length) res(); else pump() }) } }; pump() })
  const t1 = performance.now()
  // one more frame so a renderer pass is included
  await new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)))
  return [t1 - t0, performance.now() - t0]
}
</script></body></html>`
const srv = http.createServer((q, s) => {
  if (q.url === '/') { s.setHeader('content-type', 'text/html'); return s.end(html) }
  if (q.url === '/cat') { // the file as a pty would deliver it: \n -> \r\n
    s.setHeader('content-type', 'text/plain'); return s.end(fs.readFileSync(FILE, 'utf8').replace(/\n/g, '\r\n'))
  }
  fs.readFile(path.join(__dirname, q.url), (e, b) => { if (e) { s.statusCode = 404; return s.end() } s.setHeader('content-type', q.url.endsWith('.css') ? 'text/css' : 'application/javascript'); s.end(b) })
}).listen(0, async () => {
  const port = srv.address().port
  const b = await chromium.launch()
  const pg = await b.newPage({ viewport: { width: 1200, height: 700 } })
  await pg.goto(`http://localhost:${port}/`)
  console.log('webgl addon loaded:', await pg.evaluate(g => setup(g), webgl))
  console.log('webgl context ok:', await pg.evaluate(() => !!document.createElement('canvas').getContext('webgl2')))
  const catData = await pg.evaluate(async () => { const t = await (await fetch('/cat')).text(); const c = []; for (let i = 0; i < t.length; i += 65536) c.push(t.slice(i, i + 65536)); window.__cat = c; return t.length })
  console.log('cat bytes', catData)
  if (process.env.SEQN) await pg.evaluate(n => { window.SEQN = n }, +process.env.SEQN)
  for (const kind of ['seq', 'cat']) {
    const parsed = [], framed = []
    for (let i = 0; i < runs; i++) {
      const [a, f] = await pg.evaluate(async k => run(k, window.__cat), kind)
      parsed.push(a); framed.push(f)
    }
    const med = a => [...a].sort((x, y) => x - y)[Math.floor(a.length / 2)]
    console.log(`xterm.js webgl=${webgl} ${kind}: parsed ms median=${med(parsed).toFixed(0)} worst=${Math.max(...parsed).toFixed(0)} (all ${parsed.map(x => x.toFixed(0))}); +2 frames median=${med(framed).toFixed(0)}`)
  }
  await b.close(); srv.close()
})
