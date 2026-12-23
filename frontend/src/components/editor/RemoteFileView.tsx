import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Button } from '@flint-ide/ui'
import { EditorState, type Extension } from '@codemirror/state'
import { EditorView, type KeyBinding } from '@codemirror/view'
import { indentUnit } from '@codemirror/language'
import { errorMessage } from '../../api/backend'
import { languageFor } from '../../lib/language'
import { minimalChange } from '../../lib/textDiff'
import {
  binaryNotice, changedNotice, conflictDecision, goneNotice, reportedFromStat, unavailableNotice, isNotConnected, readOnlyNotice, saveFailure, saveOutcome, type Reported,
} from '../../lib/remoteFiles'
import { workspaceLine } from '../../lib/remoteWorkspace'
import { registerProblem, registerSaver, registerView, useEditor, type RemoteFileTab } from '../../store/editor'
import { tabHas } from '../../lib/editorKinds'
import { lspActions, lspExtension, type LspHooks } from '../../lib/lsp'
import { breakpointGutter } from '../../lib/breakpointGutter'
import { builtinDebugger } from '../../lib/debugFiles'
import { locationAddress } from '../../lib/remoteCode'
import { remoteUri } from '../../lib/remoteUri'
import { breakpointHooks } from '../../store/debug'
import { breakpointMenu } from '../../store/breakpointMenu'
import { useLsp } from '../../store/lsp'
import { openPeek } from '../../store/codePeek'
import { openContextMenu } from '../../store/contextMenu'
import { confirmAction, showToast } from '../../store/dialog'
import { useSettings } from '../../store/settings'
import { RemoteWorkspaceAPI, connectMachine, machineName, useRemote } from '../../features/remoteworkspace/store'
import { openRemoteDiff } from '../../features/remoteworkspace/diff'
import { refreshChangesIfShown } from '../../features/remoteworkspace/filesStore'
import { remoteLspClient, remoteSaved } from '../../features/remoteworkspace/remoteCode'
import { outlineExtension } from '../../lib/outlineField'
import { hasTreeOutline } from '../../lib/outlineTree'
import { stickyHeaders } from '../../lib/stickyHeaders'
import { crumbTracker } from '../../lib/crumbTracker'
import { Breadcrumbs } from './Breadcrumbs'
import { CodeEditor } from './CodeEditor'

// A file of a remote workspace's folder (docs/design/remote-workspaces-files.md). It builds its editor
// from the same base as a local file (theme, keymap, find, vim, language by file name) and
// nothing else: no language server, run or test gutter, breakpoint, blame, git gutter, AI,
// extension hook or editor snapshot. The text from the machine goes into CodeMirror as text.

interface Loaded {
  content: string
  /** The version the buffer is based on; '' for a file that cannot be saved. */
  version: string
  size: number
  binary: boolean
  readOnly: boolean
}

type Bar = { kind: 'changed'; version: string } | { kind: 'gone' } | { kind: 'unavailable' } | null

const READ_ONLY: Extension = [EditorState.readOnly.of(true), EditorView.editable.of(false)]

