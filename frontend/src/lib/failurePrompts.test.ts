import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import {
  DEBUG_FRAMES,
  DEBUG_VALUE_CHARS,
  DEBUG_VARIABLES,
  MAX_LINE_CHARS,
  RUN_OUTPUT_LINES,
  SQL_ERROR_KEYS,
  SQL_MAX_TABLES,
  debugStopPrompt,
  describeExit,
  describeRunCommand,
  describeTestRequest,
  failedExit,
  frameLine,
  httpFailed,
  httpFailurePrompt,
  HTTP_CANCELLED,
  isExceptionStop,
  orderTables,
  outputLines,
  outputTail,
  runExitPrompt,
  sqlErrorPrompt,
  type DebugFrame,
  type RunExitInfo,
  type SqlErrorInfo,
} from './failurePrompts'

describe('outputLines / outputTail', () => {
  const cases: { name: string; in: string; want: string[] }[] = [
    { name: 'colours stripped', in: '\x1b[31mFAIL\x1b[0m pkg\n', want: ['FAIL pkg'] },
    { name: 'OSC title and hyperlink stripped', in: '\x1b]0;title\x07a \x1b]8;;file:///x\x1b\\link\x1b]8;;\x1b\\\n', want: ['a link'] },
    { name: 'progress collapsed to its last state', in: 'building 10%\rbuilding 50%\rbuilding 100%\ndone', want: ['building 100%', 'done'] },
    { name: 'CRLF normalised', in: 'a\r\nb\r\n', want: ['a', 'b'] },
    { name: 'blank edges dropped', in: '\n\n a\n\n', want: [' a'] },
  ]
  for (const c of cases) it(c.name, () => assert.deepEqual(outputLines(c.in), c.want))

  it('keeps the last lines and cuts long ones', () => {
    const text = Array.from({ length: 10 }, (_, i) => `line ${i}`).join('\n')
    assert.equal(outputTail(text, 3), 'line 7\nline 8\nline 9')
    const long = 'x'.repeat(MAX_LINE_CHARS + 10)
    assert.equal(outputTail(long, 1), `${'x'.repeat(MAX_LINE_CHARS)}…`)
  })
})

describe('describeRunCommand', () => {
  const cases: { name: string; in: Parameters<typeof describeRunCommand>[0]; want: string }[] = [
    { name: 'shell line', in: { type: 'command', command: 'docker compose up | tee log' }, want: 'docker compose up | tee log' },
    { name: 'program and args', in: { type: 'command', command: 'node', args: ['server.js', 'a b'] }, want: "node server.js 'a b'" },
    { name: 'go', in: { type: 'go', package: './cmd/app', buildFlags: ['-race'], args: ['--port', '8080'] }, want: 'go run -race ./cmd/app --port 8080' },
    { name: 'go default package', in: { type: 'go' }, want: 'go run .' },
    { name: 'npm', in: { type: 'npm', script: 'dev', args: ['--host'] }, want: 'npm run dev -- --host' },
    { name: 'make', in: { type: 'make', target: 'build' }, want: 'make build' },
    { name: 'make default', in: { type: 'make' }, want: 'make' },
    { name: 'before', in: { type: 'make', target: 'run', before: 'make gen' }, want: 'make gen && make run' },
  ]
  for (const c of cases) it(c.name, () => assert.equal(describeRunCommand(c.in), c.want))
})

describe('describeExit / failedExit', () => {
  it('words each ending', () => {
    assert.equal(describeExit({ code: 2, stopped: false }), 'exited with code 2')
    assert.equal(describeExit({ code: -1, signal: 'SIGSEGV', stopped: false }), 'was killed by SIGSEGV')
    assert.equal(describeExit({ code: -1, stopped: false, error: 'exec: "nope": not found' }), 'failed to start: exec: "nope": not found')
  })
  it('offers a fix only for failures the user did not cause', () => {
    assert.equal(failedExit({ code: 1, stopped: false }), true)
    assert.equal(failedExit({ code: 0, stopped: false }), false)
    assert.equal(failedExit({ code: -1, signal: 'SIGTERM', stopped: true }), false)
    assert.equal(failedExit({ code: -1, signal: 'SIGKILL', stopped: false }), true)
    assert.equal(failedExit(null), false)
  })
})

