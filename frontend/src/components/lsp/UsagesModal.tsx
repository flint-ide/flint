import { Fragment, memo, useEffect, useMemo } from 'react'
import type { lsp } from '../../wails/models'
import { useLsp } from '../../store/lsp'
import { openPlace } from '../../store/codePeek'
import { useWorkspace } from '../../store/workspace'
import { displayPath } from '../../lib/workspaceRoots'
import { sourceOpener } from '../../lib/debugTargets'
import { countOf, placesOf } from '../../lib/declaration'
import { Modal } from '../layout/Modal'
import { useListCursor } from '../../lib/useListCursor'
import { useEventCallback } from '../../lib/useEventCallback'
import { basename } from '../../lib/paths'

/** The path a remote address names, to show it as the usage's file. */
const remoteAddressPath = (path: string): string | null => {
  const t = sourceOpener(path)
  return t?.kind === 'remote' ? t.address.path : null
}

/** IntelliJ-style "Find Usages" popup: ↑/↓ to move, Enter to jump. */
export function UsagesModal() {
  const usages = useLsp((s) => s.usages)
  const close = useLsp((s) => s.closeUsages)
  const roots = useWorkspace((s) => s.roots)
  const { listRef, cursor, setCursor, hover } = useListCursor()

  useEffect(() => setCursor(0), [usages, setCursor])

  const locations = useMemo(() => (usages ? placesOf(usages) : []), [usages])
  const choose = useEventCallback((i: number) => {
    // A usage on a machine opens as a remote file tab; anything else that is not a local path opens nothing.
    if (locations[i]) openPlace(locations[i])
    close()
  })

  if (!usages) return null
  const { what, symbol } = usages
  // Of an interface: its implementations first, then its usages.
  const implementations = usages.implementations?.length ?? 0
  const others = usages.locations.length
  const counts = [...(implementations ? [countOf('implementations', implementations)] : []), ...(others ? [countOf(what, others)] : [])]
  const heading = (i: number) => (!implementations || !others ? null : i === 0 ? 'Implementations' : i === implementations ? 'Usages' : null)

  return (
    <Modal onClose={close} className="quick-open usages">
      <div
        className="usages-title"
        tabIndex={0}
        autoFocus
        ref={(el) => el?.focus()}
        onKeyDown={(e) => {
          if (e.key === 'ArrowDown') setCursor((c) => Math.min(c + 1, locations.length - 1))
          else if (e.key === 'ArrowUp') setCursor((c) => Math.max(c - 1, 0))
          else if (e.key === 'Enter') choose(cursor)
          else return
          e.preventDefault()
        }}
      >
        {counts.join(' and ')} of <code>{symbol || 'symbol'}</code>
      </div>
      <div className="quick-list" ref={listRef}>
        {locations.map((loc, i) => (
          <Fragment key={`${i}:${loc.path}:${loc.range.start.line}:${loc.range.start.character}`}>
            {heading(i) && <div className="usages-heading">{heading(i)}</div>}
            <UsageRow
              location={loc}
              path={remoteAddressPath(loc.path) ?? displayPath(roots, loc.path)}
              index={i}
              selected={i === cursor}
              onHover={hover}
              onPick={choose}
            />
          </Fragment>
        ))}
      </div>
    </Modal>
  )
}

/** One usage; memoized so moving the highlight re-renders only two rows. */
const UsageRow = memo(function UsageRow({ location, path, index, selected, onHover, onPick }: {
  location: lsp.Location
  path: string
  index: number
  selected: boolean
  onHover: (i: number) => void
  onPick: (i: number) => void
}) {
  return (
    <div className={`quick-item${selected ? ' selected' : ''}`} onMouseMove={() => onHover(index)} onClick={() => onPick(index)}>
      <span className="file-name">{basename(path)}:{location.range.start.line + 1}</span>
      <code className="muted usage-preview">{location.preview}</code>
      <span className="muted path-hint">{path}</span>
    </div>
  )
})
