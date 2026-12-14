import { Button, IconButton, PanelHeader } from '@flint-ide/ui'
import { RefreshCw } from '@flint-ide/ui/icons'
import { useCallback, useEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react'
import * as API from '../../../bindings/flint/internal/features/extensions/api'
import type { Row, View } from '../../../bindings/flint/internal/extensions/host/models'
import { errorMessage } from '../../api/backend'
import { showToast } from '../../store/dialog'
import { registerSaver, useEditor } from '../../store/editor'
import { modKey } from '../../lib/platform'
import { refreshKey, useExtensions } from './store'
import { useToolbar, ViewBanners, ViewToolbarControls } from './ViewChrome'
import { filterTableRows } from './viewModel'
import { ViewChart } from './ViewChart'
import { ViewForm } from './ViewForm'
import { ViewTable } from './ViewTable'

const report = (err: unknown) => showToast(errorMessage(err), 'error')

interface Props {
  ext: string
  view: string
  title: string
  /** The tab's key; '' for a sidebar panel. */
  tabKey: string
  /** The editor tab's id (title, unsaved dot, Save); '' for a sidebar panel. */
  tabId: string
  /** The tab's saved data, passed to view/resolve. */
  data: unknown
  /** Whether it is on screen (a panel always is while mounted). */
  active: boolean
}

/**
 * A table, form or chart of an extension (docs/design/extensions.md,
 * "Component catalog"), in a sidebar panel or an editor tab: Flint draws it
 * from the data of view/resolve, which Go typed and bounded, with the view's
 * toolbar and banners above it. In a tab, the answer's title becomes the
 * tab's, a form with changed values marks the tab unsaved, and with `save`
 * ⌘S / Ctrl+S submits it. The extension runs while it is on screen, and a
 * view/refresh from it loads it again.
 */
export function DeclarativeView({ ext, view, title, tabKey, tabId, data, active }: Props) {
  const all = useExtensions((s) => s.refresh[refreshKey(ext, view)] ?? 0)
  const one = useExtensions((s) => (tabKey ? (s.refresh[refreshKey(ext, view, tabKey)] ?? 0) : 0))
  const [root, setRoot] = useState<View | null>(null)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)
  // A restored tab resolves when it is first shown, not when the session loads.
  const [shown, setShown] = useState(active)
  useEffect(() => {
    if (active) setShown(true)
  }, [active])
  const dataRef = useRef(data)
  dataRef.current = data
  const latest = useRef(0)

  const load = useCallback(() => {
    const call = ++latest.current
    setLoading(true)
    API.ResolveView(ext, view, tabKey, (dataRef.current ?? null) as never)
      .then(
        (v) => {
          if (call !== latest.current) return // a later load answers
          setRoot(v)
          setError('')
        },
        (err: unknown) => call === latest.current && setError(errorMessage(err)),
      )
      .finally(() => call === latest.current && setLoading(false))
  }, [ext, view, tabKey])

  useEffect(() => {
    if (shown) load()
  }, [shown, load, all, one])

  useEffect(() => {
    if (!shown) return
    void API.SetViewVisible(ext, view, tabKey, active).catch(() => {})
    return () => void API.SetViewVisible(ext, view, tabKey, false).catch(() => {})
  }, [ext, view, tabKey, active, shown])

  const action = (item: string, id: string) => void API.ViewAction(ext, view, tabKey, item, id).catch(report)
  const command = (row: Row) => row.command && void API.Execute(ext, row.command.id, row.command.args ?? null).catch(report)
  const toolbar = useToolbar(root, (control, value) => API.ViewControl(ext, view, tabKey, control, value), load)
  const table = useMemo(() => (root?.kind === 'table' && root.table ? filterTableRows(root.table, toolbar.query) : null), [root, toolbar.query])

  // A tab's title from the answer (a message's too); "" keeps the tab's.
  useEffect(() => {
    if (tabId && root?.title) useEditor.getState().retitleTab(tabId, root.title)
  }, [tabId, root])

  // A form tab: the unsaved dot while a value differs, and ⌘S when the form asks for it.
  const submitRef = useRef<(() => void) | null>(null)
  const isForm = root?.kind === 'form' && !!root.form
  const saves = !!tabId && isForm && !!root?.form?.save
  const onDirty = useCallback((dirty: boolean) => tabId && useEditor.getState().setDirty(tabId, dirty), [tabId])
  useEffect(() => {
    if (tabId && !isForm) useEditor.getState().setDirty(tabId, false)
  }, [tabId, isForm])
  useEffect(() => (saves ? registerSaver(tabId, async () => submitRef.current?.()) : undefined), [saves, tabId])
  const onKeyDown = (e: KeyboardEvent) => {
    if (saves && modKey(e) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 's') {
      e.preventDefault()
      submitRef.current?.()
    }
  }

  const body = error ? (
    <div className="placeholder">
      <span className="error selectable">{error}</span>
      <Button variant="ghost" size="sm" onClick={load}>Try again</Button>
    </div>
  ) : !root ? (
    <div className="placeholder muted">{loading ? 'Loading…' : ''}</div>
  ) : table ? (
    <ViewTable table={table} truncated={!!root.truncated} onCommand={command} onAction={action} empty={toolbar.query !== '' && (root.table?.rows.length ?? 0) > 0 ? 'Nothing matches.' : undefined} />
  ) : root.kind === 'form' && root.form ? (
    <div className="scroll ext-view-scroll">
      <ViewForm
        form={root.form}
        onSubmit={(values) => API.SubmitForm(ext, view, tabKey, values as never)}
        onAccepted={load}
        onDirty={tabId ? onDirty : undefined}
        submitRef={submitRef}
      />
    </div>
  ) : root.kind === 'chart' && root.chart ? (
    <div className="scroll ext-view-scroll">
      <ViewChart chart={root.chart} truncated={!!root.truncated} compact={!tabKey} />
    </div>
  ) : root.kind === 'message' ? (
    <div className="placeholder">
      <span>{root.text}</span>
      {root.actions?.map((a) => (
        <Button key={a.id} variant="ghost" size="sm" onClick={() => action('', a.id)}>
          {a.label}
        </Button>
      ))}
    </div>
  ) : (
    <div className="placeholder muted">This Flint can't draw a “{root.kind}” view.</div>
  )

  return (
    <div className={tabKey ? 'panel ext-view-tab' : 'panel'} onKeyDown={onKeyDown}>
      <PanelHeader
        title={title}
        actions={<IconButton variant="ghost" size="sm" title="Refresh" aria-label={`Refresh ${title}`} disabled={loading} onClick={load}><RefreshCw /></IconButton>}
      />
      {root && root.kind !== 'message' && !error && (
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
      {body}
    </div>
  )
}