describe('runExitPrompt', () => {
  const base: RunExitInfo = {
    title: 'API server',
    kind: 'config',
    command: 'go run ./cmd/api',
    cwd: '/p/services',
    envNames: ['DB_URL', 'PORT'],
    exit: { code: 2, stopped: false },
    output: 'starting\npanic: boom\n',
  }

  it('gives the command, folder, env names and output', () => {
    const p = runExitPrompt(base, '/p')
    assert.match(p, /^`API server` failed \(it exited with code 2\)\. Find out why and fix it:/)
    assert.match(p, /Command \(in services\):\n\n```sh\ngo run \.\/cmd\/api\n```/)
    assert.match(p, /\(values not shown\): DB_URL, PORT/)
    assert.match(p, /Output:\n\n```\nstarting\npanic: boom\n```/)
    assert.ok(!/last \d+ lines/.test(p))
  })

  it('leaves out the folder when it is the root, and env when there is none', () => {
    const p = runExitPrompt({ ...base, cwd: '/p', envNames: [] }, '/p/')
    assert.match(p, /Command:\n/)
    assert.ok(!/environment/.test(p))
  })

  it('notes a cut output and keeps its end', () => {
    const output = Array.from({ length: RUN_OUTPUT_LINES + 5 }, (_, i) => `l${i}`).join('\n')
    const p = runExitPrompt({ ...base, output }, '/p')
    assert.match(p, new RegExp(`Output \\(last ${RUN_OUTPUT_LINES} lines\\)`))
    assert.ok(!/\nl4\n/.test(p))
    assert.match(p, new RegExp(`l${RUN_OUTPUT_LINES + 4}\n`))
  })

  it('says when nothing was printed, and words a failed start', () => {
    const p = runExitPrompt({ ...base, output: '', exit: { code: -1, stopped: false, error: 'no such file' } }, '/p')
    assert.match(p, /it failed to start: no such file/)
    assert.match(p, /It printed nothing\./)
  })

  it('words a test run that failed without a failed test', () => {
    const command = describeTestRequest({ lang: 'go', dirs: ['/p/internal/db'], tests: ['TestOpen'] }, '/p')
    assert.equal(command, 'Go tests in internal/db (TestOpen)')
    assert.equal(describeTestRequest({ lang: 'js', dirs: ['/p'], files: ['/p/a.test.ts', '/p/b.test.ts'] }, '/p'), 'JavaScript tests in a.test.ts, b.test.ts')
    const p = runExitPrompt({ ...base, kind: 'tests', title: 'Tests', command, cwd: '', envNames: [], output: 'db.go:3: undefined: x' }, '/p')
    assert.match(p, /^The test run \(Go tests in internal\/db \(TestOpen\)\) exited with code 2 before any test reported a failure/)
    assert.ok(!/Command/.test(p))
  })
})

