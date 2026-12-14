import { Button, IconButton, PanelHeader, TreeRow } from '@flint-ide/ui'
import { RefreshCw } from '@flint-ide/ui/icons'
import { useCallback, useEffect, useId, useMemo, useRef, useState, type KeyboardEvent } from 'react'
import * as API from '../../../bindings/flint/internal/features/extensions/api'
import type { Item, View } from '../../../bindings/flint/internal/extensions/host/models'
import { errorMessage } from '../../api/backend'
import { showToast } from '../../store/dialog'
import { openContextMenu } from '../../store/contextMenu'
import { Icon } from '../../components/ui/Icon'
import { isIconName } from '../../components/ui/icons'
import { refreshKey, useExtensions } from './store'
import { useToolbar, ViewBanners, ViewToolbarControls } from './ViewChrome'
import { actionMenu, inlineActions, lazyToLoad, noteSeen, severityOf, treeLines, type Children, type TreeLine } from './viewModel'

const report = (err: unknown) => showToast(errorMessage(err), 'error')

type ItemLine = Extract<TreeLine, { kind: 'item' }>

/**
 * A panel of an extension, drawn by Flint from the data of view/resolve: a
 * tree (children inline or opened lazily) or a list, or a message, with the
 * view's toolbar and banners above it. The extension runs while the panel is
 * on screen, and a view/refresh from it reloads what is shown, keeping what
 * the user opened and the filter's text.
 */
