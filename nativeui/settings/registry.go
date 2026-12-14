package settings

import (
	"slices"
	"strings"
	"sync"

	"gioui.org/layout"

	isettings "flint/internal/settings"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// Pages other areas add to the Settings tab: the web UI's settingsPages of
// a feature module (lib/features.ts SettingsPage, lib/contributions.ts),
// listed with Flint's own pages by Order. OpenRequest{Page} opens them too.

// Page is a page another area adds to the Settings tab.
type Page struct {
	// ID names the page for OpenRequest ("todo", "extension:<id>").
	ID string
	// Title is its entry in the nav.
	Title string
	// Order places it among Flint's own pages (Appearance 10 … Import 160;
	// TODO List 130, Extensions 155, extensions' own pages 1000).
	Order int
	// Rows are the page's rows, top to bottom, made for each frame. f draws
	// rows the way Flint's own pages do and reads and changes the settings.
	Rows func(f *Form) []layout.Widget
	// Shown, if set, runs when the page is opened or the tab is shown again
	// with it (the web UI's effects on mount).
	Shown func()
}

// pageSet is one window's contributed pages.
type pageSet struct {
	pages    []*Page
	sections []*Section
}

var (
	pagesMu  sync.Mutex
	pageSets = map[*shell.Shell]*pageSet{}
)

// AddPage adds p to the Settings tab of s's window; remove takes it away. A
// page with the ID of one already added replaces it until removed. Call it
// on the UI goroutine, before or after the settings area is installed.
func AddPage(s *shell.Shell, p Page) (remove func()) {
	pp := &p
	pagesMu.Lock()
	set := pageSets[s]
	if set == nil {
		set = &pageSet{}
		pageSets[s] = set
	}
	set.pages = append(set.pages, pp)
	pagesMu.Unlock()
	s.Invalidate()
	return func() {
		pagesMu.Lock()
		if set := pageSets[s]; set != nil {
			set.pages = slices.DeleteFunc(set.pages, func(x *Page) bool { return x == pp })
		}
		pagesMu.Unlock()
		s.Invalidate()
	}
}

// contributed lists s's pages, the latest of each id.
func contributed(s *shell.Shell) []*Page {
	pagesMu.Lock()
	defer pagesMu.Unlock()
	set := pageSets[s]
	if set == nil {
		return nil
	}
	var out []*Page
	for i := len(set.pages) - 1; i >= 0; i-- {
		p := set.pages[i]
		if !slices.ContainsFunc(out, func(x *Page) bool { return x.ID == p.ID }) {
			out = append(out, p)
		}
	}
	slices.Reverse(out)
	return out
}

// Form draws the rows of a contributed page as Flint's own pages are drawn
// (components/settings/fields.tsx), and reads and changes the settings the
// way they do: a change applies at once and is saved shortly after. The
// ids name a control's state, which is kept between frames; they need only
// be unique within the page.
type Form struct {
	v    *view
	page string
}

// Settings are the settings in use. Don't modify them: change them with
// Update.
func (f *Form) Settings() isettings.Settings { return f.v.a.cur }

// Update applies a change (to a copy of the settings) and saves it.
func (f *Form) Update(change func(s *isettings.Settings)) { f.v.a.update(change) }

// Flush saves a pending change now (flushSettings).
func (f *Form) Flush() { f.v.a.Flush() }

// Kit is the controls' kit of the Settings tab.
func (f *Form) Kit() *controls.Kit { return f.v.k }

func (f *Form) id(id string) string { return f.page + "\x00" + id }

// H2 is the page's title.
func (f *Form) H2(title string) layout.Widget { return f.v.h2(title) }

// H3 is a heading inside the page.
func (f *Form) H3(title string) layout.Widget { return f.v.h3(title) }

// Note is a muted paragraph (.settings-note).
func (f *Form) Note(text string) layout.Widget { return f.v.note(text) }

// Muted is muted text without the note's margins.
func (f *Form) Muted(text string) layout.Widget { return f.v.muted(text) }

// Error is text in the error colour.
func (f *Form) Error(text string) layout.Widget { return f.v.errorText(text) }

// Row is a labelled row with an optional hint (Row in fields.tsx).
func (f *Form) Row(label, hint string, ws ...layout.Widget) layout.Widget {
	return f.v.row(label, hint, ws...)
}

// Stack lays widgets out one under the other (.settings-control-stack).
func (f *Form) Stack(ws ...layout.Widget) layout.Widget {
	return func(gtx C) D { return vbox(gtx, ws...) }
}

// Actions is a row of buttons (.settings-actions).
func (f *Form) Actions(ws ...layout.Widget) layout.Widget { return f.v.actions(ws...) }

// Button is a small button.
func (f *Form) Button(id, label string, variant controls.Variant, disabled bool, onClick func()) layout.Widget {
	return f.v.button(f.id(id), label, variant, disabled, onClick)
}

// Switch is a switch showing on; set gets the new state.
func (f *Form) Switch(id string, on, disabled bool, set func(bool)) layout.Widget {
	return f.v.toggle(f.id(id), on, disabled, set)
}

// Checkbox is a checkbox showing on; set gets the new state.
func (f *Form) Checkbox(id string, on, disabled bool, set func(bool)) layout.Widget {
	return f.v.checkbox(f.id(id), on, disabled, set)
}

// Number is NumberField: valid values are committed as they are typed.
func (f *Form) Number(id string, value, lo, hi, step float64, suffix string, disabled bool, commit func(float64)) layout.Widget {
	return f.v.number(f.id(id), value, lo, hi, step, suffix, disabled, commit)
}

// Text is TextField: committed on Enter or when it loses the focus if check
// returns "" for it (else check's text is shown under it).
func (f *Form) Text(id, value, placeholder string, check func(string) string, commit func(string)) layout.Widget {
	return f.v.text(f.id(id), value, placeholder, check, commit)
}

// Lines is a multi-line field saved when it loses the focus: parse returns
// what to save (nil for nothing) and the text for invalid lines.
func (f *Form) Lines(id, value, placeholder string, disabled bool, parse func(string) (save func(), errText string)) layout.Widget {
	return f.v.areaField(f.id(id), value, placeholder, disabled, parse)
}

// Select is a select of options; set gets the chosen value.
func (f *Form) Select(id, value string, options []controls.Option, disabled bool, set func(string)) layout.Widget {
	return f.v.selectField(f.id(id), value, options, disabled, set)
}

// ---- the nav ----

// allPages are Flint's own pages that apply here and the contributed ones,
// by order (byOrder: a stable sort).
func (v *view) allPages() []page {
	ps := pages()
	if v.a.unconfined != nil && v.a.unconfined.Applies {
		ps = append(ps, page{"windows", "Windows", 150})
	}
	for _, p := range contributed(v.a.s) {
		ps = append(ps, page{id: p.ID, label: p.Title, order: p.Order})
	}
	slices.SortStableFunc(ps, func(a, b page) int { return a.order - b.order })
	return ps
}

// contributedPage is the shown page when another area added it.
func (v *view) contributedPage(id string) *Page {
	for _, p := range contributed(v.a.s) {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// Form is the Form of a contributed page (nil when none has the id).
func (v *view) Form(id string) *Form {
	if p := v.contributedPage(id); p != nil {
		return &Form{v: v, page: id}
	}
	return nil
}

// Pages lists the ids of the pages in the nav, in order (for tests and
// the host).
func (a *Area) Pages() []string {
	var out []string
	for _, p := range a.view.allPages() {
		out = append(out, p.id)
	}
	return out
}

// ParseExcludes is parseExcludes (lib/settings.ts): one pattern per line →
// the patterns to save (trimmed, unique, at most 100) and the lines that
// are not valid (validExclude: no leading ! and no commas).
func ParseExcludes(text string) (patterns, invalid []string) {
	return parseLines(text, func(p string) bool {
		return p != "" && len(p) <= 200 && !strings.HasPrefix(p, "!") && !badExclude.MatchString(p)
	}, 100)
}

// PageForm is the Form of the contributed page id (nil when none has it),
// for an area's tests and its own actions.
func (a *Area) PageForm(id string) *Form { return a.view.Form(id) }

// Loaded reports whether the settings were loaded from the backend.
func (a *Area) Loaded() bool { return a.loaded }

// Section is part of one of Flint's own pages that another area adds: the
// web UI's sections of a page that belong to another feature (Settings ▸
// Agents ▸ Defined agents and Prompts are the agents area's,
// AgentDefsSection.tsx and PromptsSection.tsx in AgentsSection.tsx).
type Section struct {
	// Page is the page's id ("agents").
	Page string
	// ID names the section; a later section with the same page and id
	// replaces it until removed.
	ID string
	// Order places it among the page's own sections (SectionOrders).
	Order int
	// Rows are the section's rows, made for each frame.
	Rows func(f *Form) []layout.Widget
	// Shown, if set, runs when its page is opened or shown again.
	Shown func()
}

// The orders of the Agents page's own sections, as AgentsSection.tsx lists
// them: the CLIs' rows and their note, then (CustomAgentsSection,
// AgentDefsSection, AgentTasksSection) Orchestration, (TerminalAgentSection,
// PromptsSection, AgentReviewSection) Notifications. Sections go between
// them by Order.
const (
	AgentsOrderCLIs          = 0
	AgentsOrderDefined       = 20
	AgentsOrderOrchestration = 40
	AgentsOrderPrompts       = 60
	AgentsOrderNotifications = 80
)

// AddSection adds a section to a page of s's Settings tab. remove takes it
// away again.
func AddSection(s *shell.Shell, sec Section) (remove func()) {
	ps := &sec
	pagesMu.Lock()
	set := pageSets[s]
	if set == nil {
		set = &pageSet{}
		pageSets[s] = set
	}
	set.sections = append(set.sections, ps)
	pagesMu.Unlock()
	s.Invalidate()
	return func() {
		pagesMu.Lock()
		if set := pageSets[s]; set != nil {
			set.sections = slices.DeleteFunc(set.sections, func(x *Section) bool { return x == ps })
		}
		pagesMu.Unlock()
		s.Invalidate()
	}
}

// sections lists the sections of page, the latest of each id, by order.
func sections(s *shell.Shell, page string) []*Section {
	pagesMu.Lock()
	defer pagesMu.Unlock()
	set := pageSets[s]
	if set == nil {
		return nil
	}
	var out []*Section
	for i := len(set.sections) - 1; i >= 0; i-- {
		x := set.sections[i]
		if x.Page == page && !slices.ContainsFunc(out, func(y *Section) bool { return y.ID == x.ID }) {
			out = append(out, x)
		}
	}
	slices.Reverse(out)
	slices.SortStableFunc(out, func(a, b *Section) int { return a.Order - b.Order })
	return out
}

// withSections puts page's sections between its own parts: own are the
// page's sections with their orders.
func (v *view) withSections(page string, own []ownSection) []layout.Widget {
	var out []layout.Widget
	added := sections(v.a.s, page)
	i := 0
	for _, o := range own {
		for ; i < len(added) && added[i].Order < o.order; i++ {
			out = append(out, v.sectionRows(added[i])...)
		}
		out = append(out, o.rows()...)
	}
	for ; i < len(added); i++ {
		out = append(out, v.sectionRows(added[i])...)
	}
	return out
}

type ownSection struct {
	order int
	rows  func() []layout.Widget
}

func (v *view) sectionRows(sec *Section) []layout.Widget {
	if sec.Rows == nil {
		return nil
	}
	return sec.Rows(&Form{v: v, page: sec.Page + "\x00" + sec.ID})
}

// sectionsShown runs the Shown of page's sections.
func (v *view) sectionsShown(page string) {
	for _, sec := range sections(v.a.s, page) {
		if sec.Shown != nil {
			sec.Shown()
		}
	}
}

// SectionForm is the Form of a section of page (nil when none has the id),
// for an area's tests.
func (a *Area) SectionForm(page, id string) *Form {
	for _, sec := range sections(a.s, page) {
		if sec.ID == id {
			return &Form{v: a.view, page: page + "\x00" + id}
		}
	}
	return nil
}
