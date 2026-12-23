// The "rewind" key of settings.json (Go: internal/features/rewind/settings.go).
import { defineSection } from '../../lib/settingsSections'

export interface RewindSettings {
  enabled: boolean
  /** How long a turn's files are kept. */
  days: number
  maxTotalMB: number
  maxFileKB: number
}

declare module '../../lib/settingsSections' {
  interface FeatureSettings {
    /** What Flint keeps to go back in a chat. */
    rewind: RewindSettings
  }
}

export const DEFAULTS: RewindSettings = { enabled: true, days: 14, maxTotalMB: 500, maxFileKB: 5120 }

/** Same bounds as Go. */
export const BOUNDS = { days: [1, 365], maxTotalMB: [10, 10240], maxFileKB: [1, 10240] } as const

export function coerceRewind(v: unknown): RewindSettings {
  const raw = (v && typeof v === 'object' ? v : {}) as Record<string, unknown>
  const num = (key: keyof typeof BOUNDS) => {
    const n = raw[key]
    const [lo, hi] = BOUNDS[key]
    return Number.isInteger(n) && (n as number) >= lo && (n as number) <= hi ? (n as number) : DEFAULTS[key]
  }
  return {
    enabled: typeof raw.enabled === 'boolean' ? raw.enabled : DEFAULTS.enabled,
    days: num('days'), maxTotalMB: num('maxTotalMB'), maxFileKB: num('maxFileKB'),
  }
}

export const rewindSettings = defineSection('rewind', DEFAULTS, coerceRewind)
