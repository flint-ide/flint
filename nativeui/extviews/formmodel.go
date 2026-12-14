package extviews

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// The data side of a form view: a port of frontend/src/features/extensions/
// formModel.ts. The checks only spare a round trip: the host checks the
// submitted values again with the same rules (host.checkField) before the
// extension sees them, and so the messages here are the host's (manifest.
// Property.Check), not the web UI's own.

// draft is what the user has typed or chosen in one field: the editor's text
// (strings, numbers, a list one entry per line, an enum's chosen value) or a
// check box.
type draft struct {
	Text string
	On   bool
}

// The longest text a field holds (protocol.md, "Form views"): 4,096 characters,
// and up to 262,144 (256 Ki) for a multiline field whose maxLength says so.
const (
	maxFieldLength     = 4096
	maxMultilineLength = 256 << 10
)

// patterns caches the compiled `^(?:pattern)$` of a property. manifest.
// Property.Check does not check a pattern on a property that was decoded from
// JSON (its compiled expression is unexported and only parseProperty sets
// it), so it is checked here.
var patterns sync.Map // string -> *regexp.Regexp or nil

func compiled(pattern string) *regexp.Regexp {
	if v, ok := patterns.Load(pattern); ok {
		re, _ := v.(*regexp.Regexp)
		return re
	}
	re, err := regexp.Compile(`^(?:` + pattern + `)$`)
	if err != nil {
		re = nil
	}
	patterns.Store(pattern, re)
	return re
}

// fieldError says why v can't be submitted for f ("" when it can), like
// host.checkField: the property's own rules, then required.
func fieldError(f FormField, v any) string {
	if err := f.Property.Check(v); err != nil {
		return err.Error()
	}
	if p := f.Property.Pattern; p != "" {
		if re := compiled(p); re != nil {
			switch x := v.(type) {
			case string:
				if !re.MatchString(x) {
					return "must match " + p
				}
			case []any:
				for _, e := range x {
					if s, ok := e.(string); ok && !re.MatchString(s) {
						return fmt.Sprintf("%q: must match %s", s, p)
					}
				}
			}
		}
	}
	if f.Required {
		switch x := v.(type) {
		case string:
			if x == "" {
				return "is required"
			}
		case []any:
			if len(x) == 0 {
				return "is required"
			}
		}
	}
	return ""
}

// valueOf is the typed value of a field's draft: the property's type decides.
// A number field's text that isn't a number stays text, so that the check
// refuses it (parseNumber in formModel.ts). A list is one entry per line,
// blank lines dropped (linesToList in schema.ts).
func valueOf(f FormField, d draft) any {
	switch f.Property.Type {
	case "boolean":
		return d.On
	case "integer", "number":
		s := strings.TrimSpace(d.Text)
		if n, err := strconv.ParseFloat(s, 64); err == nil && s != "" && !math.IsNaN(n) && !math.IsInf(n, 0) {
			return n
		}
		return d.Text
	case "array":
		list := []any{}
		for _, l := range strings.Split(d.Text, "\n") {
			if l = strings.TrimSpace(l); l != "" {
				list = append(list, l)
			}
		}
		return list
	}
	return d.Text
}

// draftOf is the draft that shows value v in field f.
func draftOf(f FormField, v any) draft {
	switch x := v.(type) {
	case bool:
		return draft{On: x}
	case float64:
		return draft{Text: strconv.FormatFloat(x, 'f', -1, 64)}
	case string:
		return draft{Text: x}
	case []any:
		parts := make([]string, 0, len(x))
		for _, e := range x {
			if s, ok := e.(string); ok {
				parts = append(parts, s)
			}
		}
		return draft{Text: strings.Join(parts, "\n")}
	}
	return draft{}
}

// initialDrafts are the drafts a form starts with: each field's value when
// its rules accept it, else its default; a secret field starts empty.
func initialDrafts(fields []FormField) []draft {
	out := make([]draft, len(fields))
	for i, f := range fields {
		if f.Secret {
			continue
		}
		v := f.Property.Default
		if f.Value != nil && fieldError(FormField{Property: f.Property}, f.Value) == "" {
			v = f.Value
		}
		out[i] = draftOf(f, v)
	}
	return out
}

// validateForm returns the reason of each field whose draft can't be
// submitted, by field id.
func validateForm(fields []FormField, drafts []draft) map[string]string {
	out := map[string]string{}
	for i, f := range fields {
		if why := fieldError(f, valueOf(f, drafts[i])); why != "" {
			out[f.Property.Key] = why
		}
	}
	return out
}

// submitValues are the values sent with form/submit: every field's, by id.
func submitValues(fields []FormField, drafts []draft) map[string]any {
	out := make(map[string]any, len(fields))
	for i, f := range fields {
		out[f.Property.Key] = valueOf(f, drafts[i])
	}
	return out
}

// fieldLabel is a field's label: its title, else its id.
func fieldLabel(f FormField) string {
	if f.Property.Title != "" {
		return f.Property.Title
	}
	return f.Property.Key
}

// capital upper-cases the first letter, for a reason shown under a field.
func capital(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return strings.ToUpper(string(r)) + s[n:]
}
