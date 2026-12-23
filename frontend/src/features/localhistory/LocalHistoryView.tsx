import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Button, ViewToolbar } from '@flint-ide/ui'
import * as LocalHistory from '../../../bindings/flint/internal/features/localhistory/api'
import type { FileVersions } from '../../../bindings/flint/internal/features/localhistory/models'
import { errorMessage, Workspace } from '../../api/backend'
import { TextDiff } from '../../components/editor/TextDiff'
import type { ContributedTab } from '../../lib/features'
import { basename } from '../../lib/paths'
import { fileTabId, useEditor, viewFor } from '../../store/editor'
import { useSettings } from '../../store/settings'
import { EventsOn } from '../../wails/runtime'
import { HistoryList } from './HistoryList'
import { ReadOnlyText } from './ReadOnlyText'
import { restoreDeleted, restoreHunk, restoreVersion } from './store'
import { causeLabel, coercePath, firstToShow, timeLabel, versionTooltip, type Version } from './versions'

/** The file as it is: the editor's text when it is open (unsaved edits too), else the one on disk. */
async function currentText(path: string): Promise<string> {
  const view = viewFor(fileTabId(path))
  if (view) return view.state.doc.toString()
  const file = await Workspace.ReadFile(path)
  if (file.binary || file.tooLarge) throw new Error('The file as it is now is not text Flint can compare.')
  return file.content
}

/** The versions Flint kept of a file on top; below, the selected one against the file as it is. */
export function LocalHistoryView({ tab, active }: { tab: ContributedTab; active: boolean }) {
  const path = coercePath(tab.data)
  const enabled = useSettings((s) => s.settings.localHistory.enabled)
  const [history, setHistory] = useState<FileVersions | null>(null)
  const [chosen, setChosen] = useState<string | null>(null) // a version's id; null: the first to show
  const [texts, setTexts] = useState<{ id: string; text: string; current: string | null } | null>(null)
  const [error, setError] = useState('')
  const loads = useRef(0)

  const load = useCallback(() => {
    const n = ++loads.current
    LocalHistory.Versions(path).then(
      (h) => {
        if (n !== loads.current) return
        setHistory(h)
        setError('')
      },
      (err) => n === loads.current && setError(errorMessage(err)),
    )
  }, [path])
  useEffect(() => {
    if (active) load()
  }, [active, load])
  useEffect(() => EventsOn('localhistory:changed', (paths: string[]) => (paths.length === 0 || paths.includes(path)) && load()), [path, load])

  const versions: Version[] = useMemo(() => history?.versions ?? [], [history])
  const found = versions.findIndex((v) => v.id === chosen)
  const index = found >= 0 ? found : firstToShow(versions, !!history?.exists)
  const version = versions[index]

  useEffect(() => {
    // Stay on what is shown when newer versions arrive (a restored block makes one).
    if (version) setChosen(version.id)
    if (!history || !version || version.deleted) return setTexts(null)
    let cancelled = false
    Promise.all([LocalHistory.Text(path, version.id), history.exists ? currentText(path) : null]).then(
      ([text, current]) => {
        if (cancelled) return
        setTexts({ id: version.id, text, current })
        setError('')
      },
      (err) => {
        if (cancelled) return
        setTexts(null)
        setError(errorMessage(err))
      },
    )
    return () => {
      cancelled = true
    }
  }, [path, history, version?.id]) // eslint-disable-line react-hooks/exhaustive-deps

  const name = basename(path)
  const shown = texts && texts.id === version?.id ? texts : null
  const restore = () => {
    if (!shown || !version) return
    if (shown.current === null) void restoreDeleted(path, version.id)
    else void restoreVersion(path, shown.text, timeLabel(version.time))
  }
  return (
    <div className="history-view">
      <ViewToolbar aria-label="Local history">
        <span className="truncate" title={path}>Local history of {name}</span>
        {history && versions.length > 0 && !history.exists && <span className="muted">deleted</span>}
        <span className="fui-grow" />
        {history?.exists && (
          <Button variant="ghost" size="sm" onClick={() => useEditor.getState().openFile(path)}>
            Open file
          </Button>
        )}
        <Button
          variant="outline"
          size="sm"
          disabled={!shown || shown.text.replace(/\r\n?/g, '\n') === shown.current?.replace(/\r\n?/g, '\n')}
          title={shown?.current === null ? 'Write the file back with this text' : 'Replace the text of the file with this version. You can undo it in the editor'}
          onClick={restore}
        >
          Restore
        </Button>
      </ViewToolbar>
      {!enabled && <p className="muted history-note">Local history is switched off, so new changes are not kept (Settings ▸ Local History).</p>}
      {history && versions.length === 0 && (
        <div className="placeholder muted">{enabled ? 'No earlier versions yet. Flint keeps one each time the file changes.' : 'No earlier versions.'}</div>
      )}
      {versions.length > 0 && (
        <HistoryList
          rows={versions.map((v) => ({ key: v.id, ...causeLabel(v), time: timeLabel(v.time), tip: versionTooltip(v, path) }))}
          selected={index}
          focus={active}
          label="Versions"
          onSelect={(i) => setChosen(versions[i].id)}
        />
      )}
      {error && <div className="placeholder error selectable">{error}</div>}
      {version?.deleted && <div className="placeholder muted">The file was deleted here. Select an earlier version to get it back.</div>}
      {shown && (
        <div className="history-diff diff-view">
          {shown.current === null ? (
            <ReadOnlyText text={shown.text} path={path} />
          ) : (
            <TextDiff
              base={shown.text}
              current={shown.current}
              path={path}
              same="This is the text the file has now."
              onRestore={(hunk) => void restoreHunk(path, shown.text, shown.current ?? '', hunk).then(load)}
            />
          )}
        </div>
      )}
    </div>
  )
}
