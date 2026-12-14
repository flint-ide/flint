package projects

import (
	"slices"
	"testing"

	"gioui.org/io/input"

	fp "flint/internal/features/projects"
	isettings "flint/internal/settings"
	"flint/nativeui/settings"
	"flint/nativeui/settings/settingstest"
	"flint/nativeui/shell/shelltest"
)

func init() { isettings.Register(fp.IssuesSection) }

// Settings ▸ Projects: listed at 124, opened by OpenRequest, reading and
// writing "projectIssues".
func TestProjectsSettingsPage(t *testing.T) {
	s, h := shelltest.New(t, false)
	sa, b := settingstest.Install(t, s, h, isettings.Default())
	var r input.Router
	h.Do(func() { Install(s, &fake{project: sampleProject()}) })
	h.Do(func() {
		got := sa.Pages()
		if i := slices.Index(got, SettingsPage); i < 0 || got[i-1] != "ci" {
			t.Errorf("Projects not after CI: %v", got)
		}
		s.Bus.Publish(settings.OpenRequest{Page: SettingsPage})
	})
	h.Do(func() {
		settingstest.Frame(s, &r)
		if st := fp.IssuesSection.Get(sa.Settings()); st.WriteBack || st.MaxResults != 50 {
			t.Errorf("defaults %+v", st)
		}
		f := sa.PageForm(SettingsPage)
		setIssues(f, func(s *fp.IssueSettings) { s.WriteBack = true })
		setIssues(f, func(s *fp.IssueSettings) { s.MaxResults = 20 })
	})
	b.Saved(t, h, func(st isettings.Settings) bool {
		v := fp.IssuesSection.Get(st)
		return v.WriteBack && v.MaxResults == 20
	})
	h.Do(func() { settingstest.Frame(s, &r) })
}
