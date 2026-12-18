import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { askWhyPrompt, fileLabel, outsideWhat, revertDone, revertQuestion, type TaskFile } from './taskFiles'

const t = { title: 'Add retry', branch: 'agent/add-retry', base: 'main' }
const file = (over: Partial<TaskFile> = {}): TaskFile => ({ path: 'src/a.go', origPath: '', added: 3, deleted: 1, binary: false, untracked: false, ...over })

describe('askWhyPrompt', () => {
  it('asks about the change and names the file', () => {
    assert.equal(askWhyPrompt(t, file(), null), 'In the task "Add retry" you changed src/a.go. Why? Explain what you changed in this file and why the task needed it.')
  })

  it('says added for a new file and renamed for a rename', () => {
    assert.match(askWhyPrompt(t, file({ untracked: true }), null), /you added src\/a\.go\./)
    assert.match(askWhyPrompt(t, file({ origPath: 'src/old.go' }), null), /you renamed src\/old\.go to src\/a\.go\./)
  })

  it('mentions a file outside the scope', () => {
    const p = askWhyPrompt(t, file(), 'the expected paths')
    assert.match(p, /The file lies outside the expected paths: say why the change had to be made there\.$/)
  })
})

describe('revertQuestion', () => {
  it('names the file, what is lost and the committed case', () => {
    const q = revertQuestion(t, file())
    assert.match(q, /^Revert src\/a\.go in the worktree of "Add retry"\? It goes back to how it was where agent\/add-retry left main\./)
    assert.match(q, /\+3 −1 lines/)
    assert.match(q, /uncommitted edits included/)
    assert.match(q, /new commit on agent\/add-retry/)
  })

  it('says a new file is deleted and a rename is undone on both paths', () => {
    assert.match(revertQuestion(t, file({ untracked: true })), /The task added it: the file is deleted\./)
    const r = revertQuestion(t, file({ origPath: 'src/old.go' }))
    assert.match(r, /^Revert src\/old\.go → src\/a\.go/)
    assert.match(r, /src\/old\.go is restored and src\/a\.go is removed/)
  })

  it('does not count lines of a binary file', () => {
    assert.match(revertQuestion(t, file({ binary: true })), /its binary change/)
  })
})

describe('fileLabel and revertDone', () => {
  it('words a rename and a commit', () => {
    assert.equal(fileLabel(file({ origPath: 'b' })), 'b → src/a.go')
    assert.equal(revertDone(['a.txt'], ''), 'Reverted a.txt in the worktree')
    assert.equal(revertDone(['b', 'a'], '1a2b3c'), "Reverted b and a; the undo is committed on the task's branch (1a2b3c)")
  })
})

describe('outsideWhat', () => {
  it('names the expected paths or the agent scope with the globs', () => {
    assert.equal(outsideWhat(['src/**'], 'task'), "the task's expected paths (src/**)")
    assert.equal(outsideWhat(['a', 'b'], 'agent'), 'your requested scope (a, b)')
  })
})
