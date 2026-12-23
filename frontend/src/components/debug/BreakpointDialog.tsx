import { useState } from 'react'
import { Alert, Button, Form, FormActions, Input } from '@flint-ide/ui'
import { MAX_EXPRESSION, type BreakpointOptions } from '../../lib/breakpoints'
import { breakpointProblem, closeBreakpointDialog, setBreakpointOptions, toggleBreakpoint, useDebug } from '../../store/debug'
import { Modal } from '../layout/Modal'
import { basename } from '../../lib/paths'

/** Edits what the breakpoint on a line does: its condition, hits and log message (all empty: a plain breakpoint). */
export function BreakpointDialog({ at: { path, line } }: { at: { path: string; line: number } }) {
  const existing = useDebug((s) => s.breakpoints[path]?.find((b) => b.line === line))
  const problem = useDebug((s) => breakpointProblem(path, line, s))
  const [options, setOptions] = useState<BreakpointOptions>(existing ?? {})
  const field = (name: keyof BreakpointOptions) => ({
    value: options[name] ?? '',
    maxLength: MAX_EXPRESSION,
    spellCheck: false,
    className: 'breakpoint-expression',
    onChange: (e: { target: { value: string } }) => setOptions((o) => ({ ...o, [name]: e.target.value })),
  })
  return (
    <Modal title={`${existing ? 'Edit' : 'New'} breakpoint: ${basename(path)}:${line}`} onClose={closeBreakpointDialog} className="breakpoint-dialog">
      <Form
        onSubmit={(e) => {
          e.preventDefault()
          setBreakpointOptions(path, line, options)
          closeBreakpointDialog()
        }}
      >
        <Input {...field('condition')} autoFocus label="Condition" placeholder="i > 10" helper="Stops only when this expression, in the program’s language, is true." />
        <Input {...field('hitCondition')} label="Hit count" placeholder="> 5, == 3 or % 10" helper="Stops only on these hits of the line." />
        <Input {...field('logMessage')} label="Log message" placeholder="user is {user.name}" helper="Prints this in the debug console instead of stopping. Text in { } is evaluated." />
        {problem && <Alert size="inline" variant="negative">The running debugger didn’t set it: {problem}</Alert>}
        <FormActions align="start">
          {existing && (
            <Button
              variant="destructive"
              type="button"
              onClick={() => {
                toggleBreakpoint(path, line)
                closeBreakpointDialog()
              }}
            >
              Remove
            </Button>
          )}
          <span className="fui-grow" />
          <Button variant="plain" type="button" onClick={closeBreakpointDialog}>Cancel</Button>
          <Button variant="primary" type="submit">{existing ? 'Save' : 'Add'}</Button>
        </FormActions>
      </Form>
    </Modal>
  )
}
