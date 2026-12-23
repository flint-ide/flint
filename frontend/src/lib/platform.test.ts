import { afterEach, describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { fileManagerName, isMac, isWindows, keyringName, pathName, setMac, setWindows, trashName } from './platform'

describe('platform names', () => {
  afterEach(() => setMac(true))
  const names = () => [fileManagerName(), trashName(), keyringName(), pathName()]

  it('uses the names of each system', () => {
    setMac(true)
    assert.deepEqual(names(), ['Finder', 'Trash', 'Keychain', "your login shell's PATH"])
    setMac(false)
    assert.deepEqual(names(), ['File Manager', 'Trash', 'system keyring', "your login shell's PATH"])
    setWindows()
    assert.deepEqual(names(), ['File Explorer', 'Recycle Bin', 'Windows Credential Manager', 'your PATH'])
    assert.deepEqual([isMac(), isWindows()], [false, true])
  })
})
