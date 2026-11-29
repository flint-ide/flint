import { useEffect, useState } from 'react'
import * as SettingsAPI from '../../../bindings/flint/settingsapi'
import { useSettings } from '../../store/settings'
import { kindDetail, kindTitle, overriddenLines, requestedValue, stateText, switchState, type UnconfinedViewData } from '../../lib/windowsUnconfined'
import { Row } from './fields'
import { Switch } from '@flint-ide/ui'

/**
 * Settings ▸ Windows ▸ Run without a sandbox. Flint has no sandbox for Windows,
 * so agents, workflow script steps and extension programs run only after the
 * user allowed that, here, and confirmed it in a native dialog that this page
 * cannot answer. The switches call Go; they are not part of the settings draft.
 */
export function WindowsSection({ view, onChanged }: { view: UnconfinedViewData; onChanged: () => void }) {
  const [error, setError] = useState('')
  const revision = useSettings((s) => s.settings.windows)
  useEffect(onChanged, [revision])
  const choose = (kind: string, on: boolean) => {
    setError('')
    SettingsAPI.AllowUnconfined(kind, on)
      .then(onChanged)
      .catch((e: unknown) => setError(String((e as Error)?.message ?? e)))
  }
  return (
    <section>
      <h2>Windows</h2>
      <h3>Run without a sandbox</h3>
      <p className="settings-hint">
        Flint has no sandbox for Windows yet. Until it has, agents, workflow script steps and extension programs run only if you allow it here, and then with all your rights. Turning a switch on asks you to confirm. Whatever you allow can also change Flint's settings, including turning on the other switches, without asking.
      </p>
      {view.kinds.map((k) => {
        const state = switchState(k)
        const lines = state === 'off' ? [] : overriddenLines(k)
        return (
          <Row key={k.kind} label={kindTitle(k.kind)} hint={`${kindDetail(k.kind)} ${k.warning}`}>
            <div className="settings-control settings-control-stack">
              <Switch checked={state === 'on'} onCheckedChange={() => choose(k.kind, requestedValue(state))} aria-label={`Run ${kindTitle(k.kind)} without a sandbox`} />
              <span className={state === 'off' ? 'settings-note' : 'error'}>{stateText(state)}</span>
              {state === 'unconfirmed' && (
                <button type="button" onClick={() => choose(k.kind, true)}>
                  Confirm…
                </button>
              )}
              {lines.map((l) => (
                <span key={l} className="settings-note">
                  {l}
                </span>
              ))}
            </div>
          </Row>
        )
      })}
      {view.error && <span className="error">{view.error}</span>}
      {error && <span className="error">{error}</span>}
    </section>
  )
}
