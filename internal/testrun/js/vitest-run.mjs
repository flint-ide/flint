// Runs the project's own vitest with Flint's reporter added to the project's.
// Nothing is written into the project: its configuration is read by vitest as usual.
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { pathToFileURL } from 'node:url'
import report from './report.cjs'
import FlintReporter from './vitest-reporter.mjs'

const run = report.takeRun()
const list = (v) => (v === undefined ? [] : Array.isArray(v) ? v : [v])

const { exports } = JSON.parse(readFileSync(join(run.runner, 'package.json'), 'utf8'))
const node = exports['./node']
const { parseCLI, startVitest } = await import(pathToFileURL(join(run.runner, node.default ?? node.import ?? node)).href)

process.argv = [process.argv[0], run.bin, ...run.args]
const { filter, options } = parseCLI(['vitest', ...run.args])
if (options.exclude) options.cliExclude = list(options.exclude) // as vitest's own command does
delete options.exclude
delete options.outputFile
Object.assign(options, { run: true, watch: false, ui: false, open: false, includeTaskLocation: true })
if (run.name) options.testNamePattern = run.name
if (run.name || run.files.length) options.coverage = { ...options.coverage, enabled: false }
if (run.debug) Object.assign(options, { fileParallelism: false, testTimeout: 0, hookTimeout: 0, teardownTimeout: 86_400_000 })

const plugins = []
if (run.report) {
  const reporter = new FlintReporter()
  const reporters = list(options.reporters ?? options.reporter)
  delete options.reporter
  if (reporters.length) options.reporters = [...reporters, reporter]
  else {
    plugins.push({
      name: 'flint',
      config(config) {
        config.test ??= {}
        const own = list(config.test.reporters)
        config.test.reporters = [...(own.length ? own : ['default']), reporter]
      },
    })
  }
}

const vitest = await startVitest('test', run.files.length ? run.files : filter, options, { plugins })
if (!vitest?.shouldKeepServer()) await vitest?.exit()
