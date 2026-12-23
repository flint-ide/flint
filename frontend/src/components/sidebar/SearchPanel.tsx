import { useEffect, useMemo, useRef, useState } from 'react'
import { useVirtualList } from '../../lib/virtualList'
import { useSearch } from '../../store/search'
import { useWorkspace } from '../../store/workspace'
import { useEditor } from '../../store/editor'
import type { SearchMatch } from '../../api/backend'
import { FileIcon } from '../icons/FileIcon'
import { displayPath, labelOf } from '../../lib/workspaceRoots'
import { fileKey, matchKey } from '../../lib/replaceTargets'
import { formatKeys } from '../../lib/commands'
import { modKey } from '../../lib/platform'
import { Badge, Button, Checkbox, Input, InputGroup, InputGroupAddon, PanelHeader, TreeRow } from '@flint-ide/ui'
import { basename, joinPath } from '../../lib/paths'

/** The folder part of a path in a list, '' for none. */
const folderOf = (p: string) => (p.includes('/') ? p.slice(0, p.lastIndexOf('/')) : '')

const ROW_HEIGHT = 22
const DEBOUNCE_MS = 250

// Remembers what was last searched so remounting the panel doesn't re-run the same search.
let lastSearchKey = ''

type Row = { kind: 'file'; path: string; count: number } | { kind: 'match'; match: SearchMatch }

/** Groups matches by file; rows are keyed by absolute path (files of several folders may share a relative path). */
function groupRows(matches: SearchMatch[], collapsed: Set<string>): Row[] {
  const byFile = new Map<string, SearchMatch[]>()
  for (const m of matches) {
    const abs = joinPath(m.root, m.path)
    const list = byFile.get(abs)
    if (list) list.push(m)
    else byFile.set(abs, [m])
  }
  const rows: Row[] = []
  for (const [path, list] of byFile) {
    rows.push({ kind: 'file', path, count: list.length })
    if (!collapsed.has(path)) for (const match of list) rows.push({ kind: 'match', match })
  }
  return rows
}

