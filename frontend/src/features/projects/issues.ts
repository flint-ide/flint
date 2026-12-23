// Issues of a project (Go: internal/features/projects, docs/design/project-issues.md): the pure logic of
// Import Issues…, Refresh from Issues and an item's link, testable with node:test. Go fetches, cleans and
// writes everything; the UI passes repository names, issue numbers and item ids only, and shows issue text
// as plain text (never as HTML).

/** An item's link to an issue (Go: projects.IssueView). */
export interface IssueView {
  /** "acme/api#123" */
  ref: string
  tracker: string
  /** open or closed as of the last import or refresh; '' when unknown. */
  state: string
  /** Why the link can't be used ('' when it can). */
  problem: string
  /** The issue's title when the last refresh found both sides changed the title. */
  conflict: string
  /** Report to Issue… applies. */
  report: boolean
  /** Why Flint proposed the item from the issue ('' for an imported one), and who had a part in that without working on the repository. */
  proposed: string
  outside: string
}

/** A label whose issues Flint proposes (Go: projects.IssueWatchView). */
export interface IssueWatchInfo {
  repo: string
  label: string
  /** When Flint last looked (RFC 3339, '' not yet), and why that did not work. */
  checked: string
  problem: string
}

/** A repository of the project as the tracker sees it (Go: projects.Source). */
export interface IssueSource {
  repo: string
  space: string
  problem: string
}

/** One issue of a preview (Go: projects.IssueRow). */
export interface IssueRowInfo {
  number: number
  ref: string
  title: string
  state: string
  labels: string[]
  author: string
  updated: string
  excerpt: string
  /** The item already linked to the issue ('' when none). */
  importedAs: string
}

export type IssueState = 'open' | 'closed' | 'all'

/** The fields of the dialog's filter, as typed. */
export interface IssueFields {
  repo: string
  state: IssueState
  /** Comma-separated. */
  labels: string
  milestone: string
  assignee: string
  search: string
}

/** The filter Go takes (Go: projects.IssueQuery). */
export interface IssueQueryInfo {
  repo: string
  state: string
  labels: string[]
  milestone: string
  assignee: string
  search: string
}

export const ISSUE_STATES: readonly { value: IssueState; label: string }[] = [
  { value: 'open', label: 'Open' },
  { value: 'closed', label: 'Closed' },
  { value: 'all', label: 'All' },
]

export const MAX_LABELS = 10
const MAX_VALUE = 100
const MAX_SEARCH = 256

export const emptyFields = (repo = ''): IssueFields => ({ repo, state: 'open', labels: '', milestone: '', assignee: '', search: '' })

/** The first repository whose issues can be imported ('' when none). */
export const firstSource = (sources: readonly IssueSource[]): string => sources.find((s) => !s.problem)?.repo ?? ''

/**
 * The dialog's fields as Go's query, or why they can't be (Go checks again: this only saves a round trip).
 * Labels are split at commas; empty ones are dropped.
 */
export function issueQuery(f: IssueFields): { query: IssueQueryInfo; error: string } {
  const labels = f.labels.split(',').map((l) => l.trim()).filter((l) => l !== '')
  const query: IssueQueryInfo = {
    repo: f.repo, state: f.state, labels, milestone: f.milestone.trim(), assignee: f.assignee.trim(), search: f.search.trim(),
  }
  let error = ''
  if (!f.repo) error = 'Choose a repository.'
  else if (labels.length > MAX_LABELS) error = `At most ${MAX_LABELS} labels.`
  else if ([...labels, query.milestone].some((v) => v.length > MAX_VALUE)) error = `A label or milestone has at most ${MAX_VALUE} characters.`
  else if ([...labels, query.milestone].some((v) => v.includes('"'))) error = 'Labels and the milestone cannot contain a quote.'
  else if (query.assignee && !/^(none|[A-Za-z0-9][A-Za-z0-9-]{0,38})$/i.test(query.assignee)) error = 'The assignee is a GitHub login, or none.'
  else if (query.search.length > MAX_SEARCH) error = `The search has at most ${MAX_SEARCH} characters.`
  return { query, error }
}

/** An issue already in the project can't be ticked. */
export const selectable = (row: Pick<IssueRowInfo, 'importedAs'>): boolean => !row.importedAs

/** Ticks or unticks an issue; never an imported one, never more than max. */
export function toggleIssue(selected: readonly number[], row: Pick<IssueRowInfo, 'number' | 'importedAs'>, max: number): number[] {
  if (selected.includes(row.number)) return selected.filter((n) => n !== row.number)
  if (!selectable(row) || selected.length >= max) return [...selected]
  return [...selected, row.number]
}

/** Ticks every issue that can be ticked (up to max), or none when they all are. */
export function toggleAll(selected: readonly number[], rows: readonly IssueRowInfo[], max: number): number[] {
  const open = rows.filter(selectable).map((r) => r.number)
  if (open.length > 0 && open.every((n) => selected.includes(n))) return []
  return open.slice(0, max)
}

/** The note on an imported row. */
export const importedNote = (row: Pick<IssueRowInfo, 'importedAs'>): string => (row.importedAs ? `in the project as ${row.importedAs}` : '')

