import type { MouseEvent } from 'react'
import { errorMessage } from '../../../api/backend'
import { openContextMenu } from '../../../store/contextMenu'
import { showToast } from '../../../store/dialog'
import type { DropdownItem } from '../../../components/ui/Dropdown'

/** Copies text for a "Copy …" item of the panel's menus and confirms it in a toast. */
export function copyText(text: string): void {
  navigator.clipboard.writeText(text).then(
    () => showToast(`Copied ${text.length > 60 ? `${text.slice(0, 57)}…` : text}`),
    (err: unknown) => showToast(`Copy failed: ${errorMessage(err)}`, 'error'),
  )
}

/** A right-click handler opening the menu built at click time. */
export function onMenu(build: () => DropdownItem[]) {
  return (e: MouseEvent) => {
    e.preventDefault()
    e.stopPropagation()
    openContextMenu(e.clientX, e.clientY, build())
  }
}
