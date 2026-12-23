import { useEditor } from '../store/editor'
import { activeRoot, rootFor } from '../store/activeRoot'
import { chatTabId, useAgentChat } from '../store/agentChat'
import { attachPath } from '../store/chatImages'
import { useAgent } from '../store/agent'
import { showToast } from '../store/dialog'
import type { Attachment } from './agentReducer'
import { appendToDraft, pickChat } from './agentPrompt'
import { engineOf } from './agentDefs'
import { useAgentDefs } from '../store/agentDefs'
import * as Chat from '../../bindings/flint/agentchatapi'
import { ChatContext } from '../../bindings/flint/models'
import { errorMessage } from '../api/backend'
import { fromChatContext, toChatContext } from './agentRedact'

export interface AskAgentOptions {
  /** Message text, added after whatever the user already typed in the draft. */
  prompt: string
  /** Files or line ranges sent along (duplicates of ones already attached are skipped). */
  attachments?: Attachment[]
  /**
   * Send right away (⌥-click) instead of leaving it in the draft for the user to
   * add words. A busy agent keeps it in the draft.
   */
  send?: boolean
  /**
   * Workspace folder the request is about; its chats are preferred. Defaults to the
   * folder of the first attachment, else the active tab's folder.
   */
  root?: string
  /** Only a chat with this agent will do (a prompt limited to one agent); a new one is started if needed. */
  agent?: string
}

/**
 * Hands a problem to the agent chat: the active (or most recently used) chat of the
 * project it is about, or a new one there with the preferred agent. Fills the draft and
 * attachments, then focuses the chat. Returns the chat session id, or null when
 * no chat could be opened.
 */
export async function askAgent({ prompt: raw, attachments: rawAttachments = [], send = false, root, agent }: AskAgentOptions): Promise<string | null> {
  const redacted = await redactForAgent({ prompt: raw, attachments: rawAttachments })
  if (!redacted) return null
  const { prompt, attachments } = redacted
  const id = await targetChat(root ?? (attachments.length ? rootFor(attachments[0].path) : activeRoot()), agent)
  if (!id) return null
  const store = useAgentChat.getState()
  const session = store.sessions[id]
  if (!session) return null
  store.setDraft(id, appendToDraft(session.draft, prompt))
  for (const a of attachments) {
    if (a.text === undefined && !a.startLine) await attachPath(id, a.path) // an image goes as one
    else store.attach(id, a)
  }
  useEditor.getState().setActive(chatTabId(id))
  if (!send) return id
  if (session.chat.busy) showToast(`${session.agent} is still working — your message waits in the draft`)
  else await useAgentChat.getState().send(id)
  return id
}

/**
 * The one redaction step every hand-off passes through (AgentChatAPI.RedactContext
 * over Go's internal/redact). Fails closed: when it fails, nothing goes in the draft.
 */
export async function redactForAgent(ctx: { prompt: string; attachments: Attachment[] }) {
  try {
    const answer = await Chat.RedactContext(ChatContext.createFrom(toChatContext(ctx)))
    const out = fromChatContext(ctx, answer)
    if (out) return out
    showToast('Could not redact the context for the agent: nothing was added to the chat', 'error')
  } catch (err) {
    showToast(`Could not redact the context for the agent: ${errorMessage(err)}`, 'error')
  }
  return null
}

/** The chat askAgent writes to, started with the preferred agent when none fits. */
async function targetChat(root: string, only?: string): Promise<string | null> {
  const chat = useAgentChat.getState()
  const { activeId, backStack } = useEditor.getState()
  // A prompt limited to claude also fits a chat with a defined agent that runs on Claude Code.
  const { defined } = useAgentDefs.getState()
  const sessions = Object.values(chat.sessions).filter((s) => !only || s.agent === only || engineOf(s.agent, defined, s.engine) === only)
  const cwds = Object.fromEntries(sessions.map((s) => [s.id, s.cwd]))
  const found = pickChat({ activeId, backStack, order: chat.order, cwds, root })
  if (found) return found
  if (only && !chat.agents.includes(only)) {
    showToast(`This is for ${only}, which isn't installed`, 'error')
    return null
  }
  const agent = only || useAgent.getState().preferred || chat.agents[0]
  if (!agent) {
    showToast('No agent installed: install claude or codex, or add one in Settings ▸ Agents', 'error')
    return null
  }
  return chat.start(agent, root)
}
