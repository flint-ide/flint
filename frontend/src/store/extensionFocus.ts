import { useEffect, useRef } from 'react'
import { createStore } from '../lib/store'
import { extensionCardId } from '../lib/lspSuggestion'
import { useEditor } from './editor'

/** The extension a suggestion asked to see in Settings ▸ Extensions (null: none). */
interface FocusState {
  id: string | null
  /** Counts requests, so asking for the same extension twice scrolls twice. */
  nonce: number
}

export const useExtensionFocus = createStore<FocusState>(() => ({ id: null, nonce: 0 }))

/**
 * Opens Settings ▸ Extensions at the extension's card. This installs nothing:
 * the card's Install… button is the normal install flow, with its permission
 * prompt.
 */
export function showExtensionInSettings(id: string): void {
  useExtensionFocus.setState((s) => ({ id, nonce: s.nonce + 1 }))
  useEditor.getState().openSettings('extensions')
}

/** For a card of extension `id`: its element id, a ref, and whether it was asked for (it scrolls into view then). */
export function useFocusedExtensionCard(id: string): { elementId: string; ref: React.RefObject<HTMLDivElement | null>; focused: boolean } {
  const asked = useExtensionFocus((s) => s.id)
  const nonce = useExtensionFocus((s) => s.nonce)
  const ref = useRef<HTMLDivElement>(null)
  const focused = asked === id
  useEffect(() => {
    if (focused) ref.current?.scrollIntoView?.({ block: 'center', behavior: 'smooth' })
  }, [focused, nonce])
  return { elementId: extensionCardId(id), ref, focused }
}
