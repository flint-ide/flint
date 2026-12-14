// Package tabs is a tab strip: tabs with a title, a dirty marker and a close
// button, scrolling horizontally when they don't fit. The state (which tabs
// exist, which is active, what closing does) is State, with no Gio
// dependency; Strip (strip.go) draws a State.
package tabs

// Tab is one tab.
type Tab struct {
	// ID identifies the tab (a file path, say); unique within a State.
	ID string
	// Title is the text shown.
	Title string
	// Dirty marks unsaved changes: a dot is shown in place of the close
	// button until the pointer is over the tab.
	Dirty bool
	// Faint draws the title in the faint colour (an exited terminal's tab,
	// the web UI's "exited" class).
	Faint bool
	// Icon names the icon drawn before the title (Strip.Icon draws it);
	// "" for none.
	Icon string
	// Badge is short text drawn after the title (a terminal agent's
	// "waiting"), in the theme colour BadgeColor ("--fg-muted" if empty).
	Badge, BadgeColor string
}

// State is the list of tabs and the active one. It isn't safe for concurrent
// use. The zero value is an empty strip.
type State struct {
	tabs   []Tab
	active int // index; -1 when empty (see Active)
	rev    int // changes whenever a tab is activated, even if it already was
}

// Len is the number of tabs.
func (s *State) Len() int { return len(s.tabs) }

// Tab returns tab i. It panics if i is out of range.
func (s *State) Tab(i int) Tab { return s.tabs[i] }

// Active is the index of the active tab, or -1 if there are no tabs.
func (s *State) Active() int {
	if len(s.tabs) == 0 {
		return -1
	}
	return s.active
}

// Index returns the index of the tab with the given ID, or -1.
func (s *State) Index(id string) int {
	for i, t := range s.tabs {
		if t.ID == id {
			return i
		}
	}
	return -1
}

func (s *State) setActive(i int) {
	s.rev++
	s.active = i
}

// Open activates the tab with t.ID if there is one (and updates its title and
// dirty flag from t); otherwise it appends t and activates it. It returns the
// tab's index.
func (s *State) Open(t Tab) int {
	if i := s.Index(t.ID); i >= 0 {
		s.tabs[i] = t
		s.setActive(i)
		return i
	}
	s.tabs = append(s.tabs, t)
	s.setActive(len(s.tabs) - 1)
	return len(s.tabs) - 1
}

// Activate makes tab i active; out of range does nothing.
func (s *State) Activate(i int) {
	if i >= 0 && i < len(s.tabs) {
		s.setActive(i)
	}
}

// Next and Prev activate the following/preceding tab, wrapping around.
func (s *State) Next() { s.step(1) }

// Prev activates the preceding tab, wrapping around.
func (s *State) Prev() { s.step(-1) }

func (s *State) step(d int) {
	if n := len(s.tabs); n > 0 {
		s.setActive(((s.active+d)%n + n) % n)
	}
}

// Close removes tab i; out of range does nothing. If it was the active tab,
// the tab that takes its place (the one to its right, or the last one) becomes
// active; closing a tab before the active one keeps the active tab.
func (s *State) Close(i int) {
	if i < 0 || i >= len(s.tabs) {
		return
	}
	s.tabs = append(s.tabs[:i], s.tabs[i+1:]...)
	switch {
	case len(s.tabs) == 0:
		s.active = 0
	case i < s.active:
		s.active--
	case i == s.active:
		s.active = min(s.active, len(s.tabs)-1)
		s.rev++
	}
}

// SetTitle and SetDirty update the tab with the given ID, if there is one.
func (s *State) SetTitle(id, title string) {
	if i := s.Index(id); i >= 0 {
		s.tabs[i].Title = title
	}
}

// SetDirty sets the dirty marker of the tab with the given ID, if any.
func (s *State) SetDirty(id string, dirty bool) {
	if i := s.Index(id); i >= 0 {
		s.tabs[i].Dirty = dirty
	}
}

// SetFaint sets the faint look of the tab with the given ID, if any.
func (s *State) SetFaint(id string, faint bool) {
	if i := s.Index(id); i >= 0 {
		s.tabs[i].Faint = faint
	}
}

// SetBadge sets the badge of the tab with the given ID, if any.
func (s *State) SetBadge(id, badge, color string) {
	if i := s.Index(id); i >= 0 {
		s.tabs[i].Badge, s.tabs[i].BadgeColor = badge, color
	}
}

// NeedsReveal reports whether the active tab must be scrolled into view,
// given a strip's layout.List.Position fields: first and count are the first
// visible tab and the number of visible tabs (the first and last may be partly
// cut), offsetFirst the pixels of the first tab scrolled out of view (> 0:
// cut), offsetLast the space after the last visible tab (< 0: cut).
func NeedsReveal(active, first, count, offsetFirst, offsetLast int) bool {
	if active < 0 || count <= 0 {
		return false
	}
	last := first + count - 1
	switch {
	case active < first || active > last:
		return true
	case active == first && offsetFirst > 0:
		return true
	case active == last && offsetLast < 0:
		return true
	}
	return false
}
