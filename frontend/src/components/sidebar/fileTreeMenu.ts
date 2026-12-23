import type { DropdownItem } from '../ui/Dropdown'
import type { TreeEntry } from '../../lib/fileTree'
import { rootOf } from '../../lib/workspaceRoots'
import { attachPathsToAgent } from '../../lib/agentContext'
import { copyPaths, findInFolder, removeFromWorkspace, revealInFinder, trashEntries, type NewKind } from '../../store/fileOps'
import { changesUnder, confirmRollbackIn, useGit } from '../../store/git'
import { useEditor } from '../../store/editor'
import { useTerminal } from '../../store/terminal'
import { useWorkspace } from '../../store/workspace'
import { showFileHistory } from '../../store/gitHistory'
import { extensionTestFile, runTestsInFile } from '../../store/run'
import { coverTestsInFile } from '../../store/coverage'
import { profileTestsInFile } from '../../store/profile'
import { debugFile, debugTestsInFile } from '../../store/debug'
import { testLang } from '../../lib/testFiles'
import { coverableTests } from '../../lib/coverage'
import { extensionDebuggerFor, extensionTestRunnerFor } from '../../lib/extensionTools'
import { builtinDebugger, canDebugFile, DEBUGGER_LABELS } from '../../lib/debugFiles'
import { formatKeys } from '../../lib/commands'
import { fileManagerName, trashName } from '../../lib/platform'
import { fileMenuFor, useContributions } from '../../lib/contributions'
import { showToast } from '../../store/dialog'
import { errorMessage } from '../../api/backend'
import { basename, dirname, joinPath } from '../../lib/paths'

export interface MenuActions {
  /** Starts inline creation of a file or folder in dir. */
  startCreate: (dir: string, kind: NewKind) => void
  startRename: (path: string) => void
}

const addProject: DropdownItem = { label: 'Add Folder to Workspace…', kbd: formatKeys('Mod+Shift+O'), onSelect: () => void useWorkspace.getState().pickRoot() }

/**
 * Items of the file tree's context menu for the right-clicked targets (the selection
 * when the click landed on it). A click on empty space passes the folder when one is
 * open, and no targets (workspace menu) when several are.
 */
