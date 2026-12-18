import { useEffect, useState } from 'react'
import { confirmAction } from '../../store/dialog'
import { useSettings } from '../../store/settings'
import { Row, NumberField } from '../../components/settings/fields'
import { AgentPicker } from './AgentPicker'
import { ScheduleDialog } from './ScheduleDialog'
import { MAX_SCHEDULES, MAX_WRITABLE, parseCommandLines, parseFolders, waitingCommandProblem, writableProblem, type SandboxNetwork, type Schedule } from './settings'
import { ReviewButton } from './ScheduleReview'
import { useWorkflows } from './store'
import { SCHEDULE_CHANGED_NOTE, scheduleWhen } from './workflows'
import { Select } from '../../components/ui/Select'
import { Button, Switch, Textarea } from '@flint-ide/ui'

const NETWORK_OPTIONS: { value: SandboxNetwork; label: string }[] = [
  { value: 'off', label: 'None' },
  { value: 'loopback', label: 'Its own loopback (local test servers)' },
  { value: 'on', label: 'Full network' },
]

const NETWORK_HINT =
  "On Linux the loopback is the step's own: services on this computer's localhost are not reachable. " +
  'Where the system cannot make one, the step gets no network and the run tab says so. On macOS it is this computer\'s localhost.'

/** Settings ▸ Workflows: attempts per step, usage limits, the script sandbox and the schedules. */
export function WorkflowsSection() {
  const settings = useSettings((s) => s.settings.workflows)
  const update = useSettings((s) => s.update)
  const set = (change: Partial<typeof settings>) => update({ workflows: { ...settings, ...change } })
  return (
    <section>
      <h2>Workflows</h2>
      <Row label="Attempts per step" hint="How many times Flint takes a step again after a check fails. After that the run stops and waits for you.">
        <NumberField value={settings.maxAttempts} min={1} max={10} step={1} onCommit={(maxAttempts) => set({ maxAttempts })} />
      </Row>
      <Row label="Ask again without a result" hint="When an agent's turn ends without its result line (often while it says it waits for something in the background), Flint asks it to finish this many times before the run waits for you. 0 means it waits at once.">
        <NumberField value={settings.nudges} min={0} max={5} step={1} onCommit={(nudges) => set({ nudges })} />
      </Row>
      <Row label="Agent for a usage limit" hint="When an agent reaches its usage limit, this agent takes the step instead. With none, the run is “Paused by a limit”.">
        <div className="settings-control">
          <AgentPicker value={settings.fallbackAgent} none="none" onChange={(fallbackAgent) => set({ fallbackAgent })} />
        </div>
      </Row>
      <Row label="Resume after" hint="A run that is “Paused by a limit” goes on by itself after this long. 0 means it waits until you click Resume.">
        <NumberField value={settings.resumeAfterMinutes} min={0} max={720} step={5} suffix="minutes" onCommit={(resumeAfterMinutes) => set({ resumeAfterMinutes })} />
      </Row>
      <Row label="Continue an agent step's chat after Flint restarts" hint="An agent or review step that was running when Flint quit goes on in its own chat, without counting a new attempt. A run you paused is never continued. Off: the step fails and Retry takes it again in a new chat.">
        <Switch checked={settings.resumeInterrupted} onCheckedChange={(resumeInterrupted) => set({ resumeInterrupted })} />
      </Row>
      <Row label="Largest file a step may leave" hint="A step that must leave a file (artifacts: in its workflow) fails when the file is larger. Flint keeps a copy with the run, at most 32 MiB per run.">
        <NumberField value={settings.artifactMaxKiB} min={1} max={16384} step={256} suffix="KiB" onCommit={(artifactMaxKiB) => set({ artifactMaxKiB })} />
      </Row>
      <Row
        label="Ask me for every tool call of a review step"
        hint="Off by default: Flint answers a review step's tool calls itself. The reviewer may read files in the run's folder and read git through Flint's own review tools; anything else (an edit, any command, a fetch) is refused and the reviewer is told why. On: you answer every one (commands stay refused), and the run waits for you."
      >
        <Switch checked={settings.reviewerAsks} onCheckedChange={(reviewerAsks) => set({ reviewerAsks })} />
      </Row>
      <Row
        label="Let review steps run on Codex"
        hint="Off by default: a review step whose agent is Codex (directly, as a defined agent's engine, or as the fallback agent) does not start. Codex runs the commands it considers read-only (git diff, git log, cat …) without asking Flint, so a repository's git configuration written by the agent under review can make them run a program, and they can read files outside the run's folder into the review (Codex's read-only sandbox still keeps them from writing and from the network). Use Claude Code or an ACP agent for review steps; turn this on only for changes you trust."
      >
        <Switch checked={settings.codexReview === 'allow'} onCheckedChange={(on) => set({ codexReview: on ? 'allow' : '' })} />
      </Row>
      <Row label="Use each step's model (fast, balanced, strong)" hint="A step's model: key picks the model of its chat, so planning and review can use a strong model and implementing a cheaper one. Off: every step runs on the run's agent and its model. Which model a tier means is set in Settings ▸ Agents.">
        <Switch checked={settings.useStepModels} onCheckedChange={(useStepModels) => set({ useStepModels })} />
      </Row>
      <Row
        label="Command when a run waits for you"
        hint="Empty by default. Flint runs this program when a run starts waiting for you: at an approval step, after a failed step, or paused by a usage limit that nothing resumes. Write the program on the first line (a command name or an absolute path) and one argument per line; no shell reads it. The program gets one JSON object on its standard input (the run's id, workflow, title and step, the reason, and the flint command to run at this computer) and what it sends leaves this computer. It only tells you: approving stays your yes here. Saved when you leave the field."
      >
        <WaitingCommand saved={settings.waitingCommand} onCommit={(waitingCommand) => set({ waitingCommand })} />
      </Row>
      <h3>Sandbox</h3>
      <Row label="Run script steps in a sandbox" hint="On by default. A script step can write only in the run's folder, a temporary folder of its own (TMPDIR) and the shared temp folders, and reaches only its own loopback. If a build or test needs a cache folder, the network, Unix sockets or a terminal, allow it below. Agent steps are not affected.">
        <Switch checked={settings.sandbox === 'on'} onCheckedChange={(on) => set({ sandbox: on ? 'on' : 'off' })} />
      </Row>
      <Row label="Network in the sandbox" hint={NETWORK_HINT}>
        <Select disabled={settings.sandbox !== 'on'} value={settings.sandboxNetwork} options={NETWORK_OPTIONS} onChange={(sandboxNetwork) => set({ sandboxNetwork })} />
      </Row>
      <Row label="Unix sockets in the sandbox" hint="Script steps can then connect to Unix sockets they can reach, which can include Docker's socket, ssh-agent, gpg-agent and the session bus. Without network they still have none. Full network includes them.">
        <Switch disabled={settings.sandbox !== 'on'} checked={settings.sandboxLocalSockets} onCheckedChange={(sandboxLocalSockets) => set({ sandboxLocalSockets })} />
      </Row>
      <Row label="Pseudo-terminals in the sandbox" hint="For tests that open a terminal (/dev/ptmx). On Linux, where user namespaces are allowed, a step gets terminals of its own. Elsewhere, including macOS, it can then also open your other terminals: read what is typed there and print into them. The run tab says which.">
        <Switch disabled={settings.sandbox !== 'on'} checked={settings.sandboxTerminals} onCheckedChange={(sandboxTerminals) => set({ sandboxTerminals })} />
      </Row>
      <Row label="Extra folders a script may write" hint={`One folder per line (an absolute folder, or one under ~/), at most ${MAX_WRITABLE}. Saved when you leave the field.`}>
        <WritableFolders disabled={settings.sandbox !== 'on'} saved={settings.sandboxWritable} onCommit={(sandboxWritable) => set({ sandboxWritable })} />
      </Row>
      <h3>Schedules</h3>
      <p className="muted settings-note">
        A schedule starts a workflow run at a time, while Flint is open and the folder is open and trusted. A missed time is not caught up.
      </p>
      <ScheduleList schedules={settings.schedules} onChange={(schedules) => set({ schedules })} />
    </section>
  )
}

