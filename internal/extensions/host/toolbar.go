package host

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"unicode/utf8"
)

// Toolbars and banners (docs/design/extension-views-without-webviews.md, A1
// and A2): controls above a declarative view and notices between them and
// its content. A control's id, a banner action's id and a message's action
// id all come back as view/action with item "". The value of a select,
// choice or text control comes back as view/action's value, checked first
// against the control Flint last drew (ViewControl).

// Limits on a toolbar and its banners.
const (
	maxControls       = 8
	maxControlID      = 64
	maxControlLabel   = 100
	maxControlValue   = 256
	maxSelectOptions  = 1000
	maxChoiceOptions  = 5
	minChoiceOptions  = 2
	maxOptionLabel    = 100
	maxOptionDescr    = 200
	maxBanners        = 3
	maxBannerActions  = 3
	maxViewCacheItems = 64
)

// ControlTypes are the kinds of toolbar control.
var ControlTypes = []string{"select", "choice", "text", "button", "filter"}

// Control is a toolbar control.
type Control struct {
	ID string `json:"id"`
	// Type is "select" (a menu), "choice" (a segmented control), "text" (a
	// one-line field), "button" or "filter" (Flint filters the loaded
	// items itself and never tells the extension).
	Type string `json:"type"`
	// Label is the accessible name, a button's tooltip and the placeholder
	// of text and filter.
	Label string `json:"label"`
	// Value is a select's, choice's or text's current value. A select's or
	// choice's value that isn't one of its options is "" (no choice).
	Value string `json:"value,omitempty"`
	// Options are a select's or a choice's.
	Options []Option `json:"options,omitempty"`
	// MaxLength is a text's longest value, in characters.
	MaxLength int `json:"maxLength,omitempty"`
	// Icon is a button's, from Flint's icon set; without one the label is
	// the button.
	Icon     string `json:"icon,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
}

// Option is an entry of a select or a choice.
type Option struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// Banner is a notice above a view's content.
type Banner struct {
	// Severity is "info", "ok", "warning" or "error": the theme's color.
	Severity string `json:"severity"`
	// Text is plain text; line breaks are kept.
	Text    string   `json:"text"`
	Actions []Action `json:"actions,omitempty"`
	// Busy draws a spinner before the text.
	Busy bool `json:"busy,omitempty"`
}

// cleanChrome cleans the toolbar and banners of a view of kind kind into out.
func cleanChrome(out *View, toolbar []Control, banners []Banner, kind string) {
	ids := map[string]bool{}
	cut := func(what string) {
		if !slices.Contains(out.Cut, what) {
			out.Cut = append(out.Cut, what)
		}
	}
	filter := false
	for _, c := range toolbar {
		if len(out.Toolbar) == maxControls {
			cut(fmt.Sprintf("toolbar controls after the first %d", maxControls))
			break
		}
		c.ID = cleanText(c.ID, maxControlID)
		c.Label = cleanText(c.Label, maxControlLabel)
		switch {
		case c.ID == "" || c.Label == "":
			cut("toolbar controls without an id or a label")
			continue
		case ids[c.ID]:
			cut("toolbar controls and banner actions with a repeated id")
			continue
		case !slices.Contains(ControlTypes, c.Type):
			cut("toolbar controls of an unknown type")
			continue
		case c.Type == "filter" && (filter || kind == "form" || kind == "chart"):
			cut("a filter in a form or a chart, or a second filter")
			continue
		}
		if !cleanControl(&c, cut) {
			continue
		}
		filter = filter || c.Type == "filter"
		ids[c.ID] = true
		out.Toolbar = append(out.Toolbar, c)
	}
	for _, b := range banners {
		if len(out.Banners) == maxBanners {
			cut(fmt.Sprintf("banners after the first %d", maxBanners))
			break
		}
		b.Text = cleanMultiline(b.Text, maxLabel)
		if b.Text == "" {
			cut("banners without text")
			continue
		}
		if !validSeverity(b.Severity) {
			b.Severity = "info"
		}
		if len(b.Actions) > maxBannerActions {
			cut(fmt.Sprintf("banner actions after the first %d", maxBannerActions))
			b.Actions = b.Actions[:maxBannerActions]
		}
		var actions []Action
		for _, a := range cleanActions(b.Actions, false) {
			if ids[a.ID] {
				cut("toolbar controls and banner actions with a repeated id")
				continue
			}
			ids[a.ID] = true
			actions = append(actions, a)
		}
		b.Actions = actions
		out.Banners = append(out.Banners, b)
	}
}

// cleanControl cleans a control of a known type; false drops it.
func cleanControl(c *Control, cut func(string)) bool {
	if c.Type != "select" && c.Type != "choice" {
		c.Options = nil
	}
	if c.Type != "text" {
		c.MaxLength = 0
	}
	if c.Type != "button" || !iconName.MatchString(c.Icon) {
		c.Icon = ""
	}
	switch c.Type {
	case "select", "choice":
		limit := maxSelectOptions
		if c.Type == "choice" {
			limit = maxChoiceOptions
		}
		c.Options = cleanOptions(c.Options, limit, cut)
		if c.Type == "choice" && len(c.Options) < minChoiceOptions {
			cut(fmt.Sprintf("choices with fewer than %d options", minChoiceOptions))
			return false
		}
		c.Value = cleanText(c.Value, maxControlValue)
		if !slices.ContainsFunc(c.Options, func(o Option) bool { return o.Value == c.Value }) {
			c.Value = ""
		}
	case "text":
		if c.MaxLength <= 0 || c.MaxLength > maxControlValue {
			c.MaxLength = maxControlValue
		}
		c.Value = cleanText(c.Value, c.MaxLength)
	default: // button, filter: no value of the extension's
		c.Value = ""
	}
	return true
}

func cleanOptions(list []Option, limit int, cut func(string)) []Option {
	out := []Option{}
	seen := map[string]bool{}
	for _, o := range list {
		if len(out) == limit {
			cut(fmt.Sprintf("options after the first %d of a select (%d of a choice)", maxSelectOptions, maxChoiceOptions))
			break
		}
		o.Value = cleanText(o.Value, maxControlValue)
		if o.Value == "" || seen[o.Value] {
			cut("options without a value or with a repeated one")
			continue
		}
		seen[o.Value] = true
		if o.Label = cleanText(o.Label, maxOptionLabel); o.Label == "" {
			o.Label = o.Value
		}
		o.Description = cleanText(o.Description, maxOptionDescr)
		out = append(out, o)
	}
	return out
}

// checkControlValue reports why value can't be sent for control c ("" when
// it can): one of a select's or choice's options, or a text within its
// length without control characters.
func checkControlValue(c Control, value string) string {
	switch c.Type {
	case "select", "choice":
		if !slices.ContainsFunc(c.Options, func(o Option) bool { return o.Value == value }) {
			return "is not one of its options"
		}
	case "text":
		if !utf8.ValidString(value) || utf8.RuneCountInString(value) > c.MaxLength || cleanText(value, c.MaxLength+1) != value {
			return fmt.Sprintf("must be one line of at most %d characters", c.MaxLength)
		}
	default:
		return "has no value"
	}
	if c.Disabled {
		return "is disabled"
	}
	return ""
}

// viewCache remembers what Flint last drew for a view, by view and tab key
// (the fields of a form, the controls of a toolbar), so what the user sends
// back is checked against what they saw.
type viewCache[T any] struct {
	mu sync.Mutex
	m  map[string]T
}

func (c *viewCache[T]) put(key string, v T, keep bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !keep {
		delete(c.m, key)
		return
	}
	if c.m == nil {
		c.m = map[string]T{}
	}
	if _, ok := c.m[key]; !ok && len(c.m) >= maxViewCacheItems {
		for k := range c.m { // any one: its view resolves again before the next use works
			delete(c.m, k)
			break
		}
	}
	c.m[key] = v
}

func (c *viewCache[T]) get(key string) (T, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.m[key]
	return v, ok
}

// ViewControl sends a toolbar control's new value (view/action with item ""
// and value) after checking it against the control Flint last drew for the
// panel (key "") or tab: a select's or choice's option, or a text within its
// length. A value Flint refuses never reaches the extension.
func (h *Host) ViewControl(ctx context.Context, id, view, key, control, value string) error {
	e, _, key, err := h.declarative(id, view, key)
	if err != nil {
		return err
	}
	toolbar, ok := e.toolbars.get(view + "\x00" + key)
	if !ok {
		return errors.New("the view has changed: refresh it and try again")
	}
	i := slices.IndexFunc(toolbar, func(c Control) bool { return c.ID == control })
	if i < 0 {
		return fmt.Errorf("%s: the view has no control %q", e.name(), cleanText(control, maxControlID))
	}
	if why := checkControlValue(toolbar[i], value); why != "" {
		return fmt.Errorf("%s: the value of %q %s", e.name(), toolbar[i].Label, why)
	}
	params := viewParams(view, key)
	params["item"], params["action"], params["value"] = "", control, value
	return e.call(ctx, h.o.CallTimeout, "view/action", params, nil)
}
