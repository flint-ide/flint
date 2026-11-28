// The one redaction step of askAgent: everything it is about to put in a chat
// draft goes to Go (AgentChatAPI.RedactContext, over internal/redact) and what
// comes back is used. These helpers turn askAgent's input into that call's
// argument and merge the answer back; they are pure so the rules are tested.

import type { Attachment } from './agentReducer'

/** AgentChatAPI.RedactContext's argument and answer (Go's ChatContext). */
export interface ChatContext {
  prompt: string
  attachments: { path: string; text: string }[]
}

/** A prompt and attachments as askAgent takes them. */
export interface AgentContext {
  prompt: string
  attachments: Attachment[]
}

/** What RedactContext takes: the prompt and each attachment's path and text ("" when it has none). */
export function toChatContext({ prompt, attachments }: AgentContext): ChatContext {
  return { prompt, attachments: attachments.map((a) => ({ path: a.path, text: a.text ?? '' })) }
}

/**
 * The context again with RedactContext's texts. A snippet whose text came back
 * empty (a file that holds credentials) is attached by its path alone. An answer
 * that does not line up with the input (another length or path) is refused:
 * null, and askAgent puts nothing in the draft.
 */
export function fromChatContext(input: AgentContext, answer: ChatContext | null | undefined): AgentContext | null {
  const got = answer?.attachments ?? []
  if (!answer || typeof answer.prompt !== 'string' || got.length !== input.attachments.length) return null
  if (input.attachments.some((a, i) => got[i]?.path !== a.path)) return null
  const attachments = input.attachments.map((a, i): Attachment => {
    if (a.text === undefined) return a
    const text = got[i].text ?? ''
    return text ? { ...a, text } : { path: a.path }
  })
  return { prompt: answer.prompt, attachments }
}
