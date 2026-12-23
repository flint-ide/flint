import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { EditorState, RangeSet, type Extension } from '@codemirror/state'
import { EditorView, GutterMarker, gutter } from '@codemirror/view'
import { Diff, errorMessage, type Hunk } from '../../api/backend'
import { languageFor } from '../../lib/language'
import { baseExtensions } from '../../lib/editorSetup'
import { diffSide, expandFold, foldsFor } from '../../lib/diffDecorations'

const COLLAPSE = { margin: 3, minSize: 6 }
const normalize = (t: string) => t.replace(/\r\n?/g, '\n')
const readOnly = [EditorState.readOnly.of(true), EditorView.editable.of(false)]

interface Props {
  /** The two texts; line ends are not compared. */
  base: string
  current: string
  /** Chooses the language. */
  path: string
  /** Offers an arrow next to each change that puts the left side's lines back. */
  onRestore?: (hunk: Hunk) => void
  /** Shown instead when the texts are the same. */
  same?: string
}

/** A read-only side-by-side diff of two texts. */
export function TextDiff({ base: rawBase, current: rawCurrent, path, onRestore, same }: Props) {
  const host = useRef<HTMLDivElement>(null)
  const left = useRef<HTMLDivElement>(null)
  const right = useRef<HTMLDivElement>(null)
  const [diff, setDiff] = useState<{ base: string; current: string; hunks: Hunk[] } | null>(null)
  const [error, setError] = useState('')
  const [language, setLanguage] = useState<Extension>([])
  const restore = useRef(onRestore)
  useLayoutEffect(() => {
    restore.current = onRestore
  })
  const canRestore = !!onRestore
  const base = normalize(rawBase)
  const current = normalize(rawCurrent)
  useEffect(() => void languageFor(path).then(setLanguage), [path])
  useEffect(() => {
    let cancelled = false
    Diff.Compare(base, current).then(
      (hunks) => {
        if (cancelled) return
        setDiff({ base, current, hunks: hunks ?? [] })
        setError('')
      },
      (err) => !cancelled && setError(errorMessage(err)),
    )
    return () => {
      cancelled = true
    }
  }, [base, current])
  useEffect(() => {
    if (!left.current || !right.current || !diff) return
    const { hunks } = diff
    const scrolled = host.current?.scrollTop ?? 0
    const folds = foldsFor(hunks, diff.base.split('\n').length, COLLAPSE)
    const views: EditorView[] = []
    const expand = (i: number) => views.forEach((v) => v.dispatch({ effects: expandFold.of(i) }))
    const arrows = canRestore ? restoreGutter(hunks, (h) => restore.current?.(h)) : []
    views.push(
      new EditorView({ parent: left.current, doc: diff.base, extensions: [baseExtensions(), language, readOnly, diffSide('a', hunks, folds, expand)] }),
      new EditorView({ parent: right.current, doc: diff.current, extensions: [arrows, baseExtensions(), language, readOnly, diffSide('b', hunks, folds, expand)] }),
    )
    if (host.current) host.current.scrollTop = scrolled // one block was put back: stay where the next one is
    return () => views.forEach((v) => v.destroy())
  }, [diff, language, canRestore])
  const identical = !!diff && diff.hunks.length === 0 && !!same
  return (
    <>
      {error && <div className="placeholder error selectable">{error}</div>}
      {!diff && !error && <div className="placeholder">Loading…</div>}
      {identical && <div className="placeholder muted">{same}</div>}
      <div className="diff-host" ref={host} hidden={!diff || identical}>
        <div className="diff-sides">
          <div className="diff-side" ref={left} />
          <div className="diff-side" ref={right} />
        </div>
      </div>
    </>
  )
}

class RestoreMarker extends GutterMarker {
  constructor(
    readonly hunk: Hunk,
    readonly run: (h: Hunk) => void,
  ) {
    super()
  }
  toDOM() {
    const el = document.createElement('button')
    el.type = 'button'
    el.className = 'cm-diff-restore-arrow'
    el.textContent = '→'
    el.title = 'Put these lines back into the file'
    el.setAttribute('aria-label', el.title)
    el.addEventListener('click', () => this.run(this.hunk))
    return el
  }
}

/** One arrow per change, at its first line on the right side (the line above the gap when lines are only missing there). */
function restoreGutter(hunks: Hunk[], run: (h: Hunk) => void): Extension {
  return gutter({
    class: 'cm-diff-restore',
    markers: (view) => {
      const doc = view.state.doc
      return RangeSet.of(
        hunks.map((h) => {
          const line = h.fromB < h.toB ? h.fromB + 1 : Math.max(h.fromB, 1)
          return new RestoreMarker(h, run).range(doc.line(Math.min(line, doc.lines)).from)
        }),
        true,
      )
    },
  })
}
