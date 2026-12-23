// The way from a blamed line to the agent's chat and workflow run.
import * as AgentBlame from '../../../bindings/flint/internal/features/agentblame/api'
import type { DropdownItem } from '../../components/ui/Dropdown'
import { chatLocalId, chatTabId, useAgentChat } from '../../store/agentChat'
import { loadTasks, openTask, useTasks } from '../../store/agentTasks'
import { showToast } from '../../store/dialog'
import { useEditor } from '../../store/editor'
import { ClipboardSetText } from '../../wails/runtime'
import { openRun } from '../workflows/store'
import type { Origin } from './origin'

export const EVENT_CHANGED = 'agentblame:changed'

export const loadOrigins = AgentBlame.Origins

/** Shows the chat that made the commit, or the agent task it worked for when its tab is closed. */
async function showChat(o: Origin): Promise<void> {
  const id = chatLocalId(o.chat)
  if (useAgentChat.getState().sessions[id]) return useEditor.getState().setActive(chatTabId(id))
  const find = () => useTasks.getState().tasks.find((t) => t.id === o.task)
  if (o.task && !find()) await loadTasks()
  const task = o.task ? find() : undefined
  if (task) return openTask(task)
  showToast(o.task ? 'This chat is closed and its agent task is not listed any more.' : 'This chat is closed.', 'info')
}

/** The gutter menu's items for a commit an agent made. */
export function originMenu(o: Origin): DropdownItem[] {
  const items: DropdownItem[] = [{ label: 'Show Agent Chat', hint: o.title || o.agent, onSelect: () => void showChat(o) }]
  if (o.run) items.push({ label: 'Show Workflow Run', hint: o.workflow, onSelect: () => openRun(o.run ?? '') })
  if (o.prompt) items.push({ label: 'Copy Prompt', onSelect: () => void ClipboardSetText(o.prompt ?? '') })
  return items
}
