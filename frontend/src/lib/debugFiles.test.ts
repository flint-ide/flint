import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import {
  builtinDebugger,
  canDebugFile,
  canDebugTests,
  canSetBreakpoints,
  debuggableType,
  debuggerNote,
  formDebugger,
  isPytestFile,
  startLine,
} from './debugFiles'

describe('debugFiles', () => {
  it('picks the built-in debugger by extension', () => {
    const cases: [string, ReturnType<typeof builtinDebugger>][] = [
      ['/w/main.go', 'dlv'],
      ['/w/app.py', 'debugpy'],
      ['/w/srv.ts', 'js-debug'],
      ['/w/srv.MJS', 'js-debug'],
      ['/w/a.cjs', 'js-debug'],
      ['/w/a.tsx', 'js-debug'],
      ['/w/a.mts', 'js-debug'],
      ['/w/app.rb', null],
      ['/w/Makefile', null],
      ['/w/.py', null],
    ]
    for (const [path, want] of cases) assert.equal(builtinDebugger(path), want, path)
  })

  it('knows pytest files', () => {
    assert.ok(isPytestFile('/w/tests/test_api.py'))
    assert.ok(isPytestFile('/w/api_test.py'))
    assert.ok(!isPytestFile('/w/app.py'))
    assert.ok(!isPytestFile('/w/test_api.js'))
  })

  it('sets breakpoints in built-in and extension files', () => {
    assert.ok(canSetBreakpoints('/w/main.go', false))
    assert.ok(canSetBreakpoints('/w/app.py', false))
    assert.ok(canSetBreakpoints('/w/index.js', false))
    assert.ok(!canSetBreakpoints('/w/app.rb', false))
    assert.ok(canSetBreakpoints('/w/app.rb', true))
    assert.ok(!canSetBreakpoints('/w/README.md', false))
  })

  it('offers Debug File for Python, JS and extension files, not Go', () => {
    assert.ok(canDebugFile('/w/app.py', false))
    assert.ok(canDebugFile('/w/srv.ts', false))
    assert.ok(canDebugFile('/w/app.rb', true))
    assert.ok(!canDebugFile('/w/main.go', false))
    assert.ok(!canDebugFile('/w/notes.txt', false))
  })

  it('debugs Go and JavaScript tests', () => {
    assert.ok(canDebugTests('/w/a_test.go'))
    assert.ok(canDebugTests('/w/math.test.ts'))
    assert.ok(canDebugTests('/w/math.spec.js'))
    assert.ok(!canDebugTests('/w/test_api.py'))
  })

  it('says what starts', () => {
    assert.equal(startLine('Server', 'dlv'), 'Building and starting Server…')
    assert.equal(startLine('Server', undefined), 'Building and starting Server…')
    assert.equal(startLine('app.py', 'debugpy'), 'Starting app.py with debugpy…')
    assert.equal(startLine('Dev', 'js-debug'), 'Starting Dev with js-debug…')
  })

  it('names the debugger of the configuration being edited', () => {
    assert.equal(formDebugger('python', 'command', ''), 'debugpy')
    assert.equal(formDebugger('npm', 'npm', 'js-debug'), 'js-debug')
    assert.equal(formDebugger('command', 'command', 'debugpy'), 'debugpy')
    assert.equal(formDebugger('command', 'go', 'dlv'), '')
    assert.equal(formDebugger('make', 'make', ''), '')
  })

  it('debuggable types and notes', () => {
    assert.ok(debuggableType('go') && debuggableType('python') && debuggableType('npm'))
    assert.ok(!debuggableType('make') && !debuggableType('command'))
    assert.match(debuggerNote('debugpy'), /debugpy/)
    assert.match(debuggerNote(''), /can’t be debugged/)
  })
})
