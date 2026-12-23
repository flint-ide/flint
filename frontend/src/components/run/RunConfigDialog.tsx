import { useEffect, useState, type MouseEvent } from 'react'
import * as RunAPI from '../../../bindings/flint/runapi'
import { runconfig } from '../../wails/models'
import { errorMessage } from '../../api/backend'
import { confirmAction } from '../../store/dialog'
import {
  closeRunConfigDialog, deleteRunConfig, runConfiguration, runUnsaved, saveRunConfig, useRun, type RunConfig, type RunType,
} from '../../store/run'
import { formatEnv, joinArgs, parseEnv, setEnvVar, splitArgs } from '../../lib/shellArgs'
import { Modal } from '../layout/Modal'
import { Select } from '../ui/Select'
import { Alert, Button, Checkbox, Field, FieldLabel, Form, FormActions, Input, Segment, Textarea } from '@flint-ide/ui'
import { debuggerNote, formDebugger } from '../../lib/debugFiles'

interface Props {
  editing: { config: RunConfig; replaces: string | null }
}

type Status = { kind: 'idle' } | { kind: 'busy' } | { kind: 'error'; message: string }

const TYPES: { value: RunType; label: string; hint: string }[] = [
  { value: 'command', label: 'Command', hint: 'program or shell line' },
  { value: 'go', label: 'Go', hint: 'go build + run' },
  { value: 'npm', label: 'npm script', hint: 'package.json' },
  { value: 'python', label: 'Python', hint: 'script or module' },
  { value: 'make', label: 'Make', hint: 'Makefile target' },
]

