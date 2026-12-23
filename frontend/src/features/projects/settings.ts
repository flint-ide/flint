// The "projectIssues" key of settings.json (Go: internal/features/projects/issues_api.go, IssuesSection).
import { defineSection } from '../../lib/settingsSections'
import { coerceIssueSettings, DEFAULT_ISSUE_SETTINGS, type ProjectIssueSettings } from './issues'

declare module '../../lib/settingsSections' {
  interface FeatureSettings {
    /** Issues of projects: Report to Issue… (off by default), the size of an import and how often labels are looked at. */
    projectIssues: ProjectIssueSettings
  }
}

export const projectIssueSettings = defineSection('projectIssues', DEFAULT_ISSUE_SETTINGS, coerceIssueSettings)