export function fileTreeMenu(roots: string[], targets: TreeEntry[], actions: MenuActions): DropdownItem[] {
  if (targets.length === 0) return [addProject]
  const paths = targets.map((t) => t.path)
  const single = targets.length === 1 ? targets[0] : null
  const isRoot = !!single && roots.includes(single.path)
  const folder = single ? (single.isDir ? single.path : dirname(single.path)) : roots[0]
  const root = rootOf(roots, folder) ?? roots[0]
  const changeGroups = changesUnder(paths)
  const changes = changeGroups.flatMap((g) => g.files)
  const changedGroup = single && !single.isDir ? changeGroups.find((g) => g.files.some((f) => joinPath(g.root, f.path) === single.path)) : undefined
  const changedFile = changedGroup?.files.find((f) => joinPath(changedGroup.root, f.path) === single?.path)

  const items: DropdownItem[] = [
    { label: 'New File…', onSelect: () => actions.startCreate(folder, 'file') },
    { label: 'New Folder…', onSelect: () => actions.startCreate(folder, 'folder') },
    { type: 'separator' },
  ]
  if (!isRoot) {
    items.push(
      { label: 'Rename…', kbd: 'F2', disabled: !single, onSelect: () => single && actions.startRename(single.path) },
      { label: `Move to ${trashName()}`, kbd: formatKeys('Mod+Backspace'), danger: true, onSelect: () => void trashEntries(paths.filter((p) => !roots.includes(p))) },
      { type: 'separator' },
    )
  }
  items.push(
    { label: targets.length > 1 ? `Copy ${targets.length} Paths` : 'Copy Path', onSelect: () => void copyPaths(paths, false) },
    { label: 'Copy Relative Path', onSelect: () => void copyPaths(paths, true) },
    { type: 'separator' },
  )
  if (single) {
    items.push(
      { label: `Reveal in ${fileManagerName()}`, onSelect: () => void revealInFinder(single.path) },
      { label: 'Open in Terminal', hint: basename(folder), onSelect: () => void useTerminal.getState().create(folder, { project: root }) },
      { label: 'Find in Folder…', hint: basename(folder), onSelect: () => findInFolder(folder) },
      { type: 'separator' },
    )
  }
  items.push({ label: 'Add to Agent Chat', onSelect: () => void attachPathsToAgent(paths) })
  // Entries feature modules contribute (lib/features.ts FileMenuItem).
  const contributed = fileMenuFor(useContributions.getState().fileMenu, paths, (err) => showToast(errorMessage(err), 'error'))
  if (contributed.length > 0) items.push({ type: 'separator' }, ...contributed)
  const lang = single && !single.isDir ? testLang(single.path) : null
  if (lang) {
    items.push({ type: 'separator' }, { label: 'Run Tests', hint: single!.name, onSelect: () => void runTestsInFile(single!.path) })
    items.push({ label: 'Debug Tests', hint: single!.name, onSelect: () => void debugTestsInFile(single!.path) })
    if (lang === 'go') {
      items.push({ label: 'Profile Tests', hint: single!.name, onSelect: () => void profileTestsInFile(single!.path) })
    }
  }
  if (single && !single.isDir && coverableTests(single.path)) {
    if (!lang) items.push({ type: 'separator' })
    items.push({ label: 'Run Tests with Coverage', hint: single.name, onSelect: () => void coverTestsInFile(single.path) })
  }
  // Debuggers and test runners extensions add for the file's language.
  const runner = single && !single.isDir && extensionTestFile(single.path) ? extensionTestRunnerFor(single.path) : undefined
  const debuggerSpec = single && !single.isDir ? extensionDebuggerFor(single.path) : undefined
  // Python, JavaScript and TypeScript files debug with Flint's own debuggers when no extension claims them.
  const builtin = single && !single.isDir && !debuggerSpec && canDebugFile(single.path, false) ? builtinDebugger(single.path) : null
  const debugHint = debuggerSpec?.label ?? (builtin ? DEBUGGER_LABELS[builtin] : undefined)
  if (runner || debugHint) items.push({ type: 'separator' })
  if (runner) items.push({ label: 'Run Tests', hint: runner.label, onSelect: () => void runTestsInFile(single!.path) })
  if (debugHint) items.push({ label: 'Debug File', hint: debugHint, onSelect: () => void debugFile(single!.path) })
  const history = single && !single.isDir && inRepo(root)
  if (history || changes.length > 0) items.push({ type: 'separator' })
  if (history) items.push({ label: 'Show History', onSelect: () => showFileHistory(single.path) })
  if (changes.length > 0) {
    const gitRoot = changedGroup?.root ?? useGit.getState().root ?? root
    if (changedFile && changedFile.kind !== 'conflicted') {
      const base = changedFile.origPath ? joinPath(gitRoot, changedFile.origPath) : single!.path
      items.push({ label: 'Show Diff', onSelect: () => useEditor.getState().openDiff(gitRoot, single!.path, base) })
    }
    items.push({
      label: changes.length === 1 ? 'Rollback…' : `Rollback ${changes.length} Changed Files…`,
      danger: true,
      onSelect: () => void confirmRollbackIn(changeGroups),
    })
  }
  if (isRoot) {
    items.push({ type: 'separator' }, addProject)
    if (single.path !== roots[0]) {
      items.push({ label: 'Remove from Workspace', onSelect: () => void removeFromWorkspace(single.path) })
    }
  }
  return items
}

/** Whether a workspace folder is in a git repository (the Commit panel's switcher counts every one). */
function inRepo(root: string): boolean {
  const git = useGit.getState()
  return git.folder === root ? git.isRepo : root in git.counts
}

