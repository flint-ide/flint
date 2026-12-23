import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import {
  AGENT_SANDBOX_TEXT,
  coerceSandboxMode,
  coerceWritableFolders,
  isWritableFolder,
  MAX_AGENT_WRITABLE,
  parseFolderLines,
  sandboxLines,
  sandboxTitle,
  supportLine,
  writableFoldersProblem,
  allowlistLine,
  allowlistWarns,
  allowedHostsProblem,
  coerceAllowedHosts,
  coerceSandboxNetwork,
  networkLines,
  normalizeAllowedHost,
  cacheLine,
  coerceSandboxCaches,
  coerceWorkspaceChats,
  defaultSandboxLine,
  tasksConfined,
  workspaceLine,
  type AgentSandboxSupport,
} from './agentSandbox'

describe('sandboxLines', () => {
  it('says where the agent writes, what it can still read, that the network is on, and what was not granted', () => {
    const lines = sandboxLines({
      mechanism: 'Landlock (ABI 6) and seccomp',
      writes: ['the worktree', "git's objects and refs", '/tmp'],
      localSockets: false,
      gaps: ['Signals are not scoped.'],
      notes: ['the folder ~/nope is not granted: it doesn\'t exist'],
    })
    assert.deepEqual(lines, [
      "The agent runs in the operating system's sandbox (Landlock (ABI 6) and seccomp).",
      "Writes only to: the worktree, git's objects and refs, /tmp.",
      "Cannot read: keys, credentials, shell history, keychains, browser profiles, Flint's folder.",
      'Can still read: your environment variables (a token exported in your shell profile), its own login (~/.claude/.credentials.json, ~/.codex/auth.json) and your other files.',
      'Network: on (needed for the model provider). It can send anything it can read to any host.',
      'Local sockets: closed.',
      "Flint's tools that run things for the agent (tests, run configurations, HTTP and SQL requests) are refused: they would run outside the sandbox.",
      'Every action is still asked or approved by your approval policy.',
      'Not closed on this system: Signals are not scoped.',
      "Not granted: the folder ~/nope is not granted: it doesn't exist",
    ])
  })
  it('copes with what Go leaves out', () => {
    const title = sandboxTitle({ mechanism: '', writes: null, localSockets: true })
    assert.match(title, /\(sandbox\)/)
    assert.match(title, /Writes only to: nothing\./)
    assert.match(title, /Local sockets: open\./)
  })
})

describe('supportLine', () => {
  it('names the mechanism, or why there is none and what the switch then does', () => {
    assert.equal(supportLine(null), '')
    assert.equal(
      supportLine({ available: true, mechanism: 'sandbox-exec', reason: '', gaps: [], localSocketsAlwaysOpen: true }),
      'Available: sandbox-exec.',
    )
    assert.equal(
      supportLine({ available: false, mechanism: '', reason: 'this kernel has no Landlock', gaps: null, localSocketsAlwaysOpen: false }),
      AGENT_SANDBOX_TEXT.unavailable('this kernel has no Landlock'),
    )
    assert.match(AGENT_SANDBOX_TEXT.unavailable('x'), /do not start/)
  })
})

describe('writable folders', () => {
  it('takes absolute and ~/ folders in Go form', () => {
    for (const ok of ['/x', '/Users/me/.cache/go-build', '~/.npm', '/', 'C:\\cache', 'C:\\']) assert.ok(isWritableFolder(ok), ok)
    for (const bad of ['', 'rel', '~', '~/', '/a/', '/a/../b', '/a/./b', '//a', '/a\nb', '~other/x', 'C:\\a\\..\\b', 'C:cache']) assert.ok(!isWritableFolder(bad), bad)
  })
  it('coerces and checks lists', () => {
    assert.deepEqual(coerceWritableFolders(['/a', 'rel', '/a', 3, '~/b']), ['/a', '~/b'])
    assert.deepEqual(coerceWritableFolders('nope'), [])
    const many = Array.from({ length: MAX_AGENT_WRITABLE + 1 }, (_, i) => `/f${i}`)
    assert.equal(coerceWritableFolders(many).length, MAX_AGENT_WRITABLE)
    assert.equal(writableFoldersProblem(many), `At most ${MAX_AGENT_WRITABLE} folders.`)
    assert.equal(writableFoldersProblem(['/a', '/a']), '/a is listed twice.')
    assert.match(writableFoldersProblem(['rel']), /rel is not an absolute/)
    assert.equal(writableFoldersProblem(parseFolderLines(' /a \n\n~/b\n')), '')
  })
})

