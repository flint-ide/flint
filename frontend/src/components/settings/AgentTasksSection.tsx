import { useEffect, useState } from 'react'
import { Switch, Textarea } from '@flint-ide/ui'
import * as SettingsAPI from '../../../bindings/flint/settingsapi'
import { useSettings } from '../../store/settings'
import { MAX_PARALLEL_LIMIT, validBranchPrefix, validWorktreeDir, type AgentTaskSettings } from '../../lib/agentTasks'
import {
  AGENT_SANDBOX_TEXT,
  MAX_AGENT_WRITABLE,
  parseFolderLines,
  supportLine,
  writableFoldersProblem,
  type AgentSandboxSupport,
} from '../../lib/agentSandbox'
import { NumberField, Row, TextField } from './fields'

/** Settings ▸ Agents ▸ Agent tasks: where worktrees go, how branches are named, how many work at once, and the sandbox. */
export function AgentTasksSection() {
  const tasks = useSettings((s) => s.settings.agentTasks)
  const update = useSettings((s) => s.update)
  const set = (change: Partial<AgentTaskSettings>) => update((s) => ({ agentTasks: { ...s.agentTasks, ...change } }))
  const [support, setSupport] = useState<AgentSandboxSupport | null>(null)
  useEffect(() => {
    let live = true
    SettingsAPI.AgentSandboxSupport()
      .then((s) => live && setSupport(s))
      .catch(() => {})
    return () => {
      live = false
    }
  }, [])
  const off = tasks.sandbox !== 'on'
  return (
    <>
      <h3>Agent tasks</h3>
      <Row
        label="Worktree folder"
        hint={'Where New Agent Task puts worktrees, as <folder>/<repository>/<branch>. An absolute path or ~/…; empty puts them in "<repository>.worktrees" next to the main checkout, like the branch widget.'}
      >
        <TextField value={tasks.worktreeDir} valid={validWorktreeDir} onCommit={(worktreeDir) => set({ worktreeDir })} />
      </Row>
      <Row label="Branch prefix" hint='Starts every task branch: "agent/" gives agent/add-rate-limiting. Letters, digits, . _ - and /; may be empty.'>
        <TextField value={tasks.branchPrefix} valid={validBranchPrefix} onCommit={(branchPrefix) => set({ branchPrefix })} />
      </Row>
      <Row
        label="Tasks working at the same time"
        hint="A task started beyond this number waits in the queue (its chat is not started and nothing is sent) until a working task finishes, fails or is stopped. 0 means no limit."
      >
        <NumberField value={tasks.maxParallel} min={0} max={MAX_PARALLEL_LIMIT} step={1} onCommit={(maxParallel) => set({ maxParallel: Math.round(maxParallel) })} />
      </Row>
      <Row label={AGENT_SANDBOX_TEXT.label} hint={AGENT_SANDBOX_TEXT.hint}>
        <div className="settings-control settings-control-stack">
          <Switch checked={!off} onCheckedChange={(on) => set({ sandbox: on ? 'on' : 'off' })} />
          {support && <span className={support.available ? 'muted' : 'warn'}>{supportLine(support)}</span>}
        </div>
      </Row>
      <Row label={AGENT_SANDBOX_TEXT.writableLabel} hint={AGENT_SANDBOX_TEXT.writableHint(MAX_AGENT_WRITABLE)}>
        <FolderLines disabled={off} saved={tasks.sandboxWritable} onCommit={(sandboxWritable) => set({ sandboxWritable })} />
      </Row>
      {support?.localSocketsAlwaysOpen ? (
        <p className="muted settings-note">{AGENT_SANDBOX_TEXT.socketsMac}</p>
      ) : (
        <Row label={AGENT_SANDBOX_TEXT.socketsLabel} hint={AGENT_SANDBOX_TEXT.socketsHint}>
          <Switch disabled={off} checked={tasks.sandboxLocalSockets} onCheckedChange={(sandboxLocalSockets) => set({ sandboxLocalSockets })} />
        </Row>
      )}
    </>
  )
}

/** Folders as a text field, one per line; saved on blur when valid, the reason shown under the field. */
function FolderLines({ saved, disabled, onCommit }: { saved: readonly string[]; disabled: boolean; onCommit: (folders: string[]) => void }) {
  const text = saved.join('\n')
  const [draft, setDraft] = useState(text)
  useEffect(() => setDraft(text), [text])
  const folders = parseFolderLines(draft)
  const problem = writableFoldersProblem(folders)
  const commit = () => {
    if (!problem && folders.join('\n') !== text) onCommit(folders)
  }
  return (
    <div className="settings-control settings-control-stack">
      <Textarea
        className="wide-field"
        disabled={disabled}
        aria-invalid={problem ? true : undefined}
        value={draft}
        spellCheck={false}
        placeholder="~/.cache/go-build"
        onChange={(e) => setDraft(e.target.value)}
        onBlur={commit}
      />
      {problem && <span className="error">{problem}</span>}
    </div>
  )
}
