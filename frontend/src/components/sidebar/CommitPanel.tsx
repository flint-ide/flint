import { useEffect, useMemo, useRef, useState, type MouseEvent, type ReactNode, type RefObject } from 'react'
import { useVisibleRows } from '../../lib/virtualList'
import { useEventCallback } from '../../lib/useEventCallback'
import { confirmRollback, tickedOf, updateProject, useGit, type FileChange, type GitStatus } from '../../store/git'
import { useEditor } from '../../store/editor'
import { useWorkspace } from '../../store/workspace'
import { rootLabels } from '../../lib/workspaceRoots'
import { showToast } from '../../store/dialog'
import { resolveConflictsWithAgent, suggestCommitMessage, useAgent } from '../../store/agent'
import { errorMessage } from '../../api/backend'
import { conflictHint } from '../../lib/customAgents'
import { agentOption, engineOf } from '../../lib/agentDefs'
import { useAgentDefs } from '../../store/agentDefs'
import { Select } from '../ui/Select'
import { openStashDialog, useStash } from '../../store/stash'
import { openContextMenu } from '../../store/contextMenu'
import type { DropdownItem } from '../ui/Dropdown'
import { StashSection } from './StashSection'
import { ReviewSection } from '../review/ReviewSection'
import { reviewChanges, useAgentReview } from '../../store/agentReview'
import { formatKeys } from '../../lib/commands'
import { modKey } from '../../lib/platform'
import { Icon } from '../ui/Icon'
import { Button, Checkbox, IconButton, PanelHeader, Textarea, TreeRow, TreeSection } from '@flint-ide/ui'
import { Archive, ArrowDownToLine, Download, ExternalLink, FileSearch, RefreshCw, Sparkles, Undo2, Upload } from '@flint-ide/ui/icons'
import { KIND_LETTER } from '../../lib/changeStatus'
import { openMergeEditor } from '../../store/mergeEditor'
import { folderName, joinPath } from '../../lib/paths'

interface Group {
  key: string
  title: string
  files: FileChange[]
}

/** A repository the panel lists: the shown one alone, or every one of the workspace. */
interface Section {
  folder: string
  root: string
  status: GitStatus
}

function groupsOf(status: GitStatus | null): Group[] {
  const files = status?.files ?? []
  return [
    { key: 'conflicts', title: 'Merge Conflicts', files: files.filter((f) => f.kind === 'conflicted') },
    { key: 'changes', title: 'Changes', files: files.filter((f) => f.kind !== 'conflicted' && f.kind !== 'untracked') },
    { key: 'untracked', title: 'Unversioned Files', files: files.filter((f) => f.kind === 'untracked') },
  ].filter((g) => g.files.length > 0)
}

function showGitMenu(e: MouseEvent, items: DropdownItem[]): void {
  e.preventDefault()
  openContextMenu(e.clientX, e.clientY, items)
}

function openRepoMenu(e: MouseEvent, root: string, status: GitStatus | null): void {
  const { busy, remote, refreshAll } = useGit.getState()
  const files = status?.files ?? []
  const tracked = files.filter((f) => f.kind !== 'conflicted' && f.kind !== 'untracked')
  const changing = !!busy || useStash.getState().busy
  showGitMenu(e, [
    { label: 'Stash Changes…', disabled: changing || files.length === 0 || files.some((f) => f.kind === 'conflicted'), onSelect: () => openStashDialog(root) },
    { label: 'Rollback Tracked Changes…', danger: true, disabled: changing || tracked.length === 0, onSelect: () => void confirmRollback(tracked, root) },
    { type: 'separator' },
    { label: 'Fetch', disabled: changing, onSelect: () => void remote('fetch', root) },
    { label: 'Pull', disabled: changing, onSelect: () => void remote('pull', root) },
    { label: 'Push', disabled: changing, onSelect: () => void remote('push', root) },
    { label: 'Refresh', onSelect: () => void refreshAll() },
  ])
}

const ROW_HEIGHT = 22

