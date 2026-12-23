import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import type { ChatItem } from '../../lib/agentReducer'
import { conversationWords, keptWords, picksOf, quotedDraft, quoteEarlier, sinceWords, sortFiles, whyWords, type PlannedFile } from './rewind'
import { coerceRewind, DEFAULTS } from './settings'

const file = (path: string, why = ''): PlannedFile => ({ path, name: path.slice(1), change: 'modify', now: `now ${path}`, why }) as PlannedFile

describe('going back in a chat', () => {
  it('ticks what only the agent changed, and nothing with unsaved edits', () => {
    const { agents, others } = sortFiles([file('/a'), file('/b', 'you'), file('/c'), file('/d', 'edited')], (p) => p === '/c' || p === '/d')
    assert.deepEqual(agents.map((f) => f.path), ['/a'])
    assert.deepEqual(others.map((f) => [f.path, f.why]), [['/b', 'you'], ['/c', 'unsaved'], ['/d', 'edited']])
  })

  it('sends the state each ticked file was shown in', () => {
    assert.deepEqual(picksOf([file('/a'), file('/b')], new Set(['/b', '/gone'])), [{ path: '/b', now: 'now /b' }])
  })

  it('has words for every reason Go gives', () => {
    for (const why of ['you', 'other', 'unknown', 'restart', 'edited', 'unsaved']) assert.ok(whyWords(why), why)
    for (const reason of ['secret', 'large', 'limit', 'link', 'filter', 'unreadable', 'ignored']) assert.ok(keptWords(reason), reason)
  })

  it('says that commits and branches stay', () => {
    assert.equal(sinceWords({ commits: 0, moved: false }), '')
    assert.match(sinceWords({ commits: 1, moved: false }), /^1 commit was made since\. It stays/)
    assert.match(sinceWords({ commits: 3, moved: false }), /^3 commits/)
    assert.match(sinceWords({ commits: 3, moved: true }), /another branch/)
  })

  it('never says that an agent forgot what it did not', () => {
    assert.match(conversationWords('exact', 'claude'), /claude knows nothing of what came after/)
    assert.match(conversationWords('text', 'gemini'), /gemini can't go back/)
    assert.match(conversationWords('new', 'claude'), /new chat/)
  })

  it('quotes the end of the conversation, whole messages, and says what the quote is', () => {
    const items: ChatItem[] = [
      { type: 'user', text: 'first', attachments: [] }, { type: 'thought', text: 'hm' }, { type: 'assistant', text: 'answer' },
      { type: 'end', stopReason: 'end_turn' }, { type: 'user', text: 'second', attachments: [] }, { type: 'assistant', text: ' ' },
    ]
    assert.equal(quoteEarlier(items), 'User: first\n\nAgent: answer\n\nUser: second')
    assert.equal(quoteEarlier(items, 30), 'Agent: answer\n\nUser: second')
    assert.equal(quoteEarlier([{ type: 'assistant', text: 'x'.repeat(50) + 'end' }], 10), 'Agent: … xxxxxxxend')
    assert.equal(quoteEarlier([]), '')
    assert.equal(quotedDraft('', 'go'), 'go')
    assert.match(quotedDraft('User: first', 'go'), /^The end of an earlier chat.*not seen it:\n\nUser: first\n\n---\n\ngo$/s)
  })

  it('reads its settings with the bounds of Go', () => {
    assert.deepEqual(coerceRewind(undefined), DEFAULTS)
    assert.deepEqual(coerceRewind({ enabled: false, days: 0, maxTotalMB: 100, maxFileKB: 1.5 }), { ...DEFAULTS, enabled: false, maxTotalMB: 100 })
  })
})
