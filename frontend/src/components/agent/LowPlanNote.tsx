import { useEffect, useState } from 'react'
import * as UsageAPI from '../../../bindings/flint/usageapi'
import { useUsage } from '../../store/usage'

/** Before a lot of work is started: which windows of the plans behind these agents are nearly used up (Go knows the engine of a defined agent). */
export function LowPlanNote({ agents }: { agents: string[] }) {
  const windows = useUsage((s) => s.plan.windows)
  const [note, setNote] = useState('')
  const names = [...new Set(agents)].join('\n')
  useEffect(() => {
    let live = true
    const ask = names && windows.some((w) => w.low) ? UsageAPI.LowPlan(names.split('\n')) : Promise.resolve('')
    ask.then((text) => live && setNote(text), () => live && setNote(''))
    return () => {
      live = false
    }
  }, [names, windows])
  if (!note) return null
  return <p className="muted hint plan-note">{note}</p>
}
