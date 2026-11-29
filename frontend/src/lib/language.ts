import type { Extension } from '@codemirror/state'
import { StreamLanguage, type StreamParser } from '@codemirror/language'
import { commentTokens, compileGrammar, extensionLanguageFor, type LanguageSpec } from './extensionLanguages'

type Loader = () => Promise<Extension>

// Languages load lazily so startup only pays for what is opened.
const byExtension: Record<string, Loader> = {
  go: () => import('@codemirror/lang-go').then((m) => m.go()),
  py: () => import('@codemirror/lang-python').then((m) => m.python()),
  js: () => import('@codemirror/lang-javascript').then((m) => m.javascript({ jsx: true })),
  jsx: () => import('@codemirror/lang-javascript').then((m) => m.javascript({ jsx: true })),
  mjs: () => import('@codemirror/lang-javascript').then((m) => m.javascript()),
  ts: () => import('@codemirror/lang-javascript').then((m) => m.javascript({ typescript: true })),
  tsx: () => import('@codemirror/lang-javascript').then((m) => m.javascript({ typescript: true, jsx: true })),
  json: () => import('@codemirror/lang-json').then((m) => m.json()),
  yaml: () => import('@codemirror/lang-yaml').then((m) => m.yaml()),
  yml: () => import('@codemirror/lang-yaml').then((m) => m.yaml()),
  md: () => import('@codemirror/lang-markdown').then((m) => m.markdown()),
  html: () => import('@codemirror/lang-html').then((m) => m.html()),
  css: () => import('@codemirror/lang-css').then((m) => m.css()),
  sql: () => import('@codemirror/lang-sql').then((m) => m.sql({ dialect: m.PostgreSQL })),
  sh: () => legacy(import('@codemirror/legacy-modes/mode/shell').then((m) => m.shell)),
  mk: () => legacy(import('@codemirror/legacy-modes/mode/shell').then((m) => m.shell)),
  mod: () => legacy(import('./gomod').then((m) => m.goMod)),
  bash: () => legacy(import('@codemirror/legacy-modes/mode/shell').then((m) => m.shell)),
  zsh: () => legacy(import('@codemirror/legacy-modes/mode/shell').then((m) => m.shell)),
  toml: () => legacy(import('@codemirror/legacy-modes/mode/toml').then((m) => m.toml)),
  proto: () => legacy(import('@codemirror/legacy-modes/mode/protobuf').then((m) => m.protobuf)),
  env: () => legacy(import('@codemirror/legacy-modes/mode/properties').then((m) => m.properties)),
  ini: () => legacy(import('@codemirror/legacy-modes/mode/properties').then((m) => m.properties)),
  xml: () => legacy(import('@codemirror/legacy-modes/mode/xml').then((m) => m.xml)),
  c: clike('c'),
  h: clike('c'),
  cc: clike('cpp'),
  cpp: clike('cpp'),
  cxx: clike('cpp'),
  hh: clike('cpp'),
  hpp: clike('cpp'),
  hxx: clike('cpp'),
  java: clike('java'),
  cs: clike('csharp'),
  kt: clike('kotlin'),
  kts: clike('kotlin'),
  rb: () => ruby(),
  rake: () => ruby(),
  gemspec: () => ruby(),
  ru: () => ruby(),
  lua: () => legacy(import('@codemirror/legacy-modes/mode/lua').then((m) => m.lua)),
  swift: () => legacy(import('@codemirror/legacy-modes/mode/swift').then((m) => m.swift)),
  rs: () => legacy(import('@codemirror/legacy-modes/mode/rust').then((m) => m.rust)),
  // No grammar for these without a new dependency: comment syntax only, so
  // Toggle Comment works (the same fallback an extension language gets).
  php: phpLoader,
  zig: zigLoader,
  zon: zigLoader,
  http: () => legacy(import('./httpLanguage').then((m) => m.httpRequests)),
  rest: () => legacy(import('./httpLanguage').then((m) => m.httpRequests)),
}

