// Pictures in agent chats (docs/design/chat-images.md): what may be attached, how
// it is scaled before Go gets it, and the box it is shown in.
import { basename } from './paths'

/** A picture in a chat, named by its reference (mirrors Go's agentsession.Image). */
export interface ChatImageRef {
  id: string
  width: number
  height: number
}

/** The most one message takes, as in Go (maxChatImages). */
export const MAX_IMAGES = 10
/** The longest side sent: past it the models scale a picture down themselves, or refuse it in a conversation with many. */
export const MAX_EDGE = 2000
/** What Go takes (chatimage.MaxBytes): 5 MB as base64. */
export const MAX_BYTES = 3_750_000
/** The largest file read at all. */
export const MAX_FILE_BYTES = 50 << 20

const FORMATS: Record<string, string> = { png: 'image/png', jpg: 'image/jpeg', jpeg: 'image/jpeg', gif: 'image/gif', webp: 'image/webp' }

/** The formats the file picker offers. */
export const IMAGE_ACCEPT = 'image/png,image/jpeg,image/gif,image/webp'

/** Whether a file's name promises a picture that can be attached; its content decides (sniffImage). An SVG can hold a script and is a text file for an agent. */
export const attachesAsImage = (path: string): boolean => extension(path) in FORMATS

function extension(path: string): string {
  const name = basename(path)
  return name.includes('.') ? name.slice(name.lastIndexOf('.') + 1).toLowerCase() : ''
}

/** The MIME type the first bytes of a file tell, null for anything that is no picture an agent takes. */
export function sniffImage(head: Uint8Array): string | null {
  const text = String.fromCharCode(...head.subarray(0, 12))
  if (text.startsWith('\x89PNG\r\n\x1a\n')) return FORMATS.png
  if (text.startsWith('\xff\xd8\xff')) return FORMATS.jpg
  if (text.startsWith('GIF87a') || text.startsWith('GIF89a')) return FORMATS.gif
  if (text.startsWith('RIFF') && text.slice(8) === 'WEBP') return FORMATS.webp
  return null
}

/** width × height with the longest side at most max, never larger than it was. */
export function fitWithin(width: number, height: number, max: number): { width: number; height: number } {
  const scale = Math.min(1, max / Math.max(width, height))
  return { width: Math.max(1, Math.round(width * scale)), height: Math.max(1, Math.round(height * scale)) }
}

/** What the message box says about a picture that was changed before sending, '' when nothing was lost. */
export function scaledNote(name: string, from: { width: number; height: number }, to: { width: number; height: number }, compressed: boolean): string {
  if (from.width !== to.width || from.height !== to.height) return `${name} was scaled down from ${from.width} × ${from.height} to ${to.width} × ${to.height}.`
  return compressed ? `${name} was compressed to fit in a message.` : ''
}

/**
 * The files of a paste that become pictures. Text wins (a table copied from a
 * spreadsheet brings a picture of itself), unless it is only the name of a file
 * copied in the file manager.
 */
export function pastedImages<F extends { name: string; type: string }>(files: readonly F[], text: string): F[] {
  const images = files.filter((f) => f.type.startsWith('image/'))
  const typed = text.trim()
  return typed === '' || images.some((f) => f.name === typed || typed.endsWith('/' + f.name)) ? images : []
}

/** A tool's output without the lines that stand for the pictures shown next to it. */
export const withoutImageMarks = (output = ''): string =>
  output
    .split('\n')
    .filter((l) => l !== '[image]')
    .join('\n')

/** Height of a picture in the transcript, in px; its width follows from its shape. */
export const THUMB_HEIGHT = 96

/** The width of its box, known before the picture is loaded so nothing moves when it is. */
export function thumbWidth(image: { width: number; height: number }): number {
  if (!(image.width > 0 && image.height > 0)) return THUMB_HEIGHT
  return Math.min(220, Math.max(48, Math.round((image.width / image.height) * THUMB_HEIGHT)))
}

/** Where the window reads it: Go serves only what it kept (chatimage.Route). */
export const imageURL = (id: string): string => `/chat-image/${id}`
