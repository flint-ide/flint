import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { liveState, mergeQuestions, type OpenQuestion } from './agentQuestions'
import { emptyChat, type ChatState } from './agentReducer'

const request = (id: string) => ({ id, toolCall: { id: 't-' + id, title: 'Run: make', kind: 'execute' }, options: [{ id: 'allow', name: 'Allow', kind: 'allow_once' }] })
const q = (sessionId: string, id: string): OpenQuestion => ({ sessionId, request: request(id) })

describe('mergeQuestions', () => {
  it('adds an open question once, as an item that can be answered', () => {
    const chat = mergeQuestions(emptyChat, 's1', [q('s1', 'p1')])
    assert.deepEqual(chat.items, [{ type: 'permission', request: request('p1'), answer: null, settled: false }])
    assert.equal(mergeQuestions(chat, 's1', [q('s1', 'p1')]), chat)
  })
  it("ignores other chats' questions", () => {
    assert.equal(mergeQuestions(emptyChat, 's1', [q('s2', 'p1')]), emptyChat)
  })
  it('reopens a request a restore marked as expired, and leaves one answered here alone', () => {
    const restored: ChatState = { ...emptyChat, items: [{ type: 'permission', request: request('p1'), answer: null, settled: true }] }
    assert.equal((mergeQuestions(restored, 's1', [q('s1', 'p1')]).items[0] as { settled: boolean }).settled, false)
    const answered: ChatState = { ...emptyChat, items: [{ type: 'permission', request: request('p1'), answer: 'Allow', settled: true }] }
    assert.equal(mergeQuestions(answered, 's1', [q('s1', 'p1')]), answered)
  })
})

describe('liveState', () => {
  it('follows whether Go runs a turn, and says when Go does not have the chat', () => {
    assert.equal(liveState(emptyChat, [], 's1'), null)
    assert.equal(liveState(emptyChat, [{ id: 's1', busy: true }], 's1')?.busy, true)
    assert.equal(liveState(emptyChat, [{ id: 's1', busy: false }], 's1'), emptyChat)
  })
})
