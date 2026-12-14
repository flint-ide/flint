//go:build gio && !headless

package main

import (
	"reflect"
	"testing"

	"flint/internal/extensions/host"
	"flint/internal/extensions/manifest"
	"flint/internal/settings"
	nativesettings "flint/nativeui/settings"
)

func init() {
	s := settings.Default()
	s.Theme = settings.ThemeLight
	problem := &settings.Problem{Key: "editor.fontSize", Message: "out of range"}
	view := SettingsView{Settings: s, Revision: "r2", Restart: []SettingsRestart{{Key: "sessions.background", When: "after restart"}}, Origin: "file"}
	want := nativesettings.View{Settings: s, Revision: "r2", Restart: []nativesettings.Restart{{Key: "sessions.background", When: "after restart"}}, Origin: "file"}
	gioEventCases = append(gioEventCases,
		gioEventCase{eventSettingsChanged, []any{view}, nativesettings.FileChanged(want)},
		gioEventCase{eventSettingsChanged, []any{&view}, nativesettings.FileChanged(want)},
		gioEventCase{eventSettingsProblem, []any{SettingsView{Settings: s, Revision: "r1", Problem: problem, Restart: []SettingsRestart{}}},
			nativesettings.FileProblem(nativesettings.View{Settings: s, Revision: "r1", Problem: problem})},
		gioEventCase{eventAccountsChanged, nil, nativesettings.AccountsChanged{}},
		gioEventCase{eventMenuSettings, nil, nativesettings.OpenRequest{}},
	)
	gioWantAreas = append(gioWantAreas, "settings")
}

// The adapter converts main's types and copes with the modules that are
// off.
func TestGioSettingsBackendWithoutOptionalAPIs(t *testing.T) {
	g := gioSettings{}
	if _, err := g.Sources(); err == nil {
		t.Error("Sources without ImportAPI: no error")
	}
	if _, err := g.Preview("code"); err == nil {
		t.Error("Preview without ImportAPI: no error")
	}
	if _, err := g.Apply("p1"); err == nil {
		t.Error("Apply without ImportAPI: no error")
	}
	if g.Providers() != nil {
		t.Error("Providers without AccountsAPI")
	}
	if _, err := g.StartSignIn("github"); err == nil {
		t.Error("StartSignIn without AccountsAPI: no error")
	}
	g.CancelSignIn("x") // no panic
	if st := g.Status(); st.State != notifyUnavailable {
		t.Errorf("Status without AlertsAPI = %+v", st)
	}
	if g.Themes() != nil {
		t.Error("Themes without the extensions module")
	}
}

func TestGioSettingsViewConversion(t *testing.T) {
	got := gioSettingsView(SettingsView{Revision: "r", Restart: []SettingsRestart{{Key: "k", When: "w"}}, Origin: "ui"})
	want := nativesettings.View{Revision: "r", Restart: []nativesettings.Restart{{Key: "k", When: "w"}}, Origin: "ui"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

// Only enabled extensions offer their themes; each becomes a custom theme.
func TestGioSettingsThemeMapping(t *testing.T) {
	th := manifest.Theme{ID: "acme.nord.dark", Label: "Nord", Base: "dark", Colors: map[string]string{"--bg": "#2e3440"}}
	info := host.Info{Name: "Nord", Enabled: true, Themes: []manifest.Theme{th}}
	got := themesOf([]host.Info{info, {Name: "Off", Themes: []manifest.Theme{th}}})
	if len(got) != 1 || got[0].ID != "acme.nord.dark" || got[0].Group != "Nord" || got[0].Custom.Source != "acme.nord.dark" || got[0].Custom.Colors["--bg"] != "#2e3440" {
		t.Fatalf("themes %+v", got)
	}
}
