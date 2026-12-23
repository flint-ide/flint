// Runs the project's own vitest with Flint's reporter added to the project's.
// Nothing is written into the project: its configuration is read by vitest as usual.
import { readFileSync } from 'node:fs'
import { join, relative, sep } from 'node:path'
import { pathToFileURL } from 'node:url'
import report from './report.cjs'
import FlintReporter from './vitest-reporter.mjs'

const run = report.takeRun()
/** A path as a glob that matches only it. A "\" separates names on Windows and is part of one elsewhere. */
const globPath = (path) => (sep === '/' ? path : path.replaceAll(sep, '/')).replace(/[\\()[\]{}!*?+@|]/g, '\\$&')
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
if (run.coverage) {
  // The report goes to Flint's folder, also when a test failed. The folder is empty, and a sandbox may not let vitest replace it.
  options.coverage = {
    ...options.coverage, enabled: true, reporter: [['lcovonly', { projectRoot: process.cwd() }]], reportsDirectory: run.coverage, clean: false, reportOnFailure: true,
  }
  delete options.coverage.thresholds
} else if (run.name || run.files.length) options.coverage = { ...options.coverage, enabled: false }
if (run.debug) Object.assign(options, { fileParallelism: false, testTimeout: 0, hookTimeout: 0, teardownTimeout: 86_400_000 })

const plugins = []
if (run.coverage) {
  plugins.push({
    name: 'flint-coverage',
    config(config) {
      config.test ??= {}
      const coverage = (config.test.coverage ??= {})
      delete coverage.thresholds // about the project's whole run
      if (run.provider) coverage.provider ??= run.provider
      // Changed files no test imports count as not run; the other files aren't asked for.
      if (run.related.length) coverage.include ??= run.related.map((f) => globPath(relative(process.cwd(), f)))
    },
  })
}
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

const related = run.related.length > 0
if (related) Object.assign(options, { related: run.related, passWithNoTests: true })
const vitest = await startVitest('test', run.files.length ? run.files : related ? [] : filter, options, { plugins })
if (!vitest?.shouldKeepServer()) await vitest?.exit()
