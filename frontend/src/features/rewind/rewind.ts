// Going back in a chat: the rules and words of the dialog, without React.
import type { ChatItem } from '../../lib/agentReducer'
import type { File, Pick as PickedFile, Preview } from '../../../bindings/flint/internal/features/rewind/models'

/** A file of the preview: why also says `unsaved`, for one with unsaved edits in the editor. */
export type PlannedFile = File

/** The files going back brings back, and those it leaves alone unless they are ticked. */
export function sortFiles(files: readonly File[], unsaved: (path: string) => boolean): { agents: PlannedFile[]; others: PlannedFile[] } {
  const agents: PlannedFile[] = []
  const others: PlannedFile[] = []
  for (const f of files) {
    if (f.why) others.push(f)
    else if (unsaved(f.path)) others.push({ ...f, why: 'unsaved' })
    else agents.push(f)
  }
  return { agents, others }
}

export const picksOf = (files: readonly PlannedFile[], ticked: ReadonlySet<string>): PickedFile[] =>
  files.filter((f) => ticked.has(f.path)).map((f) => ({ path: f.path, now: f.now }))

const CHANGE: Record<string, string> = { modify: '', create: 'comes back', delete: 'is deleted', mode: 'mode only' }
/** What happens to a file, when it is not simply that its text goes back. */
export const changeWords = (change: string): string => CHANGE[change] ?? ''

const WHY: Record<string, string> = {
  you: 'you changed it in Flint while the agent worked',
  other: 'another chat was at work here',
  unknown: 'no edit or command of the agent explains the change',
  restart: 'Flint was closed before the turn ended',
  edited: "changed since the agent's edit",
  unsaved: 'has unsaved edits in the editor, which stay open there',
}
export const whyWords = (why: string): string => WHY[why] ?? ''

const KEPT: Record<string, string> = {
  secret: 'may hold credentials, so Flint keeps no copy',
  large: 'larger than Settings ▸ Going Back allows',
  limit: 'too many files had changed to keep them all',
  link: 'not a plain file',
  filter: 'stored by a git filter, such as Git LFS',
  unreadable: 'could not be read',
  ignored: 'ignored by git, or older than the message',
}
export const keptWords = (reason: string): string => KEPT[reason] ?? ''

/** What going back never does. */
export const LIMITS = "What commands did in databases, on the network or outside the chat's folder is not undone."

/** What the repository did since the message, which stays; '' when nothing. */
export function sinceWords(p: Pick<Preview, 'commits' | 'moved'>): string {
  if (p.moved) return 'The folder is on another branch now, or its history was rewritten. That stays; files brought back show up as changes.'
  if (p.commits === 1) return '1 commit was made since. It stays; files brought back show up as changes.'
  if (p.commits > 1) return `${p.commits} commits were made since. They stay; files brought back show up as changes.`
  return ''
}

/** What the conversation part does, for the three kinds of Preview.conversation. */
export function conversationWords(kind: string, agent: string): string {
  switch (kind) {
    case 'exact':
      return `Opens a copy of the chat that ends before this message, with the message as its draft. ${agent} knows nothing of what came after. This chat stays as it is.`
    case 'new':
      return `This was the first message: opens a new chat with it as the draft. This chat stays as it is.`
  }
  return `${agent} can't go back in this conversation. Opens a new chat whose draft quotes the last messages before this one; ${agent} knows only what the draft says. This chat stays as it is.`
}

/** How much of the earlier messages a draft quotes. */
export const MAX_QUOTE = 8000

/** The end of the conversation before a message as text, whole messages only; '' when there is none. */
export function quoteEarlier(items: readonly ChatItem[], max = MAX_QUOTE): string {
  const parts: string[] = []
  let size = 0
  for (const it of [...items].reverse()) {
    if (it.type !== 'user' && it.type !== 'assistant') continue
    const text = it.text.trim()
    if (!text) continue
    const part = `${it.type === 'user' ? 'User' : 'Agent'}: ${text}`
    size += part.length
    if (size > max) {
      // One long message alone still says how it ended.
      if (parts.length === 0) parts.unshift(`${it.type === 'user' ? 'User' : 'Agent'}: … ${text.slice(-max)}`)
      break
    }
    parts.unshift(part)
  }
  return parts.join('\n\n')
}

/** The draft of a new chat that quotes an earlier one: it says what the quote is. */
export const quotedDraft = (quote: string, message: string): string =>
  quote ? `The end of an earlier chat, copied here because you have not seen it:\n\n${quote}\n\n---\n\n${message}` : message

export const files = (n: number): string => (n === 1 ? '1 file' : `${n} files`)
