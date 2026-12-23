import { useEffect, useRef, useState, type RefObject } from 'react'
import type { EditorView } from '@codemirror/view'
import { errorMessage } from '../../api/backend'
import type { BlameCommit } from '../../lib/blame'
import { blameAt, blameShown, openBlameAt, setBlame, setBlameNotes } from '../../lib/blameGutter'
import { originNote, type Origins } from '../../features/agentblame/origin'
import { EVENT_CHANGED, loadOrigins, originMenu } from '../../features/agentblame/store'
import { EventsOn } from '../../wails/runtime'
import { Git } from '../../store/git'
import { onFileChanged } from '../../store/fsEvents'
import { showToast } from '../../store/dialog'
import { openContextMenu } from '../../store/contextMenu'
import { openBlameCommit, setBlameShown, showFileHistory, toggleBlame, useGitHistory } from '../../store/gitHistory'

const NONE: BlameCommit[] = []

/**
 * Feeds the blame column of a file editor: blames the buffer when annotations are
 * toggled on, again when HEAD moves (commit, checkout) or the file changes on disk
 * (save, agent edit), and offers Annotate / Show History on gutter right-click.
 * What Flint knows about the agents behind the commits follows once it is read.
 */
export function useBlame(view: RefObject<EditorView | null>, path: string, ready: boolean, headVersion: number): void {
  const shown = useGitHistory((s) => !!s.blame[path])
  const [changed, setChanged] = useState(0)
  const [commits, setCommits] = useState(NONE) // the ones annotated
  const origins = useRef<Origins | null>(null)

  useEffect(() => (shown ? onFileChanged(path, () => setChanged((n) => n + 1)) : undefined), [path, shown])

  useEffect(() => {
    const v = view.current
    if (!v || !ready) return
    if (!shown) {
      if (blameShown(v.state)) v.dispatch({ effects: setBlame.of(null) })
      setCommits(NONE)
      return
    }
    let cancelled = false
    const doc = v.state.doc
    Git.Blame(path, v.state.sliceDoc())
      .then((b) => {
        if (cancelled || view.current !== v) return
        // Typed meanwhile: line numbers moved, so blame the new text instead.
        if (v.state.doc !== doc) return setChanged((n) => n + 1)
        const open = openBlameCommit.bind(null, b.root, path)
        v.dispatch({ effects: setBlame.of({ commits: b.commits ?? [], ranges: b.ranges ?? [], untracked: b.untracked, open }) })
        setCommits(b.commits ?? [])
      })
      .catch((err) => {
        if (cancelled) return
        showToast(`Annotate: ${errorMessage(err)}`, 'error')
        setBlameShown(path, false)
      })
    return () => {
      cancelled = true
    }
  }, [view, path, ready, shown, headVersion, changed])

  useEffect(() => {
    origins.current = null
    const hashes = commits.flatMap((c) => (c.uncommitted ? [] : [c.hash]))
    if (hashes.length === 0) return
    let cancelled = false
    const load = () =>
      void loadOrigins(path, hashes).then(
        (o) => {
          const v = view.current
          if (cancelled || !v) return
          origins.current = o
          v.dispatch({ effects: setBlameNotes.of((c) => ({ mark: !!o.commits?.[c.hash], text: originNote(c, o) })) })
        },
        () => undefined, // the blame itself stands without it
      )
    load()
    const off = EventsOn(EVENT_CHANGED, load) // recorded a moment after the commit
    return () => {
      cancelled = true
      off()
    }
  }, [view, path, commits])

  useEffect(() => {
    const v = view.current
    if (!v || !ready) return
    const onContextMenu = (e: MouseEvent) => {
      // A gutter that handled the click itself (test markers) prevented the default.
      if (e.defaultPrevented || !(e.target instanceof Element) || !e.target.closest('.cm-gutters')) return
      e.preventDefault()
      const line = v.lineBlockAtHeight(e.clientY - v.documentTop)
      const commit = blameAt(v.state, line.from)
      const origin = commit && origins.current?.commits?.[commit.hash]
      openContextMenu(e.clientX, e.clientY, [
        {
          label: useGitHistory.getState().blame[path] ? 'Close Annotations' : 'Annotate with Git Blame',
          onSelect: () => toggleBlame(path),
        },
        { label: 'Show History', onSelect: () => showFileHistory(path) },
        ...(commit && !commit.uncommitted
          ? [
              { type: 'separator' as const },
              { label: `Show Diff for ${commit.hash.slice(0, 7)}`, hint: commit.summary, onSelect: () => void openBlameAt(v.state, line.from) },
              ...(origin ? originMenu(origin) : []),
            ]
          : []),
      ])
    }
    v.dom.addEventListener('contextmenu', onContextMenu)
    return () => v.dom.removeEventListener('contextmenu', onContextMenu)
  }, [view, path, ready])
}
