// What the status bar and the menu say about a folder's dev container.
// Framework-free, so it is testable with node:test.
import type { Status } from '../../../bindings/flint/internal/features/devcontainer/models'

export type { Status }

export type Action =
  | { do: 'start' | 'rebuild'; config: string }
  | { do: 'stop' | 'terminal' | 'output' }

export interface Entry {
  readonly label: string
  readonly hint?: string
  readonly title?: string
  readonly disabled?: boolean
  readonly action: Action
}

export interface StatusLine {
  readonly label: string
  readonly tone: 'offer' | 'busy' | 'running' | 'error'
  readonly tip: string
}

/** The status bar's item, or null for a folder without a configuration. */
export function statusLine(st: Status | undefined): StatusLine | null {
  if (!st || (st.configs.length === 0 && st.state === 'stopped')) return null
  switch (st.state) {
    case 'starting':
      return { label: 'Starting container…', tone: 'busy', tip: 'The output is in the run panel' }
    case 'stopping':
      return { label: 'Stopping container…', tone: 'busy', tip: 'Terminals and runs in it end' }
    case 'running': {
      const tip = [st.unmapped ? `Only terminals run in the dev container: ${st.unmapped}` : 'Runs, tests and language servers use the dev container']
      if (st.elevated.length > 0) tip.push(`It has more than a usual container: ${st.elevated.join(', ')}`)
      if (st.changed) tip.push('The configuration changed since it was made: rebuild it to apply that')
      return { label: `Container: ${st.name || 'running'}`, tone: 'running', tip: tip.join('\n') }
    }
  }
  if (st.error) return { label: 'Dev container failed', tone: 'error', tip: st.run ? `${st.error}\nThe output is in the run panel` : st.error }
  return { label: 'Dev container', tone: 'offer', tip: 'This folder describes a container with its tools. Nothing runs until you start it' }
}

const configName = (c: Status['configs'][number]) => c.name || c.path

/** The menu, in groups. */
export function menu(st: Status): Entry[][] {
  const output: Entry[] = st.run ? [{ label: 'Show Output', action: { do: 'output' } }] : []
  if (st.state === 'running') {
    const last: Entry[] = [
      { label: 'Rebuild…', hint: st.changed ? 'configuration changed' : undefined, action: { do: 'rebuild', config: st.config } },
      { label: 'Stop', action: { do: 'stop' } },
      ...output,
    ]
    return [[{ label: 'New Terminal in Container', action: { do: 'terminal' } }], last]
  }
  const busy = st.state !== 'stopped'
  const why = st.trusted ? undefined : 'Restricted Mode'
  const starts = st.configs.map((c): Entry => ({
    label: st.configs.length === 1 ? 'Start' : `Start ${configName(c)}`,
    hint: why,
    title: why ? 'Trust the folder to start its dev container: it runs code from the repository' : c.path,
    disabled: busy || !st.trusted,
    action: { do: 'start', config: c.path },
  }))
  return [starts, output].filter((g) => g.length > 0)
}

/** The configuration a command without a choice means: the one used last, else the first. */
export function defaultConfig(st: Status): string {
  return st.configs.some((c) => c.path === st.config) ? st.config : (st.configs[0]?.path ?? '')
}
