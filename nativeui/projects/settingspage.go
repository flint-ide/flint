package projects

import (
	"gioui.org/layout"

	fprojects "flint/internal/features/projects"
	isettings "flint/internal/settings"
	"flint/nativeui/settings"
)

// Settings ▸ Projects (features/projects/ProjectsSection.tsx): issues from
// GitHub, the "projectIssues" key.

// SettingsPage is the page's id (OpenRequest).
const SettingsPage = "projects"

func (a *Area) addSettingsPage() {
	settings.AddPage(a.s, settings.Page{ID: SettingsPage, Title: "Projects", Order: 124, Rows: settingsRows})
}

// setIssues changes the "projectIssues" settings.
func setIssues(f *settings.Form, change func(s *fprojects.IssueSettings)) {
	f.Update(func(s *isettings.Settings) {
		v := fprojects.IssuesSection.Get(*s)
		change(&v)
		*s = fprojects.IssuesSection.With(*s, v)
	})
}

func settingsRows(f *settings.Form) []layout.Widget {
	st := fprojects.IssuesSection.Get(f.Settings())
	return []layout.Widget{
		f.H2("Projects"),
		f.H3("Issues"),
		f.Row("Offer to report finished work on linked issues",
			"Off by default. When an item linked to an issue is done, Report to Issue… comments on the issue with its pull requests, and can close it. Flint shows you the issue and the exact comment and asks every time.",
			f.Switch("writeBack", st.WriteBack, false, func(on bool) { setIssues(f, func(s *fprojects.IssueSettings) { s.WriteBack = on }) })),
		f.Row("Issues per search", "The most issues Import Issues… shows and imports at a time (1–100).",
			f.Number("maxResults", float64(st.MaxResults), 1, 100, 10, "", false, func(n float64) {
				setIssues(f, func(s *fprojects.IssueSettings) { s.MaxResults = int(n + 0.5) })
			})),
	}
}
