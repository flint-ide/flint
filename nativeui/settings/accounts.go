package settings

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"flint/internal/accounts"
	isettings "flint/internal/settings"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// Settings ▸ Accounts (AccountsSection.tsx, accounts/SignInWithGitHub.tsx,
// store/accounts.ts): the GitHub account Flint uses and how it signs in.
// Signing in is GitHub's device flow: Go asks for a code, the user enters
// it on GitHub's page, Go waits for the token and keeps it in the keyring.

const (
	githubProvider = "github"
	oauthAppsDocs  = "https://docs.github.com/apps/oauth-apps/building-oauth-apps/creating-an-oauth-app"
)

// accountsState is store/accounts.ts' state.
type accountsState struct {
	providers []Provider
	loaded    bool
	signIn    *signIn
	err       string
	busy      bool
	loadSeq   int
}

// signIn is a sign-in in progress (one at a time).
type signIn struct {
	provider string
	// code is nil while asking for one (phase "starting").
	code    *SignInCode
	started time.Time
	cancel  context.CancelFunc
}

func keyringName() string {
	if isMac {
		return "Keychain"
	}
	return "system keyring"
}

// provider is the GitHub provider's info, nil before it is loaded.
func (a *Area) provider() *Provider {
	for i := range a.acc.providers {
		if a.acc.providers[i].ID == githubProvider {
			return &a.acc.providers[i]
		}
	}
	return nil
}

func (a *Area) loadAccounts() {
	a.acc.loadSeq++
	seq := a.acc.loadSeq
	shell.Go(a.s, func() ([]Provider, error) { return a.b.Providers(), nil }, func(p []Provider, _ error) {
		if seq == a.acc.loadSeq {
			a.acc.providers, a.acc.loaded = p, true
		}
	})
}

// startSignIn asks for a device code, then waits (in Go) until it was
// entered on GitHub's page.
func (a *Area) startSignIn() {
	a.cancelSignIn()
	ctx, cancel := context.WithCancel(context.Background())
	st := &signIn{provider: githubProvider, cancel: cancel}
	a.acc.signIn, a.acc.err = st, ""
	shell.Go(a.s, func() (SignInCode, error) { return a.b.StartSignIn(githubProvider) }, func(code SignInCode, err error) {
		if a.acc.signIn != st {
			return
		}
		if err != nil {
			a.acc.signIn, a.acc.err = nil, err.Error()
			return
		}
		st.code, st.started = &code, time.Now()
		shell.Go(a.s, func() (accounts.Account, error) { return a.b.FinishSignIn(ctx, code.ID) }, func(acc accounts.Account, err error) {
			defer a.loadAccounts()
			if a.acc.signIn != st {
				return
			}
			a.acc.signIn = nil
			if err != nil {
				a.acc.err = err.Error()
				return
			}
			a.s.Toast("Signed in to "+acc.Host+" as "+acc.Login, shell.ToastInfo)
		})
	})
}

// openSignInPage copies the code and opens GitHub's page.
func (a *Area) openSignInPage() {
	st := a.acc.signIn
	if st == nil || st.code == nil {
		return
	}
	a.s.CopyText(st.code.UserCode)
	id := st.code.ID
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.OpenSignInPage(id) }, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		}
	})
}

func (a *Area) cancelSignIn() {
	st := a.acc.signIn
	if st == nil {
		return
	}
	a.acc.signIn = nil
	st.cancel()
	if st.code != nil {
		id := st.code.ID
		go a.b.CancelSignIn(id)
	}
}

func (a *Area) signOut() {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.SignOut(githubProvider) }, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		} else {
			a.s.Toast("Signed out: the token was deleted from the system keyring", shell.ToastInfo)
		}
		a.loadAccounts()
	})
}

// importGitHubCLI stores the GitHub CLI's token (Go asks first).
func (a *Area) importGitHubCLI() {
	a.acc.busy, a.acc.err = true, ""
	shell.Go(a.s, a.b.ImportGitHubCLI, func(acc accounts.Account, err error) {
		a.acc.busy = false
		if err != nil {
			if !strings.Contains(err.Error(), "cancelled") {
				a.acc.err = err.Error()
			}
		} else {
			a.s.Toast("Using the GitHub CLI's token: signed in to "+acc.Host+" as "+acc.Login, shell.ToastInfo)
		}
		a.loadAccounts()
	})
}

func (a *Area) openAuthorizedApps() {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.OpenAuthorizedApps() }, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		}
	})
}

func (a *Area) openURL(url string) {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.OpenURL(url) }, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		}
	})
}

// ---- validity (lib/githubSettings.ts) ----

