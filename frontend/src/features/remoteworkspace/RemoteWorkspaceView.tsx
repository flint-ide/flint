import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  Alert, Badge, Button, ChatMarkdown, ChatMessage, ChatNotice, ChatPermission, Input, Textarea, ToolCall, ToolCallOutput, toolStatus,
} from '@flint-ide/ui'
import type { ContributedTab } from '../../lib/features'
import {
  EARLIER_NOTE, QUESTION_BUTTONS, TRANSCRIPT_CUT_NOTE, actionsEnabled, chatAcceptsMessages, coerceTabData, emptyTranscript, errorTitle, folderRows,
  readCoalescer, readTranscript, readAll, readsFor, runActions, runStateLabel, showsInstallSteps, taskStoppable, workspaceBanner,
  type ChatEventsReply, type Reads, type Transcript, type WorkspaceStatus,
} from '../../lib/remoteWorkspace'
import { errorMessage } from '../../api/backend'
import { showToast } from '../../store/dialog'
import { useSettings } from '../../store/settings'
import { useWorkspace } from '../../store/workspace'
import { machineLabel } from '../../lib/machines'
import { pastedImages } from '../../lib/chatImages'
import { RemoteWorkspaceAPI, connectMachine, disconnectMachine, machineName, onRemoteChanged, openRemoteFolder, refreshStatus, useRemote } from './store'

// The remote workspace tab (docs/design/remote-workspaces.md). Everything shown here is data from another
// machine: it is rendered as React text, never as HTML, and nothing in it is opened or run on this computer
// (a path in a transcript names a file on the machine). The machine decides trust and approval; "Approve…"
// and "Allow once…" are asked of you in a native dialog this view cannot answer.

/** The tab: a machine picker, a folder picker, or a workspace, by what its data says. */
export function RemoteWorkspaceView({ tab }: { tab: ContributedTab; active: boolean }) {
  const data = coerceTabData(tab.data)
  if (!data) return <p className="muted empty">This remote workspace tab has no machine.</p>
  if (!data.machine) return <MachineList />
  if (!data.folder) return <FolderList machine={data.machine} />
  return <Workspace machine={data.machine} folder={data.folder} />
}

function useStatus(machine: string): WorkspaceStatus | undefined {
  const status = useRemote((s) => s.statuses[machine])
  useEffect(() => void refreshStatus(machine), [machine])
  return status
}

function ConnectionBanner({ machine, status, onConnect }: { machine: string; status: WorkspaceStatus | undefined; onConnect: () => void }) {
  const banner = workspaceBanner(status)
  const name = machineName(machine)
  const [steps, setSteps] = useState<{ title: string; command: string; note: string }[] | null>(null)
  if (!banner) return null
  const failed = status?.state === 'failed'
  return (
    <div className={`rw-banner ${banner.tone}`} role={failed ? 'alert' : 'status'}>
      {failed && <strong>{errorTitle(status?.kind ?? '')}. </strong>}
      <span className="selectable">{banner.text}</span>
      {status?.state === 'idle' || status === undefined ? (
        <Button size="sm" variant="primary" onClick={onConnect}>Connect</Button>
      ) : banner.retry ? (
        <Button size="sm" variant="primary" onClick={onConnect}>Retry</Button>
      ) : null}
      {failed && showsInstallSteps(status?.kind ?? '') && (
        <Button size="sm" variant="plain" onClick={() => void RemoteWorkspaceAPI.InstallSteps().then((i) => setSteps(i.steps ?? []))}>
          Install steps
        </Button>
      )}
      {steps && (
        <ol className="rw-steps">
          {steps.map((s, i) => (
            <li key={i}>
              {s.title}
              {s.command && <pre className="selectable">{s.command}</pre>}
              {s.note && <div className="muted">{s.note}</div>}
            </li>
          ))}
        </ol>
      )}
      <span className="muted"> {name}</span>
    </div>
  )
}

