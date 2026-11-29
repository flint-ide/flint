import { useSettings, settingsFilePath } from '../../store/settings'
import { useEditor } from '../../store/editor'
import { notAppliedText, restartText } from '../../lib/settingsFile'
import { showToast } from '../../store/dialog'
import { errorMessage } from '../../api/backend'
import { Button } from '@flint-ide/ui'

/** Above the Settings pages while settings.json on disk cannot be applied. */
export function SettingsProblemBanner() {
  const problem = useSettings((s) => s.problem)
  if (!problem) return null
  const open = () =>
    settingsFilePath().then(
      (path) => useEditor.getState().openFile(path),
      (err) => showToast(`settings.json not opened: ${errorMessage(err)}`, 'error'),
    )
  return (
    <div className="settings-problem" role="alert">
      <span>{notAppliedText(problem)}</span>
      <Button size="sm" variant="tint" onClick={() => void open()}>
        Open settings.json
      </Button>
    </div>
  )
}

/** "Takes effect after restart" next to a field whose value is saved but read once. */
export function RestartNote({ settingKey }: { settingKey: string }) {
  const text = useSettings((s) => restartText(s.restart, settingKey))
  return text ? <span className="settings-restart muted">{text}</span> : null
}
