import { useEffect, useState } from 'react'
import { Switch, Textarea } from '@flint-ide/ui'
import * as SettingsAPI from '../../../bindings/flint/settingsapi'
import { useSettings } from '../../store/settings'
import { MAX_PARALLEL_LIMIT, MAX_PREPARE_MINUTES, sensitivePathsProblem, validBranchPrefix, validWorktreeDir, type AgentTaskSettings } from '../../lib/agentTasks'
import {
  AGENT_SANDBOX_TEXT,
  cacheLine,
  defaultSandboxLine,
  tasksConfined,
  workspaceLine,
  type CacheView,
  MAX_AGENT_WRITABLE,
  MAX_ALLOWED_HOSTS,
  allowedHostsProblem,
  allowlistLine,
  allowlistWarns,
  parseFolderLines,
  supportLine,
  writableFoldersProblem,
  type AgentSandboxSupport,
} from '../../lib/agentSandbox'
import { Select } from '../ui/Select'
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
  const [caches, setCaches] = useState<CacheView[]>([])
  const yours = tasks.sandboxCaches === 'yours'
  useEffect(() => {
    if (!yours) return
    let live = true
    SettingsAPI.AgentSandboxCaches()
      .then((c) => live && setCaches(c))
      .catch(() => {})
    return () => {
      live = false
    }
  }, [yours])
  const tasksOn = tasksConfined(tasks.sandbox, support)
  const workspaceOn = tasks.sandboxWorkspaceChats === 'on'
  // The options apply to both kinds of chat: they are idle only when neither is confined.
  const off = !tasksOn && !workspaceOn
  const defaultLine = defaultSandboxLine(tasks.sandbox, support)
  const workspaceNote = workspaceLine(support)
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
      <Row
        label="Minutes to prepare a worktree"
        hint="How long the run configuration that prepares agent tasks' worktrees may take before Flint stops it and starts the agent anyway."
      >
        <NumberField value={tasks.prepareMinutes} min={1} max={MAX_PREPARE_MINUTES} step={1} onCommit={(prepareMinutes) => set({ prepareMinutes: Math.round(prepareMinutes) })} />
      </Row>
      <Row
        label="Sensitive paths"
        hint="Shown first when you review a task's changes, besides the ones Flint knows (authentication, cryptography, migrations, CI, dependencies). One per line, relative to the worktree: src/billing (a folder) or *.sql (a name at any depth). Start a line with ! to take a path out."
      >
        <Lines placeholder="src/billing" problemOf={sensitivePathsProblem} saved={tasks.sensitivePaths} onCommit={(sensitivePaths) => set({ sensitivePaths })} />
      </Row>
      <Row
        label="Evidence in pull requests"
        hint="Create PR adds to the description the acceptance criteria and what shows each one, the workflow's script steps and checks, which changed lines the tests ran, and the files to look at first. Off: only the task's text."
      >
        <Switch checked={tasks.pullRequestEvidence} onCheckedChange={(pullRequestEvidence) => set({ pullRequestEvidence })} />
      </Row>
      <h4>{AGENT_SANDBOX_TEXT.groupLabel}</h4>
      <Row label={AGENT_SANDBOX_TEXT.label} hint={AGENT_SANDBOX_TEXT.hint}>
        <div className="settings-control settings-control-stack">
          <Switch checked={tasksOn} onCheckedChange={(on) => set({ sandbox: on ? 'on' : 'off' })} />
          {support && <span className={support.available ? 'muted' : 'warn'}>{supportLine(support)}</span>}
          {defaultLine && <span className="muted">{defaultLine}</span>}
        </div>
      </Row>
      <Row label={AGENT_SANDBOX_TEXT.workspaceLabel} hint={AGENT_SANDBOX_TEXT.workspaceHint}>
        <div className="settings-control settings-control-stack">
          <Switch checked={workspaceOn} onCheckedChange={(on) => set({ sandboxWorkspaceChats: on ? 'on' : 'off' })} />
          {workspaceNote && <span className="warn">{workspaceNote}</span>}
        </div>
      </Row>
      <Row label={AGENT_SANDBOX_TEXT.cachesLabel} hint={AGENT_SANDBOX_TEXT.cachesHint}>
        <div className="settings-control settings-control-stack">
          <Select
            disabled={off}
            value={tasks.sandboxCaches}
            options={[
              { value: 'separate', label: AGENT_SANDBOX_TEXT.cachesSeparate },
              { value: 'yours', label: AGENT_SANDBOX_TEXT.cachesYours },
            ]}
            onChange={(v) => set({ sandboxCaches: v === 'yours' ? 'yours' : 'separate' })}
          />
          {yours && (
            <>
              <span className="warn">{AGENT_SANDBOX_TEXT.cachesWarning}</span>
              <ul className="muted">
                {caches.map((c) => (
                  <li key={c.tool + c.path}>{cacheLine(c)}</li>
                ))}
              </ul>
            </>
          )}
          <span className="muted">{AGENT_SANDBOX_TEXT.commitsHint}</span>
        </div>
      </Row>
      <Row label={AGENT_SANDBOX_TEXT.writableLabel} hint={AGENT_SANDBOX_TEXT.writableHint(MAX_AGENT_WRITABLE)}>
        <Lines disabled={off} placeholder="~/.cache/go-build" problemOf={writableFoldersProblem} saved={tasks.sandboxWritable} onCommit={(sandboxWritable) => set({ sandboxWritable })} />
      </Row>
      <Row label={AGENT_SANDBOX_TEXT.networkLabel} hint={AGENT_SANDBOX_TEXT.networkHint}>
        <div className="settings-control settings-control-stack">
          <Select
            disabled={off}
            value={tasks.sandboxNetwork}
            options={[
              { value: 'open', label: AGENT_SANDBOX_TEXT.networkOpen },
              { value: 'allowlist', label: AGENT_SANDBOX_TEXT.networkAllowlist },
            ]}
            onChange={(v) => set({ sandboxNetwork: v === 'allowlist' ? 'allowlist' : 'open' })}
          />
          {allowlistLine(support, tasks) && <span className={allowlistWarns(support, tasks) ? 'warn' : 'muted'}>{allowlistLine(support, tasks)}</span>}
        </div>
      </Row>
      {tasks.sandboxNetwork === 'allowlist' && (
        <Row label={AGENT_SANDBOX_TEXT.hostsLabel} hint={AGENT_SANDBOX_TEXT.hostsHint(MAX_ALLOWED_HOSTS)}>
          <Lines disabled={off} placeholder="registry.npmjs.org" problemOf={allowedHostsProblem} saved={tasks.sandboxAllowedHosts} onCommit={(sandboxAllowedHosts) => set({ sandboxAllowedHosts })} />
        </Row>
      )}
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

/** Folders, hosts or globs as a text field, one per line; saved on blur when valid, the reason shown under the field. */
function Lines({ saved, disabled, placeholder, problemOf, onCommit }: {
  saved: readonly string[]
  disabled?: boolean
  placeholder: string
  problemOf: (lines: string[]) => string
  onCommit: (lines: string[]) => void
}) {
  const text = saved.join('\n')
  const [draft, setDraft] = useState(text)
  useEffect(() => setDraft(text), [text])
  const lines = parseFolderLines(draft) // one per line, blanks dropped
  const problem = problemOf(lines)
  const commit = () => {
    if (!problem && lines.join('\n') !== text) onCommit(lines)
  }
  return (
    <div className="settings-control settings-control-stack">
      <Textarea
        className="wide-field"
        disabled={disabled}
        aria-invalid={problem ? true : undefined}
        value={draft}
        spellCheck={false}
        placeholder={placeholder}
        onChange={(e) => setDraft(e.target.value)}
        onBlur={commit}
      />
      {problem && <span className="error">{problem}</span>}
    </div>
  )
}
