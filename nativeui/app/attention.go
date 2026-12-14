package app

import "slices"

// The "something needs you" model, ported from the web UI's
// lib/attention.ts (the parts that are not about one chat's or one
// terminal's events: those are chatSignals and terminalSignals there, fed
// by the agents and terminals areas, which reach this model through
// NeedOpened, NeedClosed, TabNeedsClosed, WorkDone and Tell on the bus).
// Pure, so every rule is testable; alerts.go feeds it and acts on it.

// NeedKind is what waits: "approval", "terminal" or "question".
type NeedKind string

// Need is something that waits for the user's answer.
type Need struct {
	Key  string
	Kind NeedKind
	// Title and Body are the desktop notification's text.
	Title, Body string
	// Tab is the editor tab it is about ("chat:<id>", "term:<id>"), "" for none.
	Tab string
	// InApp is the in-app notice shown when its tab is not the active one.
	InApp string
	// Announced: a notification was sent (Go announces its questions itself).
	Announced bool
}

// Attention is the model's state.
type Attention struct {
	// Needs wait for the user, oldest first.
	Needs []Need
	// Finished is the finished work announced since the user was last in front.
	Finished int
	// Front: Flint is the app in front, as Go says ("attention:front").
	Front bool
	// FrontSeq is the newest front event applied.
	FrontSeq uint64
}

// emptyAttention is the state at start: in front, nothing waits.
func emptyAttention() Attention { return Attention{Front: true} }

// NotifyPrefs are the settings of Settings ▸ Agents ▸ Notifications.
type NotifyPrefs struct {
	// NotifyInBackground: notifications and the badge at all.
	NotifyInBackground bool
	// NotifyOnApproval: also for what waits for an answer.
	NotifyOnApproval bool
}

// Notice is one notification to send.
type Notice struct{ Title, Body, Tab string }

// step is a new state and the notifications to send now.
type step struct {
	state  Attention
	notify []Notice
}

func noticeOf(n Need) Notice          { return Notice{Title: n.Title, Body: n.Body, Tab: n.Tab} }
func needsAllowed(p NotifyPrefs) bool { return p.NotifyInBackground && p.NotifyOnApproval }
func (a Attention) hasNeed(key string) bool {
	return slices.ContainsFunc(a.Needs, func(n Need) bool { return n.Key == key })
}
func (a Attention) hasTab(tab string) bool {
	return slices.ContainsFunc(a.Needs, func(n Need) bool { return n.Tab == tab })
}
func (a Attention) withNeeds(n []Need) Attention { a.Needs = n; return a }

// needOpened: something started waiting. Announced at once when Flint is in
// the background and the settings allow it; a key already open is not
// announced again; Go's own questions are only counted.
func needOpened(a Attention, need Need, background bool, p NotifyPrefs) step {
	if a.hasNeed(need.Key) {
		return step{state: a}
	}
	announce := need.Kind != "question" && background && needsAllowed(p)
	need.Announced = need.Kind == "question" || announce
	s := step{state: a.withNeeds(append(slices.Clone(a.Needs), need))}
	if announce {
		s.notify = []Notice{noticeOf(need)}
	}
	return s
}

// needClosed: a need was answered, expired or withdrawn.
func needClosed(a Attention, key string) Attention {
	if !a.hasNeed(key) {
		return a
	}
	return a.withNeeds(slices.DeleteFunc(slices.Clone(a.Needs), func(n Need) bool { return n.Key == key }))
}

// needsOfTabClosed: every need of a tab closed.
func needsOfTabClosed(a Attention, tab string) Attention {
	if !a.hasTab(tab) {
		return a
	}
	return a.withNeeds(slices.DeleteFunc(slices.Clone(a.Needs), func(n Need) bool { return n.Tab == tab }))
}

// workFinished: announced (and counted) only while Flint is in the background.
func workFinished(a Attention, n Notice, background bool, p NotifyPrefs) step {
	if !background || !p.NotifyInBackground {
		return step{state: a}
	}
	a.Finished++
	return step{state: a, notify: []Notice{n}}
}

// wentToBackground: what still waits and was not announced is announced now, once.
func wentToBackground(a Attention, p NotifyPrefs) step {
	if !needsAllowed(p) {
		return step{state: a}
	}
	var due []Notice
	needs := slices.Clone(a.Needs)
	for i, n := range needs {
		if !n.Announced {
			due = append(due, noticeOf(n))
			needs[i].Announced = true
		}
	}
	if len(due) == 0 {
		return step{state: a}
	}
	return step{state: a.withNeeds(needs), notify: due}
}

// cameBack: finished work is seen; what still waits stays counted.
func cameBack(a Attention) Attention {
	a.Finished = 0
	return a
}

// frontChanged: Go says Flint came to the front or left it (an older event
// than the last applied is ignored).
func frontChanged(a Attention, front bool, seq uint64, p NotifyPrefs) step {
	if seq < a.FrontSeq || (seq == a.FrontSeq && front == a.Front) {
		return step{state: a}
	}
	moved := a
	moved.Front, moved.FrontSeq = front, seq
	if front == a.Front {
		return step{state: moved}
	}
	if front {
		return step{state: cameBack(moved)}
	}
	return wentToBackground(moved, p)
}

// badgeCount is the Dock badge: what waits plus finished work not seen yet,
// as far as the settings show them.
func badgeCount(a Attention, p NotifyPrefs) int {
	if !p.NotifyInBackground {
		return 0
	}
	n := a.Finished
	if p.NotifyOnApproval {
		n += len(a.Needs)
	}
	return n
}
