// Rows and the agent's prompt of a call path (components/lsp/CallPathModal.tsx):
// the chains of calls Go found between two functions, or where they end.
import type { codenav, lsp } from '../wails/models'
import type { Attachment } from './agentReducer'
import { fenced } from './agentPrompt'

export type PathRow =
  | {
      type: 'step'
      key: string
      depth: number
      name: string
      /** Muted, before the code: how the step before leads here when that is no plain call. */
      how: string
      /** Where the row goes: the call, else the declaration. */
      target: lsp.Location
      title: string
    }
  | { type: 'note'; key: string; depth: number; text: string }

/** Kinds a call leads to in a symbol search: methods, constructors, functions. */
const CALLABLE = new Set([6, 9, 12])
/** Classes (their constructor), variables and constants (they may hold a function), but not a Go file's. */
const MAYBE_CALLABLE = new Set([5, 13, 14])
export const canBeCalled = (s: { kind: number; path: string }): boolean => CALLABLE.has(s.kind) || (MAYBE_CALLABLE.has(s.kind) && !s.path.endsWith('.go'))

const place = (l: lsp.Location) => `${l.path}:${l.range.start.line}:${l.range.start.character}`

const siteOf = (s: codenav.Step) => s.site ?? s.definition

/** Chains as one tree: what a chain shares with the one before is shown once. */
function chainRows(chains: readonly (readonly codenav.Step[])[], key: string): PathRow[] {
  const rows: PathRow[] = []
  let before: readonly codenav.Step[] = []
  chains.forEach((chain, n) => {
    let depth = 0
    while (depth < before.length && depth < chain.length && place(before[depth].definition) === place(chain[depth].definition)) depth++
    for (; depth < chain.length; depth++) {
      const step = chain[depth]
      rows.push({
        type: 'step',
        key: `${key}${n}:${depth}`,
        depth,
        name: step.name,
        how: step.mayCall ? 'may call' : '',
        target: siteOf(step),
        title: [
          step.name,
          `${step.path}:${step.line}`,
          step.site && `Called at line ${step.site.range.start.line + 1}${step.more > 0 ? ` and ${step.more} more times` : ''}`,
          step.mayCall && 'Decided when the program runs: the call goes through an interface or an overridden method',
        ]
          .filter(Boolean)
          .join('\n'),
      })
    }
    before = chain
  })
  return rows
}

/** What an answer shows, top to bottom. */
export function pathRows(path: codenav.Path): PathRow[] {
  if (path.chains.length) return chainRows(path.chains, 'c')
  const rows: PathRow[] = [{ type: 'note', key: 'none', depth: 0, text: 'No chain of calls found' }]
  path.trails.forEach((t, i) => {
    const chain = t.chain ?? []
    rows.push(...chainRows([chain], `t${i}:`), {
      type: 'step',
      key: `t${i}`,
      depth: chain.length,
      name: t.function.name,
      how: t.called ? 'called outside a function' : 'used as a value',
      target: t.site,
      title: trailText(t),
    })
  })
  if (path.ends.length) {
    rows.push({ type: 'note', key: 'ends', depth: 0, text: `${path.to.name} is reached from` })
    path.ends.forEach((s, i) =>
      rows.push({ type: 'step', key: `e${i}`, depth: 1, name: s.name, how: '', target: s.definition, title: `${s.name}\n${s.path}:${s.line}\nNothing in the folder is known to call it` }),
    )
  }
  return rows
}

/** What a trail is, in a sentence (as Go's Trail.Sentence). */
export function trailText(t: codenav.Trail): string {
  const at = t.in || 'file-level code'
  return t.called
    ? `${t.function.name} is called in ${at}, which no call leads to.`
    : `${t.function.name} is used as a value in ${at}; who calls it from there can't be told.`
}

/** The next row an arrow key moves to; notes are passed over. */
export function nextStep(rows: readonly PathRow[], index: number, by: 1 | -1): number {
  for (let i = index + by; i >= 0 && i < rows.length; i += by) if (rows[i].type === 'step') return i
  return index
}

/** Bounds of what goes in the chat draft. */
const MAX_FUNCTIONS = 12
const MAX_FUNCTION_LINES = 80

function chainText(chain: readonly codenav.Step[]): string {
  return chain
    .map((s, i) => {
      const call = s.site ? `  called at ${chain[i - 1].path}:${s.site.range.start.line + 1}: ${s.site.preview}` : ''
      return `${i ? (s.mayCall ? '→ may call ' : '→ ') : ''}${s.name} (${s.path}:${s.line})${call}`
    })
    .join('\n')
}

/** The question for the agent, with the chain and the functions in it. */
export function callPathPrompt(path: codenav.Path): { prompt: string; attachments: Attachment[] } {
  const { from, to } = path
  const parts: string[] = []
  if (path.chains.length) {
    parts.push(`Explain how \`${from.name}\` reaches \`${to.name}\`: what each step does and passes on, and under which conditions the call gets there.`)
    parts.push(`The language server knows ${path.chains.length > 1 ? 'these chains' : 'this chain'} of calls:`, fenced(path.chains.map(chainText).join('\n\n')))
  } else {
    parts.push(`Does \`${from.name}\` (${from.path}:${from.line}) reach \`${to.name}\` (${to.path}:${to.line}), and how? The language server found no chain of calls.`)
    const known = path.trails.map((t) => `${t.path}:${t.site.range.start.line + 1}: ${trailText(t)}\n  ${t.site.preview}`)
    if (known.length) parts.push('The calls end here:', fenced(known.join('\n')))
  }
  const steps = path.chains[0] ?? [from, ...path.trails.map((t) => t.function), to]
  const seen = new Set<string>()
  const attachments = steps
    .filter((s) => !seen.has(place(s.definition)) && seen.add(place(s.definition)))
    .slice(0, MAX_FUNCTIONS)
    .map((s) => ({ path: s.definition.path, startLine: s.line, endLine: Math.min(s.endLine, s.line + MAX_FUNCTION_LINES - 1) }))
  return { prompt: parts.join('\n\n'), attachments }
}
