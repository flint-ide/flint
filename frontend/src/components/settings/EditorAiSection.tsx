import { useEffect, useState } from 'react'
import { useSettings } from '../../store/settings'
import { showToast } from '../../store/dialog'
import { errorMessage } from '../../api/backend'
import * as Completions from '../../../bindings/flint/completionsapi'
import {
  COMPLETION_LIMITS,
  DEFAULT_COMPLETIONS,
  DEFAULT_INLINE_EDIT,
  DEFAULT_PREDICTIONS,
  INLINE_EDIT_LIMITS,
  PROVIDER_ENDPOINTS,
  validEndpoint,
  validModel,
  type CompletionProvider,
  type CompletionSettings,
  type PredictionSettings,
} from '../../lib/editorAiSettings'
import { Select } from '../ui/Select'
import { NumberField, Row, TextField } from './fields'
import { formatKeys } from '../../lib/commands'
import { keyringName } from '../../lib/platform'
import { Button, Input, Switch } from '@flint-ide/ui'

const PROVIDERS: { value: CompletionProvider; label: string }[] = [
  { value: 'ollama', label: 'Ollama' },
  { value: 'openai', label: 'OpenAI-compatible (/v1/completions)' },
]

/** Settings ▸ AI in the Editor: Edit with Agent (⌘I), inline completions and next-edit predictions. */
export function EditorAiSection() {
  const c = useSettings((s) => s.settings.completions)
  const p = useSettings((s) => s.settings.predictions)
  const inlineEdit = useSettings((s) => s.settings.inlineEdit)
  const update = useSettings((s) => s.update)
  const set = (change: Partial<CompletionSettings>) => update((s) => ({ completions: { ...s.completions, ...change } }))
  const setPredictions = (change: Partial<PredictionSettings>) => update((s) => ({ predictions: { ...s.predictions, ...change } }))
  const isDefault = <T extends { enabled: boolean }>(v: T, d: T) => JSON.stringify({ ...v, enabled: false }) === JSON.stringify(d)
  return (
    <section>
      <h2>AI in the Editor</h2>
      <h3>Edit with Agent ({formatKeys('Mod+I')})</h3>
      <Row label="Context lines" hint="Lines above and below the selection the default agent sees with your instruction. Secrets in them are redacted.">
        <NumberField
          value={inlineEdit.contextLines}
          min={INLINE_EDIT_LIMITS.contextLines.min}
          max={INLINE_EDIT_LIMITS.contextLines.max}
          step={1}
          onCommit={(v) => update({ inlineEdit: { contextLines: Math.round(v) } })}
        />
      </Row>
      <div className="settings-actions">
        <Button variant="plain" disabled={inlineEdit.contextLines === DEFAULT_INLINE_EDIT.contextLines} onClick={() => update({ inlineEdit: DEFAULT_INLINE_EDIT })}>
          Reset to Default
        </Button>
      </div>

      <h3>Inline completions</h3>
      <Row label="Suggest code as I type" hint="Ghost text from a code model after a typing pause; Tab accepts, Esc dismisses. Off by default: it sends the code around the cursor to the endpoint.">
        <Switch checked={c.enabled} onCheckedChange={(checked) => set({ enabled: checked })} />
      </Row>
      <ServerRows
        value={c}
        set={set}
        modelHint="A fill-in-the-middle code model, e.g. qwen2.5-coder:1.5b-base (ollama pull qwen2.5-coder:1.5b-base)."
      />
      <Row label="Longest suggestion">
        <NumberField value={c.maxTokens} {...COMPLETION_LIMITS.maxTokens} step={8} suffix="tokens" onCommit={(v) => set({ maxTokens: Math.round(v) })} />
      </Row>
      <Row label="Context lines" hint="Lines above and below the cursor sent with each request.">
        <NumberField value={c.contextLines} {...COMPLETION_LIMITS.contextLines} step={10} onCommit={(v) => set({ contextLines: Math.round(v) })} />
      </Row>
      <ApiKeyRow what="completions" endpoint={c.endpoint} />
      <div className="settings-actions">
        <Button variant="plain" disabled={isDefault(c, DEFAULT_COMPLETIONS)} onClick={() => set({ ...DEFAULT_COMPLETIONS, enabled: c.enabled })}>Reset to Defaults</Button>
      </div>

      <h3>Edit predictions</h3>
      <Row label="Predict my next edit" hint="Shows the change a code model expects next around the cursor; Tab goes to it and accepts it, Esc dismisses. Off by default: it sends the code around the cursor and your recent edits in the workspace to the endpoint.">
        <Switch checked={p.enabled} onCheckedChange={(checked) => setPredictions({ enabled: checked })} />
      </Row>
      <ServerRows
        value={p}
        set={setPredictions}
        modelHint="Zed's open-weights Zeta 2, or a model trained on its prompt format, under the name your server has it. Other code models answer with nothing usable."
      />
      <ApiKeyRow what="predictions" endpoint={p.endpoint} />
      <div className="settings-actions">
        <Button variant="plain" disabled={isDefault(p, DEFAULT_PREDICTIONS)} onClick={() => setPredictions({ ...DEFAULT_PREDICTIONS, enabled: p.enabled })}>Reset to Defaults</Button>
      </div>
    </section>
  )
}