var (
	hostLabel = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
	portRE    = regexp.MustCompile(`^[1-9]\d{0,4}$`)
	clientID  = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

func validGitHubHost(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	name := host
	if i := strings.LastIndex(host, ":"); i >= 0 {
		port := host[i+1:]
		n, _ := strconv.Atoi(port)
		if !portRE.MatchString(port) || n > 65535 {
			return false
		}
		name = host[:i]
	}
	for _, l := range strings.Split(name, ".") {
		if !hostLabel.MatchString(l) {
			return false
		}
	}
	return true
}

func validClientID(id string) bool { return id == "" || (len(id) <= 100 && clientID.MatchString(id)) }

// ---- the page ----

func (v *view) accountsPage() []layout.Widget {
	a := v.a
	g := a.cur.GitHub
	set := func(f func(g *isettings.GitHub)) {
		a.update(func(s *isettings.Settings) { f(&s.GitHub) })
		a.loadAccounts() // the host and client id decide whether Sign in can start
	}
	def := isettings.Default().GitHub
	isDefault := g.Host == def.Host && g.ClientID == "" && strings.Join(g.Scopes, ",") == strings.Join(def.Scopes, ",") && g.MaxRetryWaitSeconds == def.MaxRetryWaitSeconds
	out := []layout.Widget{
		v.h2("Accounts"),
		v.note("Pull requests, reviews and CI talk to GitHub's API with the token of the account signed in here. Flint keeps the token in the " + keyringName() + ", sends it only to the API of the host below, and never shows it."),
	}
	if p := a.provider(); p != nil {
		out = append(out, v.accountCard(*p))
	}
	savedScopes := strings.Join(g.Scopes, ", ")
	out = append(out,
		v.h3("GitHub"),
		v.row("Host", "github.com, or your GitHub Enterprise Server (ghe.example.com). Each host has its own account.",
			v.text("github.host", g.Host, "", func(s string) string {
				if !validGitHubHost(strings.ToLower(strings.TrimSpace(s))) {
					return "A host name such as github.com or ghe.example.com"
				}
				return ""
			}, func(s string) {
				h := strings.ToLower(strings.TrimSpace(s))
				set(func(g *isettings.GitHub) { g.Host = h })
			})),
		v.row("OAuth App client ID", "The app Sign in with GitHub uses. Empty: sign in with the GitHub CLI's token instead.",
			v.text("github.client", g.ClientID, "", func(s string) string {
				if !validClientID(strings.TrimSpace(s)) {
					return "Letters, digits, . _ and - only"
				}
				return ""
			}, func(s string) { id := strings.TrimSpace(s); set(func(g *isettings.GitHub) { g.ClientID = id }) })),
		v.row("Scopes", "Asked for when signing in: repo (pull requests, reviews, checks, re-runs), read:org (organization repositories), workflow.",
			v.text("github.scopes", savedScopes, "", func(s string) string {
				if _, invalid := parseScopes(s); len(invalid) > 0 {
					return "Not a scope: " + strings.Join(invalid, ", ")
				}
				return ""
			}, func(s string) {
				scopes, _ := parseScopes(s)
				if strings.Join(scopes, ", ") != savedScopes {
					set(func(g *isettings.GitHub) { g.Scopes = scopes })
				}
			})),
		v.row("Wait for GitHub's retry-after up to", "When GitHub asks Flint to slow down, a read waits this long and tries once more; longer waits are reported. 0 never waits.",
			v.number("github.wait", float64(g.MaxRetryWaitSeconds), 0, isettings.MaxGitHubRetryWait, 1, "s", false,
				func(n float64) { set(func(g *isettings.GitHub) { g.MaxRetryWaitSeconds = int(n + 0.5) }) })),
		v.actions(v.button("github.reset", "Reset to Defaults", controls.Plain, isDefault, func() {
			set(func(g *isettings.GitHub) { *g = isettings.Default().GitHub })
		})),
		v.h3("Registering an OAuth App"),
		v.note("Sign in with GitHub uses GitHub's device flow, which needs an OAuth App but no secret and no server. On GitHub (or your Enterprise server) open Settings ▸ Developer settings ▸ OAuth Apps ▸ New OAuth App, give it any homepage and callback URL (the device flow doesn't use them), create it, tick Enable Device Flow, and paste its client ID above. An organization that restricts OAuth Apps must approve it."),
		func(gtx C) D {
			return v.button("github.guide", "GitHub's guide", controls.Link, false, func() { a.openURL(oauthAppsDocs) })(gtx)
		},
	)
	return out
}

// accountCard is GitHubAccount: the signed-in account, or Sign in.
func (v *view) accountCard(p Provider) layout.Widget {
	a := v.a
	return func(gtx C) D {
		return shell.Card(gtx, v.c("--bg-raised"), v.c("--border"), func(gtx C) D {
			return layout.UniformInset(12).Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				acc := p.Account
				if acc == nil {
					intro := "Not signed in to " + p.Host + "."
					if p.EnvToken != "" {
						intro = "Using the token in " + p.EnvToken + " from Flint's environment for " + p.Host + " (read as it is, never stored). Signing in replaces it."
					}
					return vbox(gtx, v.muted(intro), func(gtx C) D { return layout.Inset{Top: 4}.Layout(gtx, v.signInWidget("")) })
				}
				source := "signed in with GitHub"
				if acc.Source == "cli" {
					source = "the GitHub CLI's token"
				}
				scopes := "none reported (a fine-grained or app token)"
				if len(acc.Scopes) > 0 {
					scopes = strings.Join(acc.Scopes, ", ")
				}
				return vbox(gtx,
					func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx C) D {
								lines := []layout.Widget{func(gtx C) D { return v.k.Text(gtx, acc.Login, controls.TextStyle{Size: 13, Weight: 700}) }}
								if acc.Name != "" {
									lines = append(lines, v.muted(acc.Name))
								}
								lines = append(lines, v.muted(acc.Host+" · "+source))
								return vbox(gtx, lines...)
							}),
							layout.Rigid(v.button("account.signOut", "Sign Out", controls.Plain, false, a.signOut)),
						)
					},
					v.muted("Scopes: "+scopes),
					v.muted("Sign Out deletes the token from the "+keyringName()+". Revoking it at GitHub needs the OAuth App's secret, which Flint doesn't have: do it on GitHub's authorized apps page."),
					v.button("account.authorized", "GitHub's authorized apps page", controls.Link, false, a.openAuthorizedApps),
				)
			})
		})
	}
}