describe('coerceSandboxMode', () => {
  it("keeps missing as the installation's default, reads an unknown value as on, like Go", () => {
    assert.equal(coerceSandboxMode(undefined), '')
    assert.equal(coerceSandboxMode(''), '')
    assert.equal(coerceSandboxMode('auto'), 'auto')
    assert.equal(coerceSandboxMode('off'), 'off')
    assert.equal(coerceSandboxMode('on'), 'on')
    assert.equal(coerceSandboxMode('strict'), 'on')
  })
  it('reads the caches and the workspace setting like Go', () => {
    assert.equal(coerceSandboxCaches(undefined), 'separate')
    assert.equal(coerceSandboxCaches('yours'), 'yours')
    assert.equal(coerceSandboxCaches('all'), 'separate')
    assert.equal(coerceWorkspaceChats(undefined), 'off')
    assert.equal(coerceWorkspaceChats('on'), 'on')
    assert.equal(coerceWorkspaceChats('x'), 'on')
  })
})

const linux: AgentSandboxSupport = {
  available: true, mechanism: 'Landlock (ABI 6) and seccomp', reason: '', gaps: [], localSocketsAlwaysOpen: false,
  defaultOn: true, autoOn: true, workspace: true,
}

describe('what the switches show', () => {
  it('follows the saved value, the installation default and the system', () => {
    assert.equal(tasksConfined('on', null), true)
    assert.equal(tasksConfined('off', linux), false)
    assert.equal(tasksConfined('', linux), true)
    assert.equal(tasksConfined('', { ...linux, defaultOn: false }), false)
    assert.equal(tasksConfined('', null), false)
    assert.equal(tasksConfined('auto', { ...linux, autoOn: false }), false)
    assert.equal(tasksConfined('auto', linux), true)
  })
  it('says why it is off by default here', () => {
    assert.equal(defaultSandboxLine('', linux), 'On by default on this system.')
    assert.equal(defaultSandboxLine('on', linux), '')
    assert.equal(defaultSandboxLine('', null), '')
    assert.equal(defaultSandboxLine('', { ...linux, defaultOn: false, defaultReason: 'off by default on macOS: the Keychain' }), 'Off by default here: off by default on macOS: the Keychain.')
    assert.match(defaultSandboxLine('', { ...linux, defaultOn: false }), /set up before the sandbox was on by default/)
    assert.equal(defaultSandboxLine('', { ...linux, available: false, reason: 'no Landlock' }), '')
  })
  it('gives the workspace line only where it is unavailable', () => {
    assert.equal(workspaceLine(linux), '')
    assert.equal(workspaceLine(null), '')
    assert.match(workspaceLine({ ...linux, workspace: false, workspaceReason: 'user namespaces are not allowed' }), /Not available here: user namespaces are not allowed\./)
    assert.match(workspaceLine({ ...linux, available: false, reason: 'no Landlock' }), /Not available here: no Landlock\./)
  })
  it('lists the caches with their state', () => {
    assert.equal(cacheLine({ tool: 'go-build', path: '~/.cache/go-build', state: 'granted', reason: '' }), '~/.cache/go-build (granted)')
    assert.equal(cacheLine({ tool: 'yarn', path: '~/.cache/yarn', state: 'missing', reason: "it doesn't exist" }), '~/.cache/yarn (not there yet)')
    assert.equal(cacheLine({ tool: 'pip', path: '~/.ssh', state: 'refused', reason: 'it is inside ~/.ssh' }), '~/.ssh (refused: it is inside ~/.ssh)')
  })
  it('warns about your own caches and about signing', () => {
    assert.match(AGENT_SANDBOX_TEXT.cachesWarning, /can then change what your own builds load/)
    assert.match(AGENT_SANDBOX_TEXT.cachesWarning, /never configuration or credentials/)
    assert.match(AGENT_SANDBOX_TEXT.commitsHint, /not signed/)
    const hint = AGENT_SANDBOX_TEXT.writableHint(10)
    assert.match(hint, /Build caches/)
    assert.ok(!/~\/\.npm|go-build/.test(hint))
  })
})

