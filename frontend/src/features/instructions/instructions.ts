// What a check of the agents' instruction files (Go: internal/instructions)
// shows in the editor and hands to an agent. Framework-free.
import type { EditorDecoration } from '../../lib/decorationModel'
import { relativeTo } from '../../lib/paths'

export interface Finding {
  line: number
  from: number
  to: number
  text: string
  message: string
}

export interface CheckedFile {
  path: string
  findings: readonly Finding[]
}

const NAMES = ['CLAUDE.md', 'CLAUDE.local.md', 'AGENTS.md', 'AGENTS.override.md']

/** Whether the file instructs coding agents (Go: instructions.Is, which decides). */
export function isInstructionFile(path: string): boolean {
  const p = path.replace(/\\/g, '/')
  return NAMES.includes(p.slice(p.lastIndexOf('/') + 1)) || (/\/\.(claude\/rules|flint\/agents)\//.test(p) && p.endsWith('.md'))
}

export const ASK = 'instructions.ask'

/** The findings as marks: a warning under what is not there, with ✦ Ask agent. */
export function findingMarks(path: string, findings: readonly Finding[]): EditorDecoration[] {
  return findings.map((f) => ({
    kind: 'diagnostic',
    line: f.line,
    endLine: f.line,
    from: f.from,
    to: f.to,
    severity: 'warning',
    message: f.message,
    actions: [{ id: ASK, label: '✦ Ask agent', command: { id: ASK, args: path } }],
  }))
}

/** Findings one prompt lists at most. */
const MAX_LISTED = 50

/** The request for an agent; nothing without a finding. */
export function instructionPrompt(files: readonly CheckedFile[], root: string): string {
  const lines = files.flatMap((f) => f.findings.map((x) => `- ${relativeTo(root, f.path) ?? f.path}:${x.line}: ${x.message}`))
  if (lines.length === 0) return ''
  const more = lines.length - MAX_LISTED
  return [
    'The instructions for coding agents in this repository name things that are not there any more:',
    '',
    ...lines.slice(0, MAX_LISTED),
    ...(more > 0 ? [`- and ${more} more`] : []),
    '',
    'Find out for each what replaced it (git log helps) and correct the instructions. If nothing replaced it, take the sentence out. If one names something on purpose, such as an example, leave it and say so. Change nothing else.',
  ].join('\n')
}