export function RemoteFileView({ tab, active }: { tab: RemoteFileTab; active: boolean }) {
  const machine = machineName(tab.machine)
  const known = useSettings((s) => s.settings.machines.some((m) => m.id === tab.machine))
  const status = useRemote((s) => s.statuses[tab.machine])
  const connected = status?.state === 'connected'
  const [file, setFile] = useState<Loaded | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [language, setLanguage] = useState<Extension>([])
  const [bar, setBar] = useState<Bar>(null)
  const view = useRef<EditorView | null>(null)
  const saved = useRef('') // the text the buffer is based on
  const base = useRef('') // its version
  const saving = useRef<Promise<void>>(Promise.resolve())
  const unregisterView = useRef<(() => void) | null>(null)
  useEffect(() => () => unregisterView.current?.(), [])
  const setDirty = useEditor((s) => s.setDirty)

  const load = useCallback(async () => {
    try {
      const [f, lang] = await Promise.all([RemoteWorkspaceAPI.ReadFile(tab.machine, tab.folder, tab.path), languageFor(tab.title)])
      saved.current = f.content
      base.current = f.version
      setLanguage(lang)
      setFile({ content: f.content, version: f.version, size: f.size, binary: f.binary, readOnly: f.readOnly })
      setError(null)
    } catch (err) {
      setError(errorMessage(err))
    }
  }, [tab.machine, tab.folder, tab.path, tab.title])

  // Read once the link is up (a restored tab waits for Connect).
  useEffect(() => {
    if (connected && known && !file) void load()
  }, [connected, known, file, load])

  const crlf = !!file?.content.includes('\r\n')

  // The machine's language server (docs/design/remote-workspaces-code.md): only while the link is up, so a
  // reconnect opens the document again on the machine with the buffer's current text. A document the
  // machine cannot take (binary, over the limit) has none.
  const lspOn = tabHas('remote-file', 'remoteLsp') && connected && !!file && !file.binary
  const lspExt = useMemo(() => {
    if (!lspOn) return []
    const client = remoteLspClient(tab.machine, tab.folder, tab.path)
    if (!client) return []
    const hooks: LspHooks = {
      // Only an address of this machine and folder opens, and only as a remote file tab.
      goTo: (loc) => {
        const a = locationAddress(loc.path, tab.machine, tab.folder)
        if (a) useEditor.getState().openRemoteFile(a, loc.range.start.line + 1)
      },
      showTargets: (targets) => useLsp.getState().showTargets(targets),
      peek: openPeek,
      notify: (message) => showToast(message),
      applyEdit: async () => false, // no multi-file edit is relayed from a machine yet
      menu: (x, y, items, onClose) => openContextMenu(x, y, items.map((it, i) => ({ key: String(i), ...it })), { minWidth: 260, onClose }),
      showCalls: () => undefined,
      showOutline: () => undefined,
      indent: () => {
        const state = view.current?.state
        return { tabSize: state?.tabSize ?? 4, insertSpaces: state ? state.facet(indentUnit) !== '\t' : false }
      },
    }
    return lspExtension(client, hooks)
  }, [lspOn, tab.machine, tab.folder, tab.path])

  // Breakpoints go in the files of the machine's debuggers, keyed by the file's address.
  const uri = remoteUri({ machine: tab.machine, folder: tab.folder, path: tab.path })
  const breakpoints = useMemo(
    () => (uri && tabHas('remote-file', 'remoteBreakpoints') && builtinDebugger(tab.path) ? breakpointGutter(uri, { ...breakpointHooks, menu: breakpointMenu }) : []),
    [uri, tab.path],
  )
  // Breadcrumbs and sticky headers, from the syntax tree alone.
  const outlined = hasTreeOutline(tab.path)
  const crumbs = useMemo(() => crumbTracker(), [])
  const extensions = useMemo(
    () => [language, outlined ? [outlineExtension, stickyHeaders, crumbs.extension] : [], breakpoints, lspExt, file?.readOnly ? READ_ONLY : [], crlf ? EditorState.lineSeparator.of('\r\n') : []],
    [language, outlined, crumbs, breakpoints, lspExt, file?.readOnly, crlf],
  )

  // Saves are chained so two writes cannot land out of order. A save always sends the version the
  // buffer is based on; `over` is the version the machine reported when the user chose Overwrite.
  const save = useCallback(
    (over?: string) => {
      saving.current = saving.current.then(async () => {
        const v = view.current
        if (!v || !file || file.readOnly || file.binary) return
        await tidyBeforeSave(v)
        const text = v.state.sliceDoc()
        try {
          const res = await RemoteWorkspaceAPI.WriteFile(tab.machine, tab.folder, tab.path, text, over ?? base.current)
          if (lspOn) remoteSaved(tab.machine, tab.folder, tab.path)
          saved.current = text
          base.current = res.version
          setBar(null)
          if (v.state.sliceDoc() === text) setDirty(tab.id, false)
          refreshChangesIfShown({ machine: tab.machine, folder: tab.folder })
        } catch (err) {
          const outcome = saveOutcome(errorMessage(err))
          if (outcome.kind === 'conflict') setBar({ kind: 'changed', version: outcome.version })
          showToast(saveFailure(outcome, machine), 'error')
        }
      })
      return saving.current
    },
    [file, lspOn, tab.machine, tab.folder, tab.path, tab.id, machine, setDirty],
  )
  useEffect(() => registerSaver(tab.id, () => save()), [tab.id, save])

  // The tab asks the machine for the file's version when it becomes active and when the window
  // regains focus: a clean buffer is reloaded in place, a dirty one gets the bar.
  const check = useCallback(async () => {
    const v = view.current
    if (!v || !file || file.binary || file.readOnly || !base.current) return
    let reported: Reported
    try {
      reported = reportedFromStat(await RemoteWorkspaceAPI.StatFile(tab.machine, tab.folder, tab.path))
    } catch (err) {
      if (isNotConnected(errorMessage(err))) return // keeps the buffer; Save says so
      if (!/no such file/.test(errorMessage(err))) return // unknown: keep the bar as it is
      reported = { state: 'missing' }
    }
    const dirty = v.state.sliceDoc() !== saved.current
    switch (conflictDecision(base.current, reported, dirty)) {
      case 'same':
        setBar(null)
        break
      case 'gone':
        setBar({ kind: 'gone' })
        break
      case 'unavailable':
        setBar({ kind: 'unavailable' })
        break
      case 'ask':
        setBar({ kind: 'changed', version: reported.state === 'version' ? reported.version : '' })
        break
      case 'reload': {
        try {
          const fresh = await RemoteWorkspaceAPI.ReadFile(tab.machine, tab.folder, tab.path)
          if (fresh.binary || fresh.readOnly || v.state.sliceDoc() !== saved.current) return
          saved.current = fresh.content
          base.current = fresh.version
          applyText(v, fresh.content)
          setDirty(tab.id, false)
        } catch {
          // The next check tries again.
        }
        break
      }
    }
  }, [file, tab.machine, tab.folder, tab.path, tab.id, setDirty])
  const checkRef = useRef(check)
  checkRef.current = check
  useEffect(() => {
    if (active) void checkRef.current()
  }, [active])
  useEffect(() => {
    const onFocus = () => active && void checkRef.current()
    window.addEventListener('focus', onFocus)
    return () => window.removeEventListener('focus', onFocus)
  }, [active])

  const compare = async () => {
    const v = view.current
    if (!v) return
    try {
      const fresh = await RemoteWorkspaceAPI.ReadFile(tab.machine, tab.folder, tab.path)
      if (fresh.binary || fresh.readOnly) return showToast('The file on the machine is too large or binary to compare', 'error')
      openRemoteDiff({ title: tab.title, path: tab.path, base: fresh.content, current: v.state.sliceDoc(), baseLabel: machine, label: 'This tab' })
    } catch (err) {
      showToast(errorMessage(err), 'error')
    }
  }
  const reload = async () => {
    const v = view.current
    if (!v || !(await confirmAction(`Discard your edits to ${tab.title} and reload it from ${machine}?`, 'Reload'))) return
    try {
      const fresh = await RemoteWorkspaceAPI.ReadFile(tab.machine, tab.folder, tab.path)
      if (fresh.binary || fresh.readOnly) return setFile(null) // shows what it now is
      applyText(v, fresh.content)
      saved.current = fresh.content
      base.current = fresh.version
      setDirty(tab.id, false)
      setBar(null)
    } catch (err) {
      showToast(errorMessage(err), 'error')
    }
  }

  const onReady = useCallback(
    (v: EditorView) => {
      view.current = v
      unregisterView.current?.()
      unregisterView.current = registerView(tab.id, v)
    },
    [tab.id],
  )
  const keys = useMemo<KeyBinding[]>(() => [{ key: 'Mod-s', preventDefault: true, run: () => (void save(), true) }], [save])
  const onDocChange = useCallback(() => {
    const state = view.current?.state
    if (!state) return
    const length = state.doc.length + (state.doc.lines - 1) * (state.lineBreak.length - 1)
    setDirty(tab.id, !(length === saved.current.length && state.sliceDoc() === saved.current))
  }, [tab.id, setDirty])

  // Said in the tab below; a peek of this file says it too.
  const problem = !known || (!file && !connected) ? `Not connected to ${machine}` : !file ? error : file.binary ? binaryNotice(machine) : null
  useEffect(() => (problem === null ? undefined : registerProblem(tab.id, problem)), [tab.id, problem])

  if (!known) return <div className="placeholder error">{tab.machine} is no longer in Settings ▸ Machines.</div>
  if (!file) {
    if (!connected) {
      return (
        <div className="placeholder">
          <p>Not connected to {machine}. {workspaceLine(status)}</p>
          <Button size="sm" variant="primary" onClick={() => void connectMachine(tab.machine)}>Connect</Button>
        </div>
      )
    }
    return error ? <div className="placeholder error selectable">{error}</div> : <div className="placeholder">Loading…</div>
  }
  if (file.binary) return <div className="placeholder">{binaryNotice(machine)}</div>

  return (
    <div className="remote-file">
      {file.readOnly && <div className="remote-file-bar" role="status">{readOnlyNotice(file.size, machine)}</div>}
      {!connected && !file.readOnly && (
        <div className="remote-file-bar" role="status">
          Not connected to {machine}: your edits are kept in this tab.
          <Button size="sm" variant="plain" onClick={() => void connectMachine(tab.machine)}>Connect</Button>
        </div>
      )}
      {bar?.kind === 'changed' && (
        <div className="remote-file-bar warn" role="alert">
          <span>{changedNotice(machine)}</span>
          <Button size="sm" variant="plain" onClick={() => void compare()}>Compare</Button>
          <Button size="sm" variant="plain" onClick={() => void reload()}>Reload</Button>
          <Button size="sm" variant="plain" onClick={() => void save(bar.version)} disabled={!bar.version}>Overwrite</Button>
        </div>
      )}
      {bar?.kind === 'unavailable' && <div className="remote-file-bar warn" role="alert">{unavailableNotice(machine)}: your buffer is kept, and it cannot be saved here.</div>}
      {bar?.kind === 'gone' && <div className="remote-file-bar warn" role="alert">{goneNotice(machine)}: your buffer is kept, and it cannot be saved here.</div>}
      {outlined && <Breadcrumbs tracker={crumbs} path={tab.path} />}
      <div className="remote-file-editor">
        <CodeEditor fileCommands initialDoc={file.content} language={extensions} keys={keys} reveal={tab.reveal} active={active} onDocChange={onDocChange} onReady={onReady} />
      </div>
    </div>
  )
}

const TIDY_TIMEOUT_MS = 3000

/** Format on save, with the machine's formatter, when it is on and the language server has one; never waits long. */
async function tidyBeforeSave(view: EditorView): Promise<void> {
  const actions = lspActions(view)
  if (!actions || !useSettings.getState().settings.editor.formatOnSave) return
  await Promise.race([actions.format(true), new Promise((resolve) => setTimeout(resolve, TIDY_TIMEOUT_MS))])
}

/** Replaces the document with text by the smallest change, in the document's own line separator. */
function applyText(v: EditorView, text: string): void {
  const change = minimalChange(v.state.doc.toString(), text.replace(/\r\n/g, '\n'))
  if (change) v.dispatch({ changes: { ...change, insert: change.insert.replace(/\n/g, v.state.lineBreak) }, userEvent: 'external' })
}
