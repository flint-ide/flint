import { useState } from 'react'
import { Button } from '@flint-ide/ui'
import { factText, factTitle, stillPasses, type TestCheckInfo } from '../../lib/testCheck'

/**
 * What Flint's check of one test gave: a quiet fact, what was taken out for it on hover, how the test failed on a
 * click (plain text, never rendered). Only a test that does not notice the change has something to ask the agent.
 */
export function TestFact({ check, onAsk }: { check: TestCheckInfo; onAsk: () => void }) {
  const [open, setOpen] = useState(false)
  return (
    <div className="test-fact">
      <span title={factTitle(check) || undefined}>{factText(check)}</span>
      {check.output && (
        <Button variant="ghost" size="sm" aria-expanded={open} onClick={() => setOpen(!open)}>
          {open ? 'Hide output' : 'Show output'}
        </Button>
      )}
      {stillPasses(check) && (
        <Button variant="ghost" size="sm" onClick={onAsk} title="Put this in the task's chat as a draft">✦ Ask agent</Button>
      )}
      {open && check.output && <pre className="wf-output test-fact-output fui-mono" aria-label="Output of the test">{check.output}</pre>}
    </div>
  )
}
