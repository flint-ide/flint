// Generates data.go: the SVG drawing data of Flint's icon set.
//
// It reads the icon modules of the lucide-react npm package, version 1.87.0
// (the version data.go was made from), and needs Node only. Fetch the
// package into a directory of its own, outside the repository, then run
// this from here:
//
//   (mkdir -p /tmp/lucide && cd /tmp/lucide && npm pack lucide-react@1.87.0 --ignore-scripts && tar -xzf lucide-react-1.87.0.tgz)
//   node gen.mjs /tmp/lucide/package/dist/esm/icons | gofmt > data.go
//
// Source of the data: the Lucide icons (https://lucide.dev, ISC licence,
// Copyright (c) 2026 Lucide Icons and Contributors; some derive from Feather,
// MIT, Copyright (c) 2013-present Cole Bemis; LICENSE-lucide). The names and
// the choice of icon come from the web UI that Flint had before its native
// window (frontend/src/components/ui/icons.ts, Flint's named icons) and, for
// the control glyphs, from DEFAULT_ICONS in @wunderui/react, which that UI's
// kit drew its chevrons, check marks and spinners with. The tables below are
// now the source. Every element (path, circle, ellipse, rect, line, polyline,
// polygon) is written as one SVG path "d" string, so the Go side parses only
// paths. To add an icon, add its name and Lucide file to a table and run the
// generator again.
import { readFileSync } from 'node:fs'
import { join } from 'node:path'

const dir = process.argv[2]
// Flint's names (the web UI's icons.ts) -> lucide file.
const flint = {
  files: 'files', search: 'search', branch: 'git-branch', fork: 'git-fork', updown: 'arrow-down-up',
  database: 'database', pencil: 'pencil', checkbox: 'square-check', ship: 'ship', cloud: 'cloud',
  helm: 'ship-wheel', terminal: 'square-terminal', sum: 'sigma', board: 'square-kanban', workflow: 'workflow',
  agents: 'sparkles', puzzle: 'puzzle', dot: 'circle-small', star: 'star', plus: 'plus', alert: 'triangle-alert',
  sparkles: 'sparkles',
}
// WunderUI's DEFAULT_ICONS keys (the ones the controls and next-wave screens use) -> lucide file;
// command … tabKey are the key symbols of the kit's Kbd (KEY_ICONS in @wunderui/react).
const wunder = {
  chevronDown: 'chevron-down', chevronUp: 'chevron-up', chevronLeft: 'chevron-left', chevronRight: 'chevron-right',
  chevronsUpDown: 'chevrons-up-down', arrowUp: 'arrow-up', arrowDown: 'arrow-down', arrowLeft: 'arrow-left', arrowRight: 'arrow-right',
  external: 'external-link', check: 'check', close: 'x', minus: 'minus', copy: 'copy', edit: 'pencil', trash: 'trash-2',
  undo: 'undo-2', retry: 'rotate-cw', reset: 'rotate-ccw', refresh: 'refresh-cw', more: 'ellipsis', moreVertical: 'ellipsis-vertical',
  grip: 'grip-vertical', menu: 'menu', show: 'eye', hide: 'eye-off', pin: 'pin', stop: 'square', filter: 'list-filter',
  spinner: 'loader-circle', warning: 'triangle-alert', error: 'circle-alert', success: 'circle-check', info: 'info',
  help: 'circle-help', lock: 'lock', play: 'play', pause: 'pause', clock: 'clock', file: 'file', document: 'file-text',
  folder: 'folder', folderOpen: 'folder-open', table: 'table-2', send: 'arrow-up', link: 'link-2', key: 'key',
  circle: 'circle', circleDot: 'circle-dot', squareCheck: 'square-check', save: 'save', download: 'download', upload: 'cloud-upload',
  command: 'command', shift: 'arrow-big-up', option: 'option', enter: 'corner-down-left', backspace: 'delete', tabKey: 'arrow-right-to-line',
  settings: 'settings', globe: 'globe', zap: 'zap', code: 'code', user: 'user-round', tool: 'wrench',
}
const want = { ...wunder, ...flint }

