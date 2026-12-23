import { isWithin } from './fileTree'
import { dirname, joinPath } from './paths'

/** One letter per git status kind: the Commit panel and the file tree. */
export const KIND_LETTER: Record<string, string> = {
  modified: 'M', added: 'A', deleted: 'D', renamed: 'R', copied: 'C',
  typechange: 'T', untracked: 'U', conflicted: '!',
}

/** Words for the tooltip and screen readers. */
export const KIND_LABEL: Record<string, string> = {
  modified: 'Modified', added: 'Added', deleted: 'Deleted', renamed: 'Renamed', untracked: 'Untracked', conflicted: 'Conflicted',
}

/** What a folder shows when its changes differ: conflict first, then modified, then new. */
const FOLDER_RANK = ['untracked', 'added', 'renamed', 'modified', 'conflicted']

/** Absolute path → kind (an `.change-<kind>` class exists for each); only changed files and their folders. */
export type ChangeMap = ReadonlyMap<string, string>

interface Repo {
  root: string
  files: readonly { path: string; kind: string; origPath?: string }[]
}

/** Copy and type change have no colour of their own: they read as added and modified. */
const toTone = (kind: string) => (kind === 'copied' ? 'added' : kind === 'typechange' ? 'modified' : kind)

/**
 * Maps every changed file, and every folder above it, to a kind. Pure: built once per status
 * change, then looked up per row. A repository nested in another owns its subtree. Git lists
 * untracked files one by one (`--untracked-files=all`); a trailing slash (a nested repository)
 * marks the folder itself.
 */
export function changeMap(repos: readonly Repo[]): ChangeMap {
  const map = new Map<string, string>()
  for (const repo of repos) {
    for (const f of repo.files) {
      const abs = joinPath(repo.root, f.path.replace(/\/$/, ''))
      if (repos.some((o) => o.root !== repo.root && o.root.length > repo.root.length && isWithin(o.root, abs))) continue
      const kind = toTone(f.kind)
      map.set(abs, kind)
      if (kind === 'deleted') continue // gone from disk, so it colours no folder
      for (let dir = dirname(abs); dir.length >= repo.root.length && isWithin(repo.root, dir); dir = dirname(dir)) {
        const old = map.get(dir)
        if (!old || FOLDER_RANK.indexOf(kind) > FOLDER_RANK.indexOf(old)) map.set(dir, kind)
        if (dir === repo.root) break
      }
    }
  }
  return map
}
