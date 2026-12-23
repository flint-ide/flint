import { useSettings } from '../../store/settings'
import { Row, NumberField } from '../../components/settings/fields'
import { Switch } from '@flint-ide/ui'

/** Settings ▸ Projects: issues from GitHub (the "projectIssues" key). */
export function ProjectsSection() {
  const settings = useSettings((s) => s.settings.projectIssues)
  const update = useSettings((s) => s.update)
  const set = (change: Partial<typeof settings>) => update({ projectIssues: { ...settings, ...change } })
  return (
    <section>
      <h2>Projects</h2>
      <h3>Issues</h3>
      <Row
        label="Offer to report finished work on linked issues"
        hint="Off by default. When an item linked to an issue is done, Report to Issue… comments on the issue with its pull requests, and can close it. Flint shows you the issue and the exact comment and asks every time."
      >
        <Switch checked={settings.writeBack} onCheckedChange={(writeBack) => set({ writeBack })} />
      </Row>
      <Row label="Issues per search" hint="The most issues Import Issues… shows and imports at a time (1–100).">
        <NumberField value={settings.maxResults} min={1} max={100} step={10} onCommit={(maxResults) => set({ maxResults })} />
      </Row>
      <Row label="Look for labeled issues every" hint="For repositories with a label under Import Issues… ▸ Propose: how often Flint asks GitHub for new issues with it (5–1440). An answer without news costs no rate limit.">
        <NumberField value={settings.watchMinutes} min={5} max={1440} step={5} suffix="min" onCommit={(watchMinutes) => set({ watchMinutes })} />
      </Row>
    </section>
  )
}
