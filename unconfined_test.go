package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"context"
	as "flint/internal/agentsession"
	"flint/internal/extensions/sandbox"
	"flint/internal/feature"
	"flint/internal/settings"
	"flint/internal/unconfined"
	"runtime"
)

type askLog struct {
	answers []bool
	asked   []string
}

func (l *askLog) ask(title, message, ok string) bool {
	l.asked = append(l.asked, title+"\n"+message+"\n"+ok)
	if len(l.answers) == 0 {
		return false
	}
	a := l.answers[0]
	l.answers = l.answers[1:]
	return a
}

func unconfinedApp(t *testing.T, content string, answers ...bool) (*App, *askLog) {
	t.Helper()
	t.Cleanup(func() { sandbox.SetUnconfinedPolicy(nil) })
	a, _ := reloadFixture(t, content)
	l := &askLog{answers: answers}
	a.ask = l.ask
	return a, l
}

func settingOn(a *App, kind string) bool {
	return a.currentSettings().Windows.AllowUnconfined.Kind(kind)
}

func TestAllowUnconfinedAsksOnceAndRecords(t *testing.T) {
	a, l := unconfinedApp(t, "", false, true, true)
	s := &SettingsAPI{app: a}
	record := filepath.Join(a.configDir, unconfined.FileName)

	// "No" changes neither file.
	if err := s.AllowUnconfined("agents", true); err != nil {
		t.Fatal(err)
	}
	if settingOn(a, "agents") || len(unconfined.Confirmed(a.configDir)) != 0 {
		t.Fatal("a refused dialog changed something")
	}
	if len(l.asked) != 1 || !strings.Contains(l.asked[0], "all your rights") || !strings.HasSuffix(l.asked[0], "Run without a sandbox") {
		t.Fatalf("dialog = %q", l.asked)
	}

	// "Yes" writes the setting and the record.
	if err := s.AllowUnconfined("agents", true); err != nil {
		t.Fatal(err)
	}
	if !settingOn(a, "agents") || !unconfined.Confirmed(a.configDir)[sandbox.KindAgents] {
		t.Fatal("yes did not turn it on")
	}
	if len(l.asked) != 2 {
		t.Fatalf("asked %d times", len(l.asked))
	}
	// Other kinds stay off.
	if settingOn(a, "scriptSteps") || settingOn(a, "extensions") {
		t.Error("another kind turned on")
	}

	// A second call while on does not ask.
	if err := s.AllowUnconfined("agents", true); err != nil || len(l.asked) != 2 {
		t.Fatalf("second call asked: %v %d", err, len(l.asked))
	}

	// Off writes false, removes the record, asks nothing.
	if err := s.AllowUnconfined("agents", false); err != nil {
		t.Fatal(err)
	}
	if settingOn(a, "agents") || len(l.asked) != 2 {
		t.Fatal("turning off asked or kept the setting")
	}
	if _, err := os.Stat(record); !os.IsNotExist(err) {
		t.Errorf("record remains: %v", err)
	}

	// On again asks again.
	if err := s.AllowUnconfined("agents", true); err != nil || len(l.asked) != 3 || !settingOn(a, "agents") {
		t.Fatalf("on again: %v, asked %d", err, len(l.asked))
	}
}

func TestAllowUnconfinedRefusesUnknownKind(t *testing.T) {
	a, l := unconfinedApp(t, "")
	if err := (&SettingsAPI{app: a}).AllowUnconfined("everything", true); err == nil {
		t.Error("an unknown kind was accepted")
	}
	if len(l.asked) != 0 {
		t.Error("asked about an unknown kind")
	}
}

func TestSettingsFileAloneDoesNotAllow(t *testing.T) {
	a, _ := unconfinedApp(t, `{"windows":{"allowUnconfined":{"agents":true}}}`)
	v := a.unconfinedView()
	var agents UnconfinedKindView
	for _, k := range v.Kinds {
		if k.Kind == "agents" {
			agents = k
		}
	}
	if !agents.On || agents.Confirmed {
		t.Errorf("view = %+v: want on in settings.json, not confirmed", agents)
	}
	if unconfined.Load(a.configDir, a.currentSettings()).Has(sandbox.KindAgents) {
		t.Error("an unconfirmed setting allows")
	}
}

func TestSaveCannotConfirm(t *testing.T) {
	a, l := unconfinedApp(t, "")
	s := &SettingsAPI{app: a}
	draft := a.currentSettings()
	draft.Windows.AllowUnconfined.Agents = true
	view := s.Load()
	if _, err := s.Save(draft, view.Revision); err != nil {
		t.Fatal(err)
	}
	if unconfined.Load(a.configDir, a.currentSettings()).Has(sandbox.KindAgents) || len(unconfined.Confirmed(a.configDir)) != 0 {
		t.Error("Save confirmed")
	}
	if settingOn(a, "agents") {
		t.Error("Save carried the draft's windows switch")
	}
	if len(l.asked) != 0 {
		t.Error("Save asked")
	}
}

