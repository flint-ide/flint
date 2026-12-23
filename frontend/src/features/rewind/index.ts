// Going back in an agent chat (Go: internal/features/rewind; docs/design/chat-rewind.md):
// the files as they were before one of the user's messages, the conversation, or both. The chat's
// messages open the dialog (components/agent/AgentChat.tsx), which Overlays.tsx shows.
import { defineFeature } from '../../lib/features'
import { lazyPreload } from '../../lib/lazyPreload'
import { rewindSettings } from './settings'
import { activeChat, goBackTo, lastTurn, undoGoingBack } from './store'

const RewindSection = lazyPreload(() => import('./RewindSection').then((m) => ({ default: m.RewindSection })))

const KEYWORDS = 'rewind checkpoint restore revert undo agent chat message earlier fork'

export default defineFeature({
  id: 'rewind',
  settings: [rewindSettings],
  commands: [
    {
      id: 'rewind.last', title: 'Go Back to the Last Message…', category: 'Agent', keywords: KEYWORDS,
      when: () => !!lastTurn(activeChat()),
      run: () => {
        const session = activeChat()
        const turn = lastTurn(session)
        if (session && turn) goBackTo(session.id, turn)
      },
    },
    {
      id: 'rewind.undo', title: 'Undo Going Back in the Chat', category: 'Agent', keywords: KEYWORDS,
      when: () => !!lastTurn(activeChat()),
      run: () => {
        const session = activeChat()
        if (session) void undoGoingBack(session.id)
      },
    },
  ],
  settingsPages: [{ id: 'rewind', label: 'Going Back', order: 106, component: RewindSection }],
})
