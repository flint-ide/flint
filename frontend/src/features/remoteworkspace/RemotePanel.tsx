import { useEffect, useMemo, useState } from 'react'
import { Button, Checkbox, Input, PanelHeader } from '@flint-ide/ui'
import { useEditor } from '../../store/editor'
import { addressName, checkRemotePath } from '../../lib/remoteUri'
import { showToast } from '../../store/dialog'
import { actionsEnabled } from '../../lib/remoteWorkspace'
import {
  commitState, groupByFile, groupChanges, searchNote, toggleGroup, toggleIncluded, trustLine, visibleRows, formatSize,
  type GitFile,
} from '../../lib/remoteFiles'
import { RemoteWorkspaceAPI, connectMachine, machineName, useRemote } from './store'
import { openRemoteDiff } from './diff'
import { RunSection } from './RemoteRun'
import {
  cancelSearch, commit, loadDir, openTargets, readChanges, refreshAll, refreshServes, refreshTree, runSearch, sameTarget, selectTarget, setIncluded,
  setMessage, targetKey, toggleDir, useRemoteFiles, type Target,
} from './filesStore'

// The Remote panel (docs/design/remote-workspaces-files.md): the files, search and changes of the folder of
// the active remote tab. Names, lines and messages are React text; a click opens a remote file
// tab or a read-only diff, never anything on this computer.

export function RemotePanel() {
  const tabs = useEditor((s) => s.tabs)
  const current = useRemoteFiles((s) => s.current)
  const targets = useMemo(() => openTargets(tabs), [tabs])
  const target = current && targets.some((t) => sameTarget(t, current)) ? current : (targets[0] ?? null)
  if (!target) return <div className="remote-panel"><p className="muted empty">Open a remote workspace to see its files.</p></div>
  return <Workspace key={targetKey(target)} target={target} targets={targets} />
}

function Workspace({ target, targets }: { target: Target; targets: Target[] }) {
  const status = useRemote((s) => s.statuses[target.machine])
  const folders = useRemote((s) => s.folders[target.machine])
  const serves = useRemoteFiles((s) => s.serves[target.machine])
  const connected = actionsEnabled(status)
  const name = machineName(target.machine)
  const trusted = folders?.find((f) => f.path === target.folder)?.trusted ?? false

  // Read when shown, when the link comes up and when the window regains focus.
  useEffect(() => {
    if (!connected) return
    refreshAll(target)
    const onFocus = () => {
      void refreshTree(target)
      void readChanges(target)
    }
    window.addEventListener('focus', onFocus)
    return () => window.removeEventListener('focus', onFocus)
  }, [connected, target.machine, target.folder]) // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => void refreshServes(target.machine), [target.machine, connected])

  return (
    <div className="remote-panel">
      <PanelHeader title="Remote" />
      <div className="remote-head">
        {targets.length > 1 ? (
          <select
            aria-label="Remote workspace"
            value={targetKey(target)}
            onChange={(e) => {
              const t = targets.find((x) => targetKey(x) === e.target.value)
              if (t) selectTarget(t)
            }}
          >
            {targets.map((t) => (
              <option key={targetKey(t)} value={targetKey(t)}>{machineName(t.machine)} ▸ {addressName({ ...t, path: '' })}</option>
            ))}
          </select>
        ) : (
          <strong className="truncate" title={`${name} ▸ ${target.folder}`}>{name} ▸ {addressName({ ...target, path: '' })}</strong>
        )}
        <span className={`muted${trusted ? '' : ' warn'}`}>{trustLine(trusted, name)}</span>
      </div>
      {!connected ? (
        <div className="remote-note">
          <p>Not connected to {name}.</p>
          <Button size="sm" variant="primary" onClick={() => void connectMachine(target.machine)}>Connect</Button>
        </div>
      ) : serves === false ? (
        <p className="remote-note">Flint on {name} is too old to show its files: update it. Settings ▸ Machines shows the install steps.</p>
      ) : (
        <>
          <details open className="remote-section">
            <summary>Files</summary>
            <FilesSection target={target} />
          </details>
          <details className="remote-section">
            <summary>Search</summary>
            <SearchSection target={target} />
          </details>
          <details className="remote-section">
            <summary>Run and Debug</summary>
            <RunSection target={target} name={name} trusted={trusted} />
          </details>
          <details open className="remote-section">
            <summary>Changes</summary>
            <ChangesSection target={target} trusted={trusted} name={name} />
          </details>
        </>
      )}
    </div>
  )
}

// ---- files ----------------------------------------------------------------