/** IntelliJ-style Commit tool window: tick changes, write a message, commit (and push). */
export function CommitPanel({ focusToken }: { focusToken: number }) {
  // Field by field: the store also carries counters bumped on every git event.
  const root = useGit((s) => s.root)
  const folder = useGit((s) => s.folder)
  const isRepo = useGit((s) => s.isRepo)
  const status = useGit((s) => s.status)
  const repos = useGit((s) => s.repos)
  const amend = useGit((s) => s.amend)
  const busy = useGit((s) => s.busy)
  // isIncluded reads these; subscribing re-renders the panel when a file is ticked.
  useGit((s) => s.excluded)
  useGit((s) => s.includedUntracked)
  const { setMessage, isIncluded, remote, refreshAll } = useGit.getState()
  const roots = useWorkspace((s) => s.roots)
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>({})
  const [generating, setGenerating] = useState(false)
  const textarea = useRef<HTMLTextAreaElement>(null)
  const agents = useAgent()
  const defined = useAgentDefs((s) => s.defined)
  const reviewing = useAgentReview((s) => !!s.running)
  useFocus(textarea, focusToken)
  useEffect(() => {
    if (!agents.loaded) void agents.load()
  }, [agents])

  // Several repositories: all of them, the shown one with its freshest status.
  const multi = repos.length > 1
  const sections = useMemo<Section[]>(() => {
    if (multi) return repos.map((r) => ({ folder: r.folder, root: r.root, status: r.root === root ? (status ?? r.status) : r.status }))
    return root && status ? [{ folder: folder ?? root, root, status }] : []
  }, [multi, repos, root, folder, status])
  const toggle = (key: string) => setCollapsed((c) => ({ ...c, [key]: !c[key] }))

  // A node as title keeps its own case; plain text gets the panel's small caps.
  const repoTitle = roots.length > 1 && folder ? <RepoSwitcher /> : 'Commit'

  if (!multi && (!root || !isRepo)) {
    return (
      <div className="panel commit-panel">
        <PanelHeader title={repoTitle} />
        <div className="placeholder muted">Not a git repository.</div>
      </div>
    )
  }

  // Recomputed each render so ticking a file updates the count (isIncluded reads the store).
  const tickedIn = (sec: Section) => (sec.status.files ?? []).filter((f) => f.kind !== 'conflicted' && isIncluded(f, sec.root))
  // Amend only rewrites the shown repository's last commit (store/git.ts commitTargets).
  const committing = amend ? sections.filter((sec) => sec.root === root) : sections
  const selected = committing.flatMap(tickedIn)
  const anyChanges = sections.some((sec) => (sec.status.files ?? []).length > 0)
  const conflicted = (status?.files ?? []).filter((f) => f.kind === 'conflicted')
  const labels = rootLabels(roots)
  const labelOfFolder = (f: string) => labels[roots.indexOf(f)] ?? folderName(f)

  // Generates a message for exactly what is ticked (in the shown repository, else the first ticked one).
  const generateMessage = async () => {
    const sec = sections.find((x) => x.root === root && tickedIn(x).length > 0) ?? sections.find((x) => tickedIn(x).length > 0)
    if (!sec) {
      showToast('Tick the files to describe first', 'error')
      return
    }
    const ticked = tickedIn(sec)
    const tracked = ticked.filter((f) => f.kind !== 'untracked').flatMap((f) => (f.origPath ? [f.path, f.origPath] : [f.path]))
    const untracked = ticked.filter((f) => f.kind === 'untracked').map((f) => f.path)
    setGenerating(true)
    try {
      setMessage(await suggestCommitMessage(sec.root, tracked, untracked))
      textarea.current?.focus()
    } catch (err) {
      showToast(errorMessage(err), 'error')
    } finally {
      setGenerating(false)
    }
  }

  return (
    <div className="panel commit-panel">
      <PanelHeader
        title={repoTitle}
        onContextMenu={root && isRepo ? (e) => openRepoMenu(e, root, status) : undefined}
        actions={
          <>
            <IconButton size="sm" variant="ghost" aria-label="Refresh" title="Refresh" onClick={() => void refreshAll()}><RefreshCw /></IconButton>
            <IconButton size="sm" variant="ghost" aria-label="Fetch" title="Fetch" disabled={!!busy || !isRepo} onClick={() => void remote('fetch')}><ArrowDownToLine /></IconButton>
            <IconButton size="sm" variant="ghost" aria-label="Update repository (pull)" title="Update repository (pull)" disabled={!!busy || !isRepo} onClick={updateProject}><Download /></IconButton>
            <IconButton size="sm" variant="ghost" aria-label="Push" title={`Push (${formatKeys('Mod+Shift+K')})`} disabled={!!busy || !isRepo} onClick={() => void remote('push')}><Upload /></IconButton>
            <IconButton size="sm" variant="ghost" aria-label="Stash changes" title="Stash changes…" disabled={!!busy || !isRepo} onClick={() => openStashDialog()}><Archive /></IconButton>
          </>
        }
      >
        {isRepo && status && (
          <span title={multi ? 'Branch of the repository the toolbar acts on (click a repository below to switch)' : undefined}>
            {multi && folder && <b>{labelOfFolder(folder)} · </b>}
            <BranchLine status={status} />
            {busy && <span className="busy"> · {busy}…</span>}
          </span>
        )}
      </PanelHeader>
      {status?.operation && root && (
        <div className="git-banner">
          <span>{capitalize(status.operation)} in progress{conflicted.length ? ` · ${conflicted.length} conflict(s)` : ''}</span>
          {conflicted.length > 0 && agents.conflictAgent && (
            <Button
              size="sm"
              variant="ghost"
              onClick={() => void resolveConflictsWithAgent(root, status.operation, conflicted.map((f) => f.path))}
              title={conflictHint(agents.preferred, agents.conflictAgent, engineOf(agents.preferred, defined))}
            >
              Resolve with {agents.conflictAgent}
            </Button>
          )}
        </div>
      )}

      <div className="tree scroll changes-list">
        {!anyChanges && !multi && <div className="placeholder muted">No changes.</div>}
        {multi
          ? sections.map((sec) => (
              <RepoSection
                key={sec.root}
                section={sec}
                label={labelOfFolder(sec.folder)}
                current={sec.root === root}
                collapsed={collapsed}
                toggle={toggle}
              />
            ))
          : sections.map((sec) => <ChangeGroups key={sec.root} section={sec} collapsed={collapsed} toggle={toggle} depth={0} />)}
        {root && isRepo && <ReviewSection root={root} />}
        {isRepo && <StashSection />}
      </div>

      <div className="commit-box">
        <div className="commit-box-tools">
          {agents.available.length > 1 ? (
            <Select
              size="sm"
              value={agents.preferred}
              options={agents.available.map((a) => agentOption(a, defined))}
              onChange={(a) => agents.setPreferred(a)}
              title="Agent used for generating messages and resolving conflicts"
            />
          ) : (
            <span className="muted">{agents.preferred || 'no agent installed'}</span>
          )}
          <span className="spacer" />
          <Button
            size="sm"
            variant="ghost"
            disabled={!agents.preferred || reviewing || (status?.files ?? []).length === 0}
            onClick={() => void reviewChanges()}
            title="Let the agent review the ticked changes (or all of them: Settings ▸ Agents ▸ Review) before you commit"
          >
            <FileSearch data-icon="inline-start" aria-hidden />
            {reviewing ? 'Reviewing…' : 'Review'}
          </Button>
          <Button
            size="sm"
            variant="ghost"
            disabled={!agents.preferred || generating || selected.length === 0}
            onClick={() => void generateMessage()}
            title="Let the agent write a message for the ticked changes"
          >
            <Sparkles data-icon="inline-start" aria-hidden />
            {generating ? 'Generating…' : 'Generate message'}
          </Button>
        </div>
        <CommitForm
          textarea={textarea}
          ready={selected.length > 0 || amend}
          note={
            <span className="muted count" title={multi ? 'One commit per repository with ticked files, same message' : undefined}>
              {selected.length} selected{multi ? (amend ? ' (amend: this repo only)' : reposNote(sections, tickedIn)) : ''}
            </span>
          }
        />
      </div>
    </div>
  )
}

