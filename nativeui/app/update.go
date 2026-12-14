package app

import (
	"fmt"
	"regexp"
	"strings"

	"gioui.org/layout"

	fupdate "flint/internal/features/update"
	isettings "flint/internal/settings"
	"flint/internal/update"
	"flint/nativeui/markdown"
	nsettings "flint/nativeui/settings"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// The release check (features/update/*): Go decides when to ask GitHub and
// remembers a skipped release; dismissing the notice hides it until the next
// launch.

// ReleaseNotesKind is the tab kind of the "What's New" tab (the web UI's
// contributed view "release-notes"); its tabs are "contrib:release-notes:<tag>".
const ReleaseNotesKind = "release-notes"

func releaseNotesTabID(tag string) string { return "contrib:" + ReleaseNotesKind + ":" + tag }

type updateState struct {
	offer    *update.Result // the release the notice offers; nil = no notice
	checking bool
}

func (a *Area) installUpdates() {
	if a.up == nil {
		return
	}
	_, _ = a.s.RegisterTabKind(shell.TabKind{ID: ReleaseNotesKind, Icon: "sparkles"})
	a.s.Commands.RegisterAll(
		shell.Command{ID: "help.checkForUpdates", Title: "Check for Updates…", Category: "Help", Keywords: "update upgrade release version new download", Run: a.checkForUpdates},
		shell.Command{ID: "help.releaseNotes", Title: "View Release Notes", Category: "Help", Keywords: "changelog what's new whats changes features fixes version", Run: a.openReleaseNotes},
	)
	shell.Subscribe(a.s.Bus, func(e UpdateAvailable) { a.offer(e.Result) })
	shell.Subscribe(a.s.Bus, func(CheckUpdatesRequest) { a.checkForUpdates() })
	nsettings.AddPage(a.s, nsettings.Page{ID: UpdatesPage, Title: "Updates", Order: 150, Rows: a.updatesRows})

	// UpdateWidget.tsx: the notice, Download, Skip This Version, Dismiss.
	shown := func(s string) func() string {
		return func() string {
			if a.updates.offer == nil {
				return ""
			}
			return s
		}
	}
	a.s.AddStatusItem(shell.BarItem{ID: "update.notice", Side: shell.Right, Order: 100,
		Text: func() string {
			if o := a.updates.offer; o != nil {
				return "Flint " + o.Latest.Tag + " available"
			}
			return ""
		},
		Tooltip: func() string {
			o := a.updates.offer
			if o == nil {
				return ""
			}
			title := ""
			if o.Latest.Name != "" && o.Latest.Name != o.Latest.Tag {
				title = o.Latest.Name + " — "
			}
			return title + offerText(*o)
		}})
	a.s.AddStatusItem(shell.BarItem{ID: "update.download", Side: shell.Right, Order: 101, Text: shown("Download"),
		Color: func() string { return "--accent" }, Tooltip: func() string { return "Open the release page in your browser" }, OnClick: a.downloadUpdate})
	a.s.AddStatusItem(shell.BarItem{ID: "update.skip", Side: shell.Right, Order: 102, Text: shown("Skip This Version"),
		Tooltip: func() string { return "Don't tell me about this version again" }, OnClick: a.skipUpdate})
	a.s.AddStatusItem(shell.BarItem{ID: "update.dismiss", Side: shell.Right, Order: 103, Text: shown("✕"),
		Tooltip: func() string { return "Hide until Flint restarts" }, OnClick: a.dismissUpdate})
}

// startUpdates: a release the background check found before the window, and
// What's New on the first launch after an update.
func (a *Area) startUpdates() {
	if a.up == nil {
		return
	}
	shell.Go(a.s, func() (*update.Result, error) { return a.up.Pending(), nil }, func(r *update.Result, _ error) {
		if r != nil {
			a.offer(*r)
		}
	})
	shell.Go(a.s, a.up.WhatsNew, func(n *update.Notes, err error) {
		// Offline at startup is not worth an error; Go tries again next launch.
		if err == nil && n != nil && n.Tag != "" {
			a.showNotes(*n)
		}
	})
}

// offerable: the notice offers available releases of release builds.
func offerable(r update.Result) bool { return r.Available && !r.Dev && r.Latest.Tag != "" }

// offerText is the notice's text.
func offerText(r update.Result) string {
	return fmt.Sprintf("Flint %s is available (you have %s)", r.Latest.Tag, r.Current)
}

// upToDateText answers "Check for Updates…" when there is nothing to offer.
func upToDateText(r update.Result) string {
	if r.Dev {
		return fmt.Sprintf("This is a development build (%s); the latest release is %s", r.Current, r.Latest.Tag)
	}
	return fmt.Sprintf("You're up to date (%s)", r.Current)
}

func (a *Area) offer(r update.Result) {
	if offerable(r) {
		a.updates.offer = &r
		a.s.Invalidate()
	}
}

// checkForUpdates asks now and always answers, up to date or not.
func (a *Area) checkForUpdates() {
	if a.up == nil || a.updates.checking {
		return
	}
	a.updates.checking = true
	shell.Go(a.s, a.up.Check, func(r update.Result, err error) {
		a.updates.checking = false
		switch {
		case err != nil:
			a.s.Toast("Update check failed: "+err.Error(), shell.ToastError)
		case r.Latest.Tag == "":
			a.s.Toast("Update check failed: unexpected answer", shell.ToastError)
		case offerable(r):
			a.updates.offer = &r
			a.s.Toast(offerText(r), shell.ToastInfo)
		default:
			a.s.Toast(upToDateText(r), shell.ToastInfo)
		}
	})
}

// downloadUpdate opens the release page and hides the notice.
func (a *Area) downloadUpdate() {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.up.OpenRelease() }, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		}
	})
	a.dismissUpdate()
}

