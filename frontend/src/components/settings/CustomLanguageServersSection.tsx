import { useEffect, useState } from 'react'
import { flushSettings, useSettings } from '../../store/settings'
import { errorMessage } from '../../api/backend'
import {
  EMPTY_CUSTOM_SERVER,
  formatLines,
  MAX_CUSTOM_LANGUAGE_SERVERS,
  parseLines,
  withEntry,
  withoutEntry,
  type CustomLanguageCheck,
  type CustomLanguageServer,
} from '../../lib/customLanguageServers'
import * as SettingsAPI from '../../../bindings/flint/settingsapi'
import { settings as models } from '../../wails/models'
import { CheckedField, Row } from './fields'
import { Button, Input, Textarea } from '@flint-ide/ui'
import { pathName } from '../../lib/platform'

/** Go's verdict on every entry of a list, in order (the same check Save runs). */
const checkList = (list: CustomLanguageServer[]): Promise<CustomLanguageCheck[]> =>
  SettingsAPI.CheckCustomLanguageServers(list.map((c) => models.CustomLanguageServer.createFrom(c)))

/** Settings ▸ Language Servers ▸ Custom language servers: list, edit, check, remove and add. */
export function CustomLanguageServersSection() {
  const list = useSettings((s) => s.settings.customLanguageServers)
  const [checks, setChecks] = useState<CustomLanguageCheck[]>([])
  useEffect(() => {
    let current = true
    checkList(list).then((c) => current && setChecks(c), () => current && setChecks([]))
    return () => {
      current = false
    }
  }, [list])
  return (
    <>
      <h3>Custom language servers</h3>
      <p className="muted settings-note">
        Any language server that talks over stdin and stdout: name the language, its file types and the command. Flint's own languages above
        always win for their file types, and a custom server wins over one from an extension. Custom servers start only in trusted folders.
      </p>
      {list.map((entry, index) => (
        <EntryRows key={entry.language} entry={entry} index={index} list={list} check={checks[index]} />
      ))}
      {list.length < MAX_CUSTOM_LANGUAGE_SERVERS && <AddEntry list={list} />}
    </>
  )
}

/** One saved entry: its fields (each checked by Go before it is saved), its note and Remove. */
function EntryRows({ entry, index, list, check }: { entry: CustomLanguageServer; index: number; list: CustomLanguageServer[]; check?: CustomLanguageCheck }) {
  const update = useSettings((s) => s.update)
  const verdict = (change: Partial<CustomLanguageServer>) => checkList(withEntry(list, index, change)).then((c) => c[index]?.error ?? '')
  const commit = (change: Partial<CustomLanguageServer>) => {
    update((s) => ({ customLanguageServers: withEntry(s.customLanguageServers, index, change) }))
    void flushSettings()
  }
  const remove = () => {
    update((s) => ({ customLanguageServers: withoutEntry(s.customLanguageServers, index) }))
    void flushSettings()
  }
  const name = entry.label || entry.language
  return (
    <>
      <h4>{name}</h4>
      <Row label="Language" hint="An id: lowercase letters, digits and dashes.">
        <CheckedField value={entry.language} check={(language) => verdict({ language })} onCommit={(language) => commit({ language })} />
      </Row>
      <Row label="Name" hint="Shown in messages; empty uses the id.">
        <CheckedField value={entry.label} placeholder={entry.language} check={(label) => verdict({ label })} onCommit={(label) => commit({ label })} />
      </Row>
      <Row label="Extensions" hint="One per line, with the dot (.ex).">
        <CheckedField
          multiline
          value={formatLines(entry.extensions)}
          check={(text) => verdict({ extensions: parseLines(text) })}
          onCommit={(text) => commit({ extensions: parseLines(text) })}
        />
      </Row>
      <Row label="File names" hint="One per line, exact names (mix.lock).">
        <CheckedField
          multiline
          value={formatLines(entry.filenames)}
          check={(text) => verdict({ filenames: parseLines(text) })}
          onCommit={(text) => commit({ filenames: parseLines(text) })}
        />
      </Row>
      <Row label="Command" hint={`A command on ${pathName()} or an absolute path.`}>
        <CheckedField value={entry.command} check={(command) => verdict({ command })} onCommit={(command) => commit({ command })} />
      </Row>
      <Row label="Arguments" hint="One per line (--stdio).">
        <CheckedField
          multiline
          value={formatLines(entry.args)}
          check={(text) => verdict({ args: parseLines(text) })}
          onCommit={(text) => commit({ args: parseLines(text) })}
        />
      </Row>
      {check?.error && <p className="error">{check.error}</p>}
      {check?.note && <p className="muted settings-note">{check.note}</p>}
      <div className="settings-actions">
        <Button variant="plain" onClick={remove}>Remove {name}</Button>
      </div>
    </>
  )
}

/** A form for a new entry; Go checks it with the rest of the list before it is added. */
function AddEntry({ list }: { list: CustomLanguageServer[] }) {
  const update = useSettings((s) => s.update)
  const [draft, setDraft] = useState<CustomLanguageServer>(EMPTY_CUSTOM_SERVER)
  const [text, setText] = useState({ extensions: '', filenames: '', args: '' })
  const [error, setError] = useState('')
  const add = async () => {
    const entry: CustomLanguageServer = {
      ...draft,
      language: draft.language.trim(),
      label: draft.label.trim(),
      command: draft.command.trim(),
      extensions: parseLines(text.extensions),
      filenames: parseLines(text.filenames),
      args: parseLines(text.args),
    }
    const next = [...list, entry]
    const reason = await checkList(next).then((c) => c[next.length - 1]?.error ?? '', (err: unknown) => errorMessage(err))
    setError(reason)
    if (reason) return
    update((s) => ({ customLanguageServers: [...s.customLanguageServers, entry] }))
    void flushSettings()
    setDraft(EMPTY_CUSTOM_SERVER)
    setText({ extensions: '', filenames: '', args: '' })
  }
  const field = (key: 'language' | 'label' | 'command', placeholder: string) => (
    <Input className="settings-text" value={draft[key]} placeholder={placeholder} spellCheck={false} onChange={(e) => setDraft({ ...draft, [key]: e.target.value })} />
  )
  const area = (key: 'extensions' | 'filenames' | 'args', placeholder: string) => (
    <Textarea className="settings-text settings-multiline" value={text[key]} placeholder={placeholder} spellCheck={false} onChange={(e) => setText({ ...text, [key]: e.target.value })} />
  )
  return (
    <>
      <h4>Add a language server</h4>
      <Row label="Language" hint="An id: lowercase letters, digits and dashes.">{field('language', 'elixir')}</Row>
      <Row label="Name" hint="Optional.">{field('label', 'Elixir')}</Row>
      <Row label="Extensions" hint="One per line, with the dot.">{area('extensions', '.ex\n.exs')}</Row>
      <Row label="File names" hint="Optional; one per line.">{area('filenames', 'mix.lock')}</Row>
      <Row label="Command" hint={`A command on ${pathName()} or an absolute path.`}>{field('command', 'elixir-ls')}</Row>
      <Row label="Arguments" hint="Optional; one per line.">{area('args', '--stdio')}</Row>
      <div className="settings-actions">
        <Button variant="plain" onClick={() => void add()} disabled={!draft.language.trim() || !draft.command.trim()}>
          Add Language Server
        </Button>
        {error && <span className="error">{error}</span>}
      </div>
    </>
  )
}