/** The message and the commit buttons. On its own, so that typing doesn't render the list of changes again. */
function CommitForm({ textarea, ready, note }: { textarea: RefObject<HTMLTextAreaElement | null>; ready: boolean; note: ReactNode }) {
  const message = useGit((s) => s.message)
  const amend = useGit((s) => s.amend)
  const busy = useGit((s) => s.busy)
  const { setMessage, setAmend, commit } = useGit.getState()
  const canCommit = !busy && message.trim() !== '' && ready
  return (
    <>
      <Textarea
        ref={textarea}
        value={message}
        placeholder="Commit message"
        spellCheck={false}
        onChange={(e) => setMessage(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === 'Enter' && modKey(e) && canCommit) {
            e.preventDefault()
            void commit(e.altKey)
          }
        }}
      />
      <div className="commit-actions">
        <Checkbox label="Amend" checked={amend} onCheckedChange={(checked) => void setAmend(checked)} />
        <span className="spacer" />
        {note}
        <Button size="sm" variant="primary" disabled={!canCommit} onClick={() => void commit(false)} title={formatKeys('Mod+Enter')}>
          {busy === 'commit' ? 'Committing…' : 'Commit'}
        </Button>
        <Button size="sm" variant="plain" disabled={!canCommit} onClick={() => void commit(true)} title={formatKeys('Alt+Mod+Enter')}>
          Commit and Push
        </Button>
      </div>
    </>
  )
}

