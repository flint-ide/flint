import report from './report.cjs'

const { ownFrame, send, withoutForeignFrames } = report

/** An error as text, and where in the project it happened. */
function errorOf(errors) {
  if (!errors?.length) return {}
  const text = errors.map((e) => {
    const stack = withoutForeignFrames(e.stack ?? '')
    // The stack starts with the name and message.
    const frames = stack.split('\n').filter((l) => /^\s*at /.test(l))
    const name = e.name && e.name !== 'Error' ? `${e.name}: ` : ''
    return [`${name}${e.message ?? e}`, e.diff, frames.join('\n')].filter(Boolean).join('\n\n')
  }).join('\n\n')
  const own = errors.flatMap((e) => e.stacks ?? e.parsedStacks ?? []).find((s) => s.file && !/[\\/]node_modules[\\/]/.test(s.file))
  return { error: text, at: own ? { file: own.file, line: own.line, column: own.column } : ownFrame(text) }
}

const at = (file, location) => location && { file, line: location.line, column: location.column }

export default class FlintReporter {
  /** Ids of the tests and files whose result was sent. */
  reported = new Set()
  streams = false

  // vitest 3 and later: each result as it comes.

  onTestModuleStart(module) {
    this.streams = true
    send({ kind: 'file', ...this.base(module) })
  }

  onTestCaseResult(test) {
    this.reported.add(test.id)
    const result = test.result()
    const status = result.state === 'pending' ? 'skipped' : result.state
    send({
      kind: 'case', ...this.base(test.module), path: this.path(test), status, ms: test.diagnostic()?.duration, note: result.note,
      at: at(test.module.moduleId, test.location), ...(status === 'failed' && errorOf(result.errors)),
    })
  }

  onTestSuiteResult(suite) {
    const errors = suite.errors()
    if (errors.length) send({ kind: 'suite', ...this.base(suite.module), path: this.path(suite), status: 'failed', ...errorOf(errors) })
  }

  onTestModuleEnd(module) {
    this.streams = true
    this.reported.add(module.id)
    for (const test of module.children.allTests()) if (!this.reported.has(test.id)) this.onTestCaseResult(test)
    const state = module.state()
    send({
      kind: 'done', ...this.base(module), status: state === 'failed' || state === 'skipped' ? state : 'passed',
      ms: module.diagnostic()?.duration, ...errorOf(module.errors()),
    })
  }

  /** Also called by vitest 3 and later, whose onTestRunEnd has the same errors. */
  onFinished(files, errors) {
    if (!this.streams) for (const file of files) this.finishedFile(file)
    for (const e of errors ?? []) send({ kind: 'error', ...errorOf([e]) })
  }

  onTestRunEnd(modules, errors) {
    this.onFinished = () => {}
    // vitest 3 doesn't tell when a file that failed to load ends.
    for (const module of modules) if (!this.reported.has(module.id)) this.onTestModuleEnd(module)
    for (const e of errors) send({ kind: 'error', ...errorOf([e]) })
  }

  base(module) {
    return { file: module.moduleId, project: module.project?.name || undefined }
  }

  path(entity) {
    const names = []
    for (let e = entity; e && e.type !== 'module'; e = e.parent) names.unshift(e.name)
    return names
  }

  // Before vitest 3: everything at the end, as tasks.

  finishedFile(file) {
    const base = { file: file.filepath, project: file.projectName || undefined }
    const walk = (tasks, path) => {
      for (const t of tasks) {
        const names = [...path, t.name]
        const failed = t.result?.state === 'fail'
        if (t.type === 'suite') {
          walk(t.tasks, names)
          if (t.result?.errors?.length) send({ kind: 'suite', ...base, path: names, status: 'failed', ...errorOf(t.result.errors) })
          continue
        }
        send({
          kind: 'case', ...base, path: names, status: failed ? 'failed' : t.result?.state === 'pass' ? 'passed' : 'skipped', ms: t.result?.duration,
          at: at(file.filepath, t.location), ...(failed && errorOf(t.result.errors)),
        })
      }
    }
    send({ kind: 'file', ...base })
    walk(file.tasks, [])
    send({
      kind: 'done', ...base, status: file.result?.state === 'fail' ? 'failed' : file.mode === 'skip' ? 'skipped' : 'passed',
      ms: file.result?.duration, ...errorOf(file.result?.errors),
    })
  }
}
