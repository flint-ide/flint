import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { coerceWindows, DEFAULT_WINDOWS, kindTitle, overriddenLines, requestedValue, showPage, stateText, switchState, unconfinedChip, unconfinedTitle, withoutWindows } from './windowsUnconfined'

describe('windows unconfined switches', () => {
  it('derives each switch state', () => {
    assert.equal(switchState({ on: false, confirmed: false }), 'off')
    assert.equal(switchState({ on: false, confirmed: true }), 'off') // a confirmation without the setting allows nothing
    assert.equal(switchState({ on: true, confirmed: true }), 'on')
    assert.equal(switchState({ on: true, confirmed: false }), 'unconfirmed')
  })
  it('asks Go to turn on from off, and off from on and from unconfirmed (so a value in settings.json can be cleared)', () => {
    assert.equal(requestedValue('off'), true)
    assert.equal(requestedValue('unconfirmed'), false)
    assert.equal(requestedValue('on'), false)
  })
  it('says what each state means', () => {
    assert.match(stateText('off'), /refused until you allow it/)
    assert.match(stateText('on'), /without a sandbox/)
    assert.match(stateText('unconfirmed'), /not confirmed/)
  })
  it('names the kinds, and an unknown one as it is', () => {
    assert.equal(kindTitle('agents'), 'Agents')
    assert.equal(kindTitle('scriptSteps'), 'Workflow script steps')
    assert.equal(kindTitle('extensions'), 'Extension programs')
    assert.equal(kindTitle('future'), 'future')
  })
  it('lists the overridden settings by name', () => {
    assert.deepEqual(overriddenLines({ overridden: [] }), [])
    assert.deepEqual(overriddenLines({ overridden: ['agentTasks.sandbox is “on”'] }), ['agentTasks.sandbox is “on”: not enforced on Windows'])
  })
  it('shows the page only where Go says it applies', () => {
    assert.equal(showPage(null), false)
    assert.equal(showPage(undefined), false)
    assert.equal(showPage({ applies: false }), false)
    assert.equal(showPage({ applies: true }), true)
  })
  it('marks an unconfined chat', () => {
    assert.equal(unconfinedChip(undefined), null)
    assert.equal(unconfinedChip(''), null)
    assert.equal(unconfinedChip('Windows: no sandbox'), 'Not sandboxed (Windows)')
  })
})

describe('windows settings', () => {
  it('carries the switches through a save as read, and anything else as off', () => {
    assert.deepEqual(coerceWindows(undefined), DEFAULT_WINDOWS)
    assert.deepEqual(coerceWindows({ allowUnconfined: { agents: true, scriptSteps: 'yes', extensions: 1, future: true } }), {
      allowUnconfined: { agents: true, scriptSteps: false, extensions: false },
    })
    assert.deepEqual(coerceWindows({ allowUnconfined: null }), DEFAULT_WINDOWS)
  })
})

describe('the chat chip tooltip', () => {
  it('lists the settings that are not enforced', () => {
    assert.ok(!/Not enforced/.test(unconfinedTitle([])))
    assert.match(unconfinedTitle(['agentTasks.sandbox is “on”', 'agentTasks.sandboxNetwork is “allowlist”']), /Not enforced here: agentTasks.sandbox is “on”; agentTasks.sandboxNetwork is “allowlist”\./)
  })
  it('never sends the windows switches with a save, so a stale draft cannot turn one back on', () => {
    const draft = { theme: 'dark', windows: { allowUnconfined: { agents: true, scriptSteps: true, extensions: false } } }
    const sent = withoutWindows(draft)
    assert.deepEqual(sent, { theme: 'dark' })
    assert.ok(!('windows' in sent))
    assert.equal(draft.windows.allowUnconfined.agents, true) // the draft itself is untouched
  })
})
