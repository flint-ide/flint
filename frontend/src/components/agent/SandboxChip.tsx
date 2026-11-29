import { Badge } from '@flint-ide/ui'
import { ShieldCheck } from '@flint-ide/ui/icons'
import { chatLocalId, useAgentChat } from '../../store/agentChat'
import { unconfinedChip, unconfinedTitle } from '../../lib/windowsUnconfined'
import { SANDBOX_CHIP, sandboxTitle, type SandboxView } from '../../lib/agentSandbox'

/** "Sandboxed" with what the confined agent may do in its tooltip; nothing for an agent that is not confined. */
export function SandboxChip({ view }: { view?: SandboxView | null }) {
  if (!view) return null
  const title = sandboxTitle(view)
  return (
    <span title={title} aria-label={title}>
      <Badge color="green" badgeStyle="light_border" size="sm">
        <ShieldCheck size={12} aria-hidden /> {SANDBOX_CHIP}
      </Badge>
    </span>
  )
}

/** The chip of the chat with this id, when that chat is open in this window. */
export function ChatSandboxChip({ chatId }: { chatId?: string }) {
  const view = useAgentChat((s) => (chatId ? s.sessions[chatLocalId(chatId)]?.sandbox : undefined))
  return <SandboxChip view={view} />
}

/** "Not sandboxed (Windows)": the chat runs without a sandbox because the user allowed it; the settings not enforced for it are in the tooltip. */
export function UnconfinedChip({ unconfined, notes }: { unconfined?: string; notes?: string[] }) {
  const text = unconfinedChip(unconfined)
  if (!text) return null
  const title = unconfinedTitle(notes ?? [])
  return (
    <span title={title} aria-label={title}>
      <Badge color="orange" badgeStyle="light_border" size="sm">
        {text}
      </Badge>
    </span>
  )
}
