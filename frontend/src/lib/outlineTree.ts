// The outline of a file from the editor's own syntax tree: what the breadcrumbs, sticky
// headers and function commands use while a language server starts, and where there is none
// (an untrusted folder, a server that is not installed, a file on another machine).
// Only for the grammars that give a real tree; the stream modes (Rust, shell, …) have tokens only.
import type { Text } from '@codemirror/state'
import type { syntaxTree } from '@codemirror/language'
import { Kind, MAX_ITEMS, type RawSymbol } from './outline'
import { basename } from './paths'

type Tree = ReturnType<typeof syntaxTree>
type SyntaxNode = Tree['topNode']
type SyntaxNodeRef = Parameters<Parameters<Tree['iterate']>[0]['enter']>[0]
interface Span {
  from: number
  to: number
}

/** What a node declares: null for nothing, 'skip' for a node with nothing inside worth a look. */
type Rule = (node: SyntaxNodeRef, doc: Text) => RawSymbol | 'skip' | null

const text = (doc: Text, n: Span) => doc.sliceString(n.from, Math.min(n.to, n.from + 200))

function symbol({ from, to }: Span, name: SyntaxNode | null, kind: number, doc: Text, owner = ''): RawSymbol | null {
  return name && { name: text(doc, name), kind, owner, from, to, nameFrom: name.from, nameTo: name.to }
}

const go: Rule = (ref, doc) => {
  switch (ref.name) {
    case 'FunctionDecl':
      return symbol(ref, ref.node.getChild('DefName'), Kind.function, doc)
    case 'MethodDecl': {
      const receiver = ref.node.getChild('Parameters')?.getChild('Parameter')
      // The parameter's type is its last part: *S[T], S.
      const owner = receiver ? doc.sliceString(receiver.lastChild?.from ?? receiver.from, receiver.to).replace(/^\*\s*|\[.*$/gs, '') : ''
      return symbol(ref, ref.node.getChild('FieldName'), Kind.method, doc, owner)
    }
    case 'TypeSpec': {
      const node = ref.node
      const kind = node.getChild('StructType') ? Kind.struct : node.getChild('InterfaceType') ? Kind.interface : Kind.class
      const decl = node.parent!
      // `type Item struct` begins at its keyword; the types of a group only at their name.
      const whole = doc.lineAt(decl.from).number === doc.lineAt(node.from).number ? decl : node
      return symbol({ from: whole.from, to: node.to }, node.getChild('DefName'), kind, doc)
    }
    case 'VarSpec':
    case 'ConstSpec':
      return symbol(ref, ref.node.getChild('DefName'), ref.name === 'VarSpec' ? Kind.variable : Kind.constant, doc)
    case 'Block': // Go has no named functions inside functions
      return 'skip'
  }
  return null
}

const python: Rule = (ref, doc) => {
  if (ref.name !== 'FunctionDefinition' && ref.name !== 'ClassDefinition') return null
  const inClass = ref.node.parent?.name === 'Body' && ref.node.parent.parent?.name === 'ClassDefinition'
  const inDecorated = ref.node.parent?.name === 'DecoratedStatement' && ref.node.parent.parent?.parent?.name === 'ClassDefinition'
  const kind = ref.name === 'ClassDefinition' ? Kind.class : inClass || inDecorated ? Kind.method : Kind.function
  // A block's node ends with the line break after it (and after blank lines and comments).
  const end = ref.from + doc.sliceString(ref.from, ref.to).trimEnd().length
  return symbol({ from: ref.from, to: end }, ref.node.getChild('VariableName'), kind, doc)
}

const FUNCTION_VALUES = ['ArrowFunction', 'FunctionExpression']
const JS_DECLARATIONS: Record<string, number> = {
  FunctionDeclaration: Kind.function, ClassDeclaration: Kind.class, InterfaceDeclaration: Kind.interface, EnumDeclaration: Kind.enum, NamespaceDeclaration: Kind.namespace,
  TypeAliasDeclaration: Kind.interface,
}
// Large and without named functions: not worth walking.
const JS_SKIP = new Set(['ParamList', 'TypeAnnotation', 'TypeParamList', 'ObjectType', 'ImportDeclaration', 'String', 'TemplateString', 'JSXElement', 'JSXSelfClosingElement'])

const javascript: Rule = (ref, doc) => {
  if (JS_SKIP.has(ref.name)) return 'skip'
  const declared = JS_DECLARATIONS[ref.name]
  if (declared) return symbol(ref, ref.node.getChild('VariableDefinition') ?? ref.node.getChild('TypeDefinition'), declared, doc)
  switch (ref.name) {
    case 'FunctionExpression': // memo(function Cart() { … })
      return symbol(ref, ref.node.getChild('VariableDefinition'), Kind.function, doc)
    case 'MethodDeclaration':
    case 'PropertyDeclaration':
    case 'Property': {
      const node = ref.node
      const name = node.getChild('PropertyDefinition') ?? node.getChild('PrivatePropertyDefinition')
      const isMethod = !!node.getChild('ParamList') || FUNCTION_VALUES.some((v) => node.getChild(v))
      if (!isMethod && ref.name === 'Property') return null
      return symbol(ref, name, name && text(doc, name) === 'constructor' ? Kind.constructor : isMethod ? Kind.method : Kind.property, doc)
    }
    case 'VariableDefinition': {
      const declaration = ref.node.parent
      if (declaration?.name !== 'VariableDeclaration') return null
      const value = ref.node.nextSibling?.name === 'Equals' ? ref.node.nextSibling.nextSibling : null
      const to = value?.to ?? ref.to
      const kind = value && FUNCTION_VALUES.includes(value.name) ? Kind.function : Kind.constant
      return symbol({ from: ref.from, to }, ref.node, kind, doc)
    }
    case 'CallExpression': {
      // describe('cart', () => { … }), app.get('/users', (req) => { … }): named by the call.
      const args = ref.node.getChild('ArgList')
      const title = args?.getChild('String') ?? args?.getChild('TemplateString')
      const callee = ref.node.firstChild
      if (!title || !callee || args!.firstChild!.nextSibling?.from !== title.from || !FUNCTION_VALUES.some((v) => args!.getChild(v))) return null
      const name = `${text(doc, callee)}(${text(doc, title)})`
      return { name, kind: Kind.function, from: ref.from, to: ref.to, nameFrom: ref.from, nameTo: title.to }
    }
  }
  return null
}

/** By the name of the grammar (Language.name). */
const RULES: Record<string, Rule> = { go, python, javascript, typescript: javascript }

/** Whether Flint's grammar for a file gives an outline: known before the file is loaded. */
export function hasTreeOutline(path: string): boolean {
  return /\.(go|py|jsx?|mjs|tsx?)$/i.test(basename(path))
}

/** The same for a grammar in use. */
export const isOutlined = (language: string): boolean => Object.hasOwn(RULES, language)

export function treeSymbols(doc: Text, tree: Tree, language: string): RawSymbol[] {
  const out: RawSymbol[] = []
  if (!isOutlined(language)) return out
  const rule = RULES[language]
  tree.iterate({
    enter(ref) {
      if (out.length >= MAX_ITEMS) return false
      const found = rule(ref, doc)
      if (found === 'skip') return false
      if (found) out.push(found)
    },
  })
  return out
}
