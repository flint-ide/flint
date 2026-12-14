package workflows

import (
	"slices"
	"testing"

	"gioui.org/io/input"

	fw "flint/internal/features/workflows"
	isettings "flint/internal/settings"
	"flint/nativeui/settings"
	"flint/nativeui/settings/settingstest"
	"flint/nativeui/shell/shelltest"
)

func init() { isettings.Register(fw.Section) }

// Settings ▸ Workflows: listed at 125, opened by OpenRequest, reading and
// writing the "workflows" key; Remove asks first.
func TestWorkflowsSettingsPage(t *testing.T) {
	s, h := shelltest.New(t, false)
	s0 := fw.Section.With(isettings.Default(), func() fw.Settings {
		v := fw.Section.Get(isettings.Default())
		v.Schedules = []fw.Schedule{{Name: "nightly", Workflow: "build", Folder: "/w", At: "02:30", Days: []string{"mon"}},
			{Name: "weekly", Workflow: "build", Folder: "/w", At: "03:00"}}
		return v
	}())
	sa, b := settingstest.Install(t, s, h, s0)
	var a *Area
	var r input.Router
	h.Do(func() { a = Install(s, &fake{runs: sampleRuns()}) })
	h.Do(func() {
		got := sa.Pages()
		if i := slices.Index(got, SettingsPage); i < 0 || got[i-1] != "ci" {
			t.Errorf("Workflows not after CI (Projects is not installed): %v", got)
		}
		s.Bus.Publish(settings.OpenRequest{Page: SettingsPage})
	})
	h.Eventually(t, func() bool { return len(a.settingsAgents) == 2 && len(a.schedules) == 1 })
	h.Do(func() {
		settingstest.Frame(s, &r)
		settingstest.Frame(s, &r)
		f := sa.PageForm(SettingsPage)
		setWorkflows(f, func(v *fw.Settings) {
			v.MaxAttempts, v.FallbackAgent, v.Sandbox, v.SandboxNetwork = 5, "codex", "on", fw.NetworkLoopback
			v.SandboxWritable = []string{"~/.cache/go-build"}
			v.CodexReview = fw.CodexReviewAllow
		})
		a.removeSchedule(f, "nightly")
	})
	h.Eventually(t, func() bool { return s.Dialogs.Current() != nil })
	h.Do(func() {
		d := s.Dialogs.Current()
		if d.Title != "Remove the schedule nightly?" {
			t.Errorf("asked %q", d.Title)
		}
		s.Dialogs.Answer(d, 0)
	})
	b.Saved(t, h, func(st isettings.Settings) bool {
		v := fw.Section.Get(st)
		return v.MaxAttempts == 5 && v.FallbackAgent == "codex" && v.SandboxNetwork == fw.NetworkLoopback &&
			slices.Equal(v.SandboxWritable, []string{"~/.cache/go-build"}) && v.CodexReview == fw.CodexReviewAllow &&
			len(v.Schedules) == 1 && v.Schedules[0].Name == "weekly"
	})
	h.Do(func() { settingstest.Frame(s, &r) })
	for _, c := range []struct {
		lines []string
		want  string
	}{
		{[]string{"/a", "~/b"}, ""},
		{[]string{"rel"}, "rel is not an absolute folder, or one under ~/."},
		{[]string{"~/"}, "~/ is not an absolute folder, or one under ~/."},
		{[]string{"/a", "/a"}, "/a is listed twice."},
		{[]string{"/1", "/2", "/3", "/4", "/5", "/6", "/7", "/8", "/9", "/10", "/11"}, "At most 10 folders."},
	} {
		if got := WritableProblem(c.lines); got != c.want {
			t.Errorf("%v: %q, want %q", c.lines, got, c.want)
		}
	}
}
