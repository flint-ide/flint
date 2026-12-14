//go:build gio && !headless

package main

import (
	"context"
	"errors"

	"flint/internal/accounts"
	"flint/internal/extensions/host"
	"flint/internal/features/extensions"
	"flint/internal/settings"
	"flint/internal/vscodeimport"
	nativesettings "flint/nativeui/settings"
)

// The settings area (nativeui/settings): the Settings tab, applying the
// settings (theme, keymap) and publishing them for the other areas, on
// SettingsAPI, ImportAPI and AccountsAPI.

func init() {
	// First, so the settings (the theme above all) apply before the other
	// areas' first work.
	registerGioArea(gioArea{name: "settings", order: 1, install: func(env *gioAreaEnv) func() {
		api, ok := gioService[*SettingsAPI](env)
		if !ok {
			return nil
		}
		g := gioSettings{api: api, app: env.host.app}
		g.imp, _ = gioService[*ImportAPI](env)
		g.acc, _ = gioService[*AccountsAPI](env)
		g.alerts, _ = gioService[*AlertsAPI](env)
		g.ext, _ = gioService[*extensions.API](env)
		g.machines, _ = gioService[*MachinesAPI](env)
		g.completions, _ = gioService[*CompletionsAPI](env)
		g.lsp, _ = gioService[*LSPAPI](env)
		g.debug, _ = gioService[*DebugAPI](env)
		a := nativesettings.Install(env.shell, g)
		return a.Start
	}})
	gioEvent(eventSettingsChanged, func(v SettingsView) any { return nativesettings.FileChanged(gioSettingsView(v)) })
	gioEvent(eventSettingsProblem, func(v SettingsView) any { return nativesettings.FileProblem(gioSettingsView(v)) })
	gioEventNoData(eventAccountsChanged, nativesettings.AccountsChanged{})
	gioEventNoData(eventMenuSettings, nativesettings.OpenRequest{})
}

// gioSettingsView converts main's SettingsView.
func gioSettingsView(v SettingsView) nativesettings.View {
	out := nativesettings.View{Settings: v.Settings, Revision: v.Revision, Problem: v.Problem, Origin: v.Origin}
	for _, r := range v.Restart {
		out.Restart = append(out.Restart, nativesettings.Restart{Key: r.Key, When: r.When})
	}
	return out
}

// gioSettings is the area's Backend on the bound APIs. ImportAPI,
// AccountsAPI, AlertsAPI and the extensions module may be missing (nil).
type gioSettings struct {
	api    *SettingsAPI
	imp    *ImportAPI
	acc    *AccountsAPI
	alerts *AlertsAPI
	ext    *extensions.API
	app    *App
	// The pages of gio_settings_tools.go; each may be missing (nil).
	machines    *MachinesAPI
	completions *CompletionsAPI
	lsp         *LSPAPI
	debug       *DebugAPI
}

func (g gioSettings) Load() nativesettings.View { return gioSettingsView(g.api.Load()) }

func (g gioSettings) Save(next settings.Settings, base string) (nativesettings.View, error) {
	v, err := g.api.Save(next, base)
	return gioSettingsView(v), err
}

func (g gioSettings) FilePath() string { return g.api.FilePath() }

func (g gioSettings) CheckAgent(name string, a settings.AgentSettings) string {
	return g.api.CheckAgent(name, a)
}

// errGioModuleOff: the API is not among the window's services.
var errGioModuleOff = errors.New("not available in this window")

func (g gioSettings) Sources() ([]vscodeimport.Source, error) {
	if g.imp == nil {
		return nil, errGioModuleOff
	}
	return g.imp.Sources()
}

func (g gioSettings) Preview(id string) (vscodeimport.Plan, error) {
	if g.imp == nil {
		return vscodeimport.Plan{}, errGioModuleOff
	}
	return g.imp.Preview(id)
}

func (g gioSettings) Apply(planID string) (settings.Settings, error) {
	if g.imp == nil {
		return settings.Settings{}, errGioModuleOff
	}
	return g.imp.Apply(planID)
}

func (g gioSettings) Providers() []nativesettings.Provider {
	if g.acc == nil {
		return nil
	}
	var out []nativesettings.Provider
	for _, p := range g.acc.Providers() {
		out = append(out, nativesettings.Provider{ID: p.ID, Name: p.Name, Host: p.Host, Account: p.Account, EnvToken: p.EnvToken, SignIn: p.SignIn})
	}
	return out
}

func (g gioSettings) StartSignIn(provider string) (nativesettings.SignInCode, error) {
	if g.acc == nil {
		return nativesettings.SignInCode{}, errGioModuleOff
	}
	c, err := g.acc.StartSignIn(provider)
	return nativesettings.SignInCode{ID: c.ID, UserCode: c.UserCode, VerificationURI: c.VerificationURI, ExpiresIn: c.ExpiresIn}, err
}

func (g gioSettings) FinishSignIn(ctx context.Context, id string) (accounts.Account, error) {
	if g.acc == nil {
		return accounts.Account{}, errGioModuleOff
	}
	return g.acc.FinishSignIn(ctx, id)
}

func (g gioSettings) OpenSignInPage(id string) error {
	if g.acc == nil {
		return errGioModuleOff
	}
	return g.acc.OpenSignInPage(id)
}

func (g gioSettings) CancelSignIn(id string) {
	if g.acc != nil {
		g.acc.CancelSignIn(id)
	}
}

func (g gioSettings) SignOut(provider string) error {
	if g.acc == nil {
		return errGioModuleOff
	}
	return g.acc.SignOut(provider)
}

func (g gioSettings) OpenAuthorizedApps() error {
	if g.acc == nil {
		return errGioModuleOff
	}
	return g.acc.OpenAuthorizedApps()
}

func (g gioSettings) ImportGitHubCLI() (accounts.Account, error) {
	if g.acc == nil {
		return accounts.Account{}, errGioModuleOff
	}
	return g.acc.ImportGitHubCLI()
}

func (g gioSettings) Status() nativesettings.NotificationStatus {
	if g.alerts == nil {
		return nativesettings.NotificationStatus{State: notifyUnavailable}
	}
	s := g.alerts.Status()
	return nativesettings.NotificationStatus{State: s.State, Detail: s.Detail}
}

func (g gioSettings) Test() error {
	if g.alerts == nil {
		return errGioModuleOff
	}
	return g.alerts.Test()
}

// Themes are the enabled extensions' color themes, in list order, grouped
// by the extension's name (features/extensions/model.ts
// themeContributions).
func (g gioSettings) Themes() []nativesettings.Theme {
	if g.ext == nil {
		return nil
	}
	return themesOf(g.ext.List())
}

func themesOf(list []host.Info) []nativesettings.Theme {
	var out []nativesettings.Theme
	for _, info := range list {
		if !info.Enabled {
			continue
		}
		for _, t := range info.Themes {
			if t.ID == "" || t.Label == "" {
				continue
			}
			out = append(out, nativesettings.Theme{ID: t.ID, Label: t.Label, Group: info.Name, Custom: t.CustomTheme()})
		}
	}
	return out
}

func (g gioSettings) SystemDark() bool { return systemPrefersDark() }

func (g gioSettings) OpenURL(url string) error { return g.app.openURL(url) }

var _ nativesettings.Backend = gioSettings{}
