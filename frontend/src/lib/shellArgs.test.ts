import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { formatEnv, joinArgs, parseEnv, setEnvVar, splitArgs } from './shellArgs'

describe('shellArgs', () => {
  it('splits like a shell', () => {
    assert.deepEqual(splitArgs(`-port 8080  --name "my app" 'it''s' a\\ b ""`), ['-port', '8080', '--name', 'my app', 'its', 'a b', ''])
    assert.deepEqual(splitArgs('   '), [])
  })

  it('round-trips through joinArgs', () => {
    const args = ['serve', 'my app', "it's", '', '--x=1']
    assert.equal(joinArgs(args), `serve 'my app' 'it'\\''s' '' --x=1`)
    assert.deepEqual(splitArgs(joinArgs(args)), args)
  })

  it('parses env lines', () => {
    assert.deepEqual(parseEnv('A=1\n# note\n\nB = two=2\nbad\n=x'), { A: '1', B: ' two=2' })
    assert.equal(formatEnv({ A: '1', B: '2' }), 'A=1\nB=2')
  })

  it('sets, replaces and removes one env variable', () => {
    const text = '# keep\nA=1\nAWS_PROFILE=old\n\nB=2\n'
    assert.equal(setEnvVar(text, 'AWS_PROFILE', 'dev'), '# keep\nA=1\nAWS_PROFILE=dev\n\nB=2\n')
    assert.equal(setEnvVar(text, 'AWS_PROFILE', null), '# keep\nA=1\n\nB=2\n')
    assert.equal(setEnvVar('A=1\nB=2', 'X', 'y'), 'A=1\nB=2\nX=y')
    assert.equal(setEnvVar('A=1\n', 'X', 'y'), 'A=1\nX=y\n')
    assert.equal(setEnvVar('', 'X', 'y'), 'X=y')
    assert.equal(setEnvVar('  \n', 'X', 'y'), 'X=y')
    assert.equal(setEnvVar('A=1', 'X', null), 'A=1')
  })

  it('treats a commented line as no variable and drops duplicates', () => {
    assert.equal(setEnvVar('# AWS_PROFILE=x', 'AWS_PROFILE', 'dev'), '# AWS_PROFILE=x\nAWS_PROFILE=dev')
    assert.equal(setEnvVar('P=1\nA=1\nP = 2', 'P', 'z'), 'P=z\nA=1')
  })
})
