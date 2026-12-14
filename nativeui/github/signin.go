package github

import (
	"context"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"flint/internal/accounts"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// Signing in to GitHub where the panel needs it: the device flow's code and
// GitHub's page, or the GitHub CLI's token (components/accounts/
// SignInWithGitHub.tsx, store/accounts.ts). The Settings ▸ Accounts section
// and the sign-in dialog belong to the settings area.

// signInState is store/accounts.ts's sign-in, one at a time.
type signInState struct {
	provider *Provider
	loaded   bool
	phase    string // "", "starting" or "code"
	code     SignInCode
	started  time.Time
	cancel   context.CancelFunc
	err      string
	busy     bool

	signIn, cli, open, cancelBtn, retry button
}

// loadProvider reads GitHub's provider (loadAccounts).
func (a *Area) loadProvider() {
	shell.Go(a.s, func() (Provider, error) { return a.b.GitHubProvider() }, func(p Provider, err error) {
		st := &a.signIn
		st.loaded = true
		if err != nil {
			st.err = err.Error()
			return
		}
		st.provider = &p
	})
}

// StartSignIn asks GitHub for a code, then waits (in Go) until it was
// entered on GitHub's page (accounts.ts signIn).
func (a *Area) StartSignIn() {
	a.CancelSignIn()
	st := &a.signIn
	st.phase, st.err = "starting", ""
	shell.Go(a.s, func() (SignInCode, error) { return a.b.StartSignIn() }, func(code SignInCode, err error) {
		if st.phase != "starting" {
			return
		}
		if err != nil {
			st.phase, st.err = "", err.Error()
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		st.phase, st.code, st.started, st.cancel = "code", code, a.Now(), cancel
		shell.Go(a.s, func() (accounts.Account, error) { return a.b.FinishSignIn(ctx, code.ID) }, func(acc accounts.Account, err error) {
			cancel()
			if st.code.ID == code.ID && st.phase == "code" {
				st.phase, st.cancel = "", nil
				if err != nil {
					st.err = err.Error()
				}
			}
			if err == nil {
				a.s.Toast("Signed in to "+acc.Host+" as "+acc.Login, shell.ToastInfo)
				a.signedIn()
			}
			a.loadProvider()
		})
	})
}

// OpenSignInPage copies the code and opens GitHub's page (Go opens the URL
// GitHub sent).
func (a *Area) OpenSignInPage() {
	st := &a.signIn
	if st.phase != "code" {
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

// CancelSignIn stops a sign-in under way.
func (a *Area) CancelSignIn() {
	st := &a.signIn
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
	if st.phase == "code" {
		id := st.code.ID
		go a.b.CancelSignIn(id)
	}
	st.phase, st.code = "", SignInCode{}
}

// ImportGitHubCLI stores the GitHub CLI's token; Go asks first.
func (a *Area) ImportGitHubCLI() {
	st := &a.signIn
	st.busy, st.err = true, ""
	shell.Go(a.s, func() (accounts.Account, error) { return a.b.ImportGitHubCLI() }, func(acc accounts.Account, err error) {
		st.busy = false
		if err != nil {
			if msg := err.Error(); !strings.Contains(msg, "cancelled") {
				st.err = msg
			}
		} else {
			a.s.Toast("Using the GitHub CLI's token: signed in to "+acc.Host+" as "+acc.Login, shell.ToastInfo)
			a.signedIn()
		}
		a.loadProvider()
	})
}

// signedIn reads everything again with the new account (the web UI does it
// on accounts:changed, which the settings area owns).
func (a *Area) signedIn() {
	a.LoadList(a.list.root, true)
	a.RefreshCI()
	for key, e := range a.details {
		if IsSignInError(e.err) {
			root, n := splitKey(key)
			a.LoadDetails(root, n, true, nil)
		}
	}
}

func splitKey(key string) (string, int) {
	i := strings.LastIndex(key, "#")
	n := 0
	for _, r := range key[i+1:] {
		n = n*10 + int(r-'0')
	}
	return key[:i], n
}

// layoutSignIn draws SignInWithGitHub: intro, Sign in and the CLI's token,
// or the code to enter while waiting.
func (a *Area) layoutSignIn(gtx C, intro string, retry func()) D {
	st := &a.signIn
	if !st.loaded {
		st.loaded = true
		a.loadProvider()
	}
	host := "GitHub"
	if st.provider != nil && st.provider.Host != "" {
		host = st.provider.Host
	}
	if st.phase == "code" {
		left := max(0, st.code.ExpiresIn-int(a.Now().Sub(st.started).Seconds()))
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second)})
		return layout.UniformInset(12).Layout(gtx, func(gtx C) D {
			return vcol(gtx, 8,
				func(gtx C) D {
					return a.text(gtx, "Enter this code on "+host+" to let Flint use your account:", txt{color: "--fg-muted", wrap: true})
				},
				func(gtx C) D { return a.text(gtx, st.code.UserCode, txt{mono: true, bold: true, size: 18}) },
				func(gtx C) D {
					return hrow(gtx, 8,
						rigid(func(gtx C) D {
							d, ok := st.open.layout(gtx, a, "Copy Code & Open GitHub", controls.Primary, false)
							if ok {
								a.OpenSignInPage()
							}
							return d
						}),
						rigid(func(gtx C) D {
							d, ok := st.cancelBtn.layout(gtx, a, "Cancel", controls.Plain, false)
							if ok {
								a.CancelSignIn()
							}
							return d
						}))
				},
				func(gtx C) D {
					mins := (left + 59) / 60
					return a.text(gtx, "Waiting for GitHub… the code expires in "+itoa(mins)+" min. The token goes straight to the system keyring.",
						txt{color: "--fg-muted", size: 12, wrap: true})
				})
		})
	}
	unavailable := ""
	if st.provider != nil {
		unavailable = st.provider.SignIn
	}
	parts := []layout.Widget{}
	if intro != "" {
		parts = append(parts, func(gtx C) D { return a.text(gtx, intro, txt{color: "--fg-muted", wrap: true}) })
	}
	parts = append(parts, func(gtx C) D {
		label := "Sign in with GitHub"
		if st.phase == "starting" {
			label = "Asking GitHub…"
		}
		d, ok := st.signIn.layout(gtx, a, label, controls.Primary, unavailable != "" || st.phase == "starting")
		if ok {
			a.StartSignIn()
		}
		if unavailable != "" && st.signIn.Hovered() {
			a.s.Tooltip(unavailable)
		}
		return d
	}, func(gtx C) D {
		d, ok := st.cli.layout(gtx, a, "Use the GitHub CLI's Token", controls.Plain, st.busy)
		if ok {
			a.ImportGitHubCLI()
		}
		if st.cli.Hovered() {
			a.s.Tooltip("Runs `gh auth token` once (after you confirm) and keeps the token in the system keyring")
		}
		return d
	})
	if unavailable != "" {
		parts = append(parts, func(gtx C) D { return a.text(gtx, unavailable, txt{color: "--fg-muted", size: 12, wrap: true}) })
	}
	if st.err != "" {
		parts = append(parts, func(gtx C) D { return a.text(gtx, st.err, txt{color: "--danger", size: 12, wrap: true}) })
	}
	if retry != nil {
		parts = append(parts, func(gtx C) D {
			d, ok := st.retry.layout(gtx, a, "Retry", controls.Ghost, false)
			if ok {
				retry()
			}
			return d
		})
	}
	return layout.UniformInset(12).Layout(gtx, func(gtx C) D { return vcol(gtx, 8, parts...) })
}

// githubError is GitHubError.tsx: Sign in with GitHub when the error means
// "no account", else the message.
func (a *Area) githubError(gtx C, msg string) D {
	if IsSignInError(msg) {
		return a.layoutSignIn(gtx, "Not signed in to GitHub.", nil)
	}
	return a.placeholder(gtx, msg, "--danger")
}
