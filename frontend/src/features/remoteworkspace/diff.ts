import { useEditor } from '../../store/editor'

/** The view of a remote workspace's read-only diff (RemoteDiffView), contributed as a tab kind. */
export const REMOTE_DIFF_VIEW = 'remote-diff'

export interface RemoteDiffData {
  path: string
  /** The left and right sides' text: held in memory with the tab, never saved with the session. */
  base: string
  current: string
  baseLabel: string
  label: string
  /** The sides were too large or binary to compare. */
  note?: string
}

let seq = 0

/** Opens a read-only diff of two texts that came from a remote machine or from a buffer. */
export function openRemoteDiff(d: Omit<RemoteDiffData, never> & { title: string }): void {
  const { title, ...data } = d
  useEditor.getState().openContributed(REMOTE_DIFF_VIEW, `diff-${++seq}`, `Δ ${title}`, data satisfies RemoteDiffData)
}

export function coerceDiff(v: unknown): RemoteDiffData | null {
  const d = v as Partial<RemoteDiffData> | null
  if (!d || typeof d.path !== 'string' || typeof d.base !== 'string' || typeof d.current !== 'string') return null
  return { path: d.path, base: d.base, current: d.current, baseLabel: String(d.baseLabel ?? ''), label: String(d.label ?? ''), note: typeof d.note === 'string' ? d.note : undefined }
}