describe('the chip of a workspace chat', () => {
  it('says .git is read-only, the caches and unsigned commits', () => {
    const base = { mechanism: 'Landlock (ABI 6) and seccomp', writes: ['the worktree'], localSockets: false }
    const ws = sandboxLines({ ...base, gitReadOnly: true, caches: 'separate' }).join('\n')
    assert.match(ws, /Git: \.git is read-only here\. The agent edits files and you commit/)
    assert.match(ws, /Build caches: separate folders/)
    assert.ok(!/not signed/.test(ws))
    const task = sandboxLines({ ...base, caches: 'yours', unsignedCommits: true }).join('\n')
    assert.match(task, /Build caches: your own/)
    assert.match(task, /not signed/)
    assert.ok(!/Git: \.git/.test(task))
  })
})

describe('network line', () => {
  const base = { mechanism: 'm', writes: [], localSockets: false }
  it('says the network is open unless the view says allowlist', () => {
    for (const network of [undefined, 'open', 'whatever']) {
      assert.match(networkLines({ ...base, network })[0], /^Network: on \(needed for the model provider\)\. It can send anything it can read to any host\.$/)
    }
  })
  it('names the hosts, what stays reachable and the setting with the allowlist', () => {
    const lines = networkLines({ ...base, network: 'allowlist', hosts: ['api.anthropic.com', 'registry.npmjs.org'], forwarded: ["Flint's MCP server"] })
    assert.deepEqual(lines, [
      "Network: only through Flint's proxy, to api.anthropic.com, registry.npmjs.org (agentTasks.sandboxAllowedHosts adds more); Flint's MCP server stays reachable. Each of them can receive what the agent reads, even with another account's key: this narrows egress, it is not data-loss prevention.",
    ])
    assert.match(networkLines({ ...base, network: 'allowlist' })[0], /to no host \(/)
  })
  it('is part of the tooltip', () => {
    assert.match(sandboxTitle({ ...base, network: 'allowlist', hosts: ['a.com'] }), /only through Flint's proxy, to a\.com/)
    assert.ok(!/Network: on \(/.test(sandboxTitle({ ...base, network: 'allowlist', hosts: ['a.com'] })))
  })
})

describe('allowlistLine', () => {
  const ok = { available: true, mechanism: 'm', reason: '', gaps: [], localSocketsAlwaysOpen: false }
  it('says whether only listed hosts can be enforced, and why not', () => {
    assert.equal(allowlistLine(null), '')
    assert.equal(allowlistLine({ ...ok, available: false }), '')
    assert.equal(allowlistLine({ ...ok, allowlist: true }), 'Only listed hosts: available.')
    assert.match(allowlistLine({ ...ok, allowlist: false, allowlistReason: 'unprivileged user namespaces are not allowed' }), /^Only listed hosts is not available here: unprivileged user namespaces are not allowed\./)
  })
  it('shows macOS as unavailable, with the reason Go gives', () => {
    const mac = { ...ok, localSocketsAlwaysOpen: true, allowlist: false, allowlistReason: "macOS cannot keep a confined agent's network to Flint's proxy" }
    const tasks = { sandboxNetwork: 'allowlist', sandboxLocalSockets: false }
    assert.match(allowlistLine(mac, tasks), /^Only listed hosts is not available here: macOS cannot keep/)
    assert.equal(allowlistWarns(mac, tasks), true)
    assert.equal(allowlistWarns(mac, { ...tasks, sandboxNetwork: 'open' }), true)
  })
  it('says the allowlist cannot be combined with local sockets', () => {
    const s = { ...ok, allowlist: true }
    const both = { sandboxNetwork: 'allowlist', sandboxLocalSockets: true }
    assert.equal(allowlistLine(s, both), AGENT_SANDBOX_TEXT.allowlistWithSockets)
    assert.match(AGENT_SANDBOX_TEXT.allowlistWithSockets, /cannot be combined with Allow local sockets/)
    assert.equal(allowlistWarns(s, both), true)
    assert.equal(allowlistLine(s, { ...both, sandboxNetwork: 'open' }), 'Only listed hosts: available.')
    assert.equal(allowlistWarns(s, { ...both, sandboxNetwork: 'open' }), false)
    assert.equal(allowlistWarns(s, { ...both, sandboxLocalSockets: false }), false)
  })
  it('says it is not data-loss prevention', () => {
    assert.match(AGENT_SANDBOX_TEXT.networkHint, /not data-loss prevention/)
    assert.match(AGENT_SANDBOX_TEXT.networkHint, /Not available on macOS/)
  })
})

describe('normalizeAllowedHost (Go: egress.ParseRule)', () => {
  const good: [string, string][] = [
    ['api.example.com', 'api.example.com'],
    [' API.Example.com. ', 'api.example.com'],
    ['*.example.com', '*.example.com'],
    ['*.Example.com:443', '*.example.com'],
    ['git.example.com:8443', 'git.example.com:8443'],
    ['xn--bcher-kva.example', 'xn--bcher-kva.example'],
  ]
  for (const [input, want] of good) it(`keeps ${JSON.stringify(input)} as ${want}`, () => assert.equal(normalizeAllowedHost(input), want))
  const bad = ['', '*', '*.com', '1.2.3.4', '[::1]', '::1', '2130706433', 'localhost', '*.localhost', 'a.localhost', 'bücher.example', '-a.example.com', 'a_b.example.com', 'a..example.com', 'x.test:0', 'x.test:65536', 'x.test:x', 'x.test:0443', 'a.b.1', '0x7f000001', '0x7f.0.0.1', 'a.0x1', '017700000001']
  for (const input of bad) it(`refuses ${JSON.stringify(input)}`, () => assert.equal(normalizeAllowedHost(input), null))
  it('coerces a list, dropping invalid and repeated entries and cutting at 50', () => {
    assert.deepEqual(coerceAllowedHosts(['A.test', 'a.test', '1.2.3.4', 5, 'b.test:8443']), ['a.test', 'b.test:8443'])
    assert.deepEqual(coerceAllowedHosts('x'), [])
    assert.equal(coerceAllowedHosts(Array.from({ length: 60 }, (_, i) => `h${i}.test`)).length, 50)
  })
  it('says why a list cannot be saved', () => {
    assert.equal(allowedHostsProblem(['a.test', '*.b.test:8443']), '')
    assert.match(allowedHostsProblem(['a.test', '1.2.3.4']), /^1\.2\.3\.4 is not a host name/)
    assert.equal(allowedHostsProblem(['a.test', 'A.test']), 'a.test is listed twice.')
    assert.equal(allowedHostsProblem(Array.from({ length: 51 }, (_, i) => `h${i}.test`)), 'At most 50 hosts.')
  })
})

describe('coerceSandboxNetwork', () => {
  it('reads missing as open and an unknown value as allowlist, as Go does', () => {
    for (const v of [undefined, null, '', 'open']) assert.equal(coerceSandboxNetwork(v), 'open')
    for (const v of ['allowlist', 'strict', 1]) assert.equal(coerceSandboxNetwork(v), 'allowlist')
  })
})
