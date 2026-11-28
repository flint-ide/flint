import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { fromChatContext, toChatContext, type AgentContext } from './agentRedact'

describe('toChatContext', () => {
  it('keeps the order and gives every attachment a text', () => {
    const ctx: AgentContext = {
      prompt: 'Fix it',
      attachments: [{ path: '/p/a.go', startLine: 3, endLine: 5, text: 'x := 1' }, { path: '/p/b.go' }],
    }
    assert.deepEqual(toChatContext(ctx), {
      prompt: 'Fix it',
      attachments: [{ path: '/p/a.go', text: 'x := 1' }, { path: '/p/b.go', text: '' }],
    })
  })
})

describe('fromChatContext', () => {
  const input: AgentContext = {
    prompt: 'token=abc',
    attachments: [
      { path: '/p/a.go', startLine: 1, endLine: 2, text: 'key := "ghp_x"' },
      { path: '/p/.env', startLine: 1, endLine: 1, text: 'API_KEY=abc' },
      { path: '/p/c.go', startLine: 7, endLine: 7 },
    ],
  }

  it('uses the redacted texts, keeps paths and lines, and attaches emptied snippets by path', () => {
    const out = fromChatContext(input, {
      prompt: 'token=[redacted]',
      attachments: [{ path: '/p/a.go', text: 'key := "[redacted]"' }, { path: '/p/.env', text: '' }, { path: '/p/c.go', text: '' }],
    })
    assert.deepEqual(out, {
      prompt: 'token=[redacted]',
      attachments: [
        { path: '/p/a.go', startLine: 1, endLine: 2, text: 'key := "[redacted]"' },
        { path: '/p/.env' },
        { path: '/p/c.go', startLine: 7, endLine: 7 },
      ],
    })
  })

  it('refuses an answer that does not line up', () => {
    assert.equal(fromChatContext(input, { prompt: 'x', attachments: [] }), null)
    assert.equal(
      fromChatContext(input, {
        prompt: 'x',
        attachments: [{ path: '/p/a.go', text: '' }, { path: '/p/other', text: '' }, { path: '/p/c.go', text: '' }],
      }),
      null,
    )
    assert.equal(fromChatContext(input, null), null)
  })

  it('accepts a missing attachments list for a context without attachments', () => {
    assert.deepEqual(fromChatContext({ prompt: 'a', attachments: [] }, { prompt: 'b', attachments: null as never }), { prompt: 'b', attachments: [] })
  })
})
