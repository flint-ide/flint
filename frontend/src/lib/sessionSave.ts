// The send path of the session autosave (store/session.ts, saveSession), without the stores and
// bindings so it can be tested: what is sent to Go, what is skipped, and which problems are told once.
import type { Fit } from './sessionSnapshot'

/** What SessionAPI.Save answers. */
export interface SaveResult {
  saved: boolean
  /** Bytes after redaction. */
  size: number
  limit: number
}

export interface SaverDeps {
  /** SessionAPI.Save. */
  send: (root: string, json: string) => Promise<SaveResult>
  /** Shows text to the user (a toast) and, when log is set, writes it to the log too. */
  report: (text: string, log: boolean) => void
  /** The largest session Go stores (SESSION_LIMIT), quoted when the frontend refuses one itself. */
  limit: number
  /** The text of an error (api/backend errorMessage). */
  describe: (err: unknown) => string
}

export const megabytes = (n: number) => `${(n / (1 << 20)).toFixed(1).replace(/\.0$/, '')} MB`

/**
 * Makes the function that saves a fitted session of a root. Fit.json is sent only when it differs from
 * what was last written and from what Go last refused (an identical resend would be refused again). Two
 * problems are told separately, each once until a save succeeds: the session does not fit (not sent,
 * or refused by Go) and the save failed (an error). The file on disk is never touched by either.
 */
export function sessionSaver(deps: SaverDeps): (root: string, fit: () => Promise<Fit>) => Promise<void> {
  const written = new Map<string, string>() // JSON last written, per root
  const refused = new Map<string, string>() // JSON Go last refused as too large, per root
  let tooLarge = false
  let failed = false

  const notSaved = (size: number, limit: number) => {
    if (tooLarge) return
    tooLarge = true
    deps.report(`Open tabs are no longer being saved: the session is ${megabytes(size)} even after shortening chats (limit ${megabytes(limit)}). The last saved session is kept.`, true)
  }

  return async (root, fit) => {
    try {
      const { size, json } = await fit()
      if (json === undefined) return notSaved(size, deps.limit)
      if (written.get(root) === json || refused.get(root) === json) return
      const res = await deps.send(root, json)
      if (!res.saved) {
        refused.set(root, json)
        return notSaved(res.size, res.limit)
      }
      written.set(root, json)
      refused.delete(root)
      tooLarge = false
      failed = false
    } catch (err) {
      if (!failed) deps.report(`Could not save open tabs: ${deps.describe(err)}`, false)
      failed = true
    }
  }
}
