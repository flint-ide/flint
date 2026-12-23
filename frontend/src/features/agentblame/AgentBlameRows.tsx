import { Button, Switch } from '@flint-ide/ui'
import * as AgentBlame from '../../../bindings/flint/internal/features/agentblame/api'
import { errorMessage } from '../../api/backend'
import { Row } from '../../components/settings/fields'
import { confirmAction, showToast } from '../../store/dialog'
import { useSettings } from '../../store/settings'

/** Settings ▸ Agents: what Flint remembers of the commits agents make. */
export function AgentBlameRows() {
  const settings = useSettings((s) => s.settings.agentBlame)
  const update = useSettings((s) => s.update)
  const clear = async () => {
    if (!(await confirmAction('Forget which agent made which commit, in all repositories? The commits themselves are not touched.', 'Forget'))) return
    try {
      await AgentBlame.Clear()
    } catch (err) {
      showToast(errorMessage(err), 'error')
    }
  }
  return (
    <Row
      label="Remember which agent made a commit"
      hint="Git blame then shows ✦ on its lines, with the chat, the workflow step and the prompt. Kept on this computer; the commits are not changed."
    >
      <Switch checked={settings.enabled} onCheckedChange={(enabled) => update({ agentBlame: { ...settings, enabled } })} />
      <Button variant="ghost" size="sm" onClick={() => void clear()}>
        Forget all…
      </Button>
    </Row>
  )
}
