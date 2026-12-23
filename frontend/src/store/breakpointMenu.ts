// Right click in the breakpoint gutter: what can be done with the line's
// breakpoint, or which kind to add.
import type { DropdownItem } from '../components/ui/Dropdown'
import { formatKeys } from '../lib/commands'
import { openContextMenu } from './contextMenu'
import { editBreakpoint, takesBreakpointOptions, toggleBreakpoint, useDebug } from './debug'

export function breakpointMenu(path: string, line: number, x: number, y: number): void {
  const exists = !!useDebug.getState().breakpoints[path]?.some((b) => b.line === line)
  const items: DropdownItem[] = [
    { label: exists ? 'Remove Breakpoint' : 'Add Breakpoint', kbd: formatKeys('Mod+F8'), onSelect: () => toggleBreakpoint(path, line) },
  ]
  if (takesBreakpointOptions(path)) {
    items.push({
      label: exists ? 'Edit Breakpoint…' : 'Add Conditional Breakpoint or Logpoint…',
      kbd: formatKeys('Mod+Shift+F8'),
      onSelect: () => editBreakpoint(path, line),
    })
  }
  openContextMenu(x, y, items, { minWidth: 240 })
}
