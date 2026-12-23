// The "agentBlame" key of settings.json (Go: internal/features/agentblame/settings.go).
import { defineSection } from '../../lib/settingsSections'

export interface AgentBlameSettings {
  enabled: boolean
}

declare module '../../lib/settingsSections' {
  interface FeatureSettings {
    /** Whether Flint records which agent chat made a commit. */
    agentBlame: AgentBlameSettings
  }
}

export const agentBlameSettings = defineSection('agentBlame', { enabled: true } as AgentBlameSettings, (v): AgentBlameSettings => {
  const enabled = (v as { enabled?: unknown } | null)?.enabled
  return { enabled: typeof enabled === 'boolean' ? enabled : true }
})
