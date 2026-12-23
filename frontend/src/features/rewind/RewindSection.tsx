import { useEffect, useState } from 'react'
import { Button, Switch } from '@flint-ide/ui'
import * as Rewind from '../../../bindings/flint/internal/features/rewind/api'
import type { Usage } from '../../../bindings/flint/internal/features/rewind/models'
import { errorMessage } from '../../api/backend'
import { NumberField, Row } from '../../components/settings/fields'
import { formatSize } from '../../lib/remoteFiles'
import { confirmAction, showToast } from '../../store/dialog'
import { useSettings } from '../../store/settings'
import { BOUNDS, type RewindSettings } from './settings'

/** Settings ▸ Going Back. */
export function RewindSection({ active }: { active: boolean }) {
  const settings = useSettings((s) => s.settings.rewind)
  const update = useSettings((s) => s.update)
  const set = (change: Partial<RewindSettings>) => update({ rewind: { ...settings, ...change } })
  const [usage, setUsage] = useState<Usage | null>(null)
  const measure = () => void Rewind.Usage().then(setUsage, () => setUsage(null))
  useEffect(() => {
    if (active) measure()
  }, [active])
  const clear = async () => {
    if (!(await confirmAction('Forget what files were before the messages of every chat? You can no longer go back to them. The files themselves are not touched.', 'Forget'))) return
    try {
      await Rewind.Clear()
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
      <h2>Going Back</h2>
      <Row label="Keep files to go back to" hint="Before an agent starts on a message, Flint notes on this computer how the files of the chat's folder are, so a message's Go Back to Here… can bring them back. Files git ignores and files that hold credentials are left out.">
        <Switch checked={settings.enabled} onCheckedChange={(enabled) => set({ enabled })} />
      </Row>
      <Row label="Keep them for">{number('days', 1, 'days')}</Row>
      <Row label="Space on disk" hint="Over this, the oldest messages' files go first.">
        {number('maxTotalMB', 50, 'MB')}
      </Row>
      <Row label="Largest file">{number('maxFileKB', 256, 'KB')}</Row>
      <Row label="Stored now">
        <span className="muted">{usage ? `${usage.chats.toLocaleString()} ${usage.chats === 1 ? 'chat' : 'chats'}, ${formatSize(usage.bytes)}` : ''}</span>
        <Button size="sm" variant="ghost" disabled={!usage?.chats} onClick={() => void clear()}>
          Clear…
        </Button>
      </Row>
    </section>
  )
}