/** "Open Remote Workspace…": the machines of Settings ▸ Machines. */
function MachineList() {
  const machines = useSettings((s) => s.settings.machines)
  const statuses = useRemote((s) => s.statuses)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState('')
  const open = async (id: string) => {
    setBusy(id)
    setError('')
    const err = await connectMachine(id)
    setBusy('')
    if (err) setError(err)
    else openRemoteFolder(id, '')
  }
  return (
    <div className="rw-page">
      <h1>Open Remote Workspace</h1>
      <p className="muted">
        Drive Flint on another computer over your own ssh: its workflow runs, agent tasks and agent chats, with gates approved here. Start
        its daemon first: <code>flint daemon --allow-desktop --trust &lt;folder&gt;</code>. Its files, search and git are in the Remote panel; language servers
        and debugging there are not in this window yet.
      </p>
      {machines.length === 0 && <p className="muted">No machines yet. Add one under Settings ▸ Machines.</p>}
      {error && <Alert size="inline" variant="negative">{error}</Alert>}
      {machines.map((m) => (
        <div key={m.id} className="rw-row">
          <span className="rw-grow selectable">{machineLabel(m)}</span>
          <span className="muted selectable">{m.port ? `${m.target}:${m.port}` : m.target}</span>
          {statuses[m.id]?.state === 'connected' && <Badge size="sm">connected</Badge>}
          <Button size="sm" variant="primary" disabled={busy !== ''} onClick={() => void open(m.id)}>
            {busy === m.id ? 'Connecting…' : 'Open'}
          </Button>
        </div>
      ))}
    </div>
  )
}

/** The folders the machine's daemon serves, each with the machine's own trust decision. */
function FolderList({ machine }: { machine: string }) {
  const status = useStatus(machine)
  const folders = useRemote((s) => s.folders[machine])
  const [error, setError] = useState('')
  const name = machineName(machine)
  const connect = async () => setError(await connectMachine(machine))
  const rows = folderRows(folders ?? [], name)
  return (
    <div className="rw-page">
      <h1>{name}</h1>
      <ConnectionBanner machine={machine} status={status} onConnect={() => void connect()} />
      {error && <Alert size="inline" variant="negative">{error}</Alert>}
      {rows.length > 0 && <p className="muted">The folders Flint on {name} serves. Trust is the machine&apos;s own decision.</p>}
      {rows.map((r) => (
        <div key={r.path} className="rw-row">
          <span className="rw-grow selectable" title={r.path}>{r.name}</span>
          <span className="muted selectable">{r.path}</span>
          <Badge size="sm" color={r.trusted ? 'green' : 'grey'}>{r.detail}</Badge>
          <Button size="sm" variant="primary" onClick={() => openRemoteFolder(machine, r.path)}>Open</Button>
        </div>
      ))}
      {status?.state === 'connected' && (
        <Button variant="plain" onClick={() => void disconnectMachine(machine)}>Disconnect</Button>
      )}
    </div>
  )
}

interface Run { id: string; workflow: string; title: string; state: string; error: string; actions: string[]; steps: Step[]; log: { text: string }[] }
interface Step { id: string; title: string; kind: string; state: string; output: string; failures: string; outputs: { attempt: number; kept: boolean }[]; question?: Question | null }
interface Question { chat: string; request: string; title: string; kind: string; input: string }
interface Task { id: string; title: string; agent: string; branch: string; state: string; error: string; blocked: string }
interface Chat { id: string; agent: string; state: string; task?: string; live: boolean; last: number }

