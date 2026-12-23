import { memo, useEffect, useMemo, useState } from 'react'
import { useEditor, viewFor, fileTabId } from '../../store/editor'
import { currentPlace, goToPlace, useTrailPopup } from '../../store/trail'
import { useWorkspace } from '../../store/workspace'
import { displayPath } from '../../lib/workspaceRoots'
import { outlineOf } from '../../lib/outlineField'
import { filterTrail, findPlace, placeName, samePlace, type Place } from '../../lib/trail'
import { useListCursor } from '../../lib/useListCursor'
import { useEventCallback } from '../../lib/useEventCallback'
import { Modal } from '../layout/Modal'
import { PaletteSearch } from '../ui/PaletteSearch'

interface Row {
  key: string
  place: Place
  name: string
  file: string
}

/** Whether the function is gone from a file whose text is at hand; one in a closed file is looked for when chosen. */
function isGone(place: Place): boolean {
  const view = viewFor(fileTabId(place.path))
  const outline = view && outlineOf(view.state)
  return !!outline && outline.size > 0 && outline.complete && findPlace(view.state, outline, place) < 0
}

/**
 * Recent Functions: the functions gone to or worked in, newest first (store/trail.ts).
 * Opened inside one of them, the one before it is selected, so ↵ goes back and forth.
 */
export function TrailModal() {
  const roots = useWorkspace((s) => s.roots)
  // As it was when it opened: choosing a row changes the trail.
  const [trail] = useState(() => useEditor.getState().trail.filter((p) => !isGone(p)))
  const [first] = useState(() => {
    const here = currentPlace()
    return here && trail.length > 1 && samePlace(trail[0], here) ? 1 : 0
  })
  const [query, setQuery] = useState('')
  const { listRef, cursor, setCursor, hover } = useListCursor(first)
  const all = useMemo<Row[]>(
    () => trail.map((place) => ({ key: [place.path, ...place.chain].join('\n'), place, name: placeName(place.chain), file: displayPath(roots, place.path) })),
    [trail, roots],
  )
  const rows = useMemo(() => filterTrail(all, query), [all, query])
  useEffect(() => setCursor(query ? 0 : first), [query, first, setCursor])

  const close = () => useTrailPopup.setState({ open: false })
  const choose = useEventCallback((row: Row | undefined) => {
    if (!row) return
    close()
    goToPlace(row.place)
  })

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === 'ArrowDown' || (e.ctrlKey && e.key === 'n')) setCursor((c) => Math.min(c + 1, rows.length - 1))
    else if (e.key === 'ArrowUp' || (e.ctrlKey && e.key === 'p')) setCursor((c) => Math.max(c - 1, 0))
    else if (e.key === 'Enter') choose(rows[cursor])
    else return
    e.preventDefault()
  }

  return (
    <Modal onClose={close} className="quick-open">
      <PaletteSearch autoFocus placeholder="Recent functions…" value={query} onChange={(e) => setQuery(e.target.value)} onKeyDown={onKeyDown} />
      <div className="quick-list" ref={listRef}>
        {rows.map((row, i) => (
          <TrailRow key={row.key} row={row} index={i} selected={i === cursor} onHover={hover} onPick={choose} />
        ))}
        {rows.length === 0 && <div className="quick-empty muted">{all.length ? 'No functions match' : 'Functions you go to or edit are listed here'}</div>}
      </div>
    </Modal>
  )
}

/** One function; memoized so moving the highlight re-renders only two rows. */
const TrailRow = memo(function TrailRow({ row, index, selected, onHover, onPick }: {
  row: Row
  index: number
  selected: boolean
  onHover: (i: number) => void
  onPick: (row: Row) => void
}) {
  return (
    <div className={`quick-item${selected ? ' selected' : ''}`} onMouseMove={() => onHover(index)} onClick={() => onPick(row)}>
      <span className="file-name">{row.name}</span>
      <span className="muted path-hint">{row.file}</span>
    </div>
  )
})
