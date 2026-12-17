import { ChevronDown, ChevronRight } from 'lucide-react'
import type { MouseEventHandler } from 'react'
import type { TwistyState } from './treeIndent'

export function TreeTwisty({ state, label, onClick }: { state: TwistyState; label?: string; onClick?: MouseEventHandler<HTMLButtonElement> }) {
  const open = state === 'open'
  const Icon = open ? ChevronDown : ChevronRight
  const icon = state === 'none' ? null : <Icon size={12} aria-hidden />
  if (!onClick || state === 'none') {
    return <span className="fui-twisty" aria-hidden>{icon}</span>
  }
  return (
    <button
      type="button"
      className="fui-twisty"
      aria-expanded={open}
      aria-label={label ?? (open ? 'Collapse' : 'Expand')}
      onClick={(e) => {
        e.stopPropagation()
        onClick(e)
      }}
      onDoubleClick={(e) => e.stopPropagation()}
    >
      {icon}
    </button>
  )
}
