// Package settingstest is a settings Backend for the tests of areas that
// add Settings pages (settings.AddPage): it keeps the settings in memory,
// records every save and answers the rest as an empty window would.
package settingstest

import (
	"context"
	"errors"
	"image"
	"sync"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"flint/internal/accounts"
	"flint/internal/lsp"
	iremote "flint/internal/remote"
	isettings "flint/internal/settings"
	"flint/internal/vscodeimport"
	"flint/nativeui/settings"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

var errNo = errors.New("not in this test")

// Backend is the fake.
type Backend struct {
	mu    sync.Mutex
	cur   isettings.Settings
	saves []isettings.Settings
	rev   int
}

// New starts with s as the settings on disk.
func New(s isettings.Settings) *Backend { return &Backend{cur: s} }

// Install installs the settings area on s with a Backend holding s0 and
// waits until it loaded them.
func Install(t testing.TB, s *shell.Shell, h *shelltest.Host, s0 isettings.Settings) (*settings.Area, *Backend) {
	t.Helper()
	b := New(s0)
	var a *settings.Area
	h.Do(func() { a = settings.Install(s, b); a.Start() })
	h.Eventually(t, func() bool { return a.Loaded() })
	return a, b
}

// Saved waits until a save passes ok.
func (b *Backend) Saved(t testing.TB, h *shelltest.Host, ok func(isettings.Settings) bool) {
	t.Helper()
	h.Eventually(t, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return len(b.saves) > 0 && ok(b.saves[len(b.saves)-1])
	})
}

// Frame lays the window out once, through a real input router.
func Frame(s *shell.Shell, r *input.Router) {
	var ops op.Ops
	gtx := layout.Context{Ops: &ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1200, 800)), Now: time.Now()}
	s.Layout(gtx)
	r.Frame(&ops)
}

func (b *Backend) Load() settings.View {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.rev == 0 {
		b.rev = 1
	}
	return settings.View{Settings: b.cur.Clone(), Revision: "r"}
}

func (b *Backend) Save(next isettings.Settings, base string) (settings.View, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cur = next.Clone()
	b.saves = append(b.saves, next.Clone())
	b.rev++
	return settings.View{Settings: next, Revision: "r", Origin: "ui"}, nil
}

func (b *Backend) FilePath() string                                  { return "/settings.json" }
func (b *Backend) CheckAgent(string, isettings.AgentSettings) string { return "" }
func (b *Backend) Sources() ([]vscodeimport.Source, error)           { return nil, nil }
func (b *Backend) Preview(string) (vscodeimport.Plan, error)         { return vscodeimport.Plan{}, errNo }
func (b *Backend) Apply(string) (isettings.Settings, error)          { return isettings.Settings{}, errNo }
func (b *Backend) Providers() []settings.Provider                    { return nil }
func (b *Backend) StartSignIn(string) (settings.SignInCode, error) {
	return settings.SignInCode{}, errNo
}
func (b *Backend) FinishSignIn(context.Context, string) (accounts.Account, error) {
	return accounts.Account{}, errNo
}
func (b *Backend) OpenSignInPage(string) error                 { return errNo }
func (b *Backend) CancelSignIn(string)                         {}
func (b *Backend) SignOut(string) error                        { return errNo }
func (b *Backend) OpenAuthorizedApps() error                   { return errNo }
func (b *Backend) ImportGitHubCLI() (accounts.Account, error)  { return accounts.Account{}, errNo }
func (b *Backend) Status() settings.NotificationStatus         { return settings.NotificationStatus{} }
func (b *Backend) Test() error                                 { return errNo }
func (b *Backend) MachineStatus() []iremote.MachineStatus      { return nil }
func (b *Backend) MachineIssues() []isettings.MachineIssue     { return nil }
func (b *Backend) CheckMachineList([]isettings.Machine) string { return "" }
func (b *Backend) CheckMachine(string) (iremote.CheckResult, error) {
	return iremote.CheckResult{}, errNo
}
func (b *Backend) InstallSteps() iremote.InstallInstructions { return iremote.InstallInstructions{} }
func (b *Backend) HasAPIKey() (bool, error)                  { return false, nil }
func (b *Backend) SetAPIKey(string) error                    { return errNo }
func (b *Backend) Languages() []lsp.LanguageInfo             { return nil }
func (b *Backend) CheckLanguageServer(string, isettings.LanguageServerSettings) string {
	return ""
}
func (b *Backend) CheckCustomLanguageServers(l []isettings.CustomLanguageServer) []isettings.CustomLanguageCheck {
	return make([]isettings.CustomLanguageCheck, len(l))
}
func (b *Backend) DebugTools(string) settings.DebugTools { return settings.DebugTools{} }
func (b *Backend) UnconfinedView() settings.Unconfined   { return settings.Unconfined{} }
func (b *Backend) AllowUnconfined(string, bool) error    { return errNo }
func (b *Backend) Themes() []settings.Theme              { return nil }
func (b *Backend) SystemDark() bool                      { return true }
func (b *Backend) OpenURL(string) error                  { return nil }

var _ settings.Backend = (*Backend)(nil)