/** Create / edit a run configuration; saved to .flint/run.json (validated in Go). */
export function RunConfigDialog({ editing }: Props) {
  const [config, setConfig] = useState<RunConfig>(editing.config)
  const [args, setArgs] = useState(joinArgs(editing.config.args))
  const [buildFlags, setBuildFlags] = useState(joinArgs(editing.config.buildFlags))
  const [env, setEnv] = useState(formatEnv(editing.config.env))
  const [status, setStatus] = useState<Status>({ kind: 'idle' })
  const savedDebugger = useRun((s) => s.capabilities[editing.config.id]?.debugger)
  const type = config.type as RunType
  // The Environment text is the only source of truth: the picker reads and edits its AWS_PROFILE line.
  const awsProfile = parseEnv(env).AWS_PROFILE?.trim() ?? ''
  const [pythonModule, setPythonModule] = useState(!!editing.config.module)
  const [awsProfiles, setAwsProfiles] = useState<string[]>([])
  useEffect(() => {
    // Names only; a failure just hides the picker.
    RunAPI.AWSProfiles().then((names) => setAwsProfiles(names ?? []), () => undefined)
  }, [])
  const update = (patch: Partial<RunConfig>) => setConfig((c) => runconfig.Config.createFrom({ ...c, ...patch }))

  /** The configuration as saved: only the fields its type uses. */
  const build = (): RunConfig => {
    const list = (s: string) => (s.trim() ? splitArgs(s) : undefined)
    const envMap = parseEnv(env)
    return runconfig.Config.createFrom({
      id: config.id,
      name: config.name.trim(),
      type,
      cwd: config.cwd?.trim() || undefined,
      env: Object.keys(envMap).length ? envMap : undefined,
      before: config.before?.trim() || undefined,
      command: type === 'command' ? config.command : undefined,
      args: type === 'make' ? undefined : list(args),
      package: type === 'go' ? config.package : undefined,
      buildFlags: type === 'go' ? list(buildFlags) : undefined,
      script: type === 'npm' ? config.script : undefined,
      target: type === 'make' ? config.target || undefined : undefined,
      program: type === 'python' && !pythonModule ? config.program?.trim() : undefined,
      module: type === 'python' && pythonModule ? config.module?.trim() : undefined,
      debug: config.debug,
      profileURL: config.profileURL?.trim() || undefined,
      preparesWorktree: config.preparesWorktree || undefined,
    })
  }

  const save = async (andRun: boolean) => {
    setStatus({ kind: 'busy' })
    try {
      const stored = await saveRunConfig(build(), editing.replaces)
      closeRunConfigDialog()
      if (andRun && stored) void runConfiguration(stored)
    } catch (err) {
      setStatus({ kind: 'error', message: errorMessage(err) })
    }
  }

  /** The buttons outside the submit path must honour `required` too. */
  const valid = (e: MouseEvent<HTMLButtonElement>) => e.currentTarget.form?.reportValidity() ?? true

  const runWithoutSaving = () => {
    closeRunConfigDialog()
    void runUnsaved(build())
  }

  const remove = async () => {
    if (!editing.replaces || !(await confirmAction(`Delete the run configuration ${config.name}?`, 'Delete'))) return
    try {
      await deleteRunConfig(editing.replaces)
      closeRunConfigDialog()
    } catch (err) {
      setStatus({ kind: 'error', message: errorMessage(err) })
    }
  }

  const title = editing.replaces ? `Edit ${editing.config.name}` : editing.config.name ? `Save ${editing.config.name}` : 'New run configuration'
  return (
    <Modal title={title} onClose={closeRunConfigDialog} className="run-config-dialog">
      <Form
        onSubmit={(e) => {
          e.preventDefault()
          void save(false)
        }}
      >
        <div className="form-row">
          <Input label="Name" wrapperClassName="grow" value={config.name} placeholder="Server" autoFocus required onChange={(e) => update({ name: e.target.value })} />
          <Field className="run-type">
            <FieldLabel>Type</FieldLabel>
            <Select block value={type} options={TYPES} onChange={(t) => update({ type: t as RunConfig['type'] })} />
          </Field>
        </div>

        {type === 'command' && (
          <>
            <Input label="Command" value={config.command ?? ''} placeholder="./bin/server --dev (shell line, or a program when arguments are set)" required onChange={(e) => update({ command: e.target.value })} />
            <Input label="Arguments" value={args} placeholder="optional; quoted like in a shell" onChange={(e) => setArgs(e.target.value)} />
          </>
        )}
        {type === 'go' && (
          <>
            <Input label="Package or file" value={config.package ?? ''} placeholder="./cmd/server, . or main.go" required onChange={(e) => update({ package: e.target.value })} />
            <div className="form-row">
              <Input label="Build flags" wrapperClassName="grow" value={buildFlags} placeholder="-race -tags dev" onChange={(e) => setBuildFlags(e.target.value)} />
              <Input label="Program arguments" wrapperClassName="grow" value={args} placeholder="-port 8080" onChange={(e) => setArgs(e.target.value)} />
            </div>
          </>
        )}
        {type === 'npm' && (
          <div className="form-row">
            <Input label="Script" wrapperClassName="grow" value={config.script ?? ''} placeholder="dev" required onChange={(e) => update({ script: e.target.value })} />
            <Input label="Arguments" wrapperClassName="grow" value={args} placeholder="--port 3000" onChange={(e) => setArgs(e.target.value)} />
          </div>
        )}
        {type === 'python' && (
          <>
            <Field>
              <FieldLabel>Runs</FieldLabel>
              <Segment
                size="sm"
                aria-label="Python runs"
                options={[{ value: 'script', label: 'Script' }, { value: 'module', label: 'Module' }]}
                value={pythonModule ? 'module' : 'script'}
                onValueChange={(v) => setPythonModule(v === 'module')}
              />
            </Field>
            <div className="form-row">
              {pythonModule ? (
                <Input label="Module" wrapperClassName="grow" value={config.module ?? ''} placeholder="pytest or app.main" required onChange={(e) => update({ module: e.target.value })} />
              ) : (
                <Input label="Script" wrapperClassName="grow" value={config.program ?? ''} placeholder="app.py (relative to the working directory)" required onChange={(e) => update({ program: e.target.value })} />
              )}
              <Input label="Arguments" wrapperClassName="grow" value={args} placeholder={pythonModule ? 'tests/test_api.py::test_login -x' : '--port 8000'} onChange={(e) => setArgs(e.target.value)} />
            </div>
            <p className="muted hint">Runs with the interpreter from Settings ▸ Debugger, else the folder’s .venv or venv, else python3.</p>
          </>
        )}
        {type === 'make' && (
          <Input label="Target" value={config.target ?? ''} placeholder="default target" onChange={(e) => update({ target: e.target.value })} />
        )}

        <div className="form-row">
          <Input label="Working directory" wrapperClassName="grow" value={config.cwd ?? ''} placeholder="workspace folder (relative path)" onChange={(e) => update({ cwd: e.target.value })} />
          <Input label="Before launch" wrapperClassName="grow" value={config.before ?? ''} placeholder="e.g. make generate" onChange={(e) => update({ before: e.target.value })} />
        </div>
        <Textarea label="Environment" className="run-env" rows={3} value={env} placeholder={'KEY=value\nDEBUG=1'} spellCheck={false} onChange={(e) => setEnv(e.target.value)} />
        {(awsProfiles.length > 0 || awsProfile) && (
          <Field>
            <FieldLabel>AWS profile</FieldLabel>
            <Select
              block
              value={awsProfile}
              options={(awsProfiles.includes(awsProfile) || !awsProfile ? awsProfiles : [awsProfile, ...awsProfiles]).map((p) => ({ value: p, label: p }))}
              allowEmpty="— none —"
              onChange={(p) => setEnv((t) => setEnvVar(t, 'AWS_PROFILE', p || null))}
            />
          </Field>
        )}
        <Input label="Profile URL" value={config.profileURL ?? ''} placeholder="http://localhost:6060/debug/pprof/profile?seconds=10 (optional, net/http/pprof)" onChange={(e) => update({ profileURL: e.target.value })} />
        <Checkbox
          label="Prepares agent tasks’ worktrees"
          title="Flint runs it once in the new worktree of each agent task, before the agent starts: install the dependencies, copy an example configuration. FLINT_PORT is the first of the task’s own ports."
          checked={!!config.preparesWorktree}
          onCheckedChange={(on) => update({ preparesWorktree: on })}
        />
        <p className="muted hint">{debuggerNote(formDebugger(type, editing.config.type, savedDebugger))}</p>

        {status.kind === 'error' && <Alert size="inline" variant="negative">{status.message}</Alert>}
        <FormActions align="start">
          {editing.replaces && (
            <Button variant="destructive" type="button" onClick={() => void remove()} disabled={status.kind === 'busy'}>
              Delete
            </Button>
          )}
          <span className="muted hint fui-grow">.flint/run.json</span>
          <Button variant="plain" type="button" onClick={closeRunConfigDialog}>Cancel</Button>
          <Button variant="plain" type="button" onClick={(e) => valid(e) && void save(true)} disabled={status.kind === 'busy'}>Save &amp; Run</Button>
          <Button variant="plain" type="button" onClick={(e) => valid(e) && runWithoutSaving()} disabled={status.kind === 'busy'}>Run without Saving</Button>
          <Button variant="primary" type="submit" disabled={status.kind === 'busy'}>Save</Button>
        </FormActions>
      </Form>
    </Modal>
  )
}