/** A folder's workspace: its runs, agent tasks and chats on the machine. */
function Workspace({ machine, folder }: { machine: string; folder: string }) {
  const status = useStatus(machine)
  const name = machineName(machine)
  const enabled = actionsEnabled(status)
  const [runs, setRuns] = useState<Run[]>([])
  const [tasks, setTasks] = useState<Task[]>([])
  const [chats, setChats] = useState<Chat[]>([])
  const [questions, setQuestions] = useState<Question[]>([])
  const [workflows, setWorkflows] = useState<string[]>([])
  const [openRun, setOpenRun] = useState('')
  const [openChat, setOpenChat] = useState('')
  const [transcript, setTranscript] = useState<Transcript>(emptyTranscript)
  const [error, setError] = useState('')
  const shown = useRef(0)
  const chatRef = useRef('')
  chatRef.current = openChat
  shown.current = transcript.last
  const transcriptRef = useRef<Transcript>(emptyTranscript)

  const guard = useCallback(async (fn: () => Promise<unknown>): Promise<boolean> => {
    try {
      await fn()
      setError('')
      return true
    } catch (err) {
      setError(errorMessage(err))
      return false
    }
  }, [])
  // Transcript reads run one at a time, each from the transcript as it is when it starts, so an older read never replaces a newer one.
  const transcriptQueue = useRef<Promise<unknown>>(Promise.resolve())

  const readNow = useCallback(
    async (r: Reads) => {
      const jobs: Promise<unknown>[] = []
      if (r.runs) jobs.push(RemoteWorkspaceAPI.Runs(machine, folder).then((v) => setRuns((v ?? []) as unknown as Run[])))
      if (r.tasks) jobs.push(RemoteWorkspaceAPI.Tasks(machine, folder).then((v) => setTasks((v ?? []) as unknown as Task[])))
      if (r.chats) jobs.push(RemoteWorkspaceAPI.Chats(machine, folder).then((v) => setChats((v ?? []) as unknown as Chat[])))
      if (r.questions) jobs.push(RemoteWorkspaceAPI.Questions(machine, folder).then((v) => setQuestions((v ?? []) as unknown as Question[])))
      const chat = chatRef.current
      if (r.transcript && chat) {
        const job = transcriptQueue.current.catch(() => undefined).then(async () => {
          if (chatRef.current !== chat) return // another chat was opened meanwhile
          const t = await readTranscript(transcriptRef.current, (after) =>
            RemoteWorkspaceAPI.ChatEvents(machine, folder, chat, after).then((v) => v as unknown as ChatEventsReply),
          )
          if (chatRef.current !== chat) return
          transcriptRef.current = t
          setTranscript(t)
        })
        transcriptQueue.current = job
        jobs.push(job)
      }
      await guard(() => Promise.all(jobs))
    },
    [machine, folder, guard],
  )
  // One read set in flight per tab, and one merged set after it, however many remote:changed arrive.
  const read = useMemo(() => readCoalescer(readNow), [readNow])

  // After a connect or a reconnect the tab reads everything again; open chats continue from the last event shown.
  useEffect(() => {
    if (!enabled) return
    void read(readAll())
    void guard(() => RemoteWorkspaceAPI.Workflows(machine, folder).then((v) => setWorkflows((v.workflows ?? []).filter((w) => !w.problem).map((w) => w.name))))
  }, [enabled, read, guard, machine, folder])

  useEffect(
    () =>
      onRemoteChanged((m, c) => {
        if (m === machine) void read(readsFor(c, chatRef.current, shown.current))
      }),
    [machine, read],
  )

  const connect = async () => {
    const err = await connectMachine(machine)
    if (err) setError(err)
  }
  const pickChat = (id: string) => {
    setTranscript(emptyTranscript)
    transcriptRef.current = emptyTranscript
    setOpenChat(id)
    chatRef.current = id
    shown.current = 0
    void read({ runs: false, tasks: false, chats: false, questions: false, transcript: true })
  }
  const run = runs.find((r) => r.id === openRun)

  return (
    <div className="rw-page rw-workspace">
      <h1>
        {name} ▸ <span className="selectable" title={folder}>{folder}</span>{' '}
        <Button size="sm" variant="plain" onClick={() => useWorkspace.getState().setSidebar('remote')} title="Files, search and changes of this folder">Files</Button>
      </h1>
      <ConnectionBanner machine={machine} status={status} onConnect={() => void connect()} />
      {error && <Alert size="inline" variant="negative">{error}</Alert>}

      <section aria-label="Runs">
        <h2>Runs <Badge size="sm">{runs.length}</Badge></h2>
        <NewRun enabled={enabled} workflows={workflows} onStart={(w, t, a) => guard(() => RemoteWorkspaceAPI.StartRun(machine, folder, w, t, a).then((r) => { setOpenRun(r.id); return read({ ...readAll(), transcript: false }) }))} />
        {runs.map((r) => (
          <div key={r.id} className={`rw-row ${openRun === r.id ? 'on' : ''}`}>
            <button className="rw-link rw-grow" onClick={() => setOpenRun(openRun === r.id ? '' : r.id)}>{r.title || r.workflow}</button>
            <span className="muted">{r.workflow}</span>
            <Badge size="sm">{runStateLabel(r.state)}</Badge>
          </div>
        ))}
        {run && <RunDetail machine={machine} folder={folder} run={run} enabled={enabled} guard={guard} onChanged={() => read({ ...readAll(), transcript: false })} />}
      </section>

      <section aria-label="Agent tasks">
        <h2>Agent tasks <Badge size="sm">{tasks.length}</Badge></h2>
        <NewTask enabled={enabled} onCreate={(d, a) => guard(() => RemoteWorkspaceAPI.NewTask(machine, folder, d, a).then(() => read({ ...readAll(), transcript: false })))} />
        {tasks.map((t) => {
          const chat = chats.find((c) => c.task === t.id)
          return (
            <div key={t.id} className="rw-row">
              <span className="rw-grow selectable">{t.title}</span>
              <span className="muted selectable">{t.branch}</span>
              <Badge size="sm">{t.state}{t.blocked ? ` (${t.blocked})` : ''}</Badge>
              {chat && <Button size="sm" variant="plain" onClick={() => pickChat(chat.id)}>Open chat</Button>}
              <Button size="sm" variant="plain" disabled={!enabled || !taskStoppable(t.state)} onClick={() => void guard(() => RemoteWorkspaceAPI.StopTask(machine, folder, t.id).then(() => read({ ...readAll(), transcript: false })))}>
                Stop
              </Button>
            </div>
          )
        })}
      </section>

      <section aria-label="Chats">
        <h2>Chats <Badge size="sm">{chats.length}</Badge></h2>
        {chats.map((c) => (
          <div key={c.id} className={`rw-row ${openChat === c.id ? 'on' : ''}`}>
            <button className="rw-link rw-grow" onClick={() => pickChat(c.id)}>{c.agent || 'agent'} · {c.id.slice(0, 8)}</button>
            <Badge size="sm">{c.state}</Badge>
          </div>
        ))}
        {questions.map((q) => (
          <ChatPermission
            key={`${q.chat}/${q.request}`}
            kind={q.kind}
            disabled={!enabled}
            title={q.title}
            input={q.input}
            options={[{ id: 'allow', name: QUESTION_BUTTONS[0], kind: 'allow_once' }, { id: 'deny', name: QUESTION_BUTTONS[1], kind: 'reject_once' }]}
            onAnswer={(id) =>
              void guard(() =>
                (id === 'allow' ? RemoteWorkspaceAPI.Allow(machine, folder, q.chat, q.request) : RemoteWorkspaceAPI.Deny(machine, folder, q.chat, q.request)).then(() =>
                  read({ ...readAll(), transcript: false }),
                ),
              )
            }
          />
        ))}
        {openChat && (
          <ChatPane
            machineName={name}
            transcript={transcript}
            chat={chats.find((c) => c.id === openChat)}
            enabled={enabled}
            onSend={(text) => guard(() => RemoteWorkspaceAPI.SendMessage(machine, folder, openChat, text))}
            onStop={() => guard(() => RemoteWorkspaceAPI.StopChat(machine, folder, openChat).then(() => read({ ...readAll(), transcript: false })))}
          />
        )}
      </section>
    </div>
  )
}

