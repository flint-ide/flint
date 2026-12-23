// Do the agents' instructions still fit the code? (Go:
// internal/features/instructions; docs/design/instruction-check.md): marks in
// CLAUDE.md, AGENTS.md … and the list in Settings ▸ Agent Context
// (InstructionRows, shown by McpServerSection).
import { defineFeature } from '../../lib/features'
import { useWorkspace } from '../../store/workspace'
import { ASK } from './instructions'
import { MARKS, askAboutFile, showInstructionCheck, watchInstructionFiles } from './store'

export default defineFeature({
  id: 'instructions',
  commands: [
    {
      id: 'instructions.check', title: 'Check Agent Instructions', category: 'Agent', keywords: 'claude.md agents.md outdated stale paths links',
      when: () => useWorkspace.getState().roots.length > 0, run: showInstructionCheck,
    },
  ],
  decorationSets: [
    {
      id: MARKS, title: 'Agent instructions', group: 'Agent instructions',
      command: (ref) => (ref.id === ASK && typeof ref.args === 'string' ? askAboutFile(ref.args) : undefined),
    },
  ],
  activate: watchInstructionFiles,
})
