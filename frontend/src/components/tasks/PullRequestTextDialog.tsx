import { Button, FormActions } from '@flint-ide/ui'
import { Modal } from '../layout/Modal'
import type { PullRequestText } from '../../store/agentTasks'

/**
 * What Create PR would publish now, as the exact Markdown: a rendered one would hide what GitHub gets and Flint
 * does not draw (a comment, HTML).
 */
export function PullRequestTextDialog({ text, onClose }: { text: PullRequestText; onClose: () => void }) {
  return (
    <Modal title={text.title} onClose={onClose} className="wf-dialog pr-text">
      <div className="muted">{text.branch} at {text.commit.slice(0, 7)} into {text.base}. Nothing is published yet.</div>
      <pre className="selectable" tabIndex={0}>{text.body}</pre>
      <FormActions align="end">
        <Button variant="plain" type="button" onClick={onClose}>Close</Button>
      </FormActions>
    </Modal>
  )
}