/** The waiting command as a text field, the program then one argument per line; saved on blur when valid, the reason shown under the field. */
function WaitingCommand({ saved, onCommit }: { saved: readonly string[]; onCommit: (argv: string[]) => void }) {
  const text = saved.join('\n')
  const [draft, setDraft] = useState(text)
  useEffect(() => setDraft(text), [text])
  const argv = parseCommandLines(draft)
  const problem = waitingCommandProblem(argv)
  const commit = () => {
    if (!problem && argv.join('\n') !== text) onCommit(argv)
  }
  return (
    <div className="settings-control settings-control-stack">
      <Textarea
        className="wide-field"
        aria-invalid={problem ? true : undefined}
        value={draft}
        spellCheck={false}
        placeholder="/home/me/bin/flint-notify"
        onChange={(e) => setDraft(e.target.value)}
        onBlur={commit}
      />
      {problem && <span className="error">{problem}</span>}
    </div>
  )
}

/** The folders as a text field, one per line; saved on blur when valid, the reason shown under the field. */
function WritableFolders({ saved, disabled, onCommit }: { saved: readonly string[]; disabled: boolean; onCommit: (folders: string[]) => void }) {
  const text = saved.join('\n')
  const [draft, setDraft] = useState(text)
  useEffect(() => setDraft(text), [text])
  const folders = parseFolders(draft)
  const problem = writableProblem(folders)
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
        placeholder="/Users/me/.cache/build"
        onChange={(e) => setDraft(e.target.value)}
        onBlur={commit}
      />
      {problem && <span className="error">{problem}</span>}
    </div>
  )
}

