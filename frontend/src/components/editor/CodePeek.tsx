import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type RefObject } from 'react'
import { createPortal } from 'react-dom'
import { IconButton } from '@flint-ide/ui'
import { ArrowLeft, ExternalLink, X } from '@flint-ide/ui/icons'
import { countColumn, EditorState, StateEffect, StateField } from '@codemirror/state'
import { Decoration, EditorView, keymap } from '@codemirror/view'
import { indentUnit } from '@codemirror/language'
import { effectiveKeys, formatKeys, getCommand, registerCommand } from '../../lib/commands'
import { nextPlace, placeRows, placesOf, type PlaceRow, type Targets } from '../../lib/declaration'
import { baseExtensions } from '../../lib/editorSetup'
import { focusSoon } from '../../lib/focusSoon'
import { languageFor } from '../../lib/language'
import { fromLsp, lspActions, lspExtension } from '../../lib/lsp'
import { secondClient, type ClientLocation } from '../../lib/lspClient'
import { basename } from '../../lib/paths'
import { closeFrame, openFrame } from '../../lib/peekFrame'
import { toAddress } from '../../lib/remoteUri'
import { secondViewOf } from '../../lib/sharedDocument'
import { displayPath } from '../../lib/workspaceRoots'
import { backToStep, closePeek, openPlace, pushPeek, releaseTab, showPlace, tabOfPlace, useCodePeek, type CodePeek as Peek, type PeekStep } from '../../store/codePeek'
import { problemFor, saveTab, setFrontView, useEditor, viewFor, watchViews } from '../../store/editor'
import { useWorkspace } from '../../store/workspace'
import { useEditorContextMenu } from './useEditorContextMenu'

/** Under this width the list is above the code instead of beside it. */
const NARROW = 620
/** The pause in going down the list before a file that is not open is read. */
const BROWSE_MS = 120

/** The peek in its frame under the host's line (store/codePeek.ts). */
export function CodePeek({ peek }: { peek: Peek }) {
  const [frame, setFrame] = useState<HTMLElement | null>(null)
  const { id, host, pos } = peek
  useLayoutEffect(() => {
    const own = () => setFrontView(null)
    host.contentDOM.addEventListener('focus', own)
    setFrame(openFrame(host, pos, () => useCodePeek.getState().peek?.id === id && closePeek()))
    return () => {
      own()
      host.contentDOM.removeEventListener('focus', own)
      closeFrame(host)
    }
  }, [id, host, pos])
  return frame && createPortal(<Panel peek={peek} />, frame)
}

function Panel({ peek }: { peek: Peek }) {
  const { steps } = peek
  const step = steps[steps.length - 1]
  const places = useMemo(() => placesOf(step.targets), [step.targets])
  const place = places[step.index]
  const several = places.length > 1
  const root = useRef<HTMLDivElement>(null)
  const code = useRef<EditorView | null>(null)
  const [narrow, setNarrow] = useState(false)
  const showPath = usePathName()

  useLayoutEffect(() => {
    const el = root.current!
    el.focus({ preventScroll: true }) // from here on nothing is typed into the file behind the peek
    const observer = new ResizeObserver(([e]) => setNarrow(e.contentRect.width < NARROW))
    observer.observe(el)
    return () => observer.disconnect()
  }, [])

  /** The shown place in its tab, at the cursor when it was moved. */
  const openInTab = useCallback((at: ClientLocation) => {
    closePeek()
    openPlace(at)
  }, [])
  const openShown = useCallback(() => {
    const v = code.current
    if (!v || v.state.selection.main.head === fromLsp(v.state.doc, place.range.start)) return openInTab(place)
    const { from, to } = v.state.selection.main
    const line = v.state.doc.lineAt(from)
    const start = { line: line.number - 1, character: from - line.from }
    openInTab({ ...place, range: { start, end: { ...start, character: Math.min(to, line.to) - line.from } } })
  }, [place, openInTab])

  // Back's own shortcut goes back in the peek while the focus is in it.
  const deeper = steps.length > 1
  const back = useCallback(() => backToStep(useCodePeek.getState().peek!.steps.length - 2), [])
  const backKeys = effectiveKeys(getCommand('nav.back') ?? { id: '', title: '', run: back })
  useEffect(() => {
    if (!deeper || !backKeys) return
    return registerCommand({ id: 'peek.back', title: 'Back in Peek', category: 'Navigate', keys: backKeys, when: () => !!root.current?.contains(document.activeElement), run: back })
  }, [deeper, back, backKeys])

  return (
    <div
      ref={root}
      className={`code-peek${narrow ? ' narrow' : ''}`}
      role="dialog"
      aria-label={`Peek: ${stepName(step)}`}
      tabIndex={-1}
      onKeyDown={(e) => {
        // The code's own Esc (completion, find, Vim's insert mode) comes first and prevents the default.
        if (e.key !== 'Escape' || e.defaultPrevented || e.nativeEvent.isComposing) return
        e.preventDefault()
        closePeek()
      }}
    >
      <div className="code-peek-head">
        {deeper && (
          <IconButton variant="ghost" size="sm" onClick={back} aria-label="Back" title={`Back${backKeys ? ` (${formatKeys(backKeys)})` : ''}`}>
            <ArrowLeft />
          </IconButton>
        )}
        <nav aria-label="Path">
          {steps.map((s, i) =>
            i === steps.length - 1 ? (
              <span key={i} aria-current="step">{stepName(s)}</span>
            ) : (
              <span key={i}>
                <button type="button" onClick={() => backToStep(i)}>{stepName(s)}</button> ›{' '}
              </span>
            ),
          )}
        </nav>
        <span className="code-peek-place" title={place.path}>
          {showPath(place.path)}:{place.range.start.line + 1}
        </span>
        <IconButton variant="ghost" size="sm" onClick={openShown} aria-label="Open in a tab" title={`Open in a tab (${formatKeys('Mod+Enter')})`}>
          <ExternalLink />
        </IconButton>
        <IconButton variant="ghost" size="sm" onClick={closePeek} aria-label="Close peek" title="Close (Esc)">
          <X />
        </IconButton>
      </div>
      <div className="code-peek-body">
        {several && <PlaceList key={steps.length} targets={step.targets} index={step.index} showPath={showPath} onOpen={(i) => openInTab(places[i])} />}
        <PeekFile peek={peek} step={step} place={place} takeFocus={!several} code={code} openInTab={openShown} />
      </div>
    </div>
  )
}

