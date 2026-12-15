import { Suspense, useRef } from 'react'
import { EditorTabs, IconButton } from '@flint-ide/ui'
import { X } from '@flint-ide/ui/icons'
import { lazyPreload } from '../../lib/lazyPreload'
import { usePersistentNumber } from '../../lib/usePersistentNumber'
import { shownRunKey } from '../../lib/runPanel'
import { closeRunSession, hideRunPanel, showRun, useRun } from '../../store/run'
import { confirmAction } from '../../store/dialog'
import { ErrorBoundary } from '../layout/ErrorBoundary'
import { Splitter } from '../layout/Splitter'
import { TabKindIcon } from '../icons/FileIcon'

// xterm is large: it loads with the first run, not with the app.
const RunView = lazyPreload(() => import('./RunView').then((m) => ({ default: m.RunView })))

const MIN_HEIGHT = 120
/** The editor keeps at least this much of the column. */
const MIN_EDITOR = 160

async function requestClose(key: string): Promise<void> {
  const session = useRun.getState().sessions[key]
  if (session?.running && !(await confirmAction(`${session.title} is still running. Stop it and close the tab?`, 'Stop'))) return
  void closeRunSession(key)
}

/** Output of runs and tests under the editor. Hiding it keeps every session mounted: a console only replays what it missed, not what it showed. */
export function RunPanel() {
  const sessions = useRun((s) => s.sessions)
  const open = useRun((s) => s.panelOpen)
  const wanted = useRun((s) => s.shownKey)
  const [height, setHeight] = usePersistentNumber('flint.runPanelHeight', 280)
  const panel = useRef<HTMLDivElement>(null)
  const keys = Object.keys(sessions)
  if (keys.length === 0) return null
  const shown = shownRunKey(keys, wanted)

  const onResize = (ratio: number) => {
    const total = panel.current?.parentElement?.getBoundingClientRect().height ?? 800
    setHeight(Math.round(Math.min(Math.max(MIN_HEIGHT, total - MIN_EDITOR), Math.max(MIN_HEIGHT, total * (1 - ratio)))))
  }

  return (
    <>
      <Splitter direction="vertical" onResize={onResize} hidden={!open} />
      <div className="run-panel" ref={panel} style={{ height }} hidden={!open} aria-label="Run output">
        <div className="tab-strip">
          <EditorTabs
            tabs={keys.map((k) => ({ id: k, title: sessions[k].title, icon: <TabKindIcon kind="run" busy={sessions[k].running} /> }))}
            active={shown ?? ''}
            onSelect={showRun}
            onClose={(k) => void requestClose(k)}
          />
          <div className="new-tab-wrap">
            <IconButton size="sm" variant="ghost" aria-label="Hide run panel" title="Hide run panel" onClick={hideRunPanel}>
              <X />
            </IconButton>
          </div>
        </div>
        <div className="run-panel-body">
          {keys.map((k) => (
            <div key={k} className="run-panel-session" hidden={!open || k !== shown}>
              <ErrorBoundary label={sessions[k].title}>
                <Suspense fallback={null}>
                  <RunView runKey={k} active={open && k === shown} />
                </Suspense>
              </ErrorBoundary>
            </div>
          ))}
        </div>
      </div>
    </>
  )
}