/** " in 2 repos" when the ticked files span several repositories. */
function reposNote(sections: Section[], tickedIn: (s: Section) => FileChange[]): string {
  const n = sections.filter((s) => tickedIn(s).length > 0).length
  return n > 1 ? ` in ${n} repos` : ''
}

function BranchLine({ status }: { status: GitStatus }) {
  return (
    <>
      <Icon name="branch" size={12} /> {status.branch || `detached ${status.head.slice(0, 7)}`}
      {status.upstream && <span> → {status.upstream}</span>}
      {!!status.ahead && <span className="ahead"> ↑{status.ahead}</span>}
      {!!status.behind && <span className="behind"> ↓{status.behind}</span>}
    </>
  )
}

/** One repository of several: a header (tick all, branch, count; click to make it the shown one) and its changes. */
function RepoSection({
  section, label, current, collapsed, toggle,
}: { section: Section; label: string; current: boolean; collapsed: Record<string, boolean>; toggle: (key: string) => void }) {
  const { isIncluded, setGroup, load } = useGit.getState()
  const files = section.status.files ?? []
  const tickable = files.filter((f) => f.kind !== 'conflicted')
  const included = tickable.filter((f) => isIncluded(f, section.root)).length
  const key = `repo:${section.root}`
  const open = !collapsed[key]
  return (
    <div className={`repo-section${current ? ' current' : ''}`}>
      <TreeRow
        emphasis="group"
        title={current ? `${section.root} (the toolbar and branch line act on this repository)` : `${section.root}\nClick to make the toolbar act on this repository`}
        twisty={open ? 'open' : 'closed'}
        onTwistyClick={() => toggle(key)}
        twistyLabel={`${open ? 'Collapse' : 'Expand'} ${label}`}
        leading={
          tickable.length > 0 && (
            <Checkbox
              aria-label={`Include all files of ${label}`}
              checked={included === tickable.length}
              indeterminate={included > 0 && included < tickable.length}
              onCheckedChange={(checked) => setGroup(tickable, checked, section.root)}
            />
          )
        }
        label={label}
        hint={<BranchLine status={section.status} />}
        badge={files.length > 0 ? files.length : undefined}
        onContextMenu={(e) => openRepoMenu(e, section.root, section.status)}
        onClick={() => {
          if (!current) void load(section.folder)
          else toggle(key)
        }}
      />
      {open &&
        (files.length > 0 ? (
          <ChangeGroups section={section} collapsed={collapsed} toggle={toggle} depth={1} />
        ) : (
          <div className="muted repo-clean">No changes</div>
        ))}
    </div>
  )
}

/** Only the rows near the visible part of the panel: a big change can hold thousands of files. */
function VisibleRows({ files, children }: { files: FileChange[]; children: (f: FileChange) => ReactNode }) {
  const { ref, from, to } = useVisibleRows<HTMLDivElement>({ count: files.length, itemSize: ROW_HEIGHT, overscan: 20 })
  return (
    <div ref={ref} style={{ paddingTop: from * ROW_HEIGHT, paddingBottom: (files.length - to) * ROW_HEIGHT }}>
      {files.slice(from, to).map(children)}
    </div>
  )
}