/** "Total", "Total usages": a step in the path. */
function stepName({ targets: { what, symbol, locations, implementations } }: PeekStep): string {
  const list = (what === 'usages' || what === 'implementations') && !implementations?.length ? what : ''
  return [symbol, list].filter(Boolean).join(' ') || basename((implementations ?? locations)[0].path)
}

/** Paths as the lists show them: relative to the workspace folder, and on a machine to the remote folder. */
function usePathName(): (path: string) => string {
  const roots = useWorkspace((s) => s.roots)
  return useCallback((path: string) => toAddress(path)?.path ?? displayPath(roots, path), [roots])
}

/** The file of a place: its tab, which is added without being drawn when it isn't open, and a second view of that tab's editor. */
function PeekFile({ peek, step, place, takeFocus, code, openInTab }: {
  peek: Peek
  step: PeekStep
  place: ClientLocation
  takeFocus: boolean
  code: RefObject<EditorView | null>
  openInTab: () => void
}) {
  const wanted = useMemo(() => tabOfPlace(place.path), [place.path])
  const [tab, setTab] = useState(wanted)
  useEffect(() => {
    const open = useEditor.getState().tabs.some((t) => t.id === wanted?.id)
    const timer = setTimeout(() => setTab(wanted), open ? 0 : BROWSE_MS)
    return () => clearTimeout(timer)
  }, [wanted])

  useEffect(() => {
    if (!tab) return
    useEditor.getState().addHidden(tab)
    const has = (tabs: readonly { id: string }[]) => tabs.some((t) => t.id === tab.id)
    const off = useEditor.subscribe((s, prev) => {
      if (s.tabs !== prev.tabs && !has(s.tabs)) closePeek() // closed or renamed under the peek
    })
    return () => {
      off()
      releaseTab(tab.id)
    }
  }, [tab])

  const id = tab?.id ?? ''
  const main = useSyncExternalStore(watchViews, () => viewFor(id))
  const problem = useSyncExternalStore(watchViews, () => problemFor(id))
  const editor = useRef<HTMLDivElement>(null)
  const [view, setView] = useState<EditorView | null>(null)
  const latest = useRef({ openInTab })
  latest.current = { openInTab }

  useEffect(() => {
    if (!main || !tab) return
    let made: EditorView | null = null
    let live = true
    void languageFor(tab.path).then((language) => {
      if (!live || !editor.current) return
      const { state } = main
      const session = lspActions(main)
      const go = (targets: Targets) => made && pushPeek(targets, made.state.selection.main.head)
      made = new EditorView({
        parent: editor.current,
        state: EditorState.create({
          doc: state.doc,
          extensions: [
            keymap.of([
              { key: 'Mod-Enter', run: () => (latest.current.openInTab(), true) },
              { key: 'Mod-s', preventDefault: true, run: () => (void saveTab(tab.id), true) },
            ]),
            baseExtensions(),
            language,
            indentUnit.of(state.facet(indentUnit)),
            EditorState.tabSize.of(state.tabSize),
            state.lineBreak === '\n' ? [] : EditorState.lineSeparator.of(state.lineBreak),
            state.readOnly ? [EditorState.readOnly.of(true), EditorView.editable.of(false)] : [],
            secondViewOf(main),
            session
              ? lspExtension(secondClient(session.client, session.flush, main !== peek.host), {
                  ...session.hooks,
                  goTo: (_loc, targets) => go(targets),
                  showTargets: go,
                  peek: (_view, _pos, targets) => go(targets),
                })
              : [],
            shownPlace,
            scrollAlone,
            EditorView.domEventHandlers({ focus: (_e, v) => (setFrontView({ view: v, tabId: peek.tabId }), false) }),
          ],
        }),
      })
      code.current = made
      setView(made)
    })
    return () => {
      live = false
      code.current = null
      setView(null)
      made?.destroy()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [main, tab])

  const { head } = step
  useEffect(() => {
    if (!view || wanted?.id !== id) return // the place is in another file, which is on its way
    const { doc } = view.state
    const from = fromLsp(doc, place.range.start)
    const to = Math.max(from, fromLsp(doc, place.range.end))
    const at = Math.min(head ?? from, doc.length)
    view.dispatch({
      selection: { anchor: at },
      effects: [markPlace.of({ from, to }), EditorView.scrollIntoView(at, step.targets.what === 'usages' ? { y: 'center' } : { y: 'start', yMargin: 2 * view.defaultLineHeight })],
    })
    if (takeFocus) return focusSoon(() => view.focus())
  }, [view, place, head, id, wanted, step.targets, takeFocus])

  useEditorContextMenu(code, tab?.path ?? '', !!view && tab?.kind === 'file', true)
  return (
    <div className="code-peek-code">
      <div className="code-editor" ref={editor} hidden={!main} />
      {!main && <p className="muted">{problem ?? 'Loading…'}</p>}
    </div>
  )
}

/** Going to a place scrolls the peek only: CodeMirror would centre it in the editor around the peek as well. */
const scrollAlone = EditorView.scrollHandler.of((view, { head }, { y, yMargin }) => {
  if (y === 'nearest') return false
  const box = view.scrollDOM
  const line = view.lineBlockAt(head)
  // Coordinates cannot be read here; the column is near enough to bring a place far to the right into sight.
  const column = countColumn(view.state.sliceDoc(line.from, head), view.state.tabSize)
  const x = view.contentDOM.offsetLeft + column * view.defaultCharacterWidth
  box.scrollTop = line.top - (y === 'center' ? (box.clientHeight - line.height) / 2 : yMargin)
  box.scrollLeft = x > box.clientWidth - 60 ? x - box.clientWidth / 2 : 0
  return true
})

const markPlace = StateEffect.define<{ from: number; to: number }>()
const placeMark = Decoration.mark({ class: 'cm-peek-place' })
/** The name the peek is about, marked instead of selected so that typing replaces nothing. */
const shownPlace = StateField.define({
  create: () => Decoration.none,
  update(value, tr) {
    for (const e of tr.effects) if (e.is(markPlace)) return e.value.to > e.value.from ? Decoration.set(placeMark.range(e.value.from, e.value.to)) : Decoration.none
    return tr.docChanged ? value.map(tr.changes) : value
  },
  provide: (f) => EditorView.decorations.from(f),
})

/** The places when there are several: ↑/↓ shows one, Enter opens it in a tab, Tab goes to the code. */
function PlaceList({ targets, index, showPath, onOpen }: { targets: Targets; index: number; showPath: (path: string) => string; onOpen: (i: number) => void }) {
  const rows = useMemo(() => placeRows(targets), [targets])
  const list = useRef<HTMLDivElement>(null)
  useEffect(() => focusSoon(() => list.current?.focus()), [])
  useEffect(() => {
    list.current?.querySelector('[aria-selected=true]')?.scrollIntoView({ block: 'nearest' })
  }, [index])
  return (
    <div
      ref={list}
      className="code-peek-list"
      role="listbox"
      aria-label="Places"
      tabIndex={0}
      onKeyDown={(e) => {
        if (e.key === 'ArrowDown') showPlace(nextPlace(rows, index, 1))
        else if (e.key === 'ArrowUp') showPlace(nextPlace(rows, index, -1))
        else if (e.key === 'Enter') onOpen(index)
        else return
        e.preventDefault()
      }}
    >
      {rows.map((row) => (
        <Row key={row.key} row={row} path={row.type === 'file' ? showPath(row.path) : ''} selected={row.type === 'place' && row.index === index} onOpen={onOpen} />
      ))}
    </div>
  )
}

const Row = memo(function Row({ row, path, selected, onOpen }: { row: PlaceRow; path: string; selected: boolean; onOpen: (i: number) => void }) {
  if ('label' in row) return <div className="usages-heading">{row.label}</div>
  if (row.type === 'file') {
    const name = basename(path)
    return (
      <div className="code-peek-file" title={path}>
        {name} <span>{path.slice(0, -name.length - 1)}</span>
      </div>
    )
  }
  return (
    <div className={`code-peek-row${selected ? ' selected' : ''}`} role="option" aria-selected={selected} title={row.preview} onClick={() => showPlace(row.index)} onDoubleClick={() => onOpen(row.index)}>
      <span>{row.line}</span>
      <code>{row.preview}</code>
    </div>
  )
})
