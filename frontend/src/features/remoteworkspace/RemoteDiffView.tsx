import { ViewToolbar } from '@flint-ide/ui'
import type { ContributedTab } from '../../lib/features'
import { TextDiff } from '../../components/editor/TextDiff'
import { coerceDiff } from './diff'

/** A read-only side-by-side diff of two texts (the machine's file against a buffer, or HEAD against the work tree). */
export function RemoteDiffView({ tab }: { tab: ContributedTab; active: boolean }) {
  const data = coerceDiff(tab.data)
  if (!data) return <p className="muted empty">Nothing to compare.</p>
  return (
    <div className="diff-view">
      <ViewToolbar aria-label="Diff">
        <span className="muted">{data.baseLabel}</span>
        <span className="truncate" title={data.path}>{data.path}</span>
        <span className="muted">{data.label}</span>
      </ViewToolbar>
      {data.note ? <div className="placeholder muted">{data.note}</div> : <TextDiff base={data.base} current={data.current} path={data.path} />}
    </div>
  )
}
