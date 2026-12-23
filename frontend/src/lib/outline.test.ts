import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { ChangeSet, EditorState, Text } from '@codemirror/state'
import { ensureSyntaxTree, language } from '@codemirror/language'
import type { Extension } from '@codemirror/state'
import { go } from '@codemirror/lang-go'
import { javascript } from '@codemirror/lang-javascript'
import { python } from '@codemirror/lang-python'
import { Kind, Outline, buildOutline, fullName, isFunction, serverSymbols } from './outline'
import { hasTreeOutline, treeSymbols } from './outlineTree'

const GO = `package shop

type Item struct {
	Name string
}

type (
	Cart struct{ items []Item }
	Total interface{ Sum() int }
)

var ErrEmpty = errors.New("empty")

// Add puts an item in.
func (c *Cart) Add(it Item) {
	c.items = append(c.items, it)
}

func New() *Cart {
	return &Cart{}
}

func (c Cart) Len() int { return len(c.items) }
`

const TS = `import { x } from 'y'
export const add = (a: number, b: number) => a + b
export const Cart = memo(function Cart() {
  const [n, setN] = useState(0)
  const onClick = async () => {
    setN(n + 1)
  }
  useEffect(() => {
    onClick()
  }, [])
  return null
})
export class Store<T> {
  items: T[] = []
  handler = () => {
    return 1
  }
  constructor(readonly a: string) {}
  get size() { return 1 }
  @dec
  load(id: string): void {
    this.items = []
  }
}
const config = {
  a: 1,
  run() { return 1 },
}
describe('the cart', () => {
  it('adds', () => {
    const z = 1
  })
})
`

const PY = `@dec
class A(B):
    @p
    async def f(self):
        def inner():
            return 1
        return inner

    def g(self): pass

def main():
    pass

# after
`

function treeOutline(text: string, lang: Extension): { doc: Text; outline: Outline } {
  const state = EditorState.create({ doc: text, extensions: lang })
  const tree = ensureSyntaxTree(state, text.length, 5000)!
  return { doc: state.doc, outline: new Outline(buildOutline(state.doc, treeSymbols(state.doc, tree, state.facet(language)!.name)), 'tree') }
}

/** name(kind) indented by nesting; * marks a scope. */
function shape(o: Outline): string[] {
  const depth = (i: number): number => (o.at(i).parent < 0 ? 0 : 1 + depth(o.at(i).parent))
  return o.all().map((x, i) => `${'  '.repeat(depth(i))}${fullName(x)}${x.scope ? '*' : ''}`)
}
const names = (o: Outline, list: number[]) => list.map((i) => fullName(o.at(i)))
const at = (text: string, find: string) => {
  const pos = text.indexOf(find)
  assert.ok(pos >= 0, find)
  return pos
}

describe('the outline of a syntax tree', () => {
  it('knows Go types, receivers and functions', () => {
    const { outline } = treeOutline(GO, go())
    assert.deepEqual(shape(outline), ['Item*', 'Cart*', 'Total*', 'ErrEmpty', 'Cart.Add*', 'New*', 'Cart.Len*'])
    assert.deepEqual(outline.all().filter(isFunction).map((x) => x.name), ['Add', 'New', 'Len'])
  })

  it('knows classes, function values and named callbacks in TypeScript', () => {
    const { outline } = treeOutline(TS, javascript({ typescript: true }))
    assert.deepEqual(shape(outline), [
      'add*', 'Cart*', '  onClick*', 'Store*', '  items', '  handler*', '  constructor*', '  size*', '  load*', 'config*', '  run*',
      "describe('the cart')*", "  it('adds')*", '    z',
    ])
    assert.equal(outline.at(1).kind, Kind.function) // memo(function Cart…) is one thing, not two
  })

  it('knows Python classes, methods and inner functions', () => {
    const { outline, doc } = treeOutline(PY, python())
    assert.deepEqual(shape(outline), ['A*', '  f*', '    inner*', '  g*', 'main*'])
    assert.equal(outline.at(1).kind, Kind.method)
    assert.equal(outline.at(2).kind, Kind.function)
    // A block's node reaches into the lines after it; the function doesn't.
    assert.equal(doc.lineAt(outline.at(4).to).text, '    pass')
  })

  it('is empty for a grammar without rules', () => {
    const state = EditorState.create({ doc: 'a' })
    assert.deepEqual(treeSymbols(state.doc, ensureSyntaxTree(state, 1) ?? ({} as never), 'json'), [])
    assert.equal(hasTreeOutline('/a/b.go'), true)
    assert.equal(hasTreeOutline('/a/b.TSX'), true)
    assert.equal(hasTreeOutline('/a/go'), false)
    assert.equal(hasTreeOutline('/a/b.rs'), false)
  })
})