function NewRun({ enabled, workflows, onStart }: { enabled: boolean; workflows: string[]; onStart: (workflow: string, task: string, agent: string) => Promise<boolean> }) {
  const [open, setOpen] = useState(false)
  const [workflow, setWorkflow] = useState('')
  const [task, setTask] = useState('')
  const [agent, setAgent] = useState('')
  if (!open) return <Button size="sm" variant="plain" disabled={!enabled} onClick={() => setOpen(true)}>Run Workflow…</Button>
  const chosen = workflow || workflows[0] || ''
  return (
    <form className="rw-form" onSubmit={(e) => { e.preventDefault(); void onStart(chosen, task, agent).then((ok) => { if (ok) { setOpen(false); setTask('') } }) }}>
      <label>Workflow <select value={chosen} onChange={(e) => setWorkflow(e.target.value)}>{workflows.map((w) => <option key={w} value={w}>{w}</option>)}</select></label>
      <Textarea aria-label="Task" placeholder="What should the run deliver?" value={task} onChange={(e) => setTask(e.target.value)} />
      <Input aria-label="Agent (optional)" placeholder="Agent (optional)" value={agent} onChange={(e) => setAgent(e.target.value)} />
      <Button type="submit" size="sm" variant="primary" disabled={!enabled || !chosen || task.trim() === ''}>Start</Button>
      <Button type="button" size="sm" variant="plain" onClick={() => setOpen(false)}>Cancel</Button>
    </form>
  )
}