/** The model's server and how soon it is asked. */
function ServerRows({ value: v, set, modelHint }: { value: PredictionSettings; set: (change: Partial<PredictionSettings>) => void; modelHint: string }) {
  return (
    <>
      <Row label="Provider">
        <Select
          value={v.provider}
          options={PROVIDERS}
          onChange={(p) => set({ provider: p, endpoint: v.endpoint === PROVIDER_ENDPOINTS[v.provider] ? PROVIDER_ENDPOINTS[p] : v.endpoint })}
        />
      </Row>
      <Row label="Endpoint" hint="Base URL of the server. Plain http only for localhost; anything else needs https, and secrets in the code are redacted before it is sent.">
        <TextField value={v.endpoint} valid={validEndpoint} onCommit={(e) => set({ endpoint: e.trim() })} />
      </Row>
      <Row label="Model" hint={modelHint}>
        <TextField value={v.model} valid={validModel} onCommit={(m) => set({ model: m.trim() })} />
      </Row>
      <Row label="Typing pause">
        <NumberField value={v.debounceMs} {...COMPLETION_LIMITS.debounceMs} step={50} suffix="ms" onCommit={(ms) => set({ debounceMs: Math.round(ms) })} />
      </Row>
    </>
  )
}

/**
 * The endpoint's API key, kept in the OS keyring (Keychain, Secret Service; never in settings.json)
 * for that endpoint's origin: another endpoint never gets it.
 */
function ApiKeyRow({ what, endpoint }: { what: 'completions' | 'predictions'; endpoint: string }) {
  const [stored, setStored] = useState<boolean | null>(null)
  const [draft, setDraft] = useState('')
  useEffect(() => {
    let cancelled = false
    Completions.HasAPIKey(what).then((has) => !cancelled && setStored(has), () => !cancelled && setStored(false))
    return () => {
      cancelled = true
    }
  }, [what, endpoint])
  const save = async (key: string) => {
    try {
      await Completions.SetAPIKey(what, key)
      setStored(key.trim() !== '')
      setDraft('')
    } catch (err) {
      showToast(`API key not saved: ${errorMessage(err)}`, 'error')
    }
  }
  return (
    <Row
      label="API key"
      hint={stored
        ? `A key for this endpoint is stored in the ${keyringName()} and sent to it as a bearer token.`
        : `Only if the endpoint needs one. Stored in the ${keyringName()} for this endpoint only.`}
    >
      <span className="settings-control">
        <Input
          type="password"
          className="settings-text"
          value={draft}
          placeholder={stored ? '••••••••' : 'none'}
          autoComplete="off"
          spellCheck={false}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => e.key === 'Enter' && draft.trim() && void save(draft)}
        />
        <Button variant="plain" disabled={!draft.trim()} onClick={() => void save(draft)}>Save</Button>
        {stored && <Button variant="plain" onClick={() => void save('')}>Remove</Button>}
      </span>
    </Row>
  )
}
