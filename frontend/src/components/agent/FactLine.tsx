import type { ReactNode } from 'react'
import { IconButton } from '@flint-ide/ui'
import { Repeat, X, type LucideIcon } from '@flint-ide/ui/icons'
import { STUCK_HINT } from '../../lib/stuck'
import { chatLocalId } from '../../store/agentChat'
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
