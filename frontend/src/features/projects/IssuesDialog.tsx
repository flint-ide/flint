import { useEffect, useState } from 'react'
import { Modal } from '../../components/layout/Modal'
import { Select } from '../../components/ui/Select'
import { MarkerBadge } from '../../components/tasks/badges'
import {
  emptyFields,
  firstSource,
  importedNote,
  issueQuery,
  ISSUE_STATES,
  rowHint,
  selectable,
  toggleAll,
  toggleIssue,
  type IssueFields,
  type IssueRowInfo,
  type IssueSource,
  type IssueState,
} from './issues'
import { closeDialog, importIssues, issueSources, previewIssues } from './store'
import { Alert, Button, Checkbox, Field, FieldDescription, FieldLabel, Form, FormActions, Input } from '@flint-ide/ui'

/**
 * Import Issues…: one of the project's repositories and a filter, Preview, then the issues to make items
 * from. Issue titles, labels and text are shown as plain text only; Import sends the numbers, and Go
 * reads each issue again before it writes the item.
 */
export function ImportIssuesDialog({ folder }: { folder: string }) {
  const [sources, setSources] = useState<IssueSource[]>([])
  const [max, setMax] = useState(50)
  const [problem, setProblem] = useState('')
  const [fields, setFields] = useState<IssueFields>(emptyFields())
  const [rows, setRows] = useState<IssueRowInfo[] | null>(null)
  const [more, setMore] = useState('')
  const [selected, setSelected] = useState<number[]>([])
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    let live = true
    void issueSources(folder).then(({ sources: s, error: err }) => {
      if (!live) return
      if (!s) return setProblem(err)
      setSources(s.sources ?? [])
      setMax(s.maxResults || 50)
      setProblem(s.problem)
      setFields((f) => ({ ...f, repo: f.repo || firstSource(s.sources ?? []) }))
    })
    return () => {
      live = false
    }
  }, [folder])
  const { query, error: queryError } = issueQuery(fields)
  const set = (change: Partial<IssueFields>) => {
    setFields((f) => ({ ...f, ...change }))
    setError('')
  }
  const preview = async () => {
    if (busy || queryError) return
    setBusy(true)
    const r = await previewIssues(folder, query)
    setBusy(false)
    if (!r.preview) return setError(r.error)
    setRows(r.preview.issues ?? [])
    setMore(r.preview.more)
    setSelected([])
  }
  const doImport = async () => {
    if (busy || selected.length === 0) return
    setBusy(true)
    const err = await importIssues(folder, fields.repo, selected)
    setBusy(false)
    if (err) return setError(err)
    closeDialog()
  }
  const repoOptions = sources.map((s) => ({ value: s.repo, label: s.space ? `${s.repo} (${s.space})` : s.repo, disabled: !!s.problem, hint: s.problem || undefined }))
  return (
    <Modal title="Import Issues" onClose={closeDialog} className="import-issues">
      <Form
        onSubmit={(e) => {
          e.preventDefault()
          void preview()
        }}
      >
        {problem && <Alert size="inline" variant="negative">{problem}</Alert>}
        <Field>
          <FieldLabel>Repository</FieldLabel>
          <Select block value={fields.repo} options={repoOptions} onChange={(repo) => set({ repo })} />
        </Field>
        <Field>
          <FieldLabel>State</FieldLabel>
          <Select block value={fields.state} options={ISSUE_STATES.map((s) => ({ value: s.value, label: s.label }))} onChange={(state: IssueState) => set({ state })} />
        </Field>
        <Input label="Labels" value={fields.labels} placeholder="bug, area/checkout (all must match)" onChange={(e) => set({ labels: e.target.value })} />
        <Input label="Milestone" value={fields.milestone} placeholder="its title" onChange={(e) => set({ milestone: e.target.value })} />
        <Input label="Assignee" value={fields.assignee} placeholder="a login, or none" onChange={(e) => set({ assignee: e.target.value })} />
        <Field>
          <Input label="Search" value={fields.search} placeholder="free text, GitHub's search syntax" onChange={(e) => set({ search: e.target.value })} />
          <FieldDescription>GitHub's search lags a little: an issue opened a moment ago may be missing.</FieldDescription>
        </Field>
        {(queryError || error) && <Alert size="inline" variant="negative">{error || queryError}</Alert>}
        {rows && (
          <div className="import-issues-list" role="group" aria-label="Issues">
            {rows.length === 0 ? (
              <span className="muted">No issues match.</span>
            ) : (
              <Checkbox
                label={`Select all (at most ${max})`}
                checked={rows.some(selectable) && rows.filter(selectable).every((r) => selected.includes(r.number))}
                onCheckedChange={() => setSelected(toggleAll(selected, rows, max))}
              />
            )}
            {rows.map((r) => (
              <div key={r.number} className="import-issues-row" title={rowHint(r)}>
                <Checkbox
                  label={`#${r.number} ${r.title}`}
                  disabled={!selectable(r)}
                  checked={selected.includes(r.number)}
                  onCheckedChange={() => setSelected(toggleIssue(selected, r, max))}
                />
                {r.state === 'closed' && <MarkerBadge>closed</MarkerBadge>}
                {r.labels.map((l) => (
                  <MarkerBadge key={l}>{l}</MarkerBadge>
                ))}
                {r.importedAs && <span className="muted">{importedNote(r)}</span>}
              </div>
            ))}
            {more && <span className="muted">{more}</span>}
          </div>
        )}
        <FormActions align="start">
          <Button variant="plain" type="button" onClick={closeDialog}>Cancel</Button>
          <Button variant="ghost" type="submit" disabled={busy || !!queryError || !!problem}>Preview</Button>
          <Button variant="primary" type="button" disabled={busy || selected.length === 0} onClick={() => void doImport()}>
            {selected.length ? `Import ${selected.length}` : 'Import'}
          </Button>
        </FormActions>
      </Form>
    </Modal>
  )
}