// signInWidget is SignInWithGitHub: the device flow's code and GitHub's
// page, or the GitHub CLI's token.
func (v *view) signInWidget(intro string) layout.Widget {
	a := v.a
	return func(gtx C) D {
		p := a.provider()
		st := a.acc.signIn
		if st != nil && st.code != nil {
			return v.enterCode(gtx, p, st)
		}
		unavailable := ""
		if p != nil {
			unavailable = p.SignIn
		}
		starting := st != nil
		label := "Sign in with GitHub"
		if starting {
			label = "Asking GitHub…"
		}
		var ws []layout.Widget
		if intro != "" {
			ws = append(ws, v.muted(intro))
		}
		ws = append(ws, func(gtx C) D {
			return v.hbox(gtx,
				func(gtx C) D {
					d := v.button("signin.start", label, controls.Primary, unavailable != "" || starting, a.startSignIn)(gtx)
					if b := get[controls.Button](v, "signin.start"); b.Hovered() && unavailable != "" {
						a.s.Tooltip(unavailable)
					}
					return d
				},
				func(gtx C) D {
					d := v.button("signin.cli", "Use the GitHub CLI's Token", controls.Plain, a.acc.busy, a.importGitHubCLI)(gtx)
					if b := get[controls.Button](v, "signin.cli"); b.Hovered() {
						a.s.Tooltip("Runs `gh auth token` once (after you confirm) and keeps the token in the system keyring")
					}
					return d
				})
		})
		if unavailable != "" {
			ws = append(ws, v.muted(unavailable))
		}
		if a.acc.err != "" {
			ws = append(ws, v.errorText(a.acc.err))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, spaced(8, ws)...)
	}
}

func spaced(gap int, ws []layout.Widget) []layout.FlexChild {
	var out []layout.FlexChild
	for i, w := range ws {
		if i > 0 {
			out = append(out, layout.Rigid(layout.Spacer{Height: 8}.Layout))
		}
		out = append(out, layout.Rigid(w))
	}
	return out
}

// enterCode shows the code to enter on GitHub and the time left.
func (v *view) enterCode(gtx C, p *Provider, st *signIn) D {
	a := v.a
	host := "GitHub"
	if p != nil {
		host = p.Host
	}
	left := st.code.ExpiresIn - int(time.Since(st.started).Round(time.Second)/time.Second)
	if left < 0 {
		left = 0
	}
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second)})
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, spaced(8, []layout.Widget{
		v.muted("Enter this code on " + host + " to let Flint use your account:"),
		func(gtx C) D {
			return v.k.Text(gtx, st.code.UserCode, controls.TextStyle{Size: 22, Mono: true, Weight: 600})
		},
		func(gtx C) D {
			return v.hbox(gtx,
				v.button("signin.open", "Copy Code & Open GitHub", controls.Primary, false, a.openSignInPage),
				v.button("signin.cancel", "Cancel", controls.Plain, false, a.cancelSignIn))
		},
		v.muted("Waiting for GitHub… the code expires in " + strconv.Itoa((left+59)/60) + " min. The token goes straight to the system keyring."),
	})...)
}
