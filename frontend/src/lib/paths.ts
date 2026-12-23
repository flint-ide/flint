// Arithmetic on the absolute paths Go hands out, as this computer writes them:
// /src/app/a.go, or C:\src\app\a.go and \\server\share\a.go on Windows. The path
// itself says which rules apply, so nothing here asks for the system, and on
// macOS and Linux a "\" stays part of a name. Paths relative to a folder (from
// Git, the search, quick-open) have "/" on every system.

const DRIVE = /^[A-Za-z]:[\\/]/

const isWindowsPath = (p: string): boolean => DRIVE.test(p) || p.startsWith('\\\\')

/** p with "/" between names, for rules written that way; not a path to hand to Go. */
export const slashed = (p: string): string => (isWindowsPath(p) ? p.replace(/\\/g, '/') : p)

export const isAbsolute = (p: string): boolean => p.startsWith('/') || isWindowsPath(p)

const lastSeparator = (p: string): number => slashed(p).lastIndexOf('/')

/** The name of the file or folder ('' for a path that ends in a separator). */
export const basename = (p: string): string => p.slice(lastSeparator(p) + 1)

/** The name to show for a folder: without a trailing separator, and a drive or "/" as it is. */
export function folderName(p: string): string {
  const name = basename(p.replace(isWindowsPath(p) ? /[\\/]+$/ : /\/+$/, ''))
  return name === '' || /^[A-Za-z]:$/.test(name) ? p : name
}

/** The folder p is in; a drive (C:\) and "/" are their own. */
export function dirname(p: string): string {
  const cut = lastSeparator(p)
  return p.slice(0, DRIVE.test(p) ? Math.max(cut, 3) : Math.max(cut, 1))
}

/** The absolute path of rel, which is relative to base and has "/" between names. */
export function joinPath(base: string, rel: string): string {
  if (isWindowsPath(base)) return `${base.replace(/[\\/]$/, '')}\\${rel.replace(/\//g, '\\')}`
  return `${base.replace(/\/$/, '')}/${rel}`
}

/** rel resolved against base ("." and ".." applied); an absolute one stays as it is. */
export function resolvePath(base: string, rel: string): string {
  if (isAbsolute(rel)) return rel
  const windows = isWindowsPath(base)
  const share = windows && !DRIVE.test(base)
  const fixed = windows ? (share ? 2 : 1) : 0 // the drive, or the server and share, which ".." can't leave
  const out: string[] = []
  for (const name of `${slashed(base)}/${windows ? rel.replace(/\\/g, '/') : rel}`.split('/')) {
    if (name === '' || name === '.') continue
    if (name !== '..') out.push(name)
    else if (out.length > fixed) out.pop()
  }
  if (!windows) return `/${out.join('/')}`
  if (share) return `\\\\${out.join('\\')}`
  return out.length === 1 ? `${out[0]}\\` : out.join('\\')
}

/** Windows ignores case, and both separators mean the same. */
const comparable = (p: string): string => (isWindowsPath(p) ? slashed(p).toLowerCase() : p)

/** Whether path is base itself or lies under it. */
export function isWithin(base: string, path: string): boolean {
  const b = comparable(base)
  const p = comparable(path)
  return p === b || p.startsWith(b.endsWith('/') ? b : `${b}/`)
}

/** path relative to base with "/" between names, '' for base itself; null when it is outside. */
export function relativeTo(base: string, path: string): string | null {
  if (!isWithin(base, path)) return null
  return slashed(path).slice(slashed(base).replace(/\/$/, '').length + 1)
}
