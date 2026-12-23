import { useEffect, useMemo, useState } from 'react'
import { Button, Checkbox, DiffStat, FormActions, ToolDiff } from '@flint-ide/ui'
import { ChevronDown, ChevronRight } from '@flint-ide/ui/icons'
import type { Diff, KeptFile, Preview, Result } from '../../../bindings/flint/internal/features/rewind/models'
import { errorMessage } from '../../api/backend'
import { FileIcon } from '../../components/icons/FileIcon'
import { Modal } from '../../components/layout/Modal'
import { countLines, previewLines, useHunks } from '../../lib/editDiff'
import { basename, dirname } from '../../lib/paths'
import { useAgentChat } from '../../store/agentChat'
import { changeWords, conversationWords, files, keptWords, LIMITS, picksOf, sinceWords, sortFiles, whyWords, type PlannedFile } from './rewind'
import { closeRewind, hasUnsaved, loadDiff, loadPreview, openEarlier, restoreFiles, undoGoingBack, useRewind } from './store'

const MAX_DIFF_LINES = 200

/** Go Back to Here…, for the message useRewind names. */
export function RewindDialog() {
  const open = useRewind((s) => s.open)
  return open && <RewindFor key={open.turn} chat={open.chat} turn={open.turn} />
}

function RewindFor({ chat, turn }: { chat: string; turn: string }) {
  const session = useAgentChat((s) => s.sessions[chat])
  const [preview, setPreview] = useState<Preview | null>(null)
  const [ticked, setTicked] = useState<ReadonlySet<string>>(new Set())
  const [withFiles, setWithFiles] = useState(true)
  const [withChat, setWithChat] = useState(true)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [result, setResult] = useState<Result | null>(null)

  useEffect(() => {
    let current = true
    loadPreview(chat, turn).then(
      (p) => {
        if (!current) return
        setPreview(p)
        setTicked(new Set(sortFiles(p.files, hasUnsaved).agents.map((f) => f.path)))
        // Quoting is not going back: it is offered, not chosen.
        setWithChat(p.conversation !== 'text')
      },
      (err) => current && setError(errorMessage(err)),
    )
    return () => {
      current = false
    }
  }, [chat, turn])

  const { agents, others } = useMemo(() => sortFiles(preview?.files ?? [], hasUnsaved), [preview])
  if (!session) return null
  if (result) return <Done chat={chat} result={result} />

  const toggle = (path: string, on: boolean) => setTicked((s) => { const next = new Set(s); if (on) next.add(path); else next.delete(path); return next })
  const any = agents.length + others.length > 0
  const chosen = withFiles ? ticked.size : 0
  const run = async () => {
    if (!preview) return
    setBusy(true)
    setError('')
    try {
      // The conversation first, so a chat that does not open leaves the files alone too.
      if (withChat) {
        await openEarlier(session, preview)
        // It is open: trying again after an error with the files must not open another.
        setWithChat(false)
      }
      const picks = withFiles ? picksOf([...agents, ...others], ticked) : []
      if (picks.length) setResult(await restoreFiles(chat, turn, picks))
      else closeRewind()
    } catch (err) {
      setError(errorMessage(err))
      setBusy(false)
    }
  }
  const row = (f: PlannedFile) => (
    <FileRow key={f.path} chat={chat} turn={turn} file={f} ticked={withFiles && ticked.has(f.path)} disabled={!withFiles || busy} onTick={(on) => toggle(f.path, on)} />
  )
  const since = preview ? sinceWords(preview) : ''

  return (
    <Modal title="Go Back to Here" onClose={closeRewind} className="rewind-dialog">
      {preview?.text && <p className="rewind-message" title={preview.text}>{preview.text}</p>}
      {!preview && !error && <p className="muted">Comparing files…</p>}
      {preview && (
        <div className="rewind-body">
          <Checkbox label="Files" checked={withFiles && any} disabled={!any || busy} onCheckedChange={setWithFiles} />
          <div className="rewind-part rewind-files">
            {!any && <p className="muted">{preview.note ? `Nothing can be brought back: ${preview.note}.` : preview.kept.length ? 'No file can be brought back.' : 'No file changed since this message.'}</p>}
            {agents.map(row)}
            {others.length > 0 && <p className="rewind-group">Left alone unless you tick them</p>}
            {others.map(row)}
            {preview.kept.length > 0 && <p className="rewind-group">Flint can't bring these back</p>}
            {preview.kept.map((f) => <KeptRow key={f.path} file={f} />)}
            {preview.partial && <p className="muted">More files may have changed than are listed.</p>}
          </div>
          {any && (
            <div className="rewind-part">
              {since && <p className="muted">{since}</p>}
              <p className="muted">{LIMITS}</p>
            </div>
          )}
          <Checkbox label="Conversation" checked={withChat} disabled={busy} onCheckedChange={setWithChat} />
          <div className="rewind-part">
            <p className="muted">{conversationWords(preview.conversation, session.agent)}</p>
          </div>
        </div>
      )}
      {error && <p className="rewind-error" role="alert">{error}</p>}
      <FormActions align="end">
        <Button variant="plain" onClick={closeRewind}>Cancel</Button>
        <Button variant="primary" disabled={!preview || busy || (chosen === 0 && !withChat)} onClick={() => void run()}>
          {busy ? 'Going back…' : 'Go Back'}
        </Button>
      </FormActions>
    </Modal>
  )
}

/** A file's name with its folder muted, as in the lists of changes. */
function Name({ name }: { name: string }) {
  // name is relative to the chat's folder, so a file right in it has no folder to show.
  const dir = /[\\/]/.test(name) ? dirname(name) : ''
  return (
    <>
      <FileIcon name={basename(name)} />
      <span className="rewind-name">{basename(name)}</span>
      {dir && <span className="rewind-dir">{dir}</span>}
    </>
  )
}

function KeptRow({ file }: { file: KeptFile }) {
  return (
    <div className="rewind-file" title={file.path}>
      <span className="rewind-head" data-static>
        <Name name={file.name} />
        <span className="rewind-note">{keptWords(file.reason)}</span>
      </span>
    </div>
  )
}

function FileRow(props: { chat: string; turn: string; file: PlannedFile; ticked: boolean; disabled: boolean; onTick: (on: boolean) => void }) {
  const { chat, turn, file, ticked, disabled, onTick } = props
  const [open, setOpen] = useState(false)
  const note = whyWords(file.why) || changeWords(file.change)
  return (
    <>
      <div className="rewind-file">
        <Checkbox aria-label={`Bring back ${file.name}`} checked={ticked} disabled={disabled} onCheckedChange={onTick} />
        <button type="button" className="rewind-head" aria-expanded={open} title={file.path} onClick={() => setOpen(!open)}>
          <Name name={file.name} />
          {note && <span className="rewind-note" title={note}>{note}</span>}
          {open ? <ChevronDown size={12} aria-hidden /> : <ChevronRight size={12} aria-hidden />}
        </button>
      </div>
      {open && <FileDiff chat={chat} turn={turn} file={file} />}
    </>
  )
}

function FileDiff({ chat, turn, file }: { chat: string; turn: string; file: PlannedFile }) {
  const [diff, setDiff] = useState<Diff | null>(null)
  const [error, setError] = useState('')
  useEffect(() => {
    let current = true
    loadDiff(chat, turn, file.path).then((d) => current && setDiff(d), (err) => current && setError(errorMessage(err)))
    return () => {
      current = false
    }
  }, [chat, turn, file.path])
  if (error) return <p className="rewind-diff muted">{error}</p>
  if (!diff) return null
  if (diff.binary) return <p className="rewind-diff muted">Not a text file.</p>
  if (diff.large) return <p className="rewind-diff muted">Too large to show here.</p>
  if (file.change === 'mode') return <p className="rewind-diff muted">Only whether it can be run changes.</p>
  return <TextDiff now={diff.now} then={diff.then} />
}

/** What going back changes in the text: red goes, green comes back. */
function TextDiff({ now, then }: { now: string; then: string }) {
  const diffs = useMemo(() => [{ path: '', oldText: now, newText: then }], [now, then])
  const hunks = useHunks(diffs)
  if (!hunks) return null
  const lines = previewLines(diffs[0], hunks[0], MAX_DIFF_LINES)
  const { add, del } = countLines(hunks)
  return (
    <div className="rewind-diff">
      <ToolDiff header={<DiffStat added={add} removed={del} />} lines={lines.slice(0, MAX_DIFF_LINES)} truncated={lines.length > MAX_DIFF_LINES} />
    </div>
  )
}

function Done({ chat, result }: { chat: string; result: Result }) {
  const undo = async () => {
    await undoGoingBack(chat, result.step)
    closeRewind()
  }
  return (
    <Modal title={result.restored.length ? `Brought back ${files(result.restored.length)}` : 'No file was brought back'} onClose={closeRewind} className="rewind-dialog">
      {result.left.length > 0 && (
        <div className="rewind-body">
          <p className="rewind-group">Left alone</p>
          {result.left.map((l) => (
            <div key={l.path} className="rewind-file" title={l.path}>
              <span className="rewind-head" data-static>
                <Name name={basename(l.path)} />
                <span className="rewind-note" title={l.reason}>{l.reason}</span>
              </span>
            </div>
          ))}
        </div>
      )}
      <FormActions align="end">
        {result.step && <Button variant="plain" onClick={() => void undo()}>Undo</Button>}
        <Button variant="primary" onClick={closeRewind}>Done</Button>
      </FormActions>
    </Modal>
  )
}
