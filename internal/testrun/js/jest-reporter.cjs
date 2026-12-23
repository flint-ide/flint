'use strict'
const { readFileSync, writeFileSync } = require('fs')
const { ownFrame, send, withoutForeignFrames } = require('./report.cjs')

const STATUS = { passed: 'passed', failed: 'failed' } // everything else is skipped, pending or todo

/** An LCOV record of a file no line of which ran. */
const notRun = (file) => {
  const lines = readFileSync(file, 'utf8').split('\n').flatMap((text, i) => (text.trim() ? [`DA:${i + 1},0\n`] : []))
  return `SF:${file}\n${lines.join('')}end_of_record\n`
}

const keyOf = (r) => JSON.stringify([...r.ancestorTitles, r.title])
const base = (test) => ({ file: test.path, project: test.context.config.displayName?.name })
// A worker's messages carry copies of the test object.
const fileKey = (test) => `${test.context.config.id ?? test.context.config.name}\0${test.path}`

module.exports = class FlintReporter {
  /** Results streamed so far, by file: how many of each name. */
  streamed = new Map()

  onTestStart(test) {
    this.streamed.set(fileKey(test), new Map())
    send({ kind: 'file', ...base(test) })
  }

  onTestCaseResult(test, r) {
    const seen = this.streamed.get(fileKey(test))
    const again = r.invocations > 1 // jest.retryTimes: the last attempt counts
    if (!again) seen?.set(keyOf(r), (seen.get(keyOf(r)) ?? 0) + 1)
    this.result(test, r, again)
  }

  onTestResult(test, result) {
    // Skipped tests, and runners that don't stream, report only here.
    const seen = this.streamed.get(fileKey(test))
    this.streamed.delete(fileKey(test))
    for (const r of result.testResults) {
      const n = seen?.get(keyOf(r)) ?? 0
      if (n > 0) seen.set(keyOf(r), n - 1)
      else this.result(test, r, false)
    }
    const failed = !!result.testExecError || result.numFailingTests > 0
    const error = result.testExecError ? withoutForeignFrames(result.failureMessage || String(result.testExecError.message)) : undefined
    send({
      kind: 'done', ...base(test), status: failed ? 'failed' : result.skipped ? 'skipped' : 'passed',
      ms: result.perfStats?.runtime, error, at: ownFrame(result.testExecError?.stack ?? ''),
    })
  }

  onRunComplete(_contexts, results) {
    if (results.runExecError) send({ kind: 'error', error: results.runExecError.stack || results.runExecError.message })
    // Without any test to run, jest leaves the changed files out of its report: none of their lines ran.
    const untested = globalThis[Symbol.for('flint.untested')]
    if (untested && results.numTotalTestSuites === 0) process.on('exit', () => writeFileSync(untested.report, untested.files.map(notRun).join('')))
  }

  result(test, r, again) {
    const error = r.failureMessages?.length ? withoutForeignFrames(r.failureMessages.join('\n\n')) : undefined
    send({
      kind: 'case', ...base(test), path: [...r.ancestorTitles, r.title], status: STATUS[r.status] ?? 'skipped', again,
      ms: r.duration ?? undefined, note: r.status === 'todo' ? 'todo' : undefined, error,
      at: (error && ownFrame(error)) || (r.location ? { file: test.path, line: r.location.line, column: r.location.column } : undefined),
    })
  }
}
