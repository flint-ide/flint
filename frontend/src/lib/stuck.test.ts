import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { newEpisodes, stuckTask, type StuckChat } from './stuck'

const chat = (sessionId: string, since: number, text = 'ran `make` 5 times with the same result', tasks: string[] = []): StuckChat => ({ sessionId, since, text, tasks })

describe('stuck chats', () => {
  it('tells an episode once', () => {
    const first = [chat('a', 1)]
    assert.deepEqual(newEpisodes([], first), first)
    assert.deepEqual(newEpisodes(first, [chat('a', 1, 'ran `make` 6 times with the same result')]), [])
    assert.deepEqual(newEpisodes(first, [chat('a', 2), chat('b', 1)]).map((s) => s.sessionId), ['a', 'b'])
    assert.deepEqual(newEpisodes(first, []), [])
  })

  it('finds the fact of a task', () => {
    const all = [chat('a', 1), chat('b', 2, 'changed no file in 20 minutes and 40 tool calls', ['t1', 't2'])]
    assert.equal(stuckTask(all, 't2'), 'The agent changed no file in 20 minutes and 40 tool calls')
    assert.equal(stuckTask(all, 't3'), '')
  })
})
