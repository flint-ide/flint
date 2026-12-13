// B3 probe for Flint's own file tree. Not part of Flint: scripts/b3-flint.sh copies it into a
// scratch copy of the built frontend (dist/) and loads it from dist/index.html, so Flint's
// source stays untouched. It does nothing unless the runner's server on 127.0.0.1 answers /cfg.
(async () => {
  const PORT = 18765
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms))
  let cfg
  try { cfg = await (await fetch('/__b3/cfg')).json() } catch { return }
  const post = (path, body) => fetch('/__b3/' + path, { method: 'POST', body: JSON.stringify(body) })
  let el
  for (let i = 0; i < 600 && !(el = document.querySelector('.tree'))?.querySelector('.fui-tree-row'); i++) await sleep(100)
  if (!el) return post('result', { error: 'no .tree' })
  post('log', 'tree found')
  await sleep(1000)
  // Expand every directory: click each closed row (the twisty shows a right triangle) while paging through the list.
  const t0 = performance.now()
  for (let pass = 0; pass < 60; pass++) {
    let clicked = 0
    for (let y = 0; y <= el.scrollHeight; y += Math.max(100, el.clientHeight - 100)) {
      el.scrollTop = y
      await sleep(25)
      for (const r of el.querySelectorAll('.fui-tree-row')) {
        if (r.querySelector('.fui-twisty')?.textContent === '▸') { r.click(); clicked++; await sleep(3) }
      }
    }
    if (!clicked) break
  }
  post('log', 'expanded')
  await sleep(1500)
  const rows = Math.round(el.scrollHeight / 22)
  el.scrollTop = 0
  await sleep(1000)
  // Each repetition: tell the runner we are ready; it takes the benchmark lock, then /__b3/go answers 204.
  let ready = 0
  for (const v of cfg.variants) {
    for (let rep = 0; rep < cfg.reps; rep++) {
      el.scrollTop = 0
      await sleep(800)
      post('log', 'ready')
      while ((await fetch('/__b3/go')).status !== 204) await sleep(250)
      const gaps = []
      let last = 0, run = true
      const raf = (t) => { if (last) gaps.push(t - last); last = t; if (run) requestAnimationFrame(raf) }
      requestAnimationFrame(raf)
      await sleep(300)
      gaps.length = 0
      await sleep(1500) // control: frame cadence of the idle page
      const idle = gaps.slice()
      gaps.length = 0
      const total = el.scrollHeight - el.clientHeight
      const step = v.step_px === 0 ? total / v.maxsteps : v.step_px
      const interval = cfg.interval_ms
      let steps = 0
      const start = performance.now()
      let next = start
      for (let off = 0; off < total && steps < v.maxsteps; off += step) {
        el.scrollTop = off
        steps++
        next += interval
        const d = next - performance.now()
        if (d > 0) await sleep(d)
      }
      await sleep(100)
      run = false
      await post('result', { variant: v.name, rep, rows, content_px: el.scrollHeight, expand_s: (start - t0) / 1000, steps, step_px: step, elapsed_s: (performance.now() - start) / 1000, raf_gaps_ms: gaps, idle_gaps_ms: idle })
      await sleep(1500)
    }
  }
})()
