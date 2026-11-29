import { useEffect, useRef, useState } from 'react'
import { ViewToolbar } from '@flint-ide/ui'
import { EditorState, type Extension } from '@codemirror/state'
import { EditorView } from '@codemirror/view'
import { Diff, errorMessage, type Hunk } from '../../api/backend'
import type { ContributedTab } from '../../lib/features'
import { languageFor } from '../../lib/language'
import { baseExtensions } from '../../lib/editorSetup'
import { diffSide, expandFold, foldsFor } from '../../lib/diffDecorations'
import { coerceDiff } from './diff'

const COLLAPSE = { margin: 3, minSize: 6 }
const normalize = (t: string) => t.replace(/\r\n?/g, '\n')

/** A read-only side-by-side diff of two texts (the machine's file against a buffer, or HEAD against the work tree). */
export function RemoteDiffView({ tab }: { tab: ContributedTab; active: boolean }) {
  const data = coerceDiff(tab.data)
  const left = useRef<HTMLDivElement>(null)
  const right = useRef<HTMLDivElement>(null)
  const [hunks, setHunks] = useState<Hunk[] | null>(null)
  const [error, setError] = useState('')
  const [language, setLanguage] = useState<Extension>([])
  const base = data ? normalize(data.base) : ''
  const current = data ? normalize(data.current) : ''
  useEffect(() => void (data && languageFor(data.path).then(setLanguage)), [data?.path]) // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    if (!data || data.note) return
    let cancelled = false
    Diff.Compare(base, current).then((h) => !cancelled && setHunks(h ?? []), (err) => !cancelled && setError(errorMessage(err)))
    return () => {
      cancelled = true
    }
  }, [base, current]) // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    if (!left.current || !right.current || !hunks) return
    const folds = foldsFor(hunks, base.split('\n').length, COLLAPSE)
    const views: EditorView[] = []
    const expand = (i: number) => views.forEach((v) => v.dispatch({ effects: expandFold.of(i) }))
    const readOnly = [EditorState.readOnly.of(true), EditorView.editable.of(false)]
    views.push(
      new EditorView({ parent: left.current, doc: base, extensions: [baseExtensions(), language, readOnly, diffSide('a', hunks, folds, expand)] }),
      new EditorView({ parent: right.current, doc: current, extensions: [baseExtensions(), language, readOnly, diffSide('b', hunks, folds, expand)] }),
    )
    return () => views.forEach((v) => v.destroy())
  }, [hunks, language, base, current])
  if (!data) return <p className="muted empty">Nothing to compare.</p>
  return (
    <div className="diff-view">
      <ViewToolbar aria-label="Diff">
        <span className="muted">{data.baseLabel}</span>
        <span className="truncate" title={data.path}>{data.path}</span>
        <span className="muted">{data.label}</span>
      </ViewToolbar>
      {data.note && <div className="placeholder muted">{data.note}</div>}
      {error && <div className="placeholder error selectable">{error}</div>}
      {!data.note && !hunks && !error && <div className="placeholder">Loading…</div>}
      <div className="diff-host" hidden={!hunks || !!data.note}>
        <div className="diff-sides">
          <div className="diff-side" ref={left} />
          <div className="diff-side" ref={right} />
        </div>
      </div>
    </div>
  )
}
