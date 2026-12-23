import { ArrowDownNarrowWide, KeyRound, Link2 } from '@flint-ide/ui/icons'
import type { Role } from '../lib/schemaTree'

const ICONS = {
  primary: { Icon: KeyRound, label: 'Primary key' },
  foreign: { Icon: Link2, label: 'Foreign key' },
  unique: { Icon: KeyRound, label: 'Unique' },
  index: { Icon: ArrowDownNarrowWide, label: 'Indexed' },
}

/** The icon before a column, key or index; without a role it only keeps the space, so names line up. */
export function RoleIcon({ role }: { role?: Role }) {
  if (!role) return <span className="role-icon" />
  const { Icon, label } = ICONS[role]
  return (
    <span className="role-icon" data-role={role}>
      <Icon size={12} aria-label={label} />
    </span>
  )
}
