import { useState } from 'react'
import { ImageOff, X } from 'lucide-react'

export type ChatThumbProps = {
  src: string
  /** Its name: the alternative text and the tooltip. */
  name: string
  /** Size of the box in px. It never changes, so a picture that loads late moves nothing. */
  width: number
  height: number
  /** A click on the picture. */
  onOpen?: () => void
  /** Shows the remove button. */
  onRemove?: () => void
}

/** A small picture of a message, loaded when it scrolls into view; one that is gone keeps its box. */
export function ChatThumb({ src, name, width, height, onOpen, onRemove }: ChatThumbProps) {
  const [gone, setGone] = useState(false)
  return (
    <span className="fui-chat-thumb" style={{ width, height }}>
      {gone ? (
        <span className="fui-chat-thumb-gone" role="img" aria-label={`${name} is no longer kept`} title={`${name} is no longer kept`}>
          <ImageOff aria-hidden />
        </span>
      ) : (
        <button type="button" className="fui-chat-thumb-open" title={name} aria-label={`Show ${name} large`} onClick={onOpen}>
          <img src={src} alt="" loading="lazy" decoding="async" draggable={false} onError={() => setGone(true)} />
        </button>
      )}
      {onRemove && (
        <button type="button" className="fui-chat-thumb-remove" title="Remove" aria-label={`Remove ${name}`} onClick={onRemove}>
          <X aria-hidden />
        </button>
      )}
    </span>
  )
}
