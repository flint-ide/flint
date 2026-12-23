// Attaching pictures to an agent chat: pasted, dropped, picked, or a file of the
// project. The page scales them, Go checks and keeps them (chat_images.go).
import * as Chat from '../../bindings/flint/agentchatapi'
import * as PreviewAPI from '../../bindings/flint/previewapi'
import { errorMessage } from '../api/backend'
import { attachesAsImage, fitWithin, MAX_BYTES, MAX_EDGE, MAX_FILE_BYTES, MAX_IMAGES, scaledNote, sniffImage, type ChatImageRef } from '../lib/chatImages'
import type { DroppedPath } from '../lib/drop'
import { basename } from '../lib/paths'
import { chatRemoteId, useAgentChat } from './agentChat'
import { openDropped } from './drop'

/** A picture on its way into a message; name is what the user knows it by. */
interface Source {
  name: string
  blob: Blob
}

/** Attaches files as pictures, or says in the message box why not. */
export async function attachImages(chat: string, files: readonly File[]): Promise<void> {
  if (files.length === 0) return
  const why = await refusal(chat)
  if (why) return refuse(chat, `${why}.`)
  await add(chat, files.map((f) => ({ name: f.name || 'image', blob: f })))
}

/** Attaches a file by its path: a picture as one when the agent takes them, anything else by name. */
export async function attachPath(chat: string, path: string): Promise<void> {
  if (!attachesAsImage(path)) return useAgentChat.getState().attach(chat, { path })
  const why = await refusal(chat)
  if (why) {
    useAgentChat.getState().attach(chat, { path })
    return refuse(chat, `${why}: ${basename(path)} is attached by its name only.`)
  }
  try {
    await add(chat, [{ name: path, blob: await readFile(path) }])
  } catch (err) {
    note(chat, `${basename(path)}: ${errorMessage(err)}`)
  }
}

/** Files dropped on a chat's message box: pictures are attached, the rest opens as anywhere else in the window. */
export async function dropOnChat(chat: string, dropped: readonly DroppedPath[]): Promise<void> {
  const images = dropped.filter((d) => !d.dir && attachesAsImage(d.path))
  const rest = dropped.filter((d) => !images.includes(d))
  if (rest.length > 0) await openDropped(rest)
  if (images.length === 0) return
  const why = await refusal(chat)
  if (why) return refuse(chat, `${why}.`)
  const sources: Source[] = []
  for (const { path } of images) {
    try {
      sources.push({ name: basename(path), blob: await readFile(path) })
    } catch (err) {
      note(chat, `${basename(path)}: ${errorMessage(err)}`)
    }
  }
  await add(chat, sources)
}

/** Why the chat's agent takes no pictures; '' also while nobody can tell (a chat to reconnect is asked before its message goes). */
async function refusal(chat: string): Promise<string> {
  if (useAgentChat.getState().sessions[chat]?.dormant) return ''
  return Chat.RefusesImages(chatRemoteId(chat)).catch(() => '') // asked again when the message is sent
}

const refuse = (chat: string, text: string) => useAgentChat.getState().setImageNote(chat, text)
/** Next to what was said of the pictures attached before. */
const note = (chat: string, text: string) => useAgentChat.getState().setImageNote(chat, text, true)

async function readFile(path: string): Promise<Blob> {
  const file = await PreviewAPI.OpenedImage(path)
  if (file.tooLarge || !file.dataUrl) throw new Error('too large to attach')
  const raw = atob(file.dataUrl.slice(file.dataUrl.indexOf(',') + 1))
  return new Blob([Uint8Array.from(raw, (c) => c.charCodeAt(0))])
}

async function add(chat: string, sources: readonly Source[]): Promise<void> {
  for (const { name, blob } of sources) {
    const session = useAgentChat.getState().sessions[chat]
    if (!session) return // closed meanwhile
    if (session.attachments.filter((a) => a.image).length >= MAX_IMAGES) {
      return note(chat, `A message takes at most ${MAX_IMAGES} images.`)
    }
    try {
      const ready = await prepare(basename(name), blob)
      const image: ChatImageRef = await Chat.AddImage(chat, ready.data)
      useAgentChat.getState().attach(chat, { path: name, image })
      if (ready.note) note(chat, ready.note)
    } catch (err) {
      note(chat, `${basename(name)}: ${errorMessage(err)}.`)
    }
  }
}

/** The picture as base64 within Go's limits: as it is, or drawn again when it is too large. */
async function prepare(name: string, blob: Blob): Promise<{ data: string; note: string }> {
  if (blob.size > MAX_FILE_BYTES) throw new Error('too large to attach')
  const mime = sniffImage(new Uint8Array(await blob.slice(0, 12).arrayBuffer()))
  if (!mime) throw new Error('not a PNG, JPEG, GIF or WebP image')
  let bitmap: ImageBitmap
  try {
    bitmap = await createImageBitmap(new Blob([blob], { type: mime }))
  } catch {
    throw new Error('the image is damaged')
  }
  try {
    const size = fitWithin(bitmap.width, bitmap.height, MAX_EDGE)
    if (size.width === bitmap.width && size.height === bitmap.height && blob.size <= MAX_BYTES) return { data: await base64(blob), note: '' }
    const drawn = await draw(bitmap, size, mime)
    return { data: await base64(drawn), note: scaledNote(name, bitmap, size, drawn.type !== 'image/png') }
  } finally {
    bitmap.close()
  }
}

async function draw(bitmap: ImageBitmap, size: { width: number; height: number }, mime: string): Promise<Blob> {
  const canvas = document.createElement('canvas')
  canvas.width = size.width
  canvas.height = size.height
  const ctx = canvas.getContext('2d')
  if (!ctx) throw new Error('the image could not be scaled down')
  ctx.imageSmoothingQuality = 'high'
  ctx.drawImage(bitmap, 0, 0, size.width, size.height)
  if (mime !== 'image/jpeg') {
    const png = await encode(canvas, 'image/png')
    if (png.size <= MAX_BYTES) return png
    // JPEG has no transparency: what was see-through becomes white, not black.
    ctx.globalCompositeOperation = 'destination-over'
    ctx.fillStyle = '#fff'
    ctx.fillRect(0, 0, size.width, size.height)
  }
  for (const quality of [0.92, 0.8, 0.6]) {
    const jpeg = await encode(canvas, 'image/jpeg', quality)
    if (jpeg.size <= MAX_BYTES) return jpeg
  }
  throw new Error('too large to attach')
}

const encode = (canvas: HTMLCanvasElement, type: string, quality?: number) =>
  new Promise<Blob>((resolve, reject) => canvas.toBlob((b) => (b ? resolve(b) : reject(new Error('the image could not be scaled down'))), type, quality))

const base64 = (blob: Blob) =>
  new Promise<string>((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve((reader.result as string).slice((reader.result as string).indexOf(',') + 1))
    reader.onerror = () => reject(new Error('the image could not be read'))
    reader.readAsDataURL(blob)
  })
