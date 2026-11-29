// The address of a file on a remote machine's folder
// (docs/design/remote-workspaces-files.md): flint-remote://<machine>/<folder>/<path>,
// the folder and each element of the path percent-encoded. A remote document
// is never a path of this computer: nothing here produces one, and a URI used
// where a local path is expected is refused (rootOf, Go's localPath).

export const REMOTE_SCHEME = 'flint-remote://'

export interface RemoteAddress {
  machine: string
  /** The folder as the machine's daemon serves it (an absolute path on that machine). */
  folder: string
  /** Slash-separated, relative to the folder, '' for the folder itself. */
  path: string
}

const MACHINE = /^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$/
export const MAX_PATH = 4096
export const MAX_NAME = 255
export const MAX_DEPTH = 128

/**
 * Why a path relative to a remote folder is refused, or null (Go: remoteproto.CheckPath,
 * which is the rule): absolute and Windows-style paths, '.' and '..' and empty
 * elements, control and bidi characters, '.git', and sizes.
 */
export function checkRemotePath(path: string): string | null {
  if (path === '') return null
  if (path.length > MAX_PATH || new TextEncoder().encode(path).length > MAX_PATH) return 'path too long'
  if (path.startsWith('/') || path.startsWith('\\')) return 'path must be relative to the folder'
  if (path.includes('\\')) return 'backslashes are not allowed in a path'
  if (/^[A-Za-z]:/.test(path)) return 'a drive letter is not allowed in a path'
  // eslint-disable-next-line no-control-regex
  if (/[\u0000-\u001f\u007f-\u009f\u200b-\u200f\u202a-\u202e\u2028\u2029\u2060-\u2069\ufeff\ufff9-\ufffb]/.test(path)) return 'path has a control character'
  if (path.includes('\ufffd')) return 'path is not valid UTF-8'
  const names = path.split('/')
  if (names.length > MAX_DEPTH) return 'path too deep'
  for (const n of names) {
    if (n === '' || n === '.' || n === '..') return 'path has an empty, . or .. element'
    if (new TextEncoder().encode(n).length > MAX_NAME) return 'a name in the path is too long'
    if (n.toLowerCase() === '.git') return "the repository's internals are not files of the folder"
  }
  return null
}

/** The URI of a file; null when an element of the address is not valid. */
export function remoteUri(a: RemoteAddress): string | null {
  if (!MACHINE.test(a.machine) || !isAbsoluteRemote(a.folder) || checkRemotePath(a.path) !== null) return null
  const path = a.path === '' ? '' : '/' + a.path.split('/').map(encodeURIComponent).join('/')
  return `${REMOTE_SCHEME}${a.machine}/${encodeURIComponent(a.folder)}${path}`
}

const isAbsoluteRemote = (folder: string): boolean => folder.length > 0 && folder.length <= MAX_PATH && folder.startsWith('/')

export function isRemoteUri(s: string): boolean {
  return s.toLowerCase().startsWith(REMOTE_SCHEME)
}

/** The address a URI names; null for anything that is not a well-formed remote URI. */
export function toAddress(uri: string): RemoteAddress | null {
  if (!uri.startsWith(REMOTE_SCHEME)) return null
  const parts = uri.slice(REMOTE_SCHEME.length).split('/')
  if (parts.length < 2) return null
  const [machine, rawFolder, ...rest] = parts
  try {
    const folder = decodeURIComponent(rawFolder)
    const path = rest.map(decodeURIComponent).join('/')
    if (!MACHINE.test(machine) || !isAbsoluteRemote(folder) || checkRemotePath(path) !== null) return null
    return remoteUri({ machine, folder, path }) === uri ? { machine, folder, path } : null // canonical form only
  } catch {
    return null // malformed percent-encoding
  }
}

/** The file name of an address (the folder's own name for the folder). */
export function addressName(a: RemoteAddress): string {
  const from = a.path || a.folder
  return from.slice(from.lastIndexOf('/') + 1)
}
