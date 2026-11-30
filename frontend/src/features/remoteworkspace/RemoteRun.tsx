import { useEffect, useState } from 'react'
import { Button } from '@flint-ide/ui'
import { debugAction, remoteErrorText, tooOldNotice, isTooOld, type RemoteRunConfig } from '../../lib/remoteCode'
import { debugRemoteConfiguration, isDebugging } from '../../store/debug'
import { RemoteWorkspaceAPI } from './store'
import type { Target } from './filesStore'

// Run and Debug of the Remote panel (docs/design/remote-workspaces-code.md): the folder's run
// configurations as the machine reads them, each with its type and a Debug button when the
// machine can debug it. Debugging starts the adapter on the machine, in the folder, by the
// configuration's id; nothing here sends a command. Names and reasons are React text.

type Loaded = { configs: RemoteRunConfig[]; error: string } | { failed: string } | null

export function RunSection({ target, name, trusted }: { target: Target; name: string; trusted: boolean }) {
  const [state, setState] = useState<Loaded>(null)
  const read = () => {
    RemoteWorkspaceAPI.RunConfigs(target.machine, target.folder).then(
      (res) => setState({ configs: (res.configs ?? []) as RemoteRunConfig[], error: res.error }),
      (err) => setState({ failed: isTooOld(err) ? tooOldNotice(name) : remoteErrorText(err) }),
    )
  }
  useEffect(read, [target.machine, target.folder]) // eslint-disable-line react-hooks/exhaustive-deps
  if (!state) return <p className="muted remote-note">Loading…</p>
  if ('failed' in state) return <p className="remote-note error selectable">{state.failed}</p>
  return (
    <div className="remote-run">
      <div className="remote-actions">
        <Button size="sm" variant="plain" onClick={read}>Refresh</Button>
      </div>
      {state.error && <p className="remote-note error selectable">{state.error}</p>}
      {!trusted && <p className="muted remote-note warn">Debugging runs this folder’s code, so {name} refuses it in Restricted Mode.</p>}
      {state.configs.length === 0 && <p className="muted remote-note">No run configurations in this folder on {name}.</p>}
      <ul className="remote-tree">
        {state.configs.map((c) => {
          const act = debugAction(c)
          return (
            <li key={c.id} className="remote-config">
              <span className="truncate" title={c.name}>{c.name}</span>
              <span className="muted">{c.type}{c.detected ? ' · detected' : ''}</span>
              {act.enabled ? (
                <Button
                  size="sm"
                  variant="plain"
                  disabled={isDebugging()}
                  onClick={() => void debugRemoteConfiguration({ machine: target.machine, folder: target.folder, label: name }, c)}
                >
                  Debug
                </Button>
              ) : (
                <span className="muted" title={act.why}>{act.why}</span>
              )}
            </li>
          )
        })}
      </ul>
    </div>
  )
}
