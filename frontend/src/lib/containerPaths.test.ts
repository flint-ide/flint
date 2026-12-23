import { it } from 'node:test'
import assert from 'node:assert/strict'
import { fromContainer, setContainerFolder } from './containerPaths'

it('fromContainer maps the project folder only', () => {
  assert.equal(fromContainer('/home/me/app', '/workspaces/app/a.go'), null)
  setContainerFolder('/home/me/app', '/workspaces/app')
  assert.equal(fromContainer('/home/me/app', '/workspaces/app/src/a.go'), '/home/me/app/src/a.go')
  assert.equal(fromContainer('/home/me/app', '/workspaces/app'), '/home/me/app')
  for (const path of ['/workspaces/app-old/a.go', '/usr/local/go/src/fmt/print.go', '/workspaces/app/../../etc/passwd', 'src/a.go']) {
    assert.equal(fromContainer('/home/me/app', path), null, path)
  }
  assert.equal(fromContainer('/other', '/workspaces/app/a.go'), null)
  setContainerFolder('/home/me/app', null)
  assert.equal(fromContainer('/home/me/app', '/workspaces/app/a.go'), null)
})
