package workflows

import (
	"slices"
	"strings"
	"testing"

	"gioui.org/io/input"
	"gioui.org/io/key"

	fw "flint/internal/features/workflows"
	isettings "flint/internal/settings"
	"flint/nativeui/settings"
	"flint/nativeui/settings/settingstest"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

func TestScheduleProblems(t *testing.T) {
	ok := fw.Schedule{Name: "nightly", Workflow: "build", Folder: "/w", Task: " notes ", At: "02:30"}
	if p := ScheduleProblemsOf(ok, []string{"weekly"}); p.Any() {
		t.Errorf("%+v", p)
	}
	p := ScheduleProblemsOf(fw.Schedule{At: "24:00"}, nil)
	if p.Name != "Give the schedule a name." || p.Workflow != "Choose a workflow." || p.Folder != "Choose a folder." ||
		p.Task != "Say what should be done." || p.At != "Use a time like 02:30." || p.First() != p.Name {
		t.Errorf("%+v", p)
	}
	bad := ok
	bad.Name, bad.Task = "Nightly", strings.Repeat("é", MaxScheduleTaskBytes/2+1)
	if p := ScheduleProblemsOf(bad, nil); p.Name == "" || p.Task != "The text is too long (at most 8000 bytes)." {
		t.Errorf("%+v", p)
	}
	if p := ScheduleProblemsOf(ok, []string{"nightly"}); p.Name != "Another schedule has this name." || p.First() != p.Name {
		t.Errorf("%+v", p)
	}
}

// Edit…: the dialog starts with the schedule; a changed name saved with
// ↵ replaces it in place. Add with nothing filled in stays open.
func TestScheduleDialog(t *testing.T) {
	s, h := shelltest.New(t, false)
	s0 := fw.Section.With(isettings.Default(), func() fw.Settings {
		v := fw.Section.Get(isettings.Default())
		v.Schedules = []fw.Schedule{{Name: "nightly", Workflow: "build", Folder: "/w", Task: "Changelog", Agent: "codex", At: "02:30", Days: []string{"mon"}},
			{Name: "weekly", Workflow: "build", Folder: "/w", Task: "Deps", At: "03:00", Days: []string{}}}
		return v
	}())
	sa, b := settingstest.Install(t, s, h, s0)
	var a *Area
	var r input.Router
	h.Do(func() {
		s.SetWorkspace(shell.Workspace{Roots: []string{"/w"}})
		a = Install(s, &fake{})
		s.Bus.Publish(settings.OpenRequest{Page: SettingsPage})
	})
	var f *settings.Form
	h.Do(func() {
		settingstest.Frame(s, &r)
		f = sa.PageForm(SettingsPage)
		st := fw.Section.Get(f.Settings())
		a.OpenScheduleDialog(f, &st.Schedules[0])
		if a.Dialog() != "scheduleEdit" {
			t.Fatalf("dialog %q", a.Dialog())
		}
	})
	h.Do(func() {
		settingstest.Frame(s, &r)
		settingstest.Frame(s, &r) // the name has the focus
		r.Queue(key.EditEvent{Range: key.Range{Start: 7, End: 7}, Text: "-2"})
		settingstest.Frame(s, &r)
		r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
		settingstest.Frame(s, &r)
		settingstest.Frame(s, &r)
	})
	b.Saved(t, h, func(st isettings.Settings) bool {
		v := fw.Section.Get(st).Schedules
		return len(v) == 2 && v[1].Name == "weekly" &&
			v[0].Name == "nightly-2" && v[0].Workflow == "build" && v[0].Folder == "/w" && v[0].Task == "Changelog" && v[0].Agent == "codex" &&
			v[0].At == "02:30" && slices.Equal(v[0].Days, []string{"mon"})
	})
	h.Do(func() {
		if a.Dialog() != "" {
			t.Errorf("dialog %q after saving", a.Dialog())
		}
		a.OpenScheduleDialog(f, nil)
		settingstest.Frame(s, &r)
		settingstest.Frame(s, &r)
		r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
		settingstest.Frame(s, &r)
		settingstest.Frame(s, &r)
		if a.Dialog() != "scheduleEdit" {
			t.Errorf("an empty schedule closed the dialog")
		}
		SaveSchedule(f, "", fw.Schedule{Name: "third"})
	})
	b.Saved(t, h, func(st isettings.Settings) bool {
		v := fw.Section.Get(st).Schedules
		return len(v) == 3 && v[2].Name == "third"
	})
}
