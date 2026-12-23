// Agent blame (Go: internal/features/agentblame; docs/design/agent-blame.md):
// which agent chat made the commit of a blamed line. It shows in the editor's
// blame column (components/editor/useBlame.ts).
import { defineFeature } from '../../lib/features'
import { agentBlameSettings } from './settings'

export default defineFeature({ id: 'agentblame', settings: [agentBlameSettings] })
