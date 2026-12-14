package extensions

import (
	"maps"
	"slices"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"

	"flint/internal/feature"
	isettings "flint/internal/settings"
	nsettings "flint/nativeui/settings"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// Settings ▸ Extensions ▸ Built-in (BuiltinExtensions.tsx,
// lib/featureToggles.ts): the optional features switched on or off in the
// "features" key. Go builds a feature only at launch, so a switch applies
// after a restart; until then the card says so.

// Builtin is an optional feature as the web UI's feature module names it
// (features/*/index.ts: optional, name, description).
type Builtin struct{ ID, Name, Description string }

// Builtins are the optional features, in the web UI's FEATURES order.
var Builtins = []Builtin{
	{"database", "Database", "PostgreSQL and ClickHouse: connections, schema browser, SQL consoles with autocomplete, result grid with local filters, row editing and EXPLAIN."},
	{"projects", "Projects", "Plan work as items above your repositories, then Delegate them to agents. A panel and a board show the items and the agent tasks behind them."},
	{"workflows", "Workflows", "Run a change through the same steps every time: agents, scripts, an independent review and your approval. A panel lists the runs, and each run is steered from one tab."},
}

// loadActive asks Go which features it built.
func (m *manager) loadActive() {
	shell.Go(m.a.s, func() ([]string, error) { return m.a.b.ActiveFeatures(), nil }, func(ids []string, _ error) {
		m.active = ids
		m.a.s.Invalidate()
	})
}

// featureOn is featureOn: an optional feature is on unless switched off.
func featureOn(t feature.Toggles, id string) bool {
	on, set := t.Enabled[id]
	return !set || on
}

// setFeature is withFeature: on removes the entry, off writes false.
func setFeature(f *nsettings.Form, id string, on bool) {
	f.Update(func(s *isettings.Settings) {
		t := feature.Section.Get(*s)
		enabled := maps.Clone(t.Enabled)
		if enabled == nil {
			enabled = map[string]bool{}
		}
		delete(enabled, id)
		if !on {
			enabled[id] = false
		}
		*s = feature.Section.With(*s, feature.Toggles{Enabled: enabled})
	})
}

func (v *manageView) builtinSection(f *nsettings.Form) []layout.Widget {
	toggles := feature.Section.Get(f.Settings())
	out := []layout.Widget{
		v.h3("Built-in"),
		v.note("Part of Flint and switched on by default. A switched-off extension isn’t started: its panel, commands, agent tools and backend are left out. Its settings and saved data are kept. Changes apply after restarting Flint."),
	}
	for _, b := range Builtins {
		on := featureOn(toggles, b.ID)
		active := slices.Contains(v.m.active, b.ID)
		state, tone := "Off", "none"
		if active {
			state, tone = "On", "ok"
		}
		badges := []layout.Widget{v.badge(state, tone)}
		if on != active {
			what := "turn off"
			if on {
				what = "turn on"
			}
			badges = append(badges, v.badge("Restart Flint to "+what, "none"))
		}
		id := b.ID
		box := v.check("builtin."+id, "", on, false, func(on bool) { setFeature(f, id, on) })
		name := func(gtx C) D { return v.k.Text(gtx, b.Name, controls.TextStyle{Size: 13, Weight: font.SemiBold}) }
		out = append(out, v.card(
			func(gtx C) D {
				return hbox(gtx, append([]layout.Widget{box, name, v.textIn("built-in", "--fg-muted", 12, false)}, badges...)...)
			},
			func(gtx C) D {
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx C) D {
					return v.k.Text(gtx, b.Description, controls.TextStyle{Size: 12, Color: v.c("--fg-muted"), Wrap: true})
				})
			},
		))
	}
	return out
}
