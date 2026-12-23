import { useCallback, useEffect, useRef, useState } from 'react'
import { Button, ViewToolbar } from '@flint-ide/ui'
import * as LocalHistory from '../../../bindings/flint/internal/features/localhistory/api'
import type { DeletedFile } from '../../../bindings/flint/internal/features/localhistory/models'
import { errorMessage } from '../../api/backend'
import type { ContributedTab } from '../../lib/features'
import { basename } from '../../lib/paths'
import { EventsOn } from '../../wails/runtime'
import { HistoryList } from './HistoryList'
import { ReadOnlyText } from './ReadOnlyText'
import { restoreDeleted, showLocalHistory } from './store'
import { below, causeLabel, coercePath, timeLabel } from './versions'

/** The deleted files of a folder that local history can bring back; below, the selected one's last text. */
export function DeletedFilesView({ tab, active }: { tab: ContributedTab; active: boolean }) {
  const folder = coercePath(tab.data)
  const [files, setFiles] = useState<DeletedFile[] | null>(null)
  const [chosen, setChosen] = useState('')
  const [text, setText] = useState<{ version: string; text: string } | null>(null)
  const [error, setError] = useState('')
  const loads = useRef(0)

  const load = useCallback(() => {
    const n = ++loads.current
    LocalHistory.Deleted(folder).then(
      (list) => {
        if (n !== loads.current) return
        setFiles(list ?? [])
        setError('')
      },
      (err) => n === loads.current && setError(errorMessage(err)),
    )
  }, [folder])
  useEffect(() => {
    if (!active) return
    load()
    return EventsOn('localhistory:changed', load)
  }, [active, load])

  const index = Math.max(files?.findIndex((f) => f.path === chosen) ?? 0, 0)
  const file = files?.[index]
  useEffect(() => {
    if (!file) return setText(null)
    let cancelled = false
    LocalHistory.Text(file.path, file.version).then(
      (t) => !cancelled && setText({ version: file.version, text: t }),
      (err) => !cancelled && setError(errorMessage(err)),
    )
    return () => {
      cancelled = true
    }
  }, [file?.path, file?.version]) // eslint-disable-line react-hooks/exhaustive-deps

  const restore = (f: DeletedFile) => void restoreDeleted(f.path, f.version).then((ok) => ok && load())
  return (
    <div className="history-view">
      <ViewToolbar aria-label="Deleted files">
        <span className="truncate" title={folder}>Deleted files in {basename(folder)}</span>
        <span className="fui-grow" />
        <Button variant="ghost" size="sm" disabled={!file} onClick={() => file && showLocalHistory(file.path)}>
          Earlier versions
        </Button>
        <Button variant="outline" size="sm" disabled={!file} title="Write the file back" onClick={() => file && restore(file)}>
          Restore
        </Button>
      </ViewToolbar>
      {error && <div className="placeholder error selectable">{error}</div>}
      {files?.length === 0 && <div className="placeholder muted">No deleted files. Flint lists the ones it saw go while the folder was open.</div>}
      {files && files.length > 0 && (
        <HistoryList
          rows={files.map((f) => {
            const { text: by, detail } = causeLabel({ cause: f.cause, deleted: true })
            return { key: f.path, text: below(folder, f.path), detail: '', time: timeLabel(f.time), tip: detail ? `${by}, ${detail}` : by }
          })}
          selected={index}
          focus={active}
          label="Deleted files"
          onSelect={(i) => setChosen(files[i].path)}
          onOpen={(i) => restore(files[i])}
        />
      )}
      {file && text?.version === file.version && (
        <div className="history-diff diff-view">
          <ReadOnlyText text={text.text} path={file.path} />
        </div>
      )}
    </div>
  )
}