/** The conflicts / changes / unversioned groups of one repository. */
function ChangeGroups({
  section, collapsed, toggle, depth,
}: { section: Section; collapsed: Record<string, boolean>; toggle: (key: string) => void; depth: number }) {
  const { root, status } = section
  const { isIncluded, setGroup, toggleFile } = useGit.getState()
  const busy = useGit((s) => s.busy)
  const defined = useAgentDefs((s) => s.defined)
  const openDiff = useEditor((s) => s.openDiff)
  const openFile = useEditor((s) => s.openFile)
  const agents = useAgent()
  const groups = groupsOf(status)
  const abs = (f: FileChange) => joinPath(root, f.path)
  const resolve = (paths: string[]) => void resolveConflictsWithAgent(root, status.operation ?? '', paths)
  const openChange = (f: FileChange) => f.kind === 'conflicted'
    ? openMergeEditor(root, abs(f))
    : openDiff(root, abs(f), f.origPath ? joinPath(root, f.origPath) : abs(f))
  const resolveWithAgent = (paths: string[]): DropdownItem[] => agents.conflictAgent
    ? [{ label: `Resolve with ${agents.conflictAgent}`, onSelect: () => resolve(paths) }]
    : []
  return (
    <>
      {groups.map((g) => {
        const included = g.files.filter((f) => isIncluded(f, root)).length
        const key = `${root}:${g.key}`
        return (
          <TreeSection
            key={g.key}
            depth={depth}
            title={g.title}
            count={g.files.length}
            open={!collapsed[key]}
            onOpenChange={() => toggle(key)}
            onContextMenu={(e) => {
              if (g.key === 'conflicts') {
                const items = resolveWithAgent(g.files.map((f) => f.path))
                if (items.length) showGitMenu(e, items)
                return
              }
              const ticked = tickedOf(g.files, root)
              showGitMenu(e, [
                { label: 'Include All in Commit', disabled: included === g.files.length, onSelect: () => setGroup(g.files, true, root) },
                { label: 'Exclude All from Commit', disabled: included === 0, onSelect: () => setGroup(g.files, false, root) },
                { label: g.key === 'untracked' ? 'Delete Included Files…' : 'Rollback Included Changes…', danger: true, disabled: !!busy || ticked.length === 0, onSelect: () => void confirmRollback(ticked, root) },
              ])
            }}
            leading={
              g.key !== 'conflicts' && (
                <Checkbox
                  aria-label={`Include all ${g.title.toLowerCase()}`}
                  checked={included === g.files.length}
                  indeterminate={included > 0 && included < g.files.length}
                  onCheckedChange={(checked) => setGroup(g.files, checked, root)}
                />
              )
            }
            actionsVisible="always"
            actions={
              <>
                {g.key !== 'conflicts' && included > 0 && (
                  <RollbackTicked files={g.files} root={root} count={included} untracked={g.key === 'untracked'} disabled={!!busy} />
                )}
                {g.key === 'conflicts' && agents.conflictAgent && (
                  <Button
                    variant="link"
                    size="sm"
                    className="agent-action"
                    title={conflictHint(agents.preferred, agents.conflictAgent, engineOf(agents.preferred, defined))}
                    onClick={() => resolve(g.files.map((f) => f.path))}
                  >
                    <Sparkles /> Resolve with {agents.conflictAgent}
                  </Button>
                )}
              </>
            }
          >
            <VisibleRows files={g.files}>{(f) => (
              <TreeRow
                key={g.key + f.path}
                depth={depth + 1}
                title={f.origPath ? `${f.origPath} → ${f.path}` : f.path}
                onClick={() => openChange(f)}
                onDoubleClick={() => openFile(abs(f))}
                onContextMenu={(e) => showGitMenu(e, [
                  { label: f.kind === 'conflicted' ? 'Open Merge Editor' : 'Show Diff', onSelect: () => openChange(f) },
                  { label: 'Open File', onSelect: () => openFile(abs(f)) },
                  ...(f.kind === 'conflicted' ? resolveWithAgent([f.path]) : [
                    { type: 'separator' } as const,
                    { label: isIncluded(f, root) ? 'Exclude from Commit' : 'Include in Commit', onSelect: () => toggleFile(f, root) },
                    { label: f.kind === 'untracked' ? 'Delete File…' : 'Rollback Changes…', danger: true, disabled: !!busy, onSelect: () => void confirmRollback([f], root) },
                  ]),
                ])}
                leading={
                  g.key !== 'conflicts' && (
                    <Checkbox
                      aria-label={`Include ${f.path}`}
                      checked={isIncluded(f, root)}
                      onCheckedChange={() => toggleFile(f, root)}
                    />
                  )
                }
                icon={<span className={`change-kind ${f.kind}`}>{KIND_LETTER[f.kind] ?? '?'}</span>}
                label={<span className={`change-${f.kind}`}>{f.path.split('/').pop()}</span>}
                file
                hint={dirOf(f.path)}
                actions={
                  <>
                    {f.kind === 'conflicted' && (
                      <>
                        <Button variant="link" size="sm" title="Resolve in the merge editor" onClick={() => openMergeEditor(root, abs(f))}>Resolve…</Button>
                        {agents.conflictAgent && (
                          <RowAction label={`Resolve with ${agents.conflictAgent} in a terminal`} onClick={() => resolve([f.path])}>
                            <Sparkles />
                          </RowAction>
                        )}
                      </>
                    )}
                    <RowAction label="Open file" onClick={() => openFile(abs(f))}>
                      <ExternalLink />
                    </RowAction>
                    {f.kind !== 'conflicted' && (
                      <RowAction label="Rollback" onClick={() => void confirmRollback([f], root)}>
                        <Undo2 />
                      </RowAction>
                    )}
                  </>
                }
              >
                {!!f.conflicts && <span className="conflict-count" title="Conflicts left in the file">{f.conflicts}</span>}
              </TreeRow>
            )}</VisibleRows>
          </TreeSection>
        )
      })}
    </>
  )
}