const num = (n) => String(+(+n).toFixed(4))
function toPath(tag, a) {
  switch (tag) {
    case 'path': return a.d
    case 'line': return `M${a.x1} ${a.y1}L${a.x2} ${a.y2}`
    case 'polyline': return `M${a.points.trim().split(/[\s,]+/).reduce((s, v, i) => s + (i % 2 ? ' ' : i ? 'L' : '') + v, '')}`
    case 'polygon': return `M${a.points.trim().split(/[\s,]+/).reduce((s, v, i) => s + (i % 2 ? ' ' : i ? 'L' : '') + v, '')}Z`
    case 'circle': { const { cx, cy, r } = a; return `M${num(+cx - +r)} ${cy}a${r} ${r} 0 1 0 ${num(2 * r)} 0a${r} ${r} 0 1 0 ${num(-2 * r)} 0Z` }
    case 'ellipse': { const { cx, cy, rx, ry } = a; return `M${num(+cx - +rx)} ${cy}a${rx} ${ry} 0 1 0 ${num(2 * rx)} 0a${rx} ${ry} 0 1 0 ${num(-2 * rx)} 0Z` }
    case 'rect': {
      const x = +a.x || 0, y = +a.y || 0, w = +a.width, h = +a.height
      let rx = a.rx !== undefined ? +a.rx : a.ry !== undefined ? +a.ry : 0
      let ry = a.ry !== undefined ? +a.ry : rx
      rx = Math.min(rx, w / 2); ry = Math.min(ry, h / 2)
      if (!rx && !ry) return `M${x} ${y}H${num(x + w)}V${num(y + h)}H${x}Z`
      return `M${num(x + rx)} ${y}H${num(x + w - rx)}A${rx} ${ry} 0 0 1 ${num(x + w)} ${num(y + ry)}V${num(y + h - ry)}A${rx} ${ry} 0 0 1 ${num(x + w - rx)} ${num(y + h)}H${num(x + rx)}A${rx} ${ry} 0 0 1 ${x} ${num(y + h - ry)}V${num(y + ry)}A${rx} ${ry} 0 0 1 ${num(x + rx)} ${y}Z`
    }
  }
  throw new Error('element ' + tag)
}

// balanced returns the bracketed array literal starting at src[i].
function balanced(src, i) {
  let depth = 0, q = ''
  for (let j = i; j < src.length; j++) {
    const c = src[j]
    if (q) { if (c === q && src[j - 1] !== '\\') q = ''; continue }
    if (c === '"' || c === "'") q = c
    else if (c === '[') depth++
    else if (c === ']' && --depth === 0) return src.slice(i, j + 1)
  }
  throw new Error('unbalanced')
}

const out = []
const names = Object.keys(want).sort()
for (const name of names) {
  let file = want[name] + '.mjs'
  let src = readFileSync(join(dir, file), 'utf8')
  // Renamed icons are a one-line re-export of the current file.
  for (let m; (m = src.match(/^export \{ default \} from '\.\/(.+)';/)); src = readFileSync(join(dir, m[1]), 'utf8'));
  let node; try { node = eval(balanced(src, src.indexOf('node: ') + 6)) } catch (e) { throw new Error(name + ': ' + e.message) }
  const ds = node.map(([tag, attrs]) => toPath(tag, attrs))
  out.push(`\t${JSON.stringify(name)}: {lucide: ${JSON.stringify(want[name])}, paths: []string{${ds.map((d) => JSON.stringify(d)).join(', ')}}},`)
}
console.log(`// Code generated by gen.mjs from the Lucide icon data (ISC licence, see LICENSE-lucide); DO NOT EDIT.

package icons

// data maps an icon's name to the Lucide icon it is drawn from and its shapes
// as SVG path data on a 24 x 24 grid, stroked (round caps and joins), not filled.
var data = map[string]struct {
	lucide string
	paths  []string
}{
${out.join('\n')}
}
`)