describe('the outline of a language server', () => {
  const doc = Text.of(TS.split('\n'))
  const pos = (p: number) => ({ line: doc.lineAt(p).number - 1, character: p - doc.lineAt(p).from })
  const sym = (name: string, kind: number, from: string, to: string, selection = name) => {
    const start = at(TS, from)
    return { name, kind, range: { start: pos(start), end: pos(at(TS, to) + to.length) }, selection: { start: pos(TS.indexOf(selection, start)), end: pos(TS.indexOf(selection, start) + selection.length) } }
  }

  it('drops the names servers make up, and tells functions from values', () => {
    const outline = new Outline(buildOutline(doc, serverSymbols(doc, [
      sym('add', 13, 'add =', 'a + b'),
      sym('Cart', 13, 'Cart = memo', 'return null\n})'),
      sym('Cart', 12, 'function Cart', 'return null\n}', 'Cart'),
      sym('onClick', 13, 'onClick = async', 'setN(n + 1)\n  }'),
      sym('useEffect() callback', 12, '() => {\n    onClick()', 'onClick()\n  }', '() =>'),
      sym('<function>', 12, '() => {\n    return 1', 'return 1\n  }', '() =>'),
      sym("describe('the cart') callback", 12, "() => {\n  it('adds'", '  })\n}', '() =>'),
    ])), 'server')
    assert.deepEqual(shape(outline), ['add*', 'Cart*', '  onClick*', "describe('the cart')*"])
    assert.ok(outline.all().every(isFunction))
    const test = outline.at(3)
    assert.equal(doc.lineAt(test.nameFrom).text, "describe('the cart', () => {")
    assert.equal(test.from, doc.lineAt(test.nameFrom).from)
  })

  it('takes a receiver out of gopls names and strips type parameters', () => {
    const d = Text.of(GO.split('\n'))
    const range = { start: { line: 14, character: 0 }, end: { line: 16, character: 1 } }
    const selection = { start: { line: 14, character: 15 }, end: { line: 14, character: 18 } }
    const [a, b, c] = serverSymbols(d, ['(*Cart).Add', '(Cart[T]).Add', 'Add'].map((name) => ({ name, kind: 6, range, selection })))
    assert.deepEqual([a.owner, a.name, b.owner, b.name, c.owner], ['Cart', 'Add', 'Cart', 'Add', ''])
  })

  it('sorts what a server lists by name and survives ranges past the end', () => {
    const d = Text.of(['a', 'b', 'c'])
    const line = (n: number) => ({ start: { line: n, character: 0 }, end: { line: n, character: 1 } })
    const out = buildOutline(d, serverSymbols(d, [
      { name: 'c', kind: 12, range: line(2), selection: line(9) },
      { name: 'a', kind: 12, range: line(0), selection: line(0) },
      { name: 'gone', kind: 12, range: line(7), selection: line(7) },
    ]))
    assert.deepEqual(out.map((x) => x.name), ['a', 'c'])
    assert.ok(out.every((x) => x.nameTo <= d.length && x.nameFrom >= x.from))
  })
})

describe('the symbols around a position', () => {
  const ts = treeOutline(TS, javascript({ typescript: true })).outline
  const goOutline = treeOutline(GO, go()).outline

  it('goes from the outside in, with the whole first line counting', () => {
    assert.deepEqual(names(ts, ts.scopesAt(at(TS, 'setN(n + 1)'))), ['Cart', 'onClick'])
    assert.deepEqual(names(ts, ts.scopesAt(at(TS, 'export class'))), ['Store'])
    assert.deepEqual(names(ts, ts.scopesAt(at(TS, '  load(') )), ['Store', 'load'])
    assert.deepEqual(names(ts, ts.scopesAt(at(TS, 'const z'))), ["describe('the cart')", "it('adds')"])
    assert.deepEqual(ts.scopesAt(0), [])
  })

  it('names the place by its function, else by its type', () => {
    assert.equal(ts.at(ts.placeAt(at(TS, 'this.items'))).name, 'load')
    assert.equal(ts.at(ts.placeAt(at(TS, 'items: T'))).name, 'Store')
    assert.equal(ts.placeAt(0), -1)
  })

  it('lists the methods of a Go type for a method, and everything on top otherwise', () => {
    const add = goOutline.placeAt(at(GO, 'c.items ='))
    assert.deepEqual(names(goOutline, goOutline.siblings(add)), ['Cart.Add', 'Cart.Len'])
    assert.equal(goOutline.at(goOutline.ownerOf(add)).name, 'Cart')
    const cart = goOutline.ownerOf(add)
    assert.equal(goOutline.siblings(cart).length, goOutline.topLevel().length)
    assert.equal(goOutline.ownerOf(cart), -1)
  })

  it('leaves the variables of a function out of its siblings', () => {
    assert.deepEqual(names(ts, ts.siblings(ts.placeAt(at(TS, 'setN(n + 1)')))), ['onClick'])
  })

  it('steps through the functions, first to the start of the one it is in', () => {
    const step = (from: string, dir: 1 | -1) => {
      const i = goOutline.nextFunction(at(GO, from), dir)
      return i < 0 ? null : goOutline.at(i).name
    }
    assert.equal(step('package', 1), 'Add')
    assert.equal(step('c.items =', 1), 'New')
    assert.equal(step('c.items =', -1), 'Add')
    assert.equal(step('Add(', -1), null)
    assert.equal(step('New() *', -1), 'Add')
    assert.equal(step('Len()', 1), null)
  })
})

describe('an outline between two answers', () => {
  const { outline, doc } = treeOutline(GO, go())

  it('moves with the text, however many edits there were', () => {
    const first = ChangeSet.of({ from: 0, insert: '// a comment\n\n' }, doc.length)
    const second = ChangeSet.of({ from: at(GO, 'func New') + 14, insert: '// another\n' }, first.newLength)
    const text = second.apply(first.apply(doc)).toString()
    const moved = outline.edited(first).edited(second)
    assert.deepEqual(names(moved, moved.scopesAt(at(text, 'return &Cart'))), ['New'])
    assert.deepEqual(moved.scopesAt(0), [])
    for (const x of moved.all()) assert.equal(text.slice(x.nameFrom, x.nameTo), x.name)
    const add = moved.at(moved.placeAt(at(text, 'c.items =')))
    assert.equal(text.slice(add.nameFrom, add.nameTo), 'Add')
  })
})
