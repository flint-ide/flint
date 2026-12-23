// The dev containers in use, for links in their output: a file of the project
// has another name in the container (Go maps what it starts there; what a
// program prints is mapped here, when it is clicked). Framework-free.

/** Workspace folder → its name in its running dev container. */
const folders = new Map<string, string>()

/** Records root's folder in its container; null when it has none (any more). */
export function setContainerFolder(root: string, folder: string | null): void {
  if (folder && folder !== '/') folders.set(root, folder)
  else folders.delete(root)
}

/** The file on this computer that path is in root's container, or null: only the container has it, or there is none. */
export function fromContainer(root: string, path: string): string | null {
  const folder = folders.get(root)
  if (!folder || path.split('/').includes('..')) return null
  if (path === folder) return root
  return path.startsWith(`${folder}/`) ? root + path.slice(folder.length) : null
}