/** ↶ on a group header: rolls back (unversioned files: deletes) every ticked file of the group at once. */
function RollbackTicked({
  files, root, count, untracked, disabled,
}: { files: FileChange[]; root: string; count: number; untracked: boolean; disabled: boolean }) {
  const onClick = useEventCallback(() => {
    void confirmRollback(tickedOf(files, root), root)
  })
  const plural = count === 1 ? '' : 's'
  return (
    // Disabled kit buttons ignore the pointer, so the hint lives on a wrapper.
    <span title={untracked ? `Delete the ${count} ticked unversioned file${plural}…` : `Rollback the ${count} ticked file${plural}…`}>
      <IconButton
        variant="ghost"
        size="sm"
        disabled={disabled}
        aria-label={untracked ? `Delete the ${count} ticked unversioned file${plural}` : `Rollback the ${count} ticked file${plural}`}
        onClick={onClick}
      >
        <Undo2 />
      </IconButton>
    </span>
  )
}

/** Focuses the message box whenever ⌘K asks for it (token changes). */
function useFocus(ref: React.RefObject<HTMLTextAreaElement | null>, token: number) {
  useEffect(() => {
    if (token > 0) ref.current?.focus()
  }, [ref, token])
}

function dirOf(path: string): string {
  const i = path.lastIndexOf('/')
  return i < 0 ? '' : path.slice(0, i)
}

function capitalize(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1)
}

/**
 * With several workspace folders: which one's repository the panel shows (it follows
 * the active tab's folder), with the number of changes in each.
 */
function RepoSwitcher() {
  const roots = useWorkspace((s) => s.roots)
  const folder = useGit((s) => s.folder)
  const counts = useGit((s) => s.counts)
  if (!folder) return null
  const labels = rootLabels(roots)
  return (
    <Select
      size="sm"
      title="Repository shown in the Commit panel (follows the active file)"
      value={folder}
      options={roots.map((r, i) => ({
        value: r,
        label: labels[i],
        hint: r in counts ? `${counts[r]} change${counts[r] === 1 ? '' : 's'}` : 'not a repository',
      }))}
      onChange={(r) => void useGit.getState().load(r)}
      />
  )
}

/** A small icon action shown on a hovered change row. */
function RowAction({ label, onClick, children }: { label: string; onClick: () => void; children: ReactNode }) {
  return (
    <IconButton variant="ghost" size="sm" aria-label={label} title={label} onClick={onClick}>
      {children}
    </IconButton>
  )
}
