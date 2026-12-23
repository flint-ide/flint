import { memo, useEffect, useMemo, useRef, useState } from 'react'
import { Button, Segment, TreeRow } from '@flint-ide/ui'
import * as LSP from '../../../bindings/flint/lspapi'
import { errorMessage } from '../../api/backend'
import type { lsp } from '../../wails/models'
import { useLsp } from '../../store/lsp'
import { useEditor } from '../../store/editor'
import { useWorkspace } from '../../store/workspace'
import { displayPath } from '../../lib/workspaceRoots'
import { basename } from '../../lib/paths'
import { callRows, callTarget, emptyCallTree, nextCall, parentRow, setLevel, setOpen, type CallRow, type CallTree } from '../../lib/callTree'
import { symbolKindName } from '../../lib/lspText'
import { Modal } from '../layout/Modal'
import { useListCursor } from '../../lib/useListCursor'
import { useEventCallback } from '../../lib/useEventCallback'

type Direction = 'callers' | 'calls'
const DIRECTIONS = [
  { value: 'callers', label: 'Callers' },
  { value: 'calls', label: 'Calls' },
]

/**
 * The call hierarchy of a function (IntelliJ ⌃⌥H), in the look of Find Usages: who
 * calls it, or what it calls. Each level is asked for when its function is opened.
 */
export function CallsModal() {
  const calls = useLsp((s) => s.calls)
  const close = useLsp((s) => s.closeCalls)
  if (!calls) return null
  return (
    <Modal onClose={close} className="quick-open calls">
      <Hierarchy path={calls.path} roots={calls.roots} close={close} />
    </Modal>
  )
}

function Hierarchy({ path, roots, close }: { path: string; roots: lsp.CallItem[]; close: () => void }) {
  const workspaceRoots = useWorkspace((s) => s.roots)
  const openFile = useEditor((s) => s.openFile)
  const [direction, setDirection] = useState<Direction>('callers')
  const [trees, setTrees] = useState<Record<Direction, CallTree>>({ callers: emptyCallTree, calls: emptyCallTree })
  const { listRef, cursor, setCursor, hover } = useListCursor()
  const focused = useRef(false)
  const tree = trees[direction]
  const outgoing = direction === 'calls'
  const rows = useMemo(() => callRows(roots, tree, outgoing ? 'It calls nothing' : 'Nothing calls it'), [roots, tree, outgoing])

  const change = (fn: (t: CallTree) => CallTree) => setTrees((all) => ({ ...all, [direction]: fn(all[direction]) }))

  const expand = useEventCallback((item: lsp.CallItem, open: boolean) => {
    change((t) => setOpen(t, item.id, open))
    const level = tree.levels[item.id]
    if (!open || (level && level.state !== 'failed')) return
    change((t) => setLevel(t, item.id, { state: 'loading', items: [], total: 0 }))
    LSP.Calls(path, item.id, outgoing).then(
      (list) => change((t) => setLevel(t, item.id, { state: 'ready', items: list.items ?? [], total: list.total })),
      (err) => change((t) => setLevel(t, item.id, { state: 'failed', items: [], total: 0, error: errorMessage(err) })),
    )
  })

  // The first level of a direction is what the dialog was opened for.
  useEffect(() => {
    setCursor(0)
    if (roots.length === 1 && !tree.levels[roots[0].id]) expand(roots[0], true)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [direction])

  const choose = useEventCallback((item: lsp.CallItem) => {
    const { path: file, range } = callTarget(item, outgoing)
    const { start, end } = range
    openFile(file, { line: start.line + 1, from: start.character, to: end.line === start.line ? end.character : start.character })
    close()
  })

  const onKeyDown = (e: React.KeyboardEvent) => {
    const row = rows[cursor]
    const call = row?.type === 'call' ? row : null
    if (e.key === 'ArrowDown') setCursor(nextCall(rows, cursor, 1))
    else if (e.key === 'ArrowUp') setCursor(nextCall(rows, cursor, -1))
    else if (e.key === 'ArrowRight' && call) call.twisty === 'closed' ? expand(call.item, true) : call.twisty === 'open' && setCursor(nextCall(rows, cursor, 1))
    else if (e.key === 'ArrowLeft' && call) call.twisty === 'open' ? expand(call.item, false) : setCursor(parentRow(rows, cursor))
    else if (e.key === 'Enter' && call) choose(call.item)
    else return
    e.preventDefault()
  }

  return (
    <>
      <div className="usages-title calls-title">
        <span className="calls-name">
          {outgoing ? 'Calls of' : 'Callers of'} <code>{roots[0].name}</code>
        </span>
        <Segment
          size="xs"
          shape="rounded"
          aria-label="Direction"
          options={DIRECTIONS}
          value={direction}
          onValueChange={(d) => {
            setDirection(d as Direction)
            listRef.current?.focus()
          }}
        />
        <Button variant="ghost" size="sm" onClick={() => useLsp.getState().showCallPath(roots[0])}>
          Find path…
        </Button>
      </div>
      <div
        className="quick-list"
        role="tree"
        aria-label="Call hierarchy"
        tabIndex={0}
        ref={(el) => {
          listRef.current = el
          if (el && !focused.current) {
            focused.current = true
            el.focus()
          }
        }}
        onKeyDown={onKeyDown}
      >
        {rows.map((row, i) => (
          <Row
            key={row.key}
            row={row}
            index={i}
            place={row.type === 'call' ? displayPath(workspaceRoots, callTarget(row.item, outgoing).path) : ''}
            outgoing={outgoing}
            selected={i === cursor}
            onHover={hover}
            onExpand={expand}
            onPick={choose}
          />
        ))}
      </div>
    </>
  )
}

/** One function; memoized so moving the highlight re-renders only two rows. */
const Row = memo(function Row({ row, index, place, outgoing, selected, onHover, onExpand, onPick }: {
  row: CallRow
  index: number
  place: string
  outgoing: boolean
  selected: boolean
  onHover: (i: number) => void
  onExpand: (item: lsp.CallItem, open: boolean) => void
  onPick: (item: lsp.CallItem) => void
}) {
  if (row.type === 'note') return <TreeRow className="calls-note" depth={row.depth} twisty="none" label={row.text} />
  const { item, depth, twisty } = row
  const sites = item.sites ?? []
  const file = basename(place)
  return (
    <TreeRow
      className={selected ? 'selected' : undefined}
      role="treeitem"
      aria-level={depth + 1}
      aria-selected={selected}
      current={selected}
      depth={depth}
      twisty={twisty}
      onTwistyClick={() => onExpand(item, twisty === 'closed')}
      label={item.name}
      hint={<code>{sites[0]?.preview}</code>}
      badge={
        <span className="muted">
          {sites.length > 1 && `${sites.length} calls · `}
          {file}:{callTarget(item, outgoing).range.start.line + 1}
        </span>
      }
      title={[`${symbolKindName(item.kind)} ${item.name}`, item.detail, place, ...sites.slice(0, 10).map((s) => `${s.range.start.line + 1}: ${s.preview}`)].filter(Boolean).join('\n')}
      onMouseMove={() => onHover(index)}
      onClick={() => onPick(item)}
    />
  )
})
