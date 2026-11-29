import { useEffect, useState } from 'react'
import { useSettings } from '../../store/settings'
import * as DebugAPI from '../../../bindings/flint/debugapi'
import { activeRoot } from '../../store/activeRoot'
import { toolStatus, validToolPath, type DebugSettings } from '../../lib/debugSettings'
import { BrowserOpenURL } from '../../wails/runtime'
import { Row, TextField } from './fields'
import { Button } from '@flint-ide/ui'

const JS_DEBUG_RELEASES = 'https://github.com/microsoft/vscode-js-debug/releases'

interface Found {
  python?: string
  pythonError?: string
  jsDebug?: string
  jsDebugError?: string
  node?: string
  nodeError?: string
}

/** Settings ▸ Debugger: the programs that debug Python (debugpy) and Node (js-debug). Go uses dlv. */
export function DebuggerSection() {
  const d = useSettings((s) => s.settings.debug)
  const update = useSettings((s) => s.update)
  const set = (change: Partial<DebugSettings>) => update((st) => ({ debug: { ...st.debug, ...change } }))
  const [found, setFound] = useState<Found>({})
  useEffect(() => {
    let live = true
    // Only looks files up in Go; nothing runs.
    DebugAPI.Tools(activeRoot()).then((t) => live && setFound(t ?? {}), () => live && setFound({}))
    return () => {
      live = false
    }
  }, [d.python, d.jsDebug, d.node])
  return (
    <section>
      <h2>Debugger</h2>
      <p className="muted settings-note">
        Go debugs with Delve (dlv). Python debugs with debugpy, run by the interpreter below; JavaScript and TypeScript debug with js-debug.
        Flint downloads neither. Python and Node debugging start only in trusted folders. Each value is a name on your PATH, an absolute path or
        a path under ~/.
      </p>
      <Row label="Python interpreter" hint={`Empty: the folder's .venv or venv, then python3 on your PATH. debugpy must be installed for it (python -m pip install debugpy). ${toolStatus(found.python, found.pythonError)}`}>
        <TextField value={d.python} valid={validToolPath} onCommit={(python) => set({ python: python.trim() })} />
      </Row>
      <Row label="js-debug" hint={`The path of js-debug/src/dapDebugServer.js from a js-debug-dap release, or Mason's js-debug-adapter. Empty: js-debug-adapter on your PATH, then Mason's install. ${toolStatus(found.jsDebug, found.jsDebugError)}`}>
        <TextField value={d.jsDebug} valid={validToolPath} onCommit={(jsDebug) => set({ jsDebug: jsDebug.trim() })} />
      </Row>
      <Row label="" hint="js-debug-dap-<version>.tar.gz from the vscode-js-debug releases page.">
        <Button variant="plain" size="sm" onClick={() => BrowserOpenURL(JS_DEBUG_RELEASES)}>
          Get js-debug…
        </Button>
      </Row>
      <Row label="Node" hint={`Runs js-debug and the program. Empty: node on your PATH. ${toolStatus(found.node, found.nodeError)}`}>
        <TextField value={d.node} valid={validToolPath} onCommit={(node) => set({ node: node.trim() })} />
      </Row>
    </section>
  )
}
