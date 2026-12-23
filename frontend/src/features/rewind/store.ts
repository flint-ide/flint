// The Go Back to Here… dialog's state and actions.
import * as Rewind from '../../../bindings/flint/internal/features/rewind/api'
import type { Pick, Preview, Result } from '../../../bindings/flint/internal/features/rewind/models'
import * as Chat from '../../../bindings/flint/agentchatapi'
import { errorMessage } from '../../api/backend'
import { messageOfTurn } from '../../lib/agentReducer'
import { redactForAgent } from '../../lib/askAgent'
import { createStore } from '../../lib/store'
import { chatRemoteId, ownImages, useAgentChat, type ChatSession } from '../../store/agentChat'
import { showToast } from '../../store/dialog'
import { fileTabId, useEditor } from '../../store/editor'
import { files, quotedDraft, quoteEarlier } from './rewind'

interface RewindState {
  /** The message the dialog is open for. */
  open: { chat: string; turn: string } | null
}

export const useRewind = createStore<RewindState>(() => ({ open: null }))

export const goBackTo = (chat: string, turn: string): void => useRewind.setState({ open: { chat, turn } })
export const closeRewind = (): void => useRewind.setState({ open: null })

export const hasUnsaved = (path: string): boolean => !!useEditor.getState().tabs.find((t) => t.id === fileTabId(path))?.dirty

/** The chat of the active tab. */
export function activeChat(): ChatSession | undefined {
  const { tabs, activeId } = useEditor.getState()
  const tab = tabs.find((t) => t.id === activeId)
  return tab?.kind === 'chat' ? useAgentChat.getState().sessions[tab.sessionId] : undefined
}

/** The turn of the chat's last message Flint can go back to, unless the agent works. */
export function lastTurn(session: ChatSession | undefined): string | undefined {
  if (!session || session.chat.busy) return undefined
  const item = session.chat.items.findLast((it) => it.type === 'user' && it.turn)
  return item?.type === 'user' ? item.turn : undefined
}

export const loadPreview = (chat: string, turn: string): Promise<Preview> => Rewind.Preview(chatRemoteId(chat), turn)
export const loadDiff = (chat: string, turn: string, path: string) => Rewind.Diff(chatRemoteId(chat), turn, path)

/** Opens the chat as it was before the message, in a tab of its own; the message is its draft. Nothing is sent. */
export async function openEarlier(session: ChatSession, preview: Preview): Promise<void> {
  const { turn, conversation } = preview
  const store = useAgentChat.getState()
  if (conversation === 'exact') {
    await store.adoptCopy(await Rewind.Fork(chatRemoteId(session.id), turn), session.id, turn)
    return
  }
  const before = messageOfTurn(session.chat.items, turn)
  if (!before) throw new Error('the message is no longer in this chat')
  let draft = before.message.text
  const quote = conversation === 'new' ? '' : quoteEarlier(before.earlier)
  if (quote) {
    const safe = await redactForAgent({ prompt: quote, attachments: [] })
    if (!safe) throw new Error('the earlier messages could not be checked for secrets')
    draft = quotedDraft(safe.prompt, draft)
  }
  const info = await Chat.Start(session.agent, session.cwd)
  const { message } = await ownImages(info.id, { message: before.message, earlier: [] })
  store.adopt(info)
  store.setDraft(info.id, draft)
  for (const a of message.attachments) store.attach(info.id, a)
}

export const restoreFiles = (chat: string, turn: string, picks: Pick[]): Promise<Result> => Rewind.Restore(chatRemoteId(chat), turn, picks)

/** Takes the last time back in the chat, in the files nobody changed since. */
export async function undoGoingBack(chat: string, step = ''): Promise<void> {
  try {
    const res = await Rewind.Undo(chatRemoteId(chat), step)
    const left = res.left.length ? `; ${files(res.left.length)} changed since and stayed` : ''
    showToast(`Undone in ${files(res.restored.length)}${left}`)
  } catch (err) {
    showToast(errorMessage(err), 'error')
  }
}