function NewTask({ enabled, onCreate }: { enabled: boolean; onCreate: (description: string, agent: string) => Promise<boolean> }) {
  const [open, setOpen] = useState(false)
  const [description, setDescription] = useState('')
  const [agent, setAgent] = useState('')
  if (!open) return <Button size="sm" variant="plain" disabled={!enabled} onClick={() => setOpen(true)}>New Agent Task…</Button>
  return (
    <form className="rw-form" onSubmit={(e) => { e.preventDefault(); void onCreate(description, agent).then((ok) => { if (ok) { setOpen(false); setDescription('') } }) }}>
      <Textarea aria-label="Description" placeholder="What should the agent do?" value={description} onChange={(e) => setDescription(e.target.value)} />
      <Input aria-label="Agent (optional)" placeholder="Agent (optional)" value={agent} onChange={(e) => setAgent(e.target.value)} />
      <Button type="submit" size="sm" variant="primary" disabled={!enabled || description.trim() === ''}>Create</Button>
      <Button type="button" size="sm" variant="plain" onClick={() => setOpen(false)}>Cancel</Button>
    </form>
  )
}

function RunDetail({ machine, folder, run, enabled, guard, onChanged }: {
  machine: string; folder: string; run: Run; enabled: boolean; guard: (fn: () => Promise<unknown>) => Promise<boolean>; onChanged: () => Promise<void>
}) {
  const a = runActions(run.actions ?? [])
  const [log, setLog] = useState<{ step: string; text: string } | null>(null)
  const [back, setBack] = useState<{ step: string; note: string } | null>(null)
  const act = (fn: () => Promise<unknown>) => guard(() => fn().then(onChanged))
  return (
    <div className="rw-detail">
      {run.error && <Alert size="inline" variant="negative">{run.error}</Alert>}
      <ol className="rw-steps">
        {run.steps.map((s) => (
          <li key={s.id}>
            <strong className="selectable">{s.title}</strong> <Badge size="sm">{s.state || 'pending'}</Badge> <span className="muted">{s.kind}</span>
            {s.question && <div className="muted selectable">Waiting for an answer in a chat: {s.question.title}</div>}
            {s.failures && <pre className="selectable">{s.failures}</pre>}
            {s.output && <pre className="selectable">{s.output}</pre>}
            {s.kind === 'script' && (s.outputs ?? []).some((o) => o.kept) && (
              <Button size="sm" variant="plain" onClick={() => void guard(() => RemoteWorkspaceAPI.RunLog(machine, folder, run.id, s.id, 0).then((l) => setLog({ step: s.title, text: l.text })))}>Show log</Button>
            )}
            {a.sendBack && <Button size="sm" variant="plain" disabled={!enabled} onClick={() => setBack({ step: s.id, note: '' })}>Send back…</Button>}
          </li>
        ))}
      </ol>
      <div className="rw-actions">
        {a.approve && <Button size="sm" variant="primary" disabled={!enabled} onClick={() => void act(() => RemoteWorkspaceAPI.Approve(machine, folder, run.id))}>Approve…</Button>}
        {a.retry && <Button size="sm" variant="plain" disabled={!enabled} onClick={() => void act(() => RemoteWorkspaceAPI.Retry(machine, folder, run.id))}>Retry</Button>}
        {a.stop && <Button size="sm" variant="plain" disabled={!enabled} onClick={() => void act(() => RemoteWorkspaceAPI.StopRun(machine, folder, run.id))}>Stop</Button>}
      </div>
      {back && (
        <form className="rw-form" onSubmit={(e) => { e.preventDefault(); void act(() => RemoteWorkspaceAPI.SendBack(machine, folder, run.id, back.step, back.note)).then((ok) => { if (ok) setBack(null) }) }}>
          <Textarea aria-label="Note" placeholder="What should the step's agent change?" value={back.note} onChange={(e) => setBack({ ...back, note: e.target.value })} />
          <Button type="submit" size="sm" variant="primary" disabled={!enabled}>Send back</Button>
          <Button type="button" size="sm" variant="plain" onClick={() => setBack(null)}>Cancel</Button>
        </form>
      )}
      {log && (
        <div>
          <strong>{log.step}</strong> <Button size="sm" variant="plain" onClick={() => setLog(null)}>Close</Button>
          <pre className="selectable rw-log">{log.text}</pre>
        </div>
      )}
      {run.log?.length > 0 && <details><summary className="muted">Log</summary>{run.log.map((l, i) => <div key={i} className="selectable muted">{l.text}</div>)}</details>}
    </div>
  )
}

