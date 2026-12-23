import { Fragment, useEffect, useState, useSyncExternalStore, type KeyboardEvent } from 'react'
import { Workspace } from '../../api/backend'
import { useEditor } from '../../store/editor'
import { useSettings } from '../../store/settings'
import { jumpTo } from '../../store/trail'
import { crumbSiblings, crumbsAt, fullName } from '../../lib/outline'
import { outlineOf } from '../../lib/outlineField'
import { symbolKindName } from '../../lib/lspText'
import { basename, dirname } from '../../lib/paths'
import type { CrumbTracker } from '../../lib/crumbTracker'
import { Dropdown, type DropdownItem } from '../ui/Dropdown'

interface Props {
  tracker: CrumbTracker
  /** The file's path; without `siblings` only its name is shown. */
  path: string
  siblings?: boolean
}

/**
 * The line above a file: its name and the type and function the cursor is in
 * (Settings ▸ Editor). Each part opens the list of what is next to it. ←/→ move
 * between the parts, Escape goes back to the text.
 */
export function Breadcrumbs(props: Props) {
  const on = useSettings((s) => s.settings.editor.breadcrumbs)
  return on ? <Bar {...props} /> : null
}

function Bar({ tracker, path, siblings }: Props) {
  const crumbs = useSyncExternalStore(tracker.subscribe, tracker.crumbs)

  const onKeyDown = (e: KeyboardEvent) => {
    const step = e.key === 'ArrowLeft' ? -1 : e.key === 'ArrowRight' ? 1 : 0
    const parts = [...e.currentTarget.querySelectorAll<HTMLElement>('button.crumb')]
    const at = parts.indexOf(e.target as HTMLElement)
    if (at < 0) return // a key pressed in an open list, which is drawn elsewhere on the page
    if (step) parts[at + step]?.focus()
    else if (e.key === 'Escape') tracker.view()?.focus()
    else return
    e.preventDefault()
  }

  return (
    <nav className="breadcrumbs" aria-label="Breadcrumbs" onKeyDown={onKeyDown}>
      {siblings ? <FileCrumb path={path} /> : <span className="crumb crumb-file">{basename(path)}</span>}
      {crumbs.map((c, i) => (
        <Fragment key={i}>
          <span className="crumb-separator" aria-hidden>
            ›
          </span>
          <Dropdown
            searchable
            minWidth={240}
            placeholder="Go to…"
            items={() => symbolItems(tracker, i)}
            trigger={(p) => (
              <button {...p} type="button" className="crumb" title={c.label}>
                {c.label}
              </button>
            )}
          />
        </Fragment>
      ))}
    </nav>
  )
}

/** What is next to breadcrumb i, as the file is now; the kind is said only where the list mixes several. */
function symbolItems(tracker: CrumbTracker, i: number): DropdownItem[] {
  const view = tracker.view()
  if (!view) return []
  const outline = outlineOf(view.state)
  const crumb = crumbsAt(outline, view.state.selection.main.head)[i]
  if (!crumb) return []
  const found = crumbSiblings(outline, crumb)
  const top = crumb.index < 0 || (outline.at(crumb.index).parent < 0 && !outline.at(crumb.index).owner)
  const kinds = new Set(found.map((x) => outline.at(x).kind))
  return found.map((x) => {
    const item = outline.at(x)
    return {
      key: String(x),
      label: top ? fullName(item) : item.name,
      hint: kinds.size > 1 ? symbolKindName(item.kind) : undefined,
      checked: x === crumb.index,
      onSelect: () => jumpTo(view, outlineOf(view.state).at(x).nameFrom),
    }
  })
}

/** The file's name; its list holds the other files of the folder. */
function FileCrumb({ path }: { path: string }) {
  const [files, setFiles] = useState<string[] | null>(null)
  useEffect(() => setFiles(null), [path])
  const load = () =>
    void Workspace.ListDir(dirname(path)).then(
      (entries) => setFiles((entries ?? []).filter((e) => !e.isDir).map((e) => e.path)),
      () => setFiles([]),
    )
  return (
    <Dropdown
      searchable
      minWidth={240}
      placeholder="Go to file in this folder…"
      emptyText={files ? 'No files' : 'Loading…'}
      onOpen={load}
      items={() => (files ?? []).map((f) => ({ key: f, label: basename(f), checked: f === path, onSelect: () => useEditor.getState().openFile(f) }))}
      trigger={(p) => (
        <button {...p} type="button" className="crumb crumb-file" title={basename(path)}>
          {basename(path)}
        </button>
      )}
    />
  )
}