func TestSettingsReloadWithTheKeyOffRevokes(t *testing.T) {
	a, _ := unconfinedApp(t, "", true)
	s := &SettingsAPI{app: a}
	if err := s.AllowUnconfined("agents", true); err != nil {
		t.Fatal(err)
	}
	// Turned off in the file.
	if err := os.WriteFile(settings.Path(a.configDir), []byte(`{"windows":{"allowUnconfined":{"agents":false}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a.reloadSettings()
	if unconfined.Confirmed(a.configDir)[sandbox.KindAgents] {
		t.Error("the confirmation survived the switch being turned off")
	}
}

func TestOverridden(t *testing.T) {
	on := func(f func(*settings.Settings)) settings.Settings {
		s := settings.Default()
		f(&s)
		return s
	}
	for _, tc := range []struct {
		name string
		kind sandbox.Kind
		s    settings.Settings
		want []string
	}{
		{"defaults: nothing asked", sandbox.KindAgents, settings.Default(), nil},
		{"agentTasks.sandbox on", sandbox.KindAgents, on(func(s *settings.Settings) { s.AgentTasks.Sandbox = settings.SandboxOn }), []string{"agentTasks.sandbox is “on”"}},
		{"agentTasks.sandbox auto", sandbox.KindAgents, on(func(s *settings.Settings) { s.AgentTasks.Sandbox = settings.SandboxAuto }), nil},
		{"agentTasks.sandbox off", sandbox.KindAgents, on(func(s *settings.Settings) { s.AgentTasks.Sandbox = settings.SandboxOff }), nil},
		{"agentTasks.sandbox unknown", sandbox.KindAgents, on(func(s *settings.Settings) { s.AgentTasks.Sandbox = "future" }), []string{"agentTasks.sandbox is “on”"}},
		{"workspace chats", sandbox.KindAgents, on(func(s *settings.Settings) { s.AgentTasks.SandboxWorkspaceChats = settings.SandboxOn }), []string{"agentTasks.sandboxWorkspaceChats is “on”"}},
		{"allowlist", sandbox.KindAgents, on(func(s *settings.Settings) { s.AgentTasks.SandboxNetwork = settings.NetworkAllowlist }), []string{"agentTasks.sandboxNetwork is “allowlist”"}},
		{"extensions default", sandbox.KindExtensions, settings.Default(), nil},
		{"unknown kind", sandbox.Kind("x"), settings.Default(), nil},
	} {
		if got := overridden(tc.kind, tc.s); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
	if got := overridden(sandbox.KindScriptSteps, settings.Default()); len(got) == 0 || got[0] != "workflows.sandbox is “on”" {
		t.Errorf("script steps default (sandbox on): %v", got)
	}
}

func TestWorkspaceChatsConfinedByTheSystem(t *testing.T) {
	on := settings.AgentTasks{SandboxWorkspaceChats: settings.SandboxOn}
	for goos, want := range map[string]bool{"linux": true, "darwin": true, "windows": false} {
		if got := workspaceChatsConfined(goos, on); got != want {
			t.Errorf("%s: %v", goos, got)
		}
		if workspaceChatsConfined(goos, settings.AgentTasks{}) {
			t.Errorf("%s: confined while off", goos)
		}
	}
}

func TestSandboxModeOnWindows(t *testing.T) {
	for _, v := range []string{settings.SandboxOn, settings.SandboxOff, settings.SandboxAuto, settings.SandboxDefault, "future"} {
		on, why := sandboxMode(v, settings.SandboxAuto, "windows", sandbox.Support{Available: true, SocketFilter: true})
		if on || why != "Flint has no sandbox for Windows" {
			t.Errorf("windows %q: (%v, %q)", v, on, why)
		}
	}
	// Unchanged elsewhere.
	if on, _ := sandboxMode(settings.SandboxOn, "", "linux", sandbox.Support{}); !on {
		t.Error("linux “on” no longer confines")
	}
	if on, _ := sandboxMode(settings.SandboxOn, "", "darwin", sandbox.Support{}); !on {
		t.Error("darwin “on” no longer confines")
	}
}

func TestConfinedMarksAnUnconfinedChat(t *testing.T) {
	a, _ := unconfinedApp(t, "")
	if _, err := a.updateSettings(func(s settings.Settings) settings.Settings {
		s.AgentTasks.Sandbox = settings.SandboxOn
		s.AgentTasks.SandboxNetwork = settings.NetworkAllowlist
		return s
	}); err != nil {
		t.Fatal(err)
	}
	old := agentsUnconfined
	t.Cleanup(func() { agentsUnconfined = old })

	var info as.SessionInfo
	a.confined(&info, nil) // as on Linux and macOS: never marked
	if info.Unconfined != "" || info.UnconfinedNotes != nil {
		t.Errorf("a chat on %s is marked: %+v", runtime.GOOS, info)
	}
	agentsUnconfined = func() bool { return true }
	a.confined(&info, nil)
	if info.Unconfined != "Windows: no sandbox" || !slices.Equal(info.UnconfinedNotes, []string{"agentTasks.sandbox is “on”", "agentTasks.sandboxNetwork is “allowlist”"}) {
		t.Errorf("info = %+v", info)
	}
}

// A script step that asked for the sandbox and runs without one (Windows,
// allowed) is checked again when it starts, and its log says so first.
func TestRunConfigurationUnconfinedStep(t *testing.T) {
	requirePTY(t)
	f := newStepFixture(t)
	writeRunJSON(t, f.repo, "echo hi")
	old := scriptUnconfined
	t.Cleanup(func() { scriptUnconfined = old })

	scriptUnconfined = func() (bool, error) { return false, &sandbox.NotAllowedError{Kind: sandbox.KindScriptSteps} }
	_, err := f.h.RunConfiguration(context.Background(), f.task.ID, "test", feature.RunOptions{Unconfined: true})
	if err == nil || !strings.Contains(err.Error(), "Settings ▸ Windows") {
		t.Fatalf("refused step: %v", err)
	}

	scriptUnconfined = func() (bool, error) { return false, nil } // not allowed, no error: still not run
	if _, err := f.h.RunConfiguration(context.Background(), f.task.ID, "test", feature.RunOptions{Unconfined: true}); err == nil {
		t.Fatal("a step ran unconfined where the system does not allow it")
	}

	scriptUnconfined = func() (bool, error) { return true, nil }
	res, err := f.h.RunConfiguration(context.Background(), f.task.ID, "test", feature.RunOptions{Unconfined: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(res.Log, unconfinedStepNote+"\n") {
		t.Errorf("log does not start with the warning:\n%s", res.Log)
	}
	// Without the option the log has no such line.
	res, err = f.h.RunConfiguration(context.Background(), f.task.ID, "test", feature.RunOptions{})
	if err != nil || strings.Contains(res.Log, "Not sandboxed") {
		t.Errorf("a normal step's log: %v\n%s", err, res.Log)
	}
}

// Each warning says that what it allows can change Flint's settings and turn
// on the other switches.
func TestUnconfinedWarningsSayTheOtherSwitches(t *testing.T) {
	for _, k := range sandbox.Kinds {
		w := unconfinedWarning(k)
		if !strings.Contains(w, "change Flint's settings") || !strings.Contains(w, "turn on the other switches") || !strings.Contains(w, "all your rights") {
			t.Errorf("%s: %q", k, w)
		}
	}
}

// A stale draft (taken while a switch was on) cannot turn it back on, or
// off, through an unrelated save: Save keeps the windows section on disk.
func TestSaveKeepsTheWindowsSwitches(t *testing.T) {
	a, _ := unconfinedApp(t, "", true, true)
	s := &SettingsAPI{app: a}
	if err := s.AllowUnconfined("agents", true); err != nil {
		t.Fatal(err)
	}
	stale := a.currentSettings() // agents on
	if err := s.AllowUnconfined("agents", false); err != nil {
		t.Fatal(err)
	}
	stale.Theme = "light"
	if _, err := s.Save(stale, s.Load().Revision); err != nil {
		t.Fatal(err)
	}
	if settingOn(a, "agents") || a.currentSettings().Theme != "light" {
		t.Errorf("after the save: agents=%v theme=%q", settingOn(a, "agents"), a.currentSettings().Theme)
	}

	// And the other way: on stays on through a draft with it off.
	if err := s.AllowUnconfined("scriptSteps", true); err != nil {
		t.Fatal(err)
	}
	draft := a.currentSettings()
	draft.Windows.AllowUnconfined.ScriptSteps = false
	if _, err := s.Save(draft, s.Load().Revision); err != nil {
		t.Fatal(err)
	}
	if !settingOn(a, "scriptSteps") || !unconfined.Confirmed(a.configDir)[sandbox.KindScriptSteps] {
		t.Error("a draft turned a switch off")
	}
}

// A confirmation that cannot be forgotten is reported (turning off, and on
// the page after any apply), never ignored.
func TestRevokeFailureIsSurfaced(t *testing.T) {
	a, _ := unconfinedApp(t, "", true)
	s := &SettingsAPI{app: a}
	if err := s.AllowUnconfined("agents", true); err != nil {
		t.Fatal(err)
	}
	held := errors.New("being used by another process")
	orig := revokeUnconfined
	t.Cleanup(func() { revokeUnconfined = orig })
	revokeUnconfined = func(string, sandbox.Kind) error { return held }

	if err := s.AllowUnconfined("agents", false); !errors.Is(err, held) {
		t.Errorf("turning off: err = %v", err)
	}
	if v := a.unconfinedView(); !strings.Contains(v.Error, "could not be forgotten") || !strings.Contains(v.Error, held.Error()) {
		t.Errorf("view error = %q", v.Error)
	}
	if unconfined.Load(a.configDir, a.currentSettings()).Has(sandbox.KindAgents) {
		t.Error("the switch still allows")
	}

	// Once forgetting works, the next apply clears the message.
	revokeUnconfined = orig
	a.applyUnconfined(a.currentSettings())
	if v := a.unconfinedView(); v.Error != "" || unconfined.Confirmed(a.configDir)[sandbox.KindAgents] {
		t.Errorf("after a working apply: %q, %v", v.Error, unconfined.Confirmed(a.configDir))
	}
}