function phpLoader(): Promise<Extension> {
  return commentsOnly('php', '//', ['/*', '*/'])
}
function zigLoader(): Promise<Extension> {
  return commentsOnly('zig', '//')
}

function clike(mode: 'c' | 'cpp' | 'java' | 'csharp' | 'kotlin'): Loader {
  return () => legacy(import('@codemirror/legacy-modes/mode/clike').then((m) => m[mode]))
}
const ruby: Loader = () => legacy(import('@codemirror/legacy-modes/mode/ruby').then((m) => m.ruby))

function commentsOnly(id: string, lineComment: string, blockComment?: readonly string[]): Promise<Extension> {
  return extensionLanguage({ id, label: id, lineComment, blockComment })
}

const goMod: Loader = () => legacy(import('./gomod').then((m) => m.goMod))
const shell: Loader = () => legacy(import('@codemirror/legacy-modes/mode/shell').then((m) => m.shell))

const byName: Record<string, Loader> = {
  Dockerfile: () => legacy(import('@codemirror/legacy-modes/mode/dockerfile').then((m) => m.dockerFile)),
  '.env': () => legacy(import('@codemirror/legacy-modes/mode/properties').then((m) => m.properties)),
  'go.mod': goMod,
  'go.work': goMod,
  'go.sum': goMod,
  // Close enough: comments, strings, variables and recipe lines are shell-like.
  Makefile: shell,
  makefile: shell,
  GNUmakefile: shell,
  '.gitignore': shell,
  '.dockerignore': shell,
  '.npmrc': () => legacy(import('@codemirror/legacy-modes/mode/properties').then((m) => m.properties)),
  Gemfile: ruby,
  Rakefile: ruby,
  '.bashrc': shell,
  '.bash_profile': shell,
  '.bash_aliases': shell,
  '.editorconfig': () => legacy(import('@codemirror/legacy-modes/mode/properties').then((m) => m.properties)),
}

function legacy(parser: Promise<StreamParser<unknown>>): Promise<Extension> {
  return parser.then((p) => StreamLanguage.define(p))
}

/** The file extensions Flint highlights itself (a test checks the languages that have a server). */
export const highlightedExtensions = (): string[] => Object.keys(byExtension)

/** The file names Flint highlights itself, beside the extensions. */
export const highlightedNames = (): string[] => Object.keys(byName)

/** Returns the lowercase extension of a path ("" if none). */
export function extensionOf(path: string): string {
  const base = path.split('/').pop() ?? ''
  const dot = base.lastIndexOf('.')
  return dot > 0 ? base.slice(dot + 1).toLowerCase() : ''
}

/** Loads the CodeMirror language support for a file path: Flint's own, else an extension's (empty extension if unknown). */
export async function languageFor(path: string): Promise<Extension> {
  const base = path.split('/').pop() ?? ''
  const loader = byName[base] ?? (base.startsWith('Dockerfile') ? byName.Dockerfile : undefined) ?? (base.startsWith('.env') ? byName['.env'] : undefined) ?? byExtension[extensionOf(path)]
  const spec = extensionLanguageFor(path)
  // Comment-only entries give way to an extension's grammar.
  if (loader && !(spec?.grammar && (loader === phpLoader || loader === zigLoader))) return loader()
  return spec ? extensionLanguage(spec) : []
}

/** An extension's language: its grammar as a simple mode with its comment syntax, or only the comment syntax. */
async function extensionLanguage(spec: LanguageSpec): Promise<Extension> {
  const states = compileGrammar(spec.grammar)
  const languageData = { commentTokens: commentTokens(spec) }
  if (states) {
    const { simpleMode } = await import('@codemirror/legacy-modes/mode/simple-mode')
    // simpleMode takes languageData beside the states; its type leaves it out.
    const parser = simpleMode({ ...states, languageData } as unknown as Parameters<typeof simpleMode>[0])
    return StreamLanguage.define({ ...parser, name: spec.id })
  }
  return StreamLanguage.define<null>({
    name: spec.id,
    token: (stream) => {
      stream.skipToEnd()
      return null
    },
    languageData,
  })
}