// skipUpdate: no notice for this release again.
func (a *Area) skipUpdate() {
	o := a.updates.offer
	if o == nil {
		return
	}
	tag := o.Latest.Tag
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.up.Skip(tag) }, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		a.dismissUpdate()
	})
}

func (a *Area) dismissUpdate() {
	a.updates.offer = nil
	a.s.Invalidate()
}

// openReleaseNotes: what changed in the running version.
func (a *Area) openReleaseNotes() {
	if a.up == nil {
		return
	}
	shell.Go(a.s, a.up.ReleaseNotes, func(n update.Notes, err error) {
		if err == nil && n.Tag == "" {
			err = fmt.Errorf("unexpected answer")
		}
		if err != nil {
			a.s.Toast("Release notes are not available: "+err.Error(), shell.ToastError)
			return
		}
		a.showNotes(n)
	})
}

// showNotes opens the "What's New" tab of n.
func (a *Area) showNotes(n update.Notes) {
	id := releaseNotesTabID(n.Tag)
	if _, ok := a.s.Tab(id); ok {
		a.s.ActivateTab(id)
		return
	}
	v := markdown.New(markdown.Options{Invalidate: a.s.Invalidate})
	v.SetOnLink(func(l markdown.Link) {
		link := l.Href
		go func() {
			if err := a.up.OpenLink(link); err != nil {
				a.s.Toast(err.Error(), shell.ToastError)
			}
		}()
	})
	v.SetSource(notesMarkdown(n))
	a.s.OpenTab(shell.Tab{ID: id, Kind: ReleaseNotesKind, Title: notesTitle(n.Tag), Content: &notesTab{a: a, v: v}})
}

type notesTab struct {
	a *Area
	v *markdown.View
}

func (t *notesTab) Layout(gtx layout.Context) layout.Dimensions {
	return t.v.Layout(gtx, t.a.s.Theme, t.a.s.UIShaper)
}

// notesTitle is the tab's title: "What's New in v1.3.0".
func notesTitle(tag string) string { return "What's New in " + tag }

var prNumber = regexp.MustCompile(`/(?:pull|issues)/(\d+)$`)

// linkLabel: "#80" for a pull request or an issue, "link" otherwise.
func linkLabel(url string) string {
	if m := prNumber.FindStringSubmatch(url); m != nil {
		return "#" + m[1]
	}
	return "link"
}

// notesMarkdown is ReleaseNotesView.tsx's page as Markdown: the heading, the
// date and the release's link, then New Features, Bug Fixes and Other
// Changes with their counts (empty sections left out).
func notesMarkdown(n update.Notes) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# What's New in Flint %s\n\n", mdEscape(n.Tag))
	if !n.PublishedAt.IsZero() && n.PublishedAt.Unix() > 0 {
		fmt.Fprintf(&b, "Released %s · ", n.PublishedAt.UTC().Format("January 2, 2006"))
	}
	fmt.Fprintf(&b, "[View on GitHub](%s)\n\n", n.URL)
	sections := []struct {
		title string
		items []update.NoteItem
	}{{"New Features", n.Features}, {"Bug Fixes", n.Fixes}, {"Other Changes", n.Other}}
	empty := true
	for _, s := range sections {
		if len(s.items) == 0 {
			continue
		}
		empty = false
		fmt.Fprintf(&b, "## %s (%d)\n\n", s.title, len(s.items))
		for _, it := range s.items {
			b.WriteString("- " + mdEscape(it.Text))
			if it.URL != "" {
				fmt.Fprintf(&b, " [%s](%s)", linkLabel(it.URL), it.URL)
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	if empty {
		b.WriteString("This release has no notes.\n")
	}
	return b.String()
}

// mdEscape keeps text literal in Markdown.
func mdEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune("\\`*_[]<>#|", r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// UpdatesPage is the id of Settings ▸ Updates.
const UpdatesPage = "updates"

// updatesRows is Settings ▸ Updates (UpdatesSection.tsx): the daily release
// check and Check Now.
func (a *Area) updatesRows(f *nsettings.Form) []layout.Widget {
	label := "Check Now"
	if a.updates.checking {
		label = "Checking…"
	}
	return []layout.Widget{
		f.H2("Updates"),
		f.Row("Check for new releases", "Once a day Flint asks GitHub which release is the latest and shows a notice in the status bar when there is a newer one.",
			f.Checkbox("checkForUpdates", fupdate.Enabled.Get(f.Settings()), false, func(on bool) {
				f.Update(func(s *isettings.Settings) { *s = fupdate.Enabled.With(*s, on) })
			})),
		f.Actions(f.Button("checkNow", label, controls.Plain, a.updates.checking, a.checkForUpdates)),
		f.Note("The check is one anonymous request to api.github.com for the latest release of flint-ide/flint, with Flint's version in the User-Agent and no " +
			"account, token, cookie or identifier. Flint never downloads or installs anything itself: Download opens the release page in your browser. " +
			"With the check off, GitHub is asked only when you choose Check Now or Help ▸ Check for Updates…."),
	}
}