/** The row's tooltip: its plain text, never rendered as HTML. */
export function rowHint(row: IssueRowInfo): string {
  const lines = [`${row.ref} by ${row.author || 'unknown'}`]
  if (row.labels.length) lines.push(`labels: ${row.labels.join(', ')}`)
  if (row.excerpt) lines.push('', row.excerpt)
  return lines.join('\n')
}

/** What an import did (Go: projects.ImportResult). */
export interface ImportResultInfo {
  created: { ref: string; id: string; title: string; path: string }[]
  skipped: { ref: string; reason: string }[]
  notes: string[]
}

/** The toast after an import: what was created and what was skipped, and why. */
export function importSummary(r: ImportResultInfo): { text: string; tone: 'info' | 'error' } {
  const created = r.created.length
  const parts = [created === 0 ? 'No items created' : `Created ${created} item${created === 1 ? '' : 's'}`]
  for (const s of r.skipped) parts.push(`${s.ref}: ${s.reason}`)
  for (const n of r.notes) parts.push(n)
  return { text: parts.join('\n'), tone: created === 0 && r.skipped.length > 0 ? 'error' : 'info' }
}

/** What a refresh did (Go: projects.RefreshResult). */
export interface RefreshResultInfo {
  checked: number
  updated: { id: string; ref: string; changes: string[] }[]
  conflicts: { id: string; ref: string; issueTitle: string }[]
  notes: string[]
  errors: { id: string; reason: string }[]
}

/** The toast after a refresh (summary) and its details (one line each). */
export function refreshSummary(r: RefreshResultInfo): { text: string; details: string[] } {
  if (r.checked === 0 && r.errors.length === 0) return { text: 'No items are linked to issues.', details: [] }
  const bits = [`${r.updated.length} updated`]
  if (r.conflicts.length) bits.push(`${r.conflicts.length} conflict${r.conflicts.length === 1 ? '' : 's'}`)
  if (r.notes.length) bits.push(`${r.notes.length} note${r.notes.length === 1 ? '' : 's'}`)
  if (r.errors.length) bits.push(`${r.errors.length} skipped`)
  const details = [
    ...r.updated.map((u) => `${u.id} (${u.ref}): ${u.changes.join(', ')} from the issue`),
    ...r.conflicts.map((c) => `${c.id} (${c.ref}): the issue's title is now "${c.issueTitle}"; the item keeps its own`),
    ...r.notes,
    ...r.errors.map((e) => `${e.id}: ${e.reason}`),
  ]
  return { text: `Checked ${r.checked} linked item${r.checked === 1 ? '' : 's'}: ${bits.join(', ')}.`, details }
}

/** What the dialog says about a watched label: the last look, or why it did not work. */
export function watchNote(watch: IssueWatchInfo | undefined, minutes: number): { text: string; problem: boolean } {
  if (!watch) return { text: '', problem: false }
  if (watch.problem) return { text: watch.problem, problem: true }
  const every = minutes % 60 === 0 ? (minutes === 60 ? 'hour' : `${minutes / 60} hours`) : `${minutes} minutes`
  const last = watch.checked ? `, last at ${new Date(watch.checked).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}` : ''
  return { text: `Looks for “${watch.label}” every ${every}${last}.`, problem: false }
}

/** The line under an item Flint proposed: where its text comes from, and who had a part in it from outside. */
export const proposedNote = (issue: IssueView): string =>
  issue.proposed || issue.outside ? [`Proposed from ${issue.tracker} issue ${issue.ref}`, issue.outside].filter(Boolean).join(' · ') : ''

/** The link's tooltip on a row or card. */
export function issueHint(issue: IssueView): string {
  if (issue.problem) return `${issue.ref}: ${issue.problem}`
  const state = issue.state ? ` (${issue.state} at the last refresh)` : ''
  const lines = [`Open ${issue.ref} on ${issue.tracker}${state}. Its title and text came from the tracker.`]
  if (issue.proposed) lines.push(`Flint proposed it: ${issue.proposed}.`)
  if (issue.conflict) lines.push(`The issue's title is now "${issue.conflict}": Use Issue Title takes it.`)
  return lines.join('\n')
}

/** Report to issues is switched on in Settings ▸ Projects (the "projectIssues" key). */
export interface ProjectIssueSettings {
  writeBack: boolean
  maxResults: number
  /** How often Flint looks for the labels it proposes issues of. */
  watchMinutes: number
}

export const DEFAULT_ISSUE_SETTINGS: ProjectIssueSettings = { writeBack: false, maxResults: 50, watchMinutes: 15 }

/** The section as read from settings.json: anything malformed falls back to the default. */
export function coerceIssueSettings(raw: unknown): ProjectIssueSettings {
  const o = (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>
  const within = (v: unknown, min: number, max: number, or: number) => (typeof v === 'number' && Number.isInteger(v) && v >= min && v <= max ? v : or)
  return {
    writeBack: o.writeBack === true,
    maxResults: within(o.maxResults, 1, 100, DEFAULT_ISSUE_SETTINGS.maxResults),
    watchMinutes: within(o.watchMinutes, 5, 1440, DEFAULT_ISSUE_SETTINGS.watchMinutes),
  }
}
