package app

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gioui.org/widget"

	"flint/nativeui/settings"
	"flint/nativeui/shell"
	"flint/nativeui/terminals"
)

// alerts is store/alerts.ts: it feeds the attention model with Go's events
// and the other areas' requests, sends the notifications it asks for and
// keeps the Dock badge in step. Used on the UI goroutine only.
type alerts struct {
	att   Attention
	prefs NotifyPrefs
	badge int
	// later are toasts kept for when the user is back (tellUser).
	later []laterToast
	// dismissed are the needs whose in-app notice the user closed.
	dismissed map[string]bool
	// now is the clock terminal notifications are spaced by (tests).
	now                   func() time.Time
	noticeShow, noticeOff widget.Clickable

	// The badge is set off the UI goroutine, the latest count last: want is
	// the count to show, sent the one shown (under sendMu).
	want   atomic.Int64
	sendMu sync.Mutex
	sent   int64
}

type laterToast struct {
	message string
	error   bool
}

// maxLater is MAX_LATER.
const maxLater = 5

func (a *Area) installAlerts() {
	a.alerts.att = emptyAttention()
	a.alerts.dismissed = map[string]bool{}
	a.alerts.now = time.Now
	// The settings' defaults (internal/settings) until settings.Changed says.
	a.alerts.prefs = NotifyPrefs{NotifyInBackground: true, NotifyOnApproval: true}
	bus := a.s.Bus
	shell.Subscribe(bus, func(e settings.Changed) {
		p := NotifyPrefs{NotifyInBackground: e.Settings.NotifyInBackground, NotifyOnApproval: e.Settings.NotifyOnApproval}
		if p != a.alerts.prefs {
			a.alerts.prefs = p
			a.showBadge()
		}
	})
	shell.Subscribe(bus, a.frontMoved)
	shell.Subscribe(bus, a.questionChanged)
	shell.Subscribe(bus, func(e Alert) { a.tellUser(e.Title, e.Body, e.Tab, e.Kind != "info") })
	shell.Subscribe(bus, func(e NotificationOpen) {
		if _, ok := a.s.Tab(e.Tab); e.Tab != "" && ok {
			a.s.ActivateTab(e.Tab)
		}
	})
	shell.Subscribe(bus, func(e WorkDone) { a.alertDone(e.Title, e.Body, e.Tab) })
	shell.Subscribe(bus, func(e Tell) { a.tellUser(e.Title, e.Body, e.Tab, e.Kind != "info") })
	shell.Subscribe(bus, func(e NeedOpened) {
		a.apply(needOpened(a.alerts.att, e.Need, !a.alerts.att.Front, a.alerts.prefs))
	})
	shell.Subscribe(bus, func(e NeedClosed) { a.applyState(needClosed(a.alerts.att, e.Key)) })
	shell.Subscribe(bus, func(e TabNeedsClosed) { a.applyState(tabGone(a.alerts.att, e.Tab)) })
	shell.Subscribe(bus, func(e TerminalAgentChanged) {
		a.apply(terminalChanged(a.alerts.att, e, a.alerts.now(), a.alerts.prefs))
	})
	// The terminals area's (store/terminal.ts terminalAgentChanged, tabClosed).
	shell.Subscribe(bus, func(e terminals.AgentChanged) {
		a.apply(terminalChanged(a.alerts.att, TerminalAgentChanged{Tab: terminals.TabID(e.ID), Cwd: e.Cwd, Command: e.Command,
			Prev: e.Prev, Next: e.Next}, a.alerts.now(), a.alerts.prefs))
	})
	shell.Subscribe(bus, func(e terminals.Gone) { a.applyState(tabGone(a.alerts.att, terminals.TabID(e.ID))) })
	a.installNotice()
}

// startAlerts asks where Flint is now (the events only say when it moves).
func (a *Area) startAlerts() {
	shell.Go(a.s, func() (Front, error) { return a.b.InFront(), nil }, func(f Front, _ error) { a.frontMoved(f) })
}

func (a *Area) applyState(st Attention) { a.apply(step{state: st}) }

// apply takes the model's step: the new state, its notifications, the badge.
func (a *Area) apply(st step) {
	a.alerts.att = st.state
	for k := range a.alerts.dismissed {
		if !st.state.hasNeed(k) {
			delete(a.alerts.dismissed, k)
		}
	}
	a.s.Invalidate()
	for _, n := range st.notify {
		n := n
		// A failure is Go's to log and to show in Settings (AlertsAPI.Status).
		go func() { _ = a.b.Notify(n.Title, n.Body, n.Tab) }()
	}
	a.showBadge()
}

func (a *Area) showBadge() {
	n := badgeCount(a.alerts.att, a.alerts.prefs)
	if n == a.alerts.badge {
		return
	}
	a.alerts.badge = n
	a.alerts.want.Store(int64(n))
	go func() {
		al := &a.alerts
		al.sendMu.Lock()
		defer al.sendMu.Unlock()
		if v := al.want.Load(); v != al.sent {
			al.sent = v
			_ = a.b.SetBadge(int(v))
		}
	}()
}

// alertDone is the web UI's alertDone; it reports whether it was announced.
func (a *Area) alertDone(title, body, tab string) bool {
	st := workFinished(a.alerts.att, Notice{Title: title, Body: body, Tab: tab}, !a.alerts.att.Front, a.alerts.prefs)
	a.apply(st)
	return len(st.notify) > 0
}

// tellUser: a toast in front; otherwise a notification when the settings
// allow one, and the toast once the user is back either way.
func (a *Area) tellUser(title, body, tab string, isError bool) {
	msg := title + ": " + body
	if a.alerts.att.Front {
		a.s.Toast(msg, toastKind(isError))
		return
	}
	a.alertDone(title, body, tab)
	if len(a.alerts.later) < maxLater {
		a.alerts.later = append(a.alerts.later, laterToast{msg, isError})
	}
}

func toastKind(isError bool) shell.ToastKind {
	if isError {
		return shell.ToastError
	}
	return shell.ToastInfo
}

// frontMoved: what waits is announced on leaving; finished work and the kept
// toasts are seen on coming back.
func (a *Area) frontMoved(e Front) {
	was := a.alerts.att.Front
	a.apply(frontChanged(a.alerts.att, e.Front, e.Seq, a.alerts.prefs))
	if was || !a.alerts.att.Front || len(a.alerts.later) == 0 {
		return
	}
	var msgs []string
	isError := false
	for _, l := range a.alerts.later {
		msgs = append(msgs, l.message)
		isError = isError || l.error
	}
	a.alerts.later = nil
	a.s.Toast(strings.Join(msgs, "\n"), toastKind(isError))
}

// questionChanged: one of Flint's own questions opened or closed; Go
// announces it, here it is counted until answered.
func (a *Area) questionChanged(q Question) {
	key := "question:" + q.ID
	if q.Open {
		a.apply(needOpened(a.alerts.att, Need{Key: key, Kind: "question", Title: "Flint needs your answer", Body: q.Title}, !a.alerts.att.Front, a.alerts.prefs))
		return
	}
	a.applyState(needClosed(a.alerts.att, key))
}
