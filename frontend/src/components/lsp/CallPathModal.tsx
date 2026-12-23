import { memo, useEffect, useMemo, useRef, useState } from 'react'
import { Button, Segment, TreeRow } from '@flint-ide/ui'
import * as LSP from '../../../bindings/flint/lspapi'
import { CodePosition } from '../../../bindings/flint/models'
import { errorMessage } from '../../api/backend'
import { EventsOn } from '../../wails/runtime'
import type { codenav, lsp } from '../../wails/models'
import { useLsp } from '../../store/lsp'
import { useEditor } from '../../store/editor'
import { useWorkspace } from '../../store/workspace'
import { displayPath, rootOf } from '../../lib/workspaceRoots'
import { basename } from '../../lib/paths'
import { askAgent } from '../../lib/askAgent'
import { callPathPrompt, canBeCalled, nextStep, pathRows, type PathRow } from '../../lib/callPath'
import { symbolKindName } from '../../lib/lspText'
import { Modal } from '../layout/Modal'
import { PaletteSearch } from '../ui/PaletteSearch'
import { useListCursor } from '../../lib/useListCursor'
import { useEventCallback } from '../../lib/useEventCallback'

const QUERY_DELAY_MS = 150

type Direction = 'to' | 'from'
const DIRECTIONS = [
  { value: 'to', label: 'reaches…' },
  { value: 'from', label: 'is reached from…' },
]

/** A search for a path: running, or how it ended. */
type Search = { state: 'running'; id: string; functions: number } | { state: 'done'; path: codenav.Path } | { state: 'failed'; error: string }

/**
 * How one function reaches another through calls: starts at the function at the
 * cursor (or of an open call hierarchy); the other end is picked by a symbol
 * search. The chains look like the call hierarchy and each row goes to its call.
 */
export function CallPathModal() {
  const callPath = useLsp((s) => s.callPath)
  const close = useLsp((s) => s.closeCallPath)
  if (!callPath) return null
  return (
    <Modal onClose={close} className="quick-open calls call-path">
      <Finder start={callPath.start} close={close} />
    </Modal>
  )
}

const cleanName = (name: string) => name.replace(/\(\)$/, '')

let searches = 0

