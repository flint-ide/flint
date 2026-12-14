package shell

import "slices"

// tabModel is the editor area's tab list, ported from the web UI's
// store/editor.ts: the order of the tabs, the active one, the Back and
// Forward history (⌘[ / ⌘], like IntelliJ) and the tabs kept but not drawn
// (settled agent chats). Pure, so it is tested without a window.
type tabModel struct {
	order   []string
	active  string
	back    []string // previously active tabs, most recent last
	forward []string
	hidden  []string
}

const tabHistoryLimit = 50

func (m *tabModel) has(id string) bool { return slices.Contains(m.order, id) }

// activate switches to id, remembering the previous tab for Back; a hidden
// tab is drawn again.
func (m *tabModel) activate(id string) {
	m.hidden = slices.DeleteFunc(m.hidden, func(x string) bool { return x == id })
	if m.active == id {
		return
	}
	if m.active != "" {
		m.back = append(m.back, m.active)
		if len(m.back) > tabHistoryLimit {
			m.back = m.back[len(m.back)-tabHistoryLimit:]
		}
	}
	m.active, m.forward = id, nil
}

// open adds id right after the active tab and activates it; background
// appends it without switching (session restore). A tab already open is
// activated (unless background).
func (m *tabModel) open(id string, background bool) {
	if m.has(id) {
		if !background {
			m.activate(id)
		}
		return
	}
	if background {
		m.order = append(m.order, id)
		return
	}
	i := slices.Index(m.order, m.active)
	m.order = slices.Insert(m.order, i+1, id)
	m.activate(id)
}

// drawn are the tabs shown in the strip, in order.
func (m *tabModel) drawn() []string {
	return slices.DeleteFunc(slices.Clone(m.order), func(id string) bool { return slices.Contains(m.hidden, id) })
}

// remove closes id; when it was active, the previously used drawn tab
// becomes active (like IntelliJ), else a drawn neighbour.
func (m *tabModel) remove(id string) {
	idx := slices.Index(m.order, id)
	if idx < 0 {
		return
	}
	old := slices.Clone(m.order)
	drop := func(s []string) []string { return slices.DeleteFunc(s, func(x string) bool { return x == id }) }
	m.order, m.back, m.forward, m.hidden = drop(m.order), drop(m.back), drop(m.forward), drop(m.hidden)
	if m.active != id {
		return
	}
	drawn := func(x string) bool { return !slices.Contains(m.hidden, x) && slices.Contains(m.order, x) }
	next := ""
	for i := len(m.back) - 1; i >= 0; i-- {
		if drawn(m.back[i]) {
			next = m.back[i]
			break
		}
	}
	if next == "" {
		next = neighbourTab(old, m.hidden, id)
	}
	if next == "" && len(m.order) > 0 {
		next = m.order[min(idx, len(m.order)-1)]
	}
	m.active = next
	m.back = slices.DeleteFunc(m.back, func(x string) bool { return x == next })
	m.hidden = slices.DeleteFunc(m.hidden, func(x string) bool { return x == next })
}

// neighbourTab is the drawn tab after id in order, else the one before it.
func neighbourTab(order, hidden []string, id string) string {
	i := slices.Index(order, id)
	for j := i + 1; j < len(order); j++ {
		if !slices.Contains(hidden, order[j]) {
			return order[j]
		}
	}
	for j := i - 1; j >= 0; j-- {
		if !slices.Contains(hidden, order[j]) {
			return order[j]
		}
	}
	return ""
}

// cycle switches to the next (1) or previous (-1) drawn tab, wrapping.
func (m *tabModel) cycle(step int) {
	d := m.drawn()
	at := slices.Index(d, m.active)
	if at < 0 || len(d) < 2 {
		return
	}
	m.activate(d[((at+step)%len(d)+len(d))%len(d)])
}

func (m *tabModel) live(id string) bool {
	return id != m.active && !slices.Contains(m.hidden, id) && m.has(id)
}

// goBack and goForward walk the history (⌘[ and ⌘]).
func (m *tabModel) goBack() {
	stack := slices.DeleteFunc(slices.Clone(m.back), func(x string) bool { return !m.live(x) })
	if len(stack) == 0 {
		return
	}
	target := stack[len(stack)-1]
	m.back = stack[:len(stack)-1]
	if m.active != "" {
		m.forward = append(m.forward, m.active)
	}
	m.active = target
}

func (m *tabModel) goForward() {
	stack := slices.DeleteFunc(slices.Clone(m.forward), func(x string) bool { return !m.live(x) })
	if len(stack) == 0 {
		return
	}
	target := stack[len(stack)-1]
	m.forward = stack[:len(stack)-1]
	if m.active != "" {
		m.back = append(m.back, m.active)
	}
	m.active = target
}

// hide stops drawing id (it stays open) and shows a drawn neighbour if it
// was active; false when no other tab is drawn.
func (m *tabModel) hide(id string) bool {
	if !m.has(id) || slices.Contains(m.hidden, id) {
		return false
	}
	next := m.active
	if m.active == id {
		next = neighbourTab(m.order, m.hidden, id)
	}
	if next == "" {
		return false
	}
	if next != m.active {
		m.activate(next)
	}
	m.hidden = append(slices.DeleteFunc(m.hidden, func(x string) bool { return x == next }), id)
	return true
}

// show draws a hidden tab again without switching to it.
func (m *tabModel) show(id string) {
	m.hidden = slices.DeleteFunc(m.hidden, func(x string) bool { return x == id })
}
