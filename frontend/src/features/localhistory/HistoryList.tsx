import { useEffect, useRef, type KeyboardEvent } from 'react'

export interface HistoryRow {
  key: string
  text: string
  /** Muted, after the text. */
  detail: string
  time: string
  tip: string
}

interface Props {
  rows: HistoryRow[]
  selected: number
  /** Takes the keyboard (the tab is the visible one). */
  focus: boolean
  label: string
  onSelect: (index: number) => void
  /** Double click or Enter. */
  onOpen?: (index: number) => void
}

/** The list on top of the history tabs: ↑ and ↓ move, the rows look like the git file history's. */
export function HistoryList({ rows, selected, focus, label, onSelect, onOpen }: Props) {
  const list = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (focus) list.current?.focus()
  }, [focus])
  useEffect(() => {
    list.current?.querySelector('.history-row.selected')?.scrollIntoView({ block: 'nearest' })
  }, [selected])
  const onKey = (e: KeyboardEvent) => {
    if (e.key === 'ArrowDown') onSelect(Math.min(selected + 1, rows.length - 1))
    else if (e.key === 'ArrowUp') onSelect(Math.max(selected - 1, 0))
    else if (e.key === 'Enter' && onOpen) onOpen(selected)
    else return
    e.preventDefault()
  }
  return (
    <div className="history-list" ref={list} tabIndex={0} role="listbox" aria-label={label} onKeyDown={onKey}>
      {rows.map((r, i) => (
        <div
          key={r.key}
          role="option"
          aria-selected={i === selected}
          className={`history-row${i === selected ? ' selected' : ''}`}
          title={r.tip}
          onClick={() => onSelect(i)}
          onDoubleClick={() => onOpen?.(i)}
        >
          <span className="history-subject">
            {r.text}
            {r.detail && <span className="muted history-detail">{r.detail}</span>}
          </span>
          <span className="history-date muted">{r.time}</span>
        </div>
      ))}
    </div>
  )
}
