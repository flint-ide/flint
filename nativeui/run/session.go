package run

import (
	"strings"

	sess "flint/nativeui/session"
)

// The run area's part of the session (store/session.ts captureAll and
// apply): the selected run configuration of each workspace folder and the
// breakpoints of the files in them. Running processes, debug sessions and
// profiles are not saved; neither are their tabs.

func (a *Area) publishSession() {
	a.s.Bus.Publish(sess.Part{Save: a.saveSession, Restore: a.restoreSession})
}

func (a *Area) saveSession(s *sess.Snapshot, f sess.Folders) {
	for _, r := range f.Roots {
		if id := a.selected[r]; id != "" {
			if s.RunConfigs == nil {
				s.RunConfigs = map[string]string{}
			}
			s.RunConfigs[r] = id
		}
	}
	if s.Breakpoints == nil {
		s.Breakpoints = map[string][]int{}
	}
	for p, lines := range a.dbg.breakpoints {
		for _, r := range f.Roots {
			if under(p, r) {
				s.Breakpoints[p] = append([]int(nil), lines...)
				break
			}
		}
	}
}

// under is breakpointsUnder's test: path lies under root.
func under(path, root string) bool {
	if !strings.HasSuffix(root, "/") {
		root += "/"
	}
	return strings.HasPrefix(path, root)
}

// restoreSession selects the saved configurations of the workspace's
// folders (restoreRunSelections) and replaces the breakpoints in them with
// the saved ones; breakpoints elsewhere stay.
func (a *Area) restoreSession(s *sess.Snapshot, f sess.Folders) {
	for r, id := range s.RunConfigs {
		if f.Has(r) {
			a.selected[r] = id
		}
	}
	if s.Breakpoints == nil {
		return
	}
	next := BreakpointMap{}
	for p, lines := range a.dbg.breakpoints {
		if !f.Inside(p) {
			next[p] = lines
		}
	}
	for p, lines := range s.Breakpoints {
		if f.Inside(p) {
			next = WithLines(next, p, lines)
		}
	}
	a.SetAllBreakpoints(next)
}
