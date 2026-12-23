import type { ReactNode } from 'react'
import { IconButton } from '@flint-ide/ui'
import { History, Repeat, X, type LucideIcon } from '@flint-ide/ui/icons'
import { sinceHint, sinceLabel, sinceText } from '../../lib/since'
import { STUCK_HINT } from '../../lib/stuck'
import { chatLocalId } from '../../store/agentChat'
import { dropSince, useSince } from '../../store/since'
import { dismissStuck, useStuck } from '../../store/stuck'

/** One quiet line that states a fact about an agent's work: details on hover, closed for good with ×. */
export function FactLine({ icon: Glyph, hint, children, onDismiss }: { icon: LucideIcon; hint: string; children: ReactNode; onDismiss?: () => void }) {
  return (
    <div className="fact-line" role="status" title={hint}>
      <Glyph size={12} aria-hidden />
      <span className="fact-line-text">{children}</span>
      {onDismiss && (
        <IconButton size="sm" variant="ghost" aria-label="Dismiss" title="Dismiss" onClick={onDismiss}>
          <X />
        </IconButton>
      )}
    </div>
  )
}

/** What Flint saw in the chat's running turn that may mean its agent is stuck. */
export function StuckLine({ chatId, agent }: { chatId: string; agent: string }) {
  const stuck = useStuck((s) => s.stuck.find((x) => chatLocalId(x.sessionId) === chatId && s.dismissed[x.sessionId] !== x.since))
  if (!stuck) return null
  return (
    <FactLine icon={Repeat} hint={STUCK_HINT} onDismiss={() => dismissStuck(stuck)}>
      {agent} {stuck.text}
    </FactLine>
  )
}

/** What happened in a chat's or a run's tab while the user looked elsewhere. */
export function SinceLine({ tab }: { tab: string }) {
  const since = useSince((s) => s.since[tab])
  if (!since) return null
  return (
    <FactLine icon={History} hint={sinceHint(since)} onDismiss={() => dropSince(tab)}>
      {sinceLabel(since)}: {sinceText(since)}
    </FactLine>
  )
}
