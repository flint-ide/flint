// What the row menu of a file in a task's change list says (components/tasks/TasksPanel.tsx; Go: tasks_files.go).
// Pure, testable with node:test.

/** The file fields the wording needs (git.FileStat). */
export interface TaskFile {
  path: string
  origPath: string
  added: number
  deleted: number
  binary: boolean
  untracked: boolean
}

/** The task fields the wording needs. */
export interface TaskInfo {
  title: string
  branch: string
  base: string
}

/** "src/a.go", or "old.go → new.go" for a rename. */
export function fileLabel(f: Pick<TaskFile, 'path' | 'origPath'>): string {
  return f.origPath ? `${f.origPath} → ${f.path}` : f.path
}

/**
 * The question "Ask agent why" leaves in the task's chat draft. `outside` names what the file lies outside of
 * (scopeWording's words: "the expected paths", "the requested scope"), or null when it does not.
 */
export function askWhyPrompt(t: Pick<TaskInfo, 'title'>, f: TaskFile, outside: string | null): string {
  const what = f.origPath ? `renamed ${f.origPath} to ${f.path}` : f.untracked ? `added ${f.path}` : `changed ${f.path}`
  let text = `In the task "${t.title}" you ${what}. Why? Explain what you changed in this file and why the task needed it.`
  if (outside) text += ` The file lies outside ${outside}: say why the change had to be made there.`
  return text
}

/** What reverting the file loses, for the confirmation (RevertFile in Go). */
export function revertQuestion(t: TaskInfo, f: TaskFile): string {
  const lines = f.binary ? 'its binary change' : `its change (+${f.added} −${f.deleted} lines)`
  const how = f.origPath
    ? `The rename is undone: ${f.origPath} is restored and ${f.path} is removed.`
    : f.untracked
      ? `The task added it: the file is deleted.`
      : `It goes back to how it was where ${t.branch} left ${t.base}.`
  return (
    `Revert ${fileLabel(f)} in the worktree of "${t.title}"? ${how} The task's work on this file, ${lines}, is lost, ` +
    `uncommitted edits included. If the change is already committed, Flint undoes it with a new commit on ${t.branch}, so a merge carries the undo.`
  )
}

/** The toast after a revert. */
export function revertDone(paths: readonly string[], commit: string): string {
  const files = paths.join(' and ')
  return commit ? `Reverted ${files}; the undo is committed on the task's branch (${commit})` : `Reverted ${files} in the worktree`
}

/** What a file outside the scope lies outside of, in a sentence (TaskChanges.scopeFrom: 'task' or the agent's). */
export function outsideWhat(scope: readonly string[], scopeFrom: string): string {
  const globs = scope.join(', ')
  return scopeFrom === 'task' ? `the task's expected paths (${globs})` : `your requested scope (${globs})`
}
