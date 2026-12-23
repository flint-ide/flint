import { memo, useState } from 'react'
import { ChatThumb } from '@flint-ide/ui'
import { LargeImage } from '../ui/LargeImage'
import { imageURL, THUMB_HEIGHT, thumbWidth, type ChatImageRef } from '../../lib/chatImages'
import { basename } from '../../lib/paths'

/** A picture of a chat, small in the transcript and large on a click. */
// memo: streaming must not touch the pictures of earlier messages.
export const ChatImage = memo(function ChatImage({ image, name }: { image: ChatImageRef; name: string }) {
  const [large, setLarge] = useState(false)
  return (
    <>
      <ChatThumb src={imageURL(image.id)} name={basename(name)} width={thumbWidth(image)} height={THUMB_HEIGHT} onOpen={() => setLarge(true)} />
      {large && <LargeImage name={basename(name)} url={imageURL(image.id)} onClose={() => setLarge(false)} />}
    </>
  )
})

const DRAFT_SIZE = 48

/** The same picture in the message box, before it is sent. */
export function DraftImage({ image, name, onRemove }: { image: ChatImageRef; name: string; onRemove: () => void }) {
  const [large, setLarge] = useState(false)
  return (
    <>
      <ChatThumb src={imageURL(image.id)} name={basename(name)} width={DRAFT_SIZE} height={DRAFT_SIZE} onOpen={() => setLarge(true)} onRemove={onRemove} />
      {large && <LargeImage name={basename(name)} url={imageURL(image.id)} onClose={() => setLarge(false)} />}
    </>
  )
}
