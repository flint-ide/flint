package app

import (
	"maps"
	"slices"
	"strings"
	"time"
)

// The "something needs you" model, ported from the web UI's
// lib/attention.ts. A chat's events (chatSignals there) are the agents
// area's to read: it reaches this model through NeedOpened, NeedClosed,
// TabNeedsClosed and WorkDone on the bus. A terminal agent's state changes
// come as TerminalAgentChanged (terminalSignals and terminalChanged, here,
// because they are spaced by what this model keeps).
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
	// Terminals is when each terminal tab last notified (terminalChanged).
	Terminals map[string]TerminalSent
}

// TerminalSent is when a terminal tab last sent a "waiting" and a
// "finished" notification (zero: never).
type TerminalSent struct{ Waiting, Finished time.Time }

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

// tabGone: a tab closed (a chat, a terminal): what it asked is gone, and so
// is what is kept about it.
func tabGone(a Attention, tab string) Attention {
	next := needsOfTabClosed(a, tab)
	if _, ok := next.Terminals[tab]; !ok {
		return next
	}
	next.Terminals = maps.Clone(next.Terminals)
	delete(next.Terminals, tab)
	return next
}

// inAppNotice is the newest need with an in-app notice whose tab is not the
// active one and that was not dismissed; nil for none.
func inAppNotice(a Attention, activeTab string, dismissed map[string]bool) *Need {
	for i := len(a.Needs) - 1; i >= 0; i-- {
		n := a.Needs[i]
		if n.InApp != "" && n.Tab != activeTab && !dismissed[n.Key] {
			return &n
		}
	}
	return nil
}

func folderName(p string) string {
	p = strings.TrimRight(p, "/")
	return p[strings.LastIndex(p, "/")+1:]
}

// TerminalAgents are the agent CLIs whose state a terminal tells the user
// about (TERMINAL_AGENTS): the state comes from sequences any program can
// print, so only these may notify.
var TerminalAgents = []string{"claude", "codex", "gemini", "opencode"}

// TerminalAgentName is the agent CLI a terminal runs ("" for none): the
// program of its command, if it is a known one.
func TerminalAgentName(command string) string {
	program, _, _ := strings.Cut(command, " ")
	if slices.Contains(TerminalAgents, program) {
		return program
	}
	return ""
}

// TerminalNotifyInterval: at most one "waiting" and one "finished"
// notification per terminal tab in this long.
const TerminalNotifyInterval = time.Minute

// terminalSignal is one of terminalSignals' results: a need (Need set), a
// closed need (Closed set) or finished work (Finished set).
type terminalSignal struct {
	Need     *Need
	Closed   string
	Finished *Notice
}

// terminalSignals are the signals of a terminal agent moving from prev to
// next ("" for none); none for a program that is not a known agent CLI. The
// texts name the program and the folder, both read by Go from the process.
func terminalSignals(t TerminalAgentChanged, prev, next string) []terminalSignal {
	agent := TerminalAgentName(t.Command)
	if prev == next || agent == "" {
		return nil
	}
	folder := folderName(t.Cwd)
	var out []terminalSignal
	if prev == "waiting" {
		out = append(out, terminalSignal{Closed: t.Tab})
	}
	if next == "waiting" {
		out = append(out, terminalSignal{Need: &Need{Key: t.Tab, Kind: "terminal", Title: agent + " is waiting for you",
			Body: "In a terminal in " + folder, Tab: t.Tab, InApp: agent + " is waiting for you in a terminal in " + folder}})
	}
	if next == "done" && (prev == "working" || prev == "waiting") {
		out = append(out, terminalSignal{Finished: &Notice{Title: agent + " finished its turn", Body: "In a terminal in " + folder, Tab: t.Tab}})
	}
	return out
}

// terminalChanged applies a terminal agent's state change at now, with at
// most one "waiting" and one "finished" notification per tab per
// TerminalNotifyInterval. A wait inside that interval still counts (badge,
// in-app notice) but is not announced; a finish inside it is not counted
// either.
func terminalChanged(a Attention, t TerminalAgentChanged, now time.Time, p NotifyPrefs) step {
	state := a
	var notify []Notice
	recent := func(at time.Time) bool { return !at.IsZero() && now.Sub(at) < TerminalNotifyInterval }
	sent := func(waiting bool) {
		m := maps.Clone(state.Terminals)
		if m == nil {
			m = map[string]TerminalSent{}
		}
		e := m[t.Tab]
		if waiting {
			e.Waiting = now
		} else {
			e.Finished = now
		}
		m[t.Tab] = e
		state.Terminals = m
	}
	for _, s := range terminalSignals(t, t.Prev, t.Next) {
		switch {
		case s.Closed != "":
			state = needClosed(state, s.Closed)
		case s.Need != nil:
			quiet := recent(state.Terminals[t.Tab].Waiting)
			st := needOpened(state, *s.Need, !state.Front && !quiet, p)
			state = st.state
			if quiet {
				needs := slices.Clone(state.Needs)
				for i := range needs {
					if needs[i].Key == s.Need.Key {
						needs[i].Announced = true
					}
				}
				state = state.withNeeds(needs)
			}
			if len(st.notify) > 0 {
				sent(true)
			}
			notify = append(notify, st.notify...)
		case !recent(state.Terminals[t.Tab].Finished):
			st := workFinished(state, *s.Finished, !state.Front, p)
			state = st.state
			if len(st.notify) > 0 {
				sent(false)
			}
			notify = append(notify, st.notify...)
		}
	}
	return step{state: state, notify: notify}
}
