import { useEffect, useRef } from 'react'
import { Button } from '@flint-ide/ui'
import { Row } from '../../components/settings/fields'
import { relativeTo } from '../../lib/paths'
import { rootFor } from '../../store/activeRoot'
import { useEditor } from '../../store/editor'
import { useWorkspace } from '../../store/workspace'
import { askToCorrect, checkAll, useInstructions } from './store'
import type { CheckedFile } from './instructions'

/** Settings ▸ Agent Context: what the instruction files name that isn't there. */
export function InstructionRows() {
  const { report, checking } = useInstructions((s) => s)
  const open = useWorkspace((s) => s.roots.length > 0)
  // The page is long and this is its end: a check that ends shows its answer.
  const end = useRef<HTMLDivElement>(null)
  const waiting = useRef(false)
  useEffect(() => {
    if (!checking && waiting.current) end.current?.scrollIntoView({ block: 'nearest' })
    waiting.current = checking
  }, [checking])
  const files = report?.files ?? []
  const outdated = files.filter((f) => f.findings.length > 0)
  const byRoot = new Map<string, CheckedFile[]>()
  for (const f of outdated) byRoot.set(rootFor(f.path), [...(byRoot.get(rootFor(f.path)) ?? []), f])
  return (
    <>
      <h3>Instruction files</h3>
      <Row
        label="Check the agents' instructions"
        hint="Paths, links and commands that CLAUDE.md, AGENTS.md, .claude/rules and .flint/agents name but the repository no longer has. Also marked in the editor. Nothing is changed."
      >
        <Button variant="plain" size="sm" disabled={checking || !open} onClick={() => void checkAll()}>
          {checking ? 'Checking…' : 'Check'}
        </Button>
      </Row>
      {report && outdated.length === 0 && report.errors.length === 0 && (
        <p className="muted settings-note">
          {files.length === 0 ? 'The open folders have no such files.' : `Nothing missing in ${files.length === 1 ? 'one file' : `${files.length} files`}.`}
        </p>
      )}
      {[...byRoot].map(([root, list]) => (
        <div key={root} className="instruction-findings">
          {list.flatMap((f) =>
            f.findings.map((x) => (
              <Button
                key={`${f.path}:${x.line}:${x.from}`} variant="ghost" size="sm" className="instruction-finding" title={`${f.path}:${x.line}`}
                onClick={() => useEditor.getState().openFile(f.path, { line: x.line, from: x.from, to: x.to })}
              >
                <span className="muted">{relativeTo(root, f.path) ?? f.path}:{x.line}</span>
                <span>{x.message}</span>
              </Button>
            )),
          )}
          <Button variant="ghost" size="sm" onClick={() => askToCorrect(list)}>✦ Ask agent</Button>
        </div>
      ))}
      {report?.errors.map((e) => <p key={e} className="settings-note error selectable">{e}</p>)}
      <div ref={end} />
    </>
  )
}
