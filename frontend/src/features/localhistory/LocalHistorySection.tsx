import { useEffect, useState } from 'react'
import { Button, Switch } from '@flint-ide/ui'
import * as LocalHistory from '../../../bindings/flint/internal/features/localhistory/api'
import type { Usage } from '../../../bindings/flint/internal/filehistory/models'
import { errorMessage } from '../../api/backend'
import { NumberField, Row } from '../../components/settings/fields'
import { formatSize } from '../../lib/remoteFiles'
import { confirmAction, showToast } from '../../store/dialog'
import { useSettings } from '../../store/settings'
import { BOUNDS, type LocalHistorySettings } from './settings'

/** Settings ▸ Local History. */
export function LocalHistorySection({ active }: { active: boolean }) {
  const settings = useSettings((s) => s.settings.localHistory)
  const update = useSettings((s) => s.update)
  const set = (change: Partial<LocalHistorySettings>) => update({ localHistory: { ...settings, ...change } })
  const [usage, setUsage] = useState<Usage | null>(null)
  const measure = () => void LocalHistory.Usage().then(setUsage, () => setUsage(null))
  useEffect(() => {
    if (active) measure()
  }, [active])
  const clear = async () => {
    if (!(await confirmAction('Delete every earlier version Flint kept, in all folders? The files themselves are not touched.', 'Delete'))) return
    try {
      await LocalHistory.Clear()
    } catch (err) {
      showToast(errorMessage(err), 'error')
    }
    measure()
  }
  const number = (key: keyof typeof BOUNDS, step: number, suffix?: string) => (
    <NumberField value={settings[key]} min={BOUNDS[key][0]} max={BOUNDS[key][1]} step={step} suffix={suffix} onCommit={(v) => set({ [key]: v })} />
  )
  return (
    <section>
      <h2>Local History</h2>
      <Row label="Keep earlier versions of files" hint="Each time a file of an open folder changes, Flint keeps its text on this computer, so you can get back what an agent, a tool or you overwrote. Binary files, files git ignores and files that hold credentials are left out.">
        <Switch checked={settings.enabled} onCheckedChange={(enabled) => set({ enabled })} />
      </Row>
      <Row label="Keep a version for" hint="Counted from when the text was replaced.">
        {number('days', 1, 'days')}
      </Row>
      <Row label="Versions per file">{number('versionsPerFile', 10)}</Row>
      <Row label="Space on disk" hint="Over this, the versions replaced longest ago go first.">
        {number('maxTotalMB', 50, 'MB')}
      </Row>
      <Row label="Largest file">{number('maxFileKB', 256, 'KB')}</Row>
      <Row label="Stored now">
        <span className="muted">{usage ? `${usage.files.toLocaleString()} files, ${formatSize(usage.bytes)}` : ''}</span>
        <Button size="sm" variant="ghost" disabled={!usage?.files} onClick={() => void clear()}>
          Clear…
        </Button>
      </Row>
    </section>
  )
}
