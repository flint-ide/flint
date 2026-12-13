package ext

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// input is one drawn field: how to read its value and where its error shows.
type input struct {
	f     Field
	obj   fyne.CanvasObject
	get   func() any // the typed value, as form/submit sends it
	raw   func() string
	errTx *canvas.Text
}

var hostnameRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)

// check applies the field's rules (the settings-schema keywords plus required) to a value.
func check(f Field, val any) string {
	maxLen := f.MaxLength
	if maxLen == 0 || maxLen > 4096 {
		maxLen = 4096
	}
	str := func(s string) string {
		if len([]rune(s)) > maxLen {
			return fmt.Sprintf("longer than %d characters", maxLen)
		}
		if f.Pattern != "" {
			if ok, _ := regexp.MatchString("^(?:"+f.Pattern+")$", s); !ok {
				return "doesn't match " + f.Pattern
			}
		}
		if s != "" {
			switch f.Format {
			case "hostname":
				if !hostnameRe.MatchString(s) {
					return "not a host name"
				}
			case "uri":
				if u, err := url.Parse(s); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
					return "not an http or https URL"
				}
			}
		}
		return ""
	}
	switch v := val.(type) {
	case string:
		if f.Required && strings.TrimSpace(v) == "" {
			return "required"
		}
		if len(f.Enum) > 0 {
			for _, e := range f.Enum {
				if e == v {
					return ""
				}
			}
			return "not one of the allowed values"
		}
		return str(v)
	case []string:
		if f.Required && len(v) == 0 {
			return "required"
		}
		for _, s := range v {
			if m := str(s); m != "" {
				return fmt.Sprintf("%q: %s", s, m)
			}
		}
	case float64:
		if f.Minimum != nil && v < *f.Minimum {
			return fmt.Sprintf("at least %v", *f.Minimum)
		}
		if f.Maximum != nil && v > *f.Maximum {
			return fmt.Sprintf("at most %v", *f.Maximum)
		}
		if f.Type == "integer" && v != float64(int64(v)) {
			return "a whole number"
		}
	case nil:
		return "not a number"
	}
	return ""
}

func str(v any) (string, bool) { s, ok := v.(string); return s, ok }

func newInput(f Field) *input {
	in := &input{f: f}
	initial := f.Value
	if initial == nil {
		initial = f.Default
	}
	if f.Secret { // Flint drops value and default: a secret field always starts empty
		initial = nil
	}
	switch {
	case f.Type == "boolean":
		c := widget.NewCheck(f.Title, nil)
		b, _ := initial.(bool)
		c.SetChecked(b)
		in.obj, in.get = c, func() any { return c.Checked }
		in.raw = func() string { return fmt.Sprint(c.Checked) }
	case f.Type == "string" && len(f.Enum) > 0:
		s := widget.NewSelect(f.Enum, nil)
		if v, ok := str(initial); ok && v != "" {
			s.SetSelected(v)
		} else {
			s.SetSelected(f.Enum[0])
		}
		in.obj, in.get = s, func() any { return s.Selected }
		in.raw = func() string { return s.Selected }
	case f.Type == "string" || f.Type == "array":
		var e *widget.Entry
		switch {
		case f.Secret:
			e = widget.NewPasswordEntry()
		case f.Multiline || f.Type == "array":
			e = widget.NewMultiLineEntry()
			e.SetMinRowsVisible(4)
		default:
			e = widget.NewEntry()
		}
		e.SetPlaceHolder(f.Placeholder)
		if v, ok := str(initial); ok {
			e.SetText(v)
		}
		if a, ok := initial.([]any); ok {
			var ls []string
			for _, x := range a {
				ls = append(ls, fmt.Sprint(x))
			}
			e.SetText(strings.Join(ls, "\n"))
		}
		in.obj, in.raw = e, func() string { return e.Text }
		if f.Type == "array" { // Flint's list editor is one item per row; here one per line
			in.get = func() any {
				var out []string
				for _, l := range strings.Split(e.Text, "\n") {
					if l = strings.TrimSpace(l); l != "" {
						out = append(out, l)
					}
				}
				if out == nil {
					out = []string{}
				}
				return out
			}
		} else {
			in.get = func() any { return e.Text }
		}
	default: // integer, number
		e := widget.NewEntry()
		e.SetPlaceHolder(f.Placeholder)
		if n, ok := initial.(float64); ok {
			e.SetText(strconv.FormatFloat(n, 'f', -1, 64))
		}
		in.obj, in.raw = e, func() string { return e.Text }
		in.get = func() any {
			n, err := strconv.ParseFloat(strings.TrimSpace(e.Text), 64)
			if err != nil {
				return nil
			}
			return n
		}
	}
	in.errTx = canvas.NewText("", theme.Color(theme.ColorNameError))
	in.errTx.TextSize = 11
	in.errTx.Hide()
	return in
}

func (in *input) setError(msg string) {
	in.errTx.Text = msg
	in.errTx.Color = current().Color(theme.ColorNameError, theme.VariantDark)
	if msg == "" {
		in.errTx.Hide()
	} else {
		in.errTx.Show()
	}
	in.errTx.Refresh()
}

// NewForm draws a form view model. Submit checks every field first and only calls the
// extension (form/submit) when all pass; its answer's errors show under the fields.
func NewForm(v View, h Host) fyne.CanvasObject {
	if len(v.Fields) > 50 {
		v.Fields = v.Fields[:50]
	}
	var ins []*input
	box := container.NewVBox()
	if v.Description != "" {
		d := widget.NewLabel(v.Description)
		d.Wrapping = fyne.TextWrapWord
		box.Add(d)
	}
	for _, f := range v.Fields {
		in := newInput(f)
		ins = append(ins, in)
		title := f.Title
		if title == "" {
			title = f.ID
		}
		if f.Required {
			title += " *"
		}
		if f.Type != "boolean" {
			lbl := widget.NewLabelWithStyle(title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
			box.Add(lbl)
		}
		box.Add(in.obj)
		if f.Description != "" {
			dl := widget.NewLabel(f.Description)
			dl.Importance = widget.LowImportance
			dl.Wrapping = fyne.TextWrapWord
			box.Add(dl)
		}
		box.Add(in.errTx)
	}
	formErr := canvas.NewText("", theme.Color(theme.ColorNameError))
	formErr.Hide()
	status := widget.NewLabel("")
	submit := v.Submit
	if submit == "" {
		submit = "Submit"
	}
	var btn *widget.Button
	btn = widget.NewButton(submit, func() {
		vals := map[string]any{}
		bad := false
		for _, in := range ins {
			val := in.get()
			if msg := check(in.f, val); msg != "" {
				in.setError(msg)
				bad = true
				continue
			}
			in.setError("")
			vals[in.f.ID] = val
		}
		formErr.Hide()
		status.SetText("")
		if bad {
			return // nothing is sent while a value fails its rules
		}
		btn.Disable()
		go func() {
			res := h.Submit(vals)
			fyne.Do(func() {
				btn.Enable()
				for _, in := range ins {
					in.setError(res.Errors[in.f.ID])
				}
				if res.Error != "" {
					formErr.Text = res.Error
					formErr.Color = current().Color(theme.ColorNameError, theme.VariantDark)
					formErr.Show()
					formErr.Refresh()
				}
				if len(res.Errors) == 0 && res.Error == "" {
					m := res.Message
					if m == "" {
						m = "Done."
					}
					status.SetText(m)
				}
			})
		}()
	})
	btn.Importance = widget.HighImportance
	box.Add(formErr)
	box.Add(container.NewHBox(btn, status))
	return container.NewVScroll(container.NewPadded(box))
}
