import { Button, IconButton, Input, Segment, Spinner } from '@flint-ide/ui'
import { CircleAlert, CircleCheck, Info, Search, TriangleAlert } from '@flint-ide/ui/icons'
import { useEffect, useState, type KeyboardEvent } from 'react'
import type { Banner, Control, View } from '../../../bindings/flint/internal/extensions/host/models'
import { errorMessage } from '../../api/backend'
import { showToast } from '../../store/dialog'
import { Icon } from '../../components/ui/Icon'
import { isIconName } from '../../components/ui/icons'
import { Select } from '../../components/ui/Select'
import { bannerSeverity, controlValue, filterControl, searchableSelect, textToSend } from './viewModel'

interface ToolbarProps {
  controls: readonly Control[]
  /** Values the user chose that the view hasn't been resolved with yet. */
  chosen: Readonly<Record<string, string>>
  /** The filter's text (Flint filters the loaded items itself). */
  filter: string
  onFilter: (text: string) => void
  /** A select's, choice's or text's new value (ViewControl). */
  onValue: (control: string, value: string) => void
  /** A button (view/action with item ""). */
  onButton: (control: string) => void
}

/**
 * An extension view's toolbar (contract 2): controls between the header and the
 * content, in the extension's order, wrapping onto more rows when narrow.
 */
export function ViewToolbarControls({ controls, chosen, filter, onFilter, onValue, onButton }: ToolbarProps) {
  if (controls.length === 0) return null
  return (
    <div className="ext-toolbar" role="toolbar" aria-label="View controls">
      {controls.map((c) => {
        const value = controlValue(c, chosen)
        switch (c.type) {
          case 'select':
            return (
              <Select
                key={c.id}
                size="sm"
                label={c.label}
                title={c.label}
                placeholder="—"
                value={value}
                disabled={c.disabled}
                searchable={searchableSelect(c)}
                options={(c.options ?? []).map((o) => ({ value: o.value, label: o.label || o.value, hint: o.description || undefined }))}
                onChange={(v) => v !== value && onValue(c.id, v)}
              />
            )
          case 'choice':
            return (
              <Segment
                key={c.id}
                size="xs"
                shape="rounded"
                aria-label={c.label}
                className="ext-toolbar-choice"
                options={(c.options ?? []).map((o) => ({ value: o.value, label: o.label || o.value, disabled: c.disabled }))}
                value={value}
                onValueChange={(v) => !c.disabled && v !== value && onValue(c.id, v)}
              />
            )
          case 'text':
            // Keyed by the shown value: a new value from the extension replaces the draft.
            return <TextControl key={`${c.id}\n${value}`} control={c} value={value} onValue={onValue} />
          case 'button':
            return c.icon && isIconName(c.icon) ? (
              <IconButton key={c.id} variant="ghost" size="sm" title={c.label} aria-label={c.label} disabled={c.disabled} onClick={() => onButton(c.id)}>
                <Icon name={c.icon} size={14} />
              </IconButton>
            ) : (
              <Button key={c.id} variant="ghost" size="sm" disabled={c.disabled} onClick={() => onButton(c.id)}>
                {c.label}
              </Button>
            )
          case 'filter':
            return (
              <Input
                key={c.id}
                size="sm"
                wrapperClassName="ext-toolbar-filter"
                leading={<Search aria-hidden />}
                aria-label={c.label}
                placeholder={c.label}
                spellCheck={false}
                disabled={c.disabled}
                value={filter}
                onChange={(e) => onFilter(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Escape' && filter !== '') {
                    e.preventDefault()
                    e.stopPropagation()
                    onFilter('')
                  }
                }}
              />
            )
          default:
            return null
        }
      })}
    </div>
  )
}

/** A one-line field; Enter sends its text, Escape goes back to the shown value. */
function TextControl({ control, value, onValue }: { control: Control; value: string; onValue: (control: string, value: string) => void }) {
  const [draft, setDraft] = useState(value)
  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Enter') {
      e.preventDefault()
      const text = textToSend(control, draft, value)
      if (text !== null) onValue(control.id, text)
    } else if (e.key === 'Escape' && draft !== value) {
      e.preventDefault()
      e.stopPropagation()
      setDraft(value)
    }
  }
  return (
    <Input
      size="sm"
      className="ext-toolbar-text"
      aria-label={control.label}
      title={control.label}
      placeholder={control.label}
      spellCheck={false}
      maxLength={control.maxLength || 256}
      disabled={control.disabled}
      value={draft}
      onChange={(e) => setDraft(e.target.value)}
      onKeyDown={onKeyDown}
    />
  )
}

const BANNER_ICONS = { info: Info, ok: CircleCheck, warning: TriangleAlert, error: CircleAlert } as const

/**
 * Notices between the toolbar and the content: a severity's color from the
 * theme, plain text (line breaks kept), up to 3 buttons, and a spinner while busy.
 */
export function ViewBanners({ banners, onAction }: { banners: readonly Banner[]; onAction: (id: string) => void }) {
  if (banners.length === 0) return null
  return (
    <div className="ext-banners">
      {banners.map((b, i) => {
        const severity = bannerSeverity(b)
        const Glyph = BANNER_ICONS[severity]
        return (
          <div key={i} className={`ext-banner ${severity}`} role={severity === 'error' || severity === 'warning' ? 'alert' : 'status'}>
            <span className="ext-banner-icon" aria-hidden>
              {b.busy ? <Spinner /> : <Glyph size={14} strokeWidth={1.6} />}
            </span>
            <span className="ext-banner-text selectable">{b.text}</span>
            {b.actions?.length ? (
              <span className="ext-banner-actions">
                {b.actions.map((a) => (
                  <Button key={a.id} variant="ghost" size="sm" onClick={() => onAction(a.id)}>
                    {a.label}
                  </Button>
                ))}
              </span>
            ) : null}
          </div>
        )
      })}
    </div>
  )
}

/**
 * The toolbar's state for one panel or tab: values the user chose (shown until
 * the next answer replaces them) and the filter's text, which stays across
 * refreshes and is not saved. send is ViewControl; after it succeeds the view
 * is resolved again, and an error is a toast (the next answer shows the
 * extension's value).
 */
export function useToolbar(root: View | null, send: (control: string, value: string) => Promise<void>, reload: () => void) {
  const [chosen, setChosen] = useState<Readonly<Record<string, string>>>({})
  const [filter, setFilter] = useState('')
  useEffect(() => setChosen({}), [root])
  const onValue = (control: string, value: string) => {
    setChosen((c) => ({ ...c, [control]: value }))
    send(control, value).then(reload, (err: unknown) => showToast(errorMessage(err), 'error'))
  }
  // Only a toolbar with a filter filters: one the extension took away no longer hides anything.
  const query = filterControl(root?.kind === 'message' ? undefined : root?.toolbar) ? filter : ''
  return { chosen, filter, setFilter, onValue, query }
}
