import { beforeEach, describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { settingsChanged, useSettings } from './settings'
import { connectToasts } from './dialog'

// The events of settings.json edited outside Flint, without the backend.
let toasts: string[] = []
connectToasts((t) => toasts.push(t.message))

const view = (settings: object, origin: string, restart: { key: string; when: string }[] = []) => ({
  settings,
  revision: `rev-${JSON.stringify(settings)}`,
  problem: null,
  restart,
  origin,
})

describe('settings:changed', () => {
  beforeEach(() => {
    toasts = []
    useSettings.setState({ restart: [], revision: '' })
  })

  it('an external edit replaces the settings and the revision', () => {
    settingsChanged(view({ theme: 'light' }, 'file'))
    assert.equal(useSettings.getState().settings.theme, 'light')
    assert.equal(useSettings.getState().revision, 'rev-{"theme":"light"}')
    assert.deepEqual(toasts, [])
  })

  it('a value read once is told once', () => {
    const restart = [{ key: 'sessions.background', when: 'after restart' }]
    settingsChanged(view({ theme: 'dark' }, 'file', restart))
    settingsChanged(view({ theme: 'light' }, 'file', restart))
    assert.deepEqual(toasts, ['sessions.background takes effect after restart.'])
  })

  it("the tab's own save keeps the state", () => {
    settingsChanged(view({ theme: 'dark' }, 'file'))
    settingsChanged(view({ theme: 'light' }, 'ui', [{ key: 'watchExclude', when: 'when a folder is opened again' }]))
    assert.equal(useSettings.getState().settings.theme, 'dark')
    assert.equal(useSettings.getState().restart.length, 1)
  })

  it('a pending edit is not dropped', () => {
    settingsChanged(view({ theme: 'dark' }, 'file'))
    useSettings.getState().update({ theme: 'system' }) // schedules a save
    settingsChanged(view({ theme: 'light' }, 'file'))
    assert.equal(useSettings.getState().settings.theme, 'system')
  })
})
