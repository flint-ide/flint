import { useRef } from 'react'
import { StatusItem } from '@flint-ide/ui'
import { Container } from '@flint-ide/ui/icons'
import type { DropdownItem } from '../../components/ui/Dropdown'
import { openContextMenu } from '../../store/contextMenu'
import { menu, statusLine, type Status } from './model'
import { perform, refresh, useDevContainers } from './store'

/** The status bar's dev container of the active tab's folder: an offer, what it does, or its name. A click opens the menu. */
export function DevContainerStatusItem() {
  const root = useDevContainers((s) => s.root)
  const st = useDevContainers((s) => (s.root ? s.statuses[s.root] : undefined))
  const label = useRef<HTMLSpanElement>(null)
  const line = statusLine(st)
  if (!root || !st || !line) return null
  const open = async () => {
    const box = label.current?.closest('button')?.getBoundingClientRect()
    if (!box) return
    // A container stopped outside Flint is noticed here.
    const now = st.state === 'running' ? ((await refresh(root, true)) ?? st) : st
    openContextMenu(box.left, box.top, items(root, now))
  }
  return (
    <StatusItem className={line.tone === 'error' ? 'status-error' : undefined} tip={line.tip} onClick={() => void open()}>
      <Container aria-hidden />
      <span className="devcontainer-status truncate" ref={label}>{line.label}</span>
    </StatusItem>
  )
}

function items(root: string, st: Status): DropdownItem[] {
  return menu(st).flatMap((group, i): DropdownItem[] => [
    ...(i > 0 ? [{ type: 'separator' as const }] : []),
    ...group.map(({ action, ...entry }) => ({ ...entry, onSelect: () => void perform(root, action) })),
  ])
}
