// Runs the project's own jest with Flint's reporter added to the project's.
// Nothing is written into the project: its configuration is read, not changed.
'use strict'
const { createRequire } = require('module')
const path = require('path')
const run = require('./report.cjs').takeRun()

const REPORTER = path.join(__dirname, 'jest-reporter.cjs')

/** The script's arguments without the ones Flint sets itself: [names of flags, whether the next word is their value]. */
const REPLACED = [
  [/^--(watch|watchAll|json|listTests)(=|$)/, false],
  [/^(--outputFile|--testNamePattern|-t)$/, true],
  [/^(--outputFile|--testNamePattern|-t)=/, false],
  ...(run.coverage || run.files.length || run.name ? [[/^--(coverage|collectCoverage)(=|$)/, false]] : []),
  ...(run.coverage ? [[/^--(coverageDirectory|coverageReporters|coverageThreshold)$/, true], [/^--(coverageDirectory|coverageReporters|coverageThreshold)=/, false]] : []),
]

function kept(args) {
  const out = []
  for (let i = 0; i < args.length; i++) {
    const hit = REPLACED.find(([flag]) => flag.test(args[i]))
    if (!hit) out.push(args[i])
    else if (hit[1]) i++
  }
  return out
}

/** The value of a flag, in either form. */
function flag(args, ...names) {
  for (let i = 0; i < args.length; i++) {
    const [name, ...value] = args[i].split('=')
    if (names.includes(name)) return value.length ? value.join('=') : args[i + 1]
  }
  return undefined
}

/**
 * Arguments that add the reporter. jest's --reporters replaces the
 * configuration's reporters, which may have options a command line can't
 * carry: a project that has some runs with its configuration read by jest
 * itself and handed over with one more reporter.
 */
async function withReporter(args, config) {
  const add = `--reporters=${REPORTER}`
  if (flag(args, '--reporters')) return [...args, add]
  const initial = await readConfig(config, flag(args, '--rootDir'))
  if (!initial?.config.reporters?.length) return [...args, '--reporters=default', add]
  const { config: options, configPath } = initial
  const dir = configPath ? path.dirname(configPath) : options.rootDir
  globalThis[Symbol.for('flint.jestConfig')] = {
    ...options,
    reporters: [...options.reporters, REPORTER],
    // A project given as an object is rooted at the file that holds it.
    ...(options.projects && {
      projects: options.projects.map((p) => (typeof p === 'string' ? p : { ...p, rootDir: path.resolve(dir, (p.rootDir ?? '.').replace('<rootDir>', options.rootDir)) })),
    }),
  }
  const rest = args.filter((a, i) => !/^(--config|-c)(=|$)/.test(a) && !/^(--config|-c)$/.test(args[i - 1] ?? ''))
  return [...rest, `--config=${path.join(__dirname, 'jest-config.cjs')}`]
}

async function readConfig(config, rootDir) {
  try {
    const cli = createRequire(createRequire(path.join(run.runner, 'package.json')).resolve('jest-cli'))
    return await cli('jest-config').readInitialOptions(config, { packageRootOrConfig: rootDir ? path.resolve(rootDir) : process.cwd() })
  } catch {
    return undefined // before jest 29.2, or a broken configuration, which jest reports itself
  }
}

async function main() {
  let args = kept(run.args)
  if (run.report) args = await withReporter(args, flag(args, '--config', '-c'))
  args.push('--testLocationInResults')
  if (run.name) args.push(`--testNamePattern=${run.name}`)
  if (run.coverage) {
    // The report goes to Flint's folder; a threshold is about the project's whole run.
    args.push('--coverage', `--coverageDirectory=${run.coverage}`, '--coverageReporters=lcovonly', '--coverageThreshold={}')
    globalThis[Symbol.for('flint.untested')] = { files: run.related, report: path.join(run.coverage, 'lcov.info') }
  } else if (run.files.length || run.name) args.push('--coverage=false')
  if (run.debug) args.push('--runInBand', '--testTimeout=86400000')
  if (run.files.length) args.push('--runTestsByPath', ...run.files)
  else if (run.related.length) args.push('--passWithNoTests', '--findRelatedTests', ...run.related)
  process.argv = [process.argv[0], run.bin, ...args]
  require(run.bin)
}

main()