/** The schedules with Add, Edit and Remove; the dialog checks one, the list is saved with the other settings. */
function ScheduleList({ schedules, onChange }: { schedules: readonly Schedule[]; onChange: (next: Schedule[]) => void }) {
  // index: the schedule being edited; -1 adds a new one; null: no dialog.
  const [editing, setEditing] = useState<number | null>(null)
  const views = useWorkflows((s) => s.schedules)
  const save = (s: Schedule) => {
    onChange(editing === null || editing < 0 ? [...schedules, s] : schedules.map((x, i) => (i === editing ? s : x)))
    setEditing(null)
  }
  const remove = async (index: number) => {
    const name = schedules[index]?.name
    if (name === undefined || !(await confirmAction(`Remove the schedule ${name}? It will no longer start runs.`, 'Remove'))) return
    // Read the list again: it may have changed while the question was open.
    onChange(schedules.filter((s) => s.name !== name))
  }
  return (
    <div className="settings-control-stack">
      {schedules.length === 0 && <p className="muted">No schedule yet.</p>}
      {schedules.map((s, i) => {
        const changed = views?.find((v) => v.name === s.name && v.changed)
        return (
        <div key={s.name} className="settings-row">
          <div className="settings-label">
            <span>{s.name}</span>
            <span className="muted" title={s.folder}>{`${s.workflow} · ${scheduleWhen(s)}`}</span>
            {changed && <span className="warn">{SCHEDULE_CHANGED_NOTE}</span>}
          </div>
          <div className="settings-control">
            {changed && <ReviewButton schedule={changed} />}
            <Button variant="ghost" size="sm" onClick={() => setEditing(i)}>Edit…</Button>
            <Button variant="ghost" size="sm" onClick={() => void remove(i)}>Remove</Button>
          </div>
        </div>
        )
      })}
      <div className="settings-actions">
        <span title={schedules.length >= MAX_SCHEDULES ? `At most ${MAX_SCHEDULES} schedules` : undefined}>
          <Button variant="plain" disabled={schedules.length >= MAX_SCHEDULES} onClick={() => setEditing(-1)}>Add Schedule…</Button>
        </span>
      </div>
      {editing !== null && (
        <ScheduleDialog
          initial={editing >= 0 ? (schedules[editing] ?? null) : null}
          taken={schedules.filter((_, i) => i !== editing).map((s) => s.name)}
          onSave={save}
          onClose={() => setEditing(null)}
        />
      )}
    </div>
  )
}
