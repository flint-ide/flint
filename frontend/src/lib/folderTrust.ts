/** A folder's Restricted Mode state, as Go's Workspace.FolderTrust reports it. */
export interface FolderTrustState {
  /** Restricted Mode is off. */
  trusted: boolean
  /** A sandboxed agent task wrote the folder: Trust Folder always refuses it, so it is not offered. */
  sandboxed: boolean
}

/** Go's answer read defensively: anything unexpected is restricted (Go stays the authority). */
export function folderTrust(v: unknown): FolderTrustState {
  const o = (v && typeof v === 'object' ? v : {}) as Record<string, unknown>
  return { trusted: o.trusted === true, sandboxed: o.sandboxed === true }
}

/**
 * Why a sandboxed task's worktree stays in Restricted Mode, and what to do instead. The banner shows it
 * before anyone tries Trust Folder, and the command palette's Trust Folder shows it rather than Go's refusal
 * (whose wording the command line wraps).
 */
export const SANDBOXED_TRUST_NOTE =
  'A sandboxed agent wrote this worktree, so Flint runs none of its code outside the sandbox and it cannot be trusted. ' +
  'Review the task in Agent Tasks and merge its branch into a checkout you trust to run its code there.'
