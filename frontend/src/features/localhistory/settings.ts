// The "localHistory" key of settings.json (Go: internal/features/localhistory/settings.go).
import { defineSection } from '../../lib/settingsSections'

export interface LocalHistorySettings {
  enabled: boolean
  /** How long a version is kept after it was replaced. */
  days: number
  versionsPerFile: number
  maxTotalMB: number
  maxFileKB: number
}

declare module '../../lib/settingsSections' {
  interface FeatureSettings {
    /** What local file history keeps. */
    localHistory: LocalHistorySettings
  }
}

export const DEFAULTS: LocalHistorySettings = { enabled: true, days: 14, versionsPerFile: 100, maxTotalMB: 500, maxFileKB: 1024 }

/** Same bounds as Go. */
export const BOUNDS = { days: [1, 365], versionsPerFile: [2, 1000], maxTotalMB: [10, 10240], maxFileKB: [1, 10240] } as const

export function coerceLocalHistory(v: unknown): LocalHistorySettings {
  const raw = (v && typeof v === 'object' ? v : {}) as Record<string, unknown>
  const num = (key: keyof typeof BOUNDS) => {
    const n = raw[key]
    const [lo, hi] = BOUNDS[key]
    return Number.isInteger(n) && (n as number) >= lo && (n as number) <= hi ? (n as number) : DEFAULTS[key]
  }
  return {
    enabled: typeof raw.enabled === 'boolean' ? raw.enabled : DEFAULTS.enabled,
    days: num('days'), versionsPerFile: num('versionsPerFile'), maxTotalMB: num('maxTotalMB'), maxFileKB: num('maxFileKB'),
  }
}

export const localHistorySettings = defineSection('localHistory', DEFAULTS, coerceLocalHistory)
