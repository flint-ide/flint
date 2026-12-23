// The one Esc binding of the editor's AI features, so their order is explicit:
// a shown suggestion or prediction is dismissed first; only then does Esc close
// the inline edit prompt (and stop a running agent). Framework-free so it is testable.

/** A key handler: true when it took the key. */
export type KeyHandler<V> = (view: V) => boolean

/** Esc: the first handler that has something to dismiss or close takes it. */
export function escapeKey<V>(...handlers: KeyHandler<V>[]): KeyHandler<V> {
  return (view) => handlers.some((h) => h(view))
}