describe('sqlErrorPrompt', () => {
  const q: SqlErrorInfo = {
    driver: 'postgres',
    database: 'app',
    readOnly: true,
    sql: 'SELECT * FROM "Orders" o JOIN public.users u ON u.id = o.user_id',
    error: 'ERROR: column o.user_id does not exist',
    tables: [
      { schema: 'public', name: 'accounts' },
      { schema: 'public', name: 'users' },
      { schema: 'public', name: 'Orders' },
    ],
  }

  it('has exactly the allowed fields: nothing for host, user, password or connection string', () => {
    assert.deepEqual([...SQL_ERROR_KEYS].sort(), Object.keys(q).sort())
    const p = sqlErrorPrompt(q)
    assert.match(p, /on a PostgreSQL database "app" \(read-only connection\)/)
    assert.match(p, /do not run statements that change data or schema without asking me/)
    assert.match(p, /```sql\nSELECT/)
    assert.match(p, /column o\.user_id does not exist/)
  })

  it('lists the tables the statement names first', () => {
    assert.match(sqlErrorPrompt(q), /names first\): public\.users, public\.Orders, public\.accounts$/)
  })

  it('caps the tables', () => {
    const tables = Array.from({ length: SQL_MAX_TABLES + 7 }, (_, i) => ({ name: `t${i}` }))
    const { shown, more } = orderTables(tables, 'select * from t150')
    assert.equal(shown.length, SQL_MAX_TABLES)
    assert.equal(more, 7)
    assert.match(sqlErrorPrompt({ ...q, tables }), /…and 7 more$/)
  })

  it('fences SQL containing backticks with a longer fence', () => {
    const p = sqlErrorPrompt({ ...q, driver: 'mysql', sql: 'SELECT ```x``` FROM `t`', tables: [] })
    assert.match(p, /MySQL/)
    assert.match(p, /````sql\nSELECT ```x``` FROM `t`\n````/)
    assert.ok(!/Tables in/.test(p))
  })
})

describe('debugStopPrompt', () => {
  const frames: DebugFrame[] = Array.from({ length: DEBUG_FRAMES + 3 }, (_, i) => ({
    name: `pkg.f${i}`,
    line: i + 1,
    source: i === 1 ? null : { path: `/p/pkg/f${i}.go` },
  }))

  it('describes an exception with bounded frames and variables', () => {
    const variables = Array.from({ length: DEBUG_VARIABLES + 2 }, (_, i) => ({ name: `v${i}`, type: 'string', value: 'x'.repeat(DEBUG_VALUE_CHARS + 5) }))
    const p = debugStopPrompt(
      { reason: 'exception', text: 'panic', exception: { id: 'panic', description: 'runtime error: index out of range [3] with length 2' }, frames, frame: frames[0], variables },
      '/p',
    )
    assert.match(p, /^The program stopped on an exception in pkg\.f0 \(pkg\/f0\.go:1\)/)
    assert.match(p, /Exception:\n\n```\npanic\nruntime error: index out of range/)
    assert.match(p, /- pkg\.f1\n/) // no source: the name alone
    assert.match(p, new RegExp(`- pkg\\.f${DEBUG_FRAMES - 1} \\(pkg/f${DEBUG_FRAMES - 1}\\.go:${DEBUG_FRAMES}\\)\n- …3 more frames`))
    assert.match(p, new RegExp(`v0 = ${'x'.repeat(DEBUG_VALUE_CHARS)}…  \\(string\\)\n`))
    assert.match(p, /…and 2 more$/)
    assert.ok(!new RegExp(`v${DEBUG_VARIABLES} `).test(p))
  })

  it('asks about any other pause, without an exception part when there is none', () => {
    const p = debugStopPrompt({ reason: 'breakpoint', frames: frames.slice(0, 1), frame: frames[0], variables: [] }, '/p')
    assert.match(p, /^The program is paused in the debugger \(breakpoint\) in pkg\.f0/)
    assert.ok(!/Exception|Stop:|Variables/.test(p))
  })

  it('knows exception stops and frames outside the root', () => {
    assert.equal(isExceptionStop('exception'), true)
    assert.equal(isExceptionStop('panic'), true)
    assert.equal(isExceptionStop('step'), false)
    assert.equal(frameLine({ name: 'fmt.Println', line: 9, source: { path: '/usr/go/src/fmt/print.go' } }, '/p'), 'fmt.Println (/usr/go/src/fmt/print.go:9)')
  })
})

describe('httpFailed / httpFailurePrompt', () => {
  it('offers the agent for failed sends and error statuses, not for cancels or successes', () => {
    assert.equal(httpFailed({ error: 'dial tcp: connection refused', response: null }), true)
    assert.equal(httpFailed({ error: HTTP_CANCELLED, response: null }), false)
    assert.equal(httpFailed({ error: null, response: { status: 404 } }), true)
    assert.equal(httpFailed({ error: null, response: { status: 500 } }), true)
    assert.equal(httpFailed({ error: null, response: { status: 302 } }), false)
    assert.equal(httpFailed({ error: null, response: null }), false)
  })

  it('words the failure and keeps the report', () => {
    assert.match(httpFailurePrompt('REPORT', 503), /^This HTTP request got a server error\..*without asking me\.\n\nREPORT$/s)
    assert.match(httpFailurePrompt('REPORT', 404), /^This HTTP request got an error response/)
    assert.match(httpFailurePrompt('REPORT'), /^This HTTP request failed\./)
  })
})