export function SearchPanel({ focusToken }: { focusToken: number }) {
  const root = useWorkspace((s) => s.root)
  const roots = useWorkspace((s) => s.roots)
  const { params, matches, summary, error, runningId, setParams, run } = useSearch()
  const excluded = useSearch((s) => s.excluded)
  const replacing = useSearch((s) => s.replacing)
  const lastReplace = useSearch((s) => s.lastReplace)
  const openFile = useEditor((s) => s.openFile)
  const [collapsed, setCollapsed] = useState<Set<string>>(new Set())
  // Open when a scope is set (file tree ▸ Find in Folder), so it's visible.
  const [showFilters, setShowFilters] = useState(() => !!params.include || !!params.exclude)
  const input = useRef<HTMLInputElement>(null)

  useEffect(() => {
    input.current?.focus()
    input.current?.select()
  }, [focusToken])

  // Re-run (debounced) whenever the query or its options change.
  useEffect(() => {
    if (roots.length === 0) return
    const key = JSON.stringify([roots, params])
    if (key === lastSearchKey) return
    const t = setTimeout(() => {
      lastSearchKey = key
      void run(roots)
    }, DEBOUNCE_MS)
    return () => clearTimeout(t)
  }, [roots, params, run])

  const rows = useMemo(() => groupRows(matches, collapsed), [matches, collapsed])
  const { scrollRef, totalSize, items } = useVirtualList({ count: rows.length, itemSize: ROW_HEIGHT, overscan: 30 })

  const toggleFile = (path: string) =>
    setCollapsed((prev) => {
      const next = new Set(prev)
      if (next.has(path)) next.delete(path)
      else next.add(path)
      return next
    })

  const open = (m: SearchMatch) => {
    const range = m.ranges[0] ?? { start: 0, end: 0 }
    openFile(joinPath(m.root || root || '', m.path), { line: m.line, from: range.start, to: range.end })
  }
  const scoped = roots.length > 1 && roots.includes(params.scope)

  return (
    <div className="panel">
      <PanelHeader title="Search" />
      <div className="search-form">
        <InputGroup className="search-input">
          <Input
            ref={input}
            value={params.query}
            placeholder={roots.length > 1 ? 'Search in workspace' : 'Search in folder'}
            spellCheck={false}
            onChange={(e) => setParams({ query: e.target.value })}
            onKeyDown={(e) => e.key === 'Enter' && roots.length > 0 && void run(roots)}
          />
          <InputGroupAddon>
            <Toggle on={params.caseSensitive} title="Match case" onClick={() => setParams({ caseSensitive: !params.caseSensitive })}>Aa</Toggle>
            <Toggle on={params.wholeWord} title="Whole word" onClick={() => setParams({ wholeWord: !params.wholeWord })}>W</Toggle>
            <Toggle on={params.regex} title="Regular expression" onClick={() => setParams({ regex: !params.regex })}>.*</Toggle>
            <Toggle on={showFilters} title="File filters" onClick={() => setShowFilters(!showFilters)}>⋯</Toggle>
            <Toggle on={params.replaceOn} title={`Replace (${formatKeys('Mod+Shift+R')})`} onClick={() => setParams({ replaceOn: !params.replaceOn })}>⇄</Toggle>
          </InputGroupAddon>
        </InputGroup>
        {params.replaceOn && (
          // The button sits outside the group: the kit dims and disables a whole group
          // that contains a disabled control (:has(:disabled)), field included.
          <div className="search-replace">
            <InputGroup className="search-input">
              <Input
                value={params.replace}
                placeholder={params.regex ? 'Replace ($1, ${name} for groups)' : 'Replace'}
                spellCheck={false}
                onChange={(e) => setParams({ replace: e.target.value })}
                onKeyDown={(e) => e.key === 'Enter' && modKey(e) && void useSearch.getState().replaceAll(roots)}
              />
            </InputGroup>
            {/* Disabled kit buttons ignore the pointer, so the hint lives on a wrapper. */}
            <span title={`Replace every ticked match (${formatKeys('Mod+Enter')})`}>
              <Button
                size="sm"
                variant="plain"
                className="replace-all"
                disabled={replacing || !!runningId || matches.length === 0}
                onClick={() => void useSearch.getState().replaceAll(roots)}
              >
                {replacing ? 'Replacing…' : 'Replace all'}
              </Button>
            </span>
          </div>
        )}
        {lastReplace?.undoable && (
          <div className="search-scope">
            <span className="muted">
              Replaced {lastReplace.replacements} in {lastReplace.files} {lastReplace.files === 1 ? 'file' : 'files'}
            </span>
            <Button size="sm" variant="ghost" onClick={() => void useSearch.getState().undoReplace(roots)}>Undo</Button>
          </div>
        )}
        {scoped && (
          <div className="search-scope">
            <Badge size="sm" badgeStyle="light_border" onRemove={() => setParams({ scope: '', include: '' })} removeLabel="Search the whole workspace">
              in {labelOf(roots, params.scope)}
            </Badge>
          </div>
        )}
        {showFilters && (
          <>
            <Input size="sm" value={params.include} placeholder="include: *.go, src/**" spellCheck={false} onChange={(e) => setParams({ include: e.target.value })} />
            <Input size="sm" value={params.exclude} placeholder="exclude: *_test.go, vendor/**" spellCheck={false} onChange={(e) => setParams({ exclude: e.target.value })} />
          </>
        )}
        <div className="search-status muted">
          {error ? (
            <span className="error">{error}</span>
          ) : runningId ? (
            `Searching… ${matches.length} matches`
          ) : summary ? (
            `${summary.matches} matches in ${summary.files} files${summary.truncated ? ' (truncated)' : ''} · ${summary.elapsedMs} ms`
          ) : null}
        </div>
      </div>
      <div className="tree" ref={scrollRef}>
        <div style={{ height: totalSize, position: 'relative' }}>
          {items.map((vi) => {
            const row = rows[vi.index]
            const style = { transform: `translateY(${vi.start}px)` }
            if (row.kind === 'file') {
              return (
                <TreeRow
                  key={`f:${row.path}`}
                  virtual
                  style={style}
                  file
                  twisty={collapsed.has(row.path) ? 'closed' : 'open'}
                  leading={params.replaceOn && <Tick on={!excluded.has(row.path)} onToggle={() => useSearch.getState().toggleExcluded(row.path)} />}
                  icon={<FileIcon name={basename(row.path)} />}
                  label={basename(row.path)}
                  hint={folderOf(displayPath(roots, row.path))}
                  badge={row.count}
                  onClick={() => toggleFile(row.path)}
                  title={row.path}
                />
              )
            }
            const m = row.match
            const skipped = params.replaceOn && (excluded.has(matchKey(m)) || excluded.has(fileKey(m)))
            return (
              <TreeRow
                key={`m:${m.root}/${m.path}:${m.line}:${vi.index}`}
                virtual
                className={`search-match${skipped ? ' excluded' : ''}`}
                style={style}
                depth={1}
                leading={params.replaceOn && <Tick on={!excluded.has(matchKey(m))} onToggle={() => useSearch.getState().toggleExcluded(matchKey(m))} />}
                icon={<span className="line-no">{m.line}</span>}
                label={<MatchText match={m} replacing={params.replaceOn} />}
                onClick={() => open(m)}
              />
            )
          })}
        </div>
      </div>
    </div>
  )
}

function Toggle(props: { on: boolean; title: string; onClick: () => void; children: React.ReactNode }) {
  return (
    <button className={`toggle${props.on ? ' on' : ''}`} title={props.title} aria-pressed={props.on} onClick={props.onClick}>
      {props.children}
    </button>
  )
}

/** A checkbox that ticks a file or line in or out of a replace (doesn't open the match). */
function Tick({ on, onToggle }: { on: boolean; onToggle: () => void }) {
  return (
    <Checkbox
      aria-label="Include in replace"
      checked={on}
      onCheckedChange={onToggle}
    />
  )
}

/**
 * Renders a matched line with highlighted ranges, trimmed of leading indentation.
 * When replacing, each range shows struck out with what it becomes after it.
 */
function MatchText({ match, replacing }: { match: SearchMatch; replacing?: boolean }) {
  const text = match.text
  const indent = text.length - text.trimStart().length
  const parts: React.ReactNode[] = []
  let pos = indent
  match.ranges.forEach((r, i) => {
    const start = Math.max(r.start, pos)
    if (start > pos) parts.push(text.slice(pos, start))
    const replacement = replacing ? match.replacements?.[i] : undefined
    if (replacement === undefined) {
      parts.push(<mark key={i}>{text.slice(start, r.end)}</mark>)
    } else {
      parts.push(<del key={`d${i}`}>{text.slice(start, r.end)}</del>)
      if (replacement) parts.push(<ins key={`i${i}`}>{replacement}</ins>)
    }
    pos = Math.max(pos, r.end)
  })
  parts.push(text.slice(pos))
  return <span className="match-text">{parts}</span>
}