function Finder({ start, close }: { start: lsp.CallItem; close: () => void }) {
  const roots = useWorkspace((s) => s.roots)
  const openFile = useEditor((s) => s.openFile)
  const [direction, setDirection] = useState<Direction>('to')
  const [query, setQuery] = useState('')
  const [symbols, setSymbols] = useState<lsp.WorkspaceSymbol[]>([])
  const [note, setNote] = useState('')
  const [other, setOther] = useState<lsp.WorkspaceSymbol | null>(null)
  const [search, setSearch] = useState<Search | null>(null)
  const { listRef, cursor, setCursor, hover } = useListCursor()
  const input = useRef<HTMLInputElement>(null)
  const root = rootOf(roots, start.definition.path)

  // The other end: asked after a typing pause; a late answer to an older query is dropped.
  useEffect(() => {
    if (other || !query.trim()) {
      setSymbols([])
      setNote('')
      return
    }
    let current = true
    const timer = setTimeout(() => {
      setNote('Searching…')
      LSP.WorkspaceSymbols(query).then(
        (list) => {
          if (!current) return
          const found = (list ?? []).filter((s) => canBeCalled(s) && rootOf(roots, s.path) === root)
          setSymbols(found)
          setNote(found.length ? '' : 'No functions match')
        },
        (err) => current && (setSymbols([]), setNote(errorMessage(err))),
      )
    }, QUERY_DELAY_MS)
    return () => {
      current = false
      clearTimeout(timer)
    }
  }, [query, other, root, roots])

  // The path between the two, again when the direction turns around.
  useEffect(() => {
    if (!other) {
      setSearch(null)
      return
    }
    const id = String(++searches)
    let current = true
    setSearch({ state: 'running', id, functions: 0 })
    const off = EventsOn('lsp:callPath', (p: { id: string; functions: number }) => {
      if (p.id === id) setSearch((s) => (s?.state === 'running' && s.id === id ? { ...s, functions: Math.max(s.functions, p.functions) } : s))
    })
    const here = new CodePosition({ path: start.definition.path, line: start.definition.range.start.line, character: start.definition.range.start.character })
    const there = new CodePosition({ path: other.path, line: other.range.start.line, character: other.range.start.character, name: cleanName(other.name) })
    const ended = (s: Search) => {
      if (!current) return
      setSearch(s)
      setCursor(0)
    }
    LSP.FindCallPath(id, direction === 'to' ? here : there, direction === 'to' ? there : here).then(
      (path) => ended({ state: 'done', path }),
      (err) => ended({ state: 'failed', error: errorMessage(err) }),
    )
    return () => {
      current = false
      off()
      void LSP.CancelCallPath(id)
    }
  }, [other, direction, start, setCursor])

  const path = search?.state === 'done' ? search.path : null
  const rows = useMemo(() => (path ? pathRows(path) : []), [path])

  useEffect(() => setCursor(rows[0]?.type === 'note' ? nextStep(rows, 0, 1) : 0), [rows, symbols, setCursor])

  const pick = useEventCallback((s: lsp.WorkspaceSymbol | undefined) => {
    if (!s) return
    setQuery(cleanName(s.name))
    setOther(s)
  })

  const open = useEventCallback((row: PathRow | undefined) => {
    if (row?.type !== 'step') return
    const { start: from, end } = row.target.range
    openFile(row.target.path, { line: from.line + 1, from: from.character, to: end.line === from.line ? end.character : from.character })
    close()
  })

  const explain = () => {
    if (!path) return
    close()
    void askAgent({ ...callPathPrompt(path), root: root ?? undefined })
  }

  const onKeyDown = (e: React.KeyboardEvent) => {
    const move = (by: 1 | -1) => setCursor((c) => (other ? nextStep(rows, c, by) : Math.max(0, Math.min(c + by, symbols.length - 1))))
    if (e.key === 'ArrowDown') move(1)
    else if (e.key === 'ArrowUp') move(-1)
    else if (e.key === 'Enter') other ? open(rows[cursor]) : pick(symbols[cursor])
    else return
    e.preventDefault()
  }

  const footer = path && [...path.notes, path.chains.length ? '' : `${path.functions} functions looked at.`].filter(Boolean).join(' ')
  return (
    <>
      <div className="usages-title calls-title">
        <span className="calls-name">
          How <code>{cleanName(start.name)}</code>
        </span>
        <Segment
          size="xs"
          shape="rounded"
          aria-label="Direction"
          options={DIRECTIONS}
          value={direction}
          onValueChange={(d) => {
            setDirection(d as Direction)
            input.current?.focus()
          }}
        />
      </div>
      <PaletteSearch
        ref={input}
        autoFocus
        placeholder="Which function?"
        value={query}
        onChange={(e) => {
          setQuery(e.target.value)
          setOther(null)
        }}
        onKeyDown={onKeyDown}
      />
      <div className="quick-list" ref={listRef} role={other ? 'tree' : 'listbox'} aria-label={other ? 'Call path' : 'Functions'}>
        {!other && symbols.map((s, i) => <SymbolRow key={`${s.path}:${s.range.start.line}:${i}`} symbol={s} place={[s.container, displayPath(roots, s.path)].filter(Boolean).join(' · ')} index={i} selected={i === cursor} onHover={hover} onPick={pick} />)}
        {!other && !symbols.length && note && <div className="quick-empty muted">{note}</div>}
        {search?.state === 'running' && (
          <div className="quick-empty muted call-path-progress">
            <span>Searching… {search.functions > 0 && `${search.functions} functions looked at`}</span>
            <Button variant="ghost" size="sm" onClick={() => setOther(null)}>
              Cancel
            </Button>
          </div>
        )}
        {search?.state === 'failed' && <div className="quick-empty muted">{search.error}</div>}
        {rows.map((row, i) => (
          <StepRow key={row.key} row={row} index={i} selected={i === cursor} onHover={hover} onPick={open} />
        ))}
      </div>
      {path && (
        <div className="call-path-foot">
          <span className="muted">{footer}</span>
          <Button variant="ghost" size="sm" title="Put the question with this code in the chat draft" onClick={explain}>
            ✦ Explain with agent
          </Button>
        </div>
      )}
    </>
  )
}

/** One function to pick; memoized so moving the highlight re-renders only two rows. */
const SymbolRow = memo(function SymbolRow({ symbol, place, index, selected, onHover, onPick }: {
  symbol: lsp.WorkspaceSymbol
  place: string
  index: number
  selected: boolean
  onHover: (i: number) => void
  onPick: (s: lsp.WorkspaceSymbol) => void
}) {
  return (
    <div className={`quick-item${selected ? ' selected' : ''}`} role="option" aria-selected={selected} onMouseMove={() => onHover(index)} onClick={() => onPick(symbol)}>
      <span className="symbol-kind muted">{symbolKindName(symbol.kind)}</span>
      <span className="file-name">{cleanName(symbol.name)}</span>
      <span className="muted path-hint">{place}</span>
    </div>
  )
})

const StepRow = memo(function StepRow({ row, index, selected, onHover, onPick }: {
  row: PathRow
  index: number
  selected: boolean
  onHover: (i: number) => void
  onPick: (row: PathRow) => void
}) {
  if (row.type === 'note') return <TreeRow className="calls-note" depth={row.depth} label={row.text} />
  return (
    <TreeRow
      className={selected ? 'selected' : undefined}
      role="treeitem"
      aria-level={row.depth + 1}
      aria-selected={selected}
      current={selected}
      depth={row.depth}
      label={row.name}
      hint={
        <>
          {row.how && `${row.how} `}
          <code>{row.target.preview}</code>
        </>
      }
      badge={
        <span className="muted">
          {basename(row.target.path)}:{row.target.range.start.line + 1}
        </span>
      }
      title={row.title}
      onMouseMove={() => onHover(index)}
      onClick={() => onPick(row)}
    />
  )
})
