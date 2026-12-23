// Shared by the jest and vitest reporters: writes each result as one line of
// JSON on stdout, marked with a record separator, for JSParser (jsresults.go).
'use strict'

/** What to run (jsRun in jstools.go), taken out of the environment the tests see. */
exports.takeRun = () => {
  const run = JSON.parse(process.env.FLINT_TEST_RUN)
  delete process.env.FLINT_TEST_RUN
  return run
}

/** Bounds an error: Flint shows at most 64 KiB of a test's output, and reads lines of up to 1 MiB. */
const MAX_ERROR = 64 << 10

exports.send = (message) => {
  if (message.error?.length > MAX_ERROR) message.error = `${message.error.slice(0, MAX_ERROR)}\n… (truncated)`
  process.stdout.write(`\x1e${JSON.stringify(message)}\n`)
}

const FRAME = /^\s*at (?:.*? \()?(?:file:\/\/)?((?:\/|[A-Za-z]:[\\/]).*?):(\d+):(\d+)\)?$/
const foreign = (path) => /[\\/]node_modules[\\/]/.test(path)

/** The first stack line in the project's own code. */
exports.ownFrame = (text) => {
  for (const line of text.split('\n')) {
    const m = FRAME.exec(line)
    if (m && !foreign(m[1])) return { file: m[1], line: Number(m[2]), column: Number(m[3]) }
  }
  return undefined
}

/** text without the stack lines of node_modules and of Node itself. */
exports.withoutForeignFrames = (text) =>
  text
    .split('\n')
    .filter((line) => !/^\s*at /.test(line) || (!foreign(line) && !/\(?node:[\w/]+:\d+:\d+\)?$/.test(line)))
    .join('\n')