/** A chat's transcript with the local chat's look; a composer, Stop, and nothing opened on this computer. */
function ChatPane({ machineName, transcript, chat, enabled, onSend, onStop }: {
  machineName: string; transcript: Transcript; chat: Chat | undefined; enabled: boolean; onSend: (text: string) => Promise<boolean>; onStop: () => Promise<boolean>
}) {
  const [text, setText] = useState('')
  const items = useMemo(() => transcript.chat.items, [transcript])
  const canSend = enabled && !!chat && chatAcceptsMessages(chat.live, chat.state)
  return (
    <div className="rw-chat">
      {transcript.cut && <ChatNotice variant="divider">{TRANSCRIPT_CUT_NOTE}</ChatNotice>}
      {transcript.earlier && !transcript.cut && <ChatNotice variant="divider">{EARLIER_NOTE(machineName)}</ChatNotice>}
      {items.map((it, i) => {
        switch (it.type) {
          case 'user':
            return <ChatMessage key={i} role="user" from={it.from}><ChatMarkdown text={it.text} /></ChatMessage>
          case 'assistant':
            return <ChatMessage key={i} role="assistant"><ChatMarkdown text={it.text} /></ChatMessage>
          case 'thought':
            return <ChatMessage key={i} role="thought"><ChatMarkdown text={it.text} /></ChatMessage>
          case 'tool':
            return (
              <ToolCall key={it.call.id} kind={it.call.kind} title={it.call.title || it.call.kind || 'tool'} status={toolStatus(it.call.status)} live={transcript.chat.busy}
                paths={(it.call.paths?.length ?? 0) > 0 && it.call.paths!.slice(0, 4).map((p) => <code key={p} className="selectable">{p}</code>)}>
                {it.call.input && <ToolCallOutput>{it.call.input}</ToolCallOutput>}
                {it.call.output && <ToolCallOutput muted>{it.call.output}</ToolCallOutput>}
              </ToolCall>
            )
          case 'error':
            return <ChatMessage key={i} role="error">{it.text}</ChatMessage>
          default:
            return null
        }
      })}
      <form className="rw-form" onSubmit={(e) => { e.preventDefault(); const t = text; setText(''); void onSend(t).then((ok) => { if (!ok) setText((cur) => cur || t) }) }}>
        <Textarea aria-label="Message" placeholder={canSend ? 'Message the agent' : 'The agent is working or waiting for you'} value={text} disabled={!canSend} onChange={(e) => setText(e.target.value)}
          onPaste={(e) => {
            if (pastedImages([...e.clipboardData.files], e.clipboardData.getData('text/plain')).length === 0) return
            e.preventDefault()
            showToast(`Images can't be sent to a chat on another machine yet: put the file in the project on ${machineName} and name it in the message.`, 'info')
          }} />
        <Button type="submit" size="sm" variant="primary" disabled={!canSend || text.trim() === ''}>Send</Button>
        <Button type="button" size="sm" variant="plain" disabled={!enabled || !chat?.live} onClick={() => void onStop().then((ok) => { if (ok) showToast('Chat stopped', 'info') })}>Stop</Button>
      </form>
    </div>
  )
}
