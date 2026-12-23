// The "devContainers" key of settings.json (Go: internal/features/devcontainer/module.go).
import { defineSection } from '../../lib/settingsSections'

export interface DevContainerSettings {
  /** The official Dev Container CLI; '' is devcontainer on PATH. */
  readonly cli: string
  /** docker or podman; '' is docker on PATH. */
  readonly docker: string
}

declare module '../../lib/settingsSections' {
  interface FeatureSettings {
    /** The programs dev containers are driven with. */
    devContainers: DevContainerSettings
  }
}

/** A name on PATH or an absolute path: a relative one would be the open folder's file (Go checks the same). */
export function validProgram(v: string): boolean {
  return !v.startsWith('-') && !/[\0\n]/.test(v) && (!v.includes('/') || v.startsWith('/'))
}

export function coerceDevContainers(v: unknown): DevContainerSettings {
  const o = typeof v === 'object' && v !== null ? (v as Record<string, unknown>) : {}
  const program = (x: unknown) => (typeof x === 'string' && validProgram(x.trim()) ? x.trim() : '')
  return { cli: program(o.cli), docker: program(o.docker) }
}

export const devContainerSettings = defineSection('devContainers', Object.freeze({ cli: '', docker: '' }) as DevContainerSettings, coerceDevContainers)