function FilesSection({ target }: { target: Target }) {
  const tree = useRemoteFiles((s) => s.trees[targetKey(target)])
  const openRemoteFile = useEditor((s) => s.openRemoteFile)
  const [path, setPath] = useState('')
  const rows = useMemo(() => (tree ? visibleRows(tree) : []), [tree])
  useEffect(() => {
    if (!tree) void loadDir(target, '')
  }, [tree, target])
  return (
    <div className="remote-files">
      <div className="remote-actions">
        <Input
          aria-label="Open a file by its path"
          placeholder="Open file: src/main.go"
          value={path}
          onChange={(e) => setPath(e.target.value)}
          onKeyDown={(e) => {
            if (e.key !== 'Enter' || path.trim() === '') return
            const rel = path.trim().replace(/^\.\//, '')
            const why = checkRemotePath(rel)
            if (why || rel === '') return showToast(why ?? 'A file is needed', 'error')
            openRemoteFile({ ...target, path: rel })
            setPath('')
          }}
        />
        <Button size="sm" variant="plain" onClick={() => void refreshTree(target)}>Refresh</Button>
      </div>
      {tree?.error && <p className="remote-note error selectable">{tree.error}</p>}
      {!tree && <p className="muted remote-note">Loading…</p>}
      <ul role="tree" className="remote-tree">
        {rows.map((r) => (
          <li key={r.path} role="treeitem" aria-expanded={r.kind === 'dir' ? r.expanded : undefined}>
            <button
              type="button"
              className={`remote-row${r.disabled ? ' disabled' : ''}`}
              style={{ paddingLeft: 8 + r.depth * 14 }}
              disabled={r.disabled}
              title={r.disabled ? `${r.name}: ${r.reason}` : r.path}
              onClick={() => (r.kind === 'dir' ? toggleDir(target, r.path) : openRemoteFile({ ...target, path: r.path }))}
            >
              <span aria-hidden>{r.kind === 'dir' ? (r.expanded ? '▾' : '▸') : ' '}</span>
              <span className="truncate">{r.name}</span>
              {r.disabled && <span className="muted"> {r.reason}</span>}
              {r.kind === 'file' && r.size > 0 && <span className="muted remote-size">{formatSize(r.size)}</span>}
            </button>
          </li>
        ))}
      </ul>
    </div>
  )
}

// ---- search ---------------------------------------------------------------

function SearchSection({ target }: { target: Target }) {
  const search = useRemoteFiles((s) => s.searches[targetKey(target)])
  const openRemoteFile = useEditor((s) => s.openRemoteFile)
  const [query, setQuery] = useState('')
  const [regex, setRegex] = useState(false)
  const [caseSensitive, setCase] = useState(false)
  const [wholeWord, setWord] = useState(false)
  const [include, setInclude] = useState('')
  const [exclude, setExclude] = useState('')
  const groups = useMemo(() => groupByFile(search?.matches ?? []), [search?.matches])
  const running = !!search && !search.done
  const go = () => void runSearch(target, { query, regex, caseSensitive, wholeWord, include, exclude })
  return (
    <div className="remote-search">
      <form onSubmit={(e) => { e.preventDefault(); go() }}>
        <Input aria-label="Search the folder" placeholder="Search" value={query} onChange={(e) => setQuery(e.target.value)} />
        <div className="remote-opts">
          <Checkbox checked={regex} onCheckedChange={(v) => setRegex(v === true)}>Regex</Checkbox>
          <Checkbox checked={caseSensitive} onCheckedChange={(v) => setCase(v === true)}>Case</Checkbox>
          <Checkbox checked={wholeWord} onCheckedChange={(v) => setWord(v === true)}>Word</Checkbox>
        </div>
        <Input aria-label="Files to include" placeholder="Include: *.go, src/**" value={include} onChange={(e) => setInclude(e.target.value)} />
        <Input aria-label="Files to exclude" placeholder="Exclude: vendor/**" value={exclude} onChange={(e) => setExclude(e.target.value)} />
        <Button type="submit" size="sm" variant="primary" disabled={query.trim() === ''}>Search</Button>
        {running && <Button type="button" size="sm" variant="plain" onClick={() => cancelSearch(target)}>Stop</Button>}
      </form>
      {search && <p className={`remote-note${search.error ? ' error' : ' muted'} selectable`} role="status">{searchNote(search)}</p>}
      <ul className="remote-results">
        {groups.map((g) => (
          <li key={g.path}>
            <div className="remote-file-name truncate" title={g.path}>{g.path} <span className="muted">{g.matches.length}</span></div>
            {g.matches.map((m, i) => (
              <button key={i} type="button" className="remote-match" onClick={() => openRemoteFile({ ...target, path: m.path }, m.line)}>
                <span className="muted">{m.line}</span> <MatchText text={m.text} ranges={m.ranges} />
              </button>
            ))}
          </li>
        ))}
      </ul>
    </div>
  )
}

/** A line with its matches marked: React text, in UTF-16 offsets like the match's ranges. */
function MatchText({ text, ranges }: { text: string; ranges: { start: number; end: number }[] }) {
  const parts: React.ReactNode[] = []
  let at = 0
  for (const [i, r] of [...ranges].sort((a, b) => a.start - b.start).entries()) {
    if (r.start < at) continue
    if (r.start > at) parts.push(text.slice(at, r.start))
    parts.push(<mark key={i}>{text.slice(r.start, r.end)}</mark>)
    at = r.end
  }
  parts.push(text.slice(at))
  return <span className="remote-line">{parts}</span>
}

// ---- changes --------------------------------------------------------------

function ChangesSection({ target, trusted, name }: { target: Target; trusted: boolean; name: string }) {
  const c = useRemoteFiles((s) => s.changes[targetKey(target)])
  const groups = useMemo(() => groupChanges(c?.files ?? []), [c?.files])
  useEffect(() => {
    if (!c?.loaded) void readChanges(target)
  }, [c?.loaded, target])
  const included = c?.included ?? []
  const state = commitState(trusted, name, c?.message ?? '', included.length)
  const open = (f: GitFile) => void showDiff(target, f)
  return (
    <div className="remote-changes">
      <div className="remote-actions">
        <span className="muted">{c?.branch ? `Branch ${c.branch}` : c?.loaded && !c.error ? 'Detached HEAD' : ''}</span>
        <Button size="sm" variant="plain" onClick={() => void readChanges(target)} disabled={c?.loading}>Refresh</Button>
      </div>
      {c?.error && <p className="remote-note error selectable">{c.error}</p>}
      {c?.operation && <p className="remote-note muted">{c.operation}</p>}
      {c?.loaded && !c.error && groups.length === 0 && <p className="remote-note muted">No changes</p>}
      {groups.map((g) => (
        <div key={g.id} className="remote-group">
          <Checkbox
            checked={g.files.every((f) => included.includes(f.path))}
            onCheckedChange={() => setIncluded(target, toggleGroup(included, g))}
          >
            {g.title} <span className="muted">{g.files.length}</span>
          </Checkbox>
          <ul>
            {g.files.map((f) => (
              <li key={f.path} className="remote-change">
                <Checkbox aria-label={`Include ${f.path}`} checked={included.includes(f.path)} onCheckedChange={() => setIncluded(target, toggleIncluded(included, f.path))} />
                <button type="button" className="remote-row" title={`${f.kind}: ${f.path}`} onClick={() => open(f)}>
                  <span className="truncate">{f.path}</span> <span className="muted">{f.kind}</span>
                </button>
              </li>
            ))}
          </ul>
        </div>
      ))}
      {c?.truncated && <p className="remote-note muted">Only the first 5,000 changed files are shown.</p>}
      <textarea
        className="remote-message"
        aria-label="Commit message"
        placeholder="Commit message"
        rows={3}
        value={c?.message ?? ''}
        onChange={(e) => setMessage(target, e.target.value)}
      />
      <Button size="sm" variant="primary" disabled={!state.enabled || c?.committing} title={state.reason} onClick={() => void commit(target)}>Commit</Button>
      {!state.enabled && state.reason && included.length > 0 && <p className="remote-note muted">{state.reason}</p>}
    </div>
  )
}

/** A read-only diff: HEAD against the file on the machine (a deleted file has an empty right side). */
async function showDiff(t: Target, f: GitFile): Promise<void> {
  const note = 'Too large or binary to compare'
  try {
    const [head, now] = await Promise.all([
      f.kind === 'untracked' ? Promise.resolve(null) : RemoteWorkspaceAPI.GitShow(t.machine, t.folder, f.origPath || f.path),
      f.kind === 'deleted' ? Promise.resolve(null) : RemoteWorkspaceAPI.ReadFile(t.machine, t.folder, f.path),
    ])
    const bad = [head, now].some((x) => x && (x.binary || x.readOnly || x.truncated))
    openRemoteDiff({ title: addressName({ ...t, path: f.path }), path: f.path, base: head?.content ?? '', current: now?.content ?? '', baseLabel: 'HEAD', label: machineName(t.machine), ...(bad ? { note } : {}) })
  } catch (err) {
    showToast(String(err instanceof Error ? err.message : err).replace(/^remote-[a-z-]+: /, ''), 'error')
  }
}
