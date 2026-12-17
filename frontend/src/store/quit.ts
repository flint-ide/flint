import * as AppAPI from '../../bindings/flint/appapi'
import { EventsOn } from '../wails/runtime'
import { saveTab, useEditor } from './editor'
import { confirmAction } from './dialog'
import { saveSession } from './session'
import { flushSettings } from './settings'

/** Flush scratchpads and confirm unsaved files before quitting or restarting. */
export async function prepareToQuit(action: 'Quit' | 'Restart'): Promise<boolean> {
  const { tabs } = useEditor.getState()
  await Promise.allSettled(tabs.filter((t) => t.kind === 'scratch').map((t) => saveTab(t.id)))

  const dirty = tabs.filter((t) => (t.kind === 'file' || t.kind === 'remote-file') && t.dirty)
  if (dirty.length > 0) {
    const names = dirty.map((t) => t.title).join(', ')
    const ok = await confirmAction(`Unsaved changes in ${names}. ${action} and discard them?`, action)
    if (!ok) return false
  }
  await Promise.allSettled([saveSession(), flushSettings()])
  return true
}

async function handleBeforeClose(): Promise<void> {
  if (await prepareToQuit('Quit')) await AppAPI.Quit()
  else await AppAPI.CancelQuit()
}

let subscribed = false
export function subscribeQuit(): void {
  if (subscribed) return
  subscribed = true
  EventsOn('app:before-close', () => void handleBeforeClose())
}
