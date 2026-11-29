// The prompts failurePrompts builds, with secrets in them, are kept in
// internal/redact/testdata/agent_prompts.json; Go's TestBuiltPromptsRedacted
// runs each through redact.String (what AgentChatAPI.RedactContext applies)
// and checks that no secret survives. This test keeps the file in step with
// the builders: when a prompt's format changes, rerun with
// FLINT_UPDATE_GOLDEN=1 (go run ../cmd/webbuild --test failurePrompts.redact)
// and commit the file; the Go test then checks the new format.

import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { DEBUG_VALUE_CHARS, MAX_LINE_CHARS, SQL_MAX_CHARS, debugStopPrompt, runExitPrompt, sqlErrorPrompt } from './failurePrompts'

/** A built prompt and the secrets in it that redaction must take out. */
interface Golden {
  name: string
  prompt: string
  secrets: string[]
}

// Long enough that the bound cuts it before its end (and before a URL's "@").
const longSecret = 'Zq9' + 'k'.repeat(DEBUG_VALUE_CHARS + 20)
const longDsnPassword = 'Pw7' + 'p'.repeat(MAX_LINE_CHARS)
const longSqlPassword = 'Sq1' + 's'.repeat(SQL_MAX_CHARS)

function built(): Golden[] {
  const frame = { name: 'main.connect', line: 42, source: { path: '/p/cmd/app/main.go' } }
  return [
    {
      name: 'debugger variables',
      prompt: debugStopPrompt(
        {
          reason: 'exception',
          exception: { id: 'panic', description: 'runtime error: invalid memory address' },
          frames: [frame],
          frame,
          variables: [
            { name: 'password', type: 'string', value: '"hunter2"' },
            { name: 'dbPassword', type: 'string', value: '"pg-Secret-41"' },
            { name: 'apiKey', type: 'string', value: '"live_abc123xyz"' },
            { name: 'dsn', type: 'string', value: '"postgres://app:dsnPass99@db.internal:5432/app"' },
            { name: 'sessionToken', type: 'string', value: `"${longSecret}"` },
            { name: 'clientSecret', value: 'cs_unquoted_77' },
            { name: 'count', type: 'int', value: '3' },
          ],
        },
        '/p',
      ),
      secrets: ['hunter2', 'pg-Secret-41', 'live_abc123xyz', 'dsnPass99', 'Zq9kkkk', 'cs_unquoted_77'],
    },
    {
      name: 'run output',
      prompt: runExitPrompt(
        {
          title: 'api',
          kind: 'config',
          command: 'go run ./cmd/api',
          cwd: '/p',
          envNames: ['DATABASE_URL'],
          exit: { code: 1, stopped: false },
          output: [
            'starting',
            `connecting to postgres://app:${longDsnPassword}@db.internal/app`,
            'DB_PASSWORD=envPass55',
            'Authorization: Bearer abcdefgh12345678',
            'exit status 1',
          ].join('\n'),
        },
        '/p',
      ),
      secrets: ['Pw7pppp', 'envPass55', 'abcdefgh12345678'],
    },
    {
      name: 'sql',
      prompt: sqlErrorPrompt({
        driver: 'postgres',
        database: 'app',
        readOnly: false,
        sql: "CREATE USER app WITH PASSWORD 'sqlPass1';\nALTER ROLE app ENCRYPTED PASSWORD 'it''s sqlPass2';",
        error: 'ERROR: role "app" already exists (SQLSTATE 42710)',
        tables: [{ schema: 'public', name: 'users' }],
      }),
      secrets: ['sqlPass1', 'sqlPass2'],
    },
    {
      name: 'mysql',
      prompt: sqlErrorPrompt({
        driver: 'mysql',
        database: 'shop',
        readOnly: false,
        sql: "CREATE USER 'a'@'%' IDENTIFIED BY 'myPass3';\nALTER USER b IDENTIFIED WITH mysql_native_password BY \"myPass4\";",
        error: "Error 1396: Operation CREATE USER failed for 'a'@'%'",
        tables: [],
      }),
      secrets: ['myPass3', 'myPass4'],
    },
    {
      name: 'sql cut inside a password',
      prompt: sqlErrorPrompt({
        driver: 'postgres',
        database: 'app',
        readOnly: false,
        sql: `ALTER USER app PASSWORD '${longSqlPassword}'`,
        error: 'ERROR: password is too long',
        tables: [],
      }),
      secrets: ['Sq1ssss'],
    },
  ]
}

// Node's process, not declared for the app's type check (webbuild runs tests in frontend/).
const { process } = globalThis as unknown as { process: { cwd(): string; env: Record<string, string | undefined> } }
const goldenPath = join(process.cwd(), '..', 'internal', 'redact', 'testdata', 'agent_prompts.json')

describe('failure prompts for Go redaction', () => {
  it('match internal/redact/testdata/agent_prompts.json', () => {
    const want = JSON.stringify(built(), null, 2) + '\n'
    if (process.env.FLINT_UPDATE_GOLDEN === '1') writeFileSync(goldenPath, want)
    assert.equal(readFileSync(goldenPath, 'utf8'), want, 'prompts changed: rerun with FLINT_UPDATE_GOLDEN=1 and commit the file')
  })

  it('hold every secret before redaction', () => {
    for (const g of built()) for (const s of g.secrets) assert.ok(g.prompt.includes(s), `${g.name}: ${s} not in the prompt`)
  })
})
