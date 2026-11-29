// Settings ▸ Windows ▸ Run without a sandbox (docs/design/windows.md, stage c).
// Pure logic: what each switch shows and asks for. The switches are not
// bound to the settings draft: they call AllowUnconfined in Go, which asks the
// native question and records the answer, so Save cannot turn one on.

export interface UnconfinedKind {
  kind: string
  /** The setting windows.allowUnconfined.<kind>. */
  on: boolean
  /** This machine recorded the user's yes to the native dialog. */
  confirmed: boolean
  warning: string
  overridden: string[]
}

export interface UnconfinedViewData {
  applies: boolean
  kinds: UnconfinedKind[]
  /** A switch turned off whose confirmation Go could not forget ("" when none). */
  error?: string
}

/** off; on (setting and confirmation); unconfirmed: on in settings.json only, which does nothing. */
export type SwitchState = 'off' | 'on' | 'unconfirmed'

export function switchState(k: Pick<UnconfinedKind, 'on' | 'confirmed'>): SwitchState {
  if (!k.on) return 'off'
  return k.confirmed ? 'on' : 'unconfirmed'
}

/** What a click on the switch asks Go for: on from off (which asks); off from on and from unconfirmed, so a value in settings.json can always be cleared here (turn it on again to confirm it). */
export function requestedValue(state: SwitchState): boolean {
  return state === 'off'
}

export const KIND_TEXT: Record<string, { title: string; detail: string }> = {
  agents: {
    title: 'Agents',
    detail:
      'Agent chats, agent tasks, Delegate, reviewers and defined agents, custom ACP agents, headless agents (commit messages, inline edits, PR review) and the agent and review steps of workflows.',
  },
  scriptSteps: {
    title: 'Workflow script steps',
    detail: 'Script steps that macOS and Linux run in the sandbox. Flint still asks once per checkout before they run without one.',
  },
  extensions: {
    title: 'Extension programs',
    detail: 'The processes of extensions that have a program. Themes, grammars, snippets and other declarative extensions load either way.',
  },
}

export function kindTitle(kind: string): string {
  return KIND_TEXT[kind]?.title ?? kind
}

export function kindDetail(kind: string): string {
  return KIND_TEXT[kind]?.detail ?? ''
}

export function stateText(state: SwitchState): string {
  switch (state) {
    case 'on':
      return 'On: runs without a sandbox'
    case 'unconfirmed':
      return 'On in settings.json, not confirmed: it does nothing until you confirm it. The switch clears it'
    default:
      return 'Off: refused until you allow it'
  }
}

/** The confinement settings a switch overrides, as the page lists them (only while the switch is on or unconfirmed-on). */
export function overriddenLines(k: Pick<UnconfinedKind, 'overridden'>): string[] {
  return k.overridden.map((o) => `${o}: not enforced on Windows`)
}

/** The page is listed only where Go says it applies (decided from the operating system, not the user agent). */
export function showPage(view: Pick<UnconfinedViewData, 'applies'> | null | undefined): boolean {
  return view?.applies === true
}

/** The chat header's chip: where a confined chat shows its sandbox, an unconfined one on Windows says so. */
export function unconfinedChip(unconfined: string | undefined): string | null {
  return unconfined ? 'Not sandboxed (Windows)' : null
}

/** windows in settings.json, as read. A save never sends it (withoutWindows): the switches change it through Go (AllowUnconfined). */
export interface WindowsSettings {
  allowUnconfined: { agents: boolean; scriptSteps: boolean; extensions: boolean }
}

export const DEFAULT_WINDOWS: WindowsSettings = { allowUnconfined: { agents: false, scriptSteps: false, extensions: false } }

export function coerceWindows(v: unknown): WindowsSettings {
  const a = (v as { allowUnconfined?: Record<string, unknown> } | null | undefined)?.allowUnconfined
  const flag = (k: string) => a != null && typeof a === 'object' && a[k] === true
  return { allowUnconfined: { agents: flag('agents'), scriptSteps: flag('scriptSteps'), extensions: flag('extensions') } }
}

/**
 * What a settings save sends: the draft without `windows`, so a stale draft
 * (taken before a switch was turned off) cannot turn it back on through an
 * unrelated save. Go keeps the section on disk either way.
 */
export function withoutWindows<T extends { windows?: unknown }>(s: T): Omit<T, 'windows'> {
  const { windows, ...rest } = s
  void windows
  return rest
}

/** The chip's tooltip: what is not protected, and the settings that are not enforced for this chat. */
export function unconfinedTitle(notes: string[]): string {
  const base = 'Flint has no sandbox on Windows, and you allowed agents to run without one: this agent runs with all your rights.'
  return notes.length === 0 ? base : `${base} Not enforced here: ${notes.join('; ')}.`
}