export function ExtensionPanel({ ext, view, title, kind }: { ext: string; view: string; title: string; kind: string }) {
  const token = useExtensions((s) => s.refresh[refreshKey(ext, view)] ?? 0)
  const [root, setRoot] = useState<View | null>(null)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)
  // Open state by node id: the first answer's `expanded`, then the user's choice, for as long as the panel is open.
  const [open, setOpen] = useState<Readonly<Record<string, boolean>>>({})
  const [children, setChildren] = useState<Readonly<Record<string, Children>>>({})
  const [selected, setSelected] = useState<string | null>(null)
  const state = useRef({ open, children })
  state.current = { open, children }
  const tree = kind === 'tree'
  const domId = useId()
  const list = useRef<HTMLDivElement>(null)

  const loadChildren = useCallback(
    (id: string) => {
      setChildren((c) => ({ ...c, [id]: c[id] && 'items' in c[id] ? c[id] : { loading: true } }))
      API.Resolve(ext, view, id).then(
        (v) => {
          const items = v.items ?? []
          setOpen((o) => noteSeen(o, items))
          setChildren((c) => ({ ...c, [id]: { items } }))
        },
        (err: unknown) => setChildren((c) => ({ ...c, [id]: { error: errorMessage(err) } })),
      )
    },
    [ext, view],
  )

  const load = useCallback(() => {
    setLoading(true)
    API.Resolve(ext, view, '')
      .then(
        (v) => {
          setOpen((o) => noteSeen(o, v.items ?? []))
          setRoot(v)
          setError('')
        },
        (err: unknown) => setError(errorMessage(err)),
      )
      .finally(() => setLoading(false))
    // Children loaded before: open ones again, closed ones when they are next opened.
    const { open: o, children: c } = state.current
    setChildren(Object.fromEntries(Object.entries(c).filter(([id]) => o[id])))
    Object.keys(c).filter((id) => o[id]).forEach(loadChildren)
  }, [ext, view, loadChildren])

  useEffect(() => {
    void API.SetVisible(ext, view, true).catch(() => {})
    return () => void API.SetVisible(ext, view, false).catch(() => {})
  }, [ext, view])
  useEffect(load, [load, token])

  const toolbar = useToolbar(root, (control, value) => API.ViewControl(ext, view, '', control, value), load)
  const items = root && root.kind !== 'message' ? root.items : null
  const lines = useMemo(() => (items ? treeLines({ items, tree, open, children, query: toolbar.query }) : []), [items, tree, open, children, toolbar.query])
  const rows = useMemo(() => lines.filter((l): l is ItemLine => l.kind === 'item'), [lines])

  // Open nodes whose children come from the extension, asked once (a node opened by `expanded` too).
  useEffect(() => {
    lazyToLoad(lines, children).forEach(loadChildren)
  }, [lines, children, loadChildren])

  const toggle = (item: Item, to?: boolean) => {
    setOpen((o) => {
      const now = o[item.id] ?? !!item.expanded
      const next = to ?? !now
      return next === now && item.id in o ? o : { ...o, [item.id]: next }
    })
  }

  const activate = (item: Item) => {
    if (item.command) API.Execute(ext, item.command.id, item.command.args ?? null).catch(report)
    else if (tree && item.hasChildren) toggle(item)
  }

  const action = (item: string, id: string) => void API.Action(ext, view, item, id).catch(report)

  const menu = (item: Item, x: number, y: number) => {
    if (!item.actions?.length) return
    openContextMenu(x, y, actionMenu(item.actions, (id) => action(item.id, id)), { onClose: () => list.current?.focus() })
  }

  const at = selected === null ? -1 : rows.findIndex((r) => r.key === selected)
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.target !== e.currentTarget || rows.length === 0) return
    const row = at >= 0 ? rows[at] : null
    const go = (i: number) => {
      e.preventDefault()
      const to = Math.max(0, Math.min(rows.length - 1, i))
      setSelected(rows[to].key)
      document.getElementById(`${domId}-${to}`)?.scrollIntoView({ block: 'nearest' })
    }
    switch (e.key) {
      case 'ArrowDown':
        return go(at + 1)
      case 'ArrowUp':
        return go(at < 0 ? 0 : at - 1)
      case 'Home':
        return go(0)
      case 'End':
        return go(rows.length - 1)
      case 'ArrowRight':
        if (!row || !tree || !row.item.hasChildren) return
        if (!row.open) {
          e.preventDefault()
          return toggle(row.item, true)
        }
        return go(at + 1)
      case 'ArrowLeft': {
        if (!row || !tree) return
        if (row.open) {
          e.preventDefault()
          return toggle(row.item, false)
        }
        const parent = rows.slice(0, at).findLastIndex((r) => r.depth === row.depth - 1)
        return parent >= 0 ? go(parent) : undefined
      }
      case 'Enter':
        if (!row) return
        e.preventDefault()
        return activate(row.item)
    }
    if ((e.key === 'ContextMenu' || (e.key === 'F10' && e.shiftKey)) && row) {
      e.preventDefault()
      const box = document.getElementById(`${domId}-${at}`)?.getBoundingClientRect()
      if (box) menu(row.item, box.left + 24, box.bottom)
    }
  }

  const line = (l: TreeLine) => {
    if (l.kind === 'loading') return <TreeRow key={l.key} depth={l.depth} className="muted" label="Loading…" />
    if (l.kind === 'error') return <TreeRow key={l.key} depth={l.depth} className="error" label={l.text} />
    const { item } = l
    const index = rows.indexOf(l)
    const severity = severityOf(item.severity)
    const buttons = inlineActions(item.actions)
    return (
      <TreeRow
        key={l.key}
        id={`${domId}-${index}`}
        role={tree ? 'treeitem' : 'option'}
        aria-level={tree ? l.depth + 1 : undefined}
        aria-selected={l.key === selected}
        selected={l.key === selected}
        depth={l.depth}
        twisty={l.twisty}
        onTwistyClick={l.twisty === 'open' || l.twisty === 'closed' ? () => toggle(item) : undefined}
        title={item.tooltip || item.label}
        onClick={() => {
          setSelected(l.key)
          activate(item)
        }}
        onContextMenu={(e) => {
          setSelected(l.key)
          if (!item.actions?.length) return
          e.preventDefault()
          menu(item, e.clientX, e.clientY)
        }}
        icon={
          item.icon && isIconName(item.icon) ? (
            <span className={`ext-item-icon${severity ? ` ${severity}` : ''}`}>
              <Icon name={item.icon} size={item.icon === 'dot' ? 10 : 14} />
            </span>
          ) : undefined
        }
        label={item.label}
        hint={item.description}
        badge={item.badge ? <span className={`ext-badge${severity ? ` ${severity}` : ''}`}>{item.badge}</span> : undefined}
        actions={
          buttons.length ? (
            <>
              {buttons.map((a) => (
                <Button key={a.id} variant="ghost" size="sm" className={`ext-inline-action${a.danger ? ' danger' : ''}`} tabIndex={-1} onClick={() => action(item.id, a.id)}>
                  {a.label}
                </Button>
              ))}
            </>
          ) : undefined
        }
      />
    )
  }

  const message = root?.kind === 'message'
  return (
    <div className="panel">
      <PanelHeader
        title={title}
        actions={<IconButton variant="ghost" size="sm" aria-label="Refresh" title="Refresh" disabled={loading} onClick={load}><RefreshCw /></IconButton>}
      />
      {root && !message && !error && (
        <>
          <ViewToolbarControls
            controls={root.toolbar ?? []}
            chosen={toolbar.chosen}
            filter={toolbar.filter}
            onFilter={toolbar.setFilter}
            onValue={toolbar.onValue}
            onButton={(id) => action('', id)}
          />
          <ViewBanners banners={root.banners ?? []} onAction={(id) => action('', id)} />
        </>
      )}
      <div
        className="tree scroll ext-tree"
        ref={list}
        tabIndex={rows.length ? 0 : undefined}
        role={rows.length ? (tree ? 'tree' : 'listbox') : undefined}
        aria-label={rows.length ? title : undefined}
        aria-activedescendant={at >= 0 ? `${domId}-${at}` : undefined}
        onKeyDown={onKeyDown}
      >
        {error ? (
          <div className="placeholder">
            <span className="error">{error}</span>
            <Button variant="ghost" size="sm" onClick={load}>Try again</Button>
          </div>
        ) : !root ? (
          <div className="placeholder muted">{loading ? 'Loading…' : ''}</div>
        ) : message ? (
          <div className="placeholder">
            <span>{root.text}</span>
            {root.actions?.map((a) => (
              <Button key={a.id} variant="ghost" size="sm" onClick={() => action('', a.id)}>
                {a.label}
              </Button>
            ))}
          </div>
        ) : root.items.length === 0 ? (
          <div className="placeholder muted">Nothing here.</div>
        ) : lines.length === 0 ? (
          <div className="placeholder muted">Nothing matches.</div>
        ) : (
          <>
            {lines.map(line)}
            {root.truncated && <div className="placeholder muted">Only the first 5,000 items are shown.</div>}
          </>
        )}
      </div>
    </div>
  )
}
