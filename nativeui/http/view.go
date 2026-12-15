package httpclient

import (
	"flint/nativeui/hand"
	"gioui.org/io/key"
	"image"
	"image/color"
	"strconv"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"flint/internal/httpfile"
	"flint/nativeui/editor"
	"flint/nativeui/editor/syntax"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// The bar above a .http editor (lib/httpEditor.ts settingsPanel) and the
// response tab (HttpResponseView.tsx). Sizes and colours follow style.css
// (.http-bar, .http-response, .http-status, .http-headers, .http-notice).

type (
	C = layout.Context
	D = layout.Dimensions
)

// ---- helpers ----

func (a *Area) text(gtx C, s, colorVar string, size unit.Sp, mono, bold bool) D {
	st := controls.TextStyle{Size: size, Mono: mono}
	if colorVar != "" {
		st.Color = a.s.Color(colorVar)
	}
	if bold {
		st.Weight = font.SemiBold
	}
	return a.kit.Text(gtx, s, st)
}

func fill(gtx C, c color.NRGBA, r image.Rectangle) {
	defer clip.Rect(r).Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

// row lays children out in a row, vertically centred, gap dp apart.
func row(gtx C, gap unit.Dp, children ...layout.FlexChild) D {
	out := make([]layout.FlexChild, 0, 2*len(children))
	for i, c := range children {
		if i > 0 && gap > 0 {
			out = append(out, layout.Rigid(layout.Spacer{Width: gap}.Layout))
		}
		out = append(out, c)
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, out...)
}

// centered draws w vertically centred in a row at least h high.
func centered(gtx C, h int, w layout.Widget) D {
	gtx.Constraints.Min.Y = 0
	m := op.Record(gtx.Ops)
	d := w(gtx)
	call := m.Stop()
	if d.Size.Y >= h {
		call.Add(gtx.Ops)
		return d
	}
	off := op.Offset(image.Pt(0, (h-d.Size.Y)/2)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
	return D{Size: image.Pt(d.Size.X, h)}
}

func grow() layout.FlexChild {
	return layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} })
}

// borderBottom draws w on bg with a 1 dp --border line under it, full width.
func (a *Area) borderBottom(gtx C, bg string, w layout.Widget) D {
	m := op.Record(gtx.Ops)
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	d := w(gtx)
	call := m.Stop()
	if bg != "" {
		fill(gtx, a.s.Color(bg), image.Rectangle{Max: d.Size})
	}
	call.Add(gtx.Ops)
	line := max(gtx.Dp(1), 1)
	fill(gtx, a.s.Color("--border"), image.Rect(0, d.Size.Y, d.Size.X, d.Size.Y+line))
	return D{Size: image.Pt(d.Size.X, d.Size.Y+line)}
}

// toneColors are the .http-status colours of a tone: text and background.
func (a *Area) toneColors(t Tone) (fg, bg color.NRGBA) {
	switch t {
	case ToneOK:
		return a.s.Color("--ok"), a.s.Color("--ok-bg")
	case ToneRedirect, ToneInfo:
		return a.s.Color("--syn-function"), a.s.Color("--info-bg")
	case ToneClientError:
		return a.s.Color("--accent"), a.s.Color("--accent-dim")
	case ToneServerError:
		return a.s.Color("--danger"), a.s.Color("--danger-bg")
	}
	return a.s.Color("--fg-muted"), a.s.Color("--bg-raised") // pending
}

// chip is .http-status: bold mono text on a rounded tint.
func (a *Area) chip(gtx C, s string, fg, bg color.NRGBA) D {
	m := op.Record(gtx.Ops)
	d := layout.Inset{Top: 1, Bottom: 1, Left: 7, Right: 7}.Layout(gtx, func(gtx C) D {
		return a.kit.Text(gtx, s, controls.TextStyle{Size: 12, Mono: true, Weight: font.SemiBold, Color: fg})
	})
	call := m.Stop()
	paint.FillShape(gtx.Ops, bg, clip.UniformRRect(image.Rectangle{Max: d.Size}, gtx.Dp(4)).Op(gtx.Ops))
	call.Add(gtx.Ops)
	return d
}

// ---- the bar above a .http editor ----

type bar struct {
	env, send controls.Button
	follow    controls.Checkbox
}

// layoutBar is the editor area's banner while a .http file's tab is
// active: environment, redirects and Send.
func (a *Area) layoutBar(gtx C) D {
	he := a.activeEditor()
	if he == nil {
		return D{}
	}
	b := &a.bar
	if b.env.Clicked() {
		a.PickEnvironment(he.path)
	}
	if b.send.Clicked() {
		a.SendAtCursor()
	}
	if b.follow.Changed() {
		a.follow = b.follow.Checked
	}
	b.follow.Checked = a.follow
	env := a.Env(he.path)
	if env == "" {
		env = "none"
	}
	keys := a.s.FormatKeys("Mod+Enter")
	return a.borderBottom(gtx, "--bg", func(gtx C) D {
		return layout.Inset{Left: 10, Right: 10, Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
			return row(gtx, 12,
				layout.Rigid(func(gtx C) D {
					return b.env.Layout(gtx, a.kit, controls.ButtonProps{Label: "env: " + env, IconEnd: "chevronsUpDown", Variant: controls.Plain, Size: controls.SM})
				}),
				layout.Rigid(func(gtx C) D { return b.follow.Layout(gtx, a.kit, controls.CheckboxProps{Label: "Follow redirects"}) }),
				grow(),
				layout.Rigid(func(gtx C) D {
					return a.text(gtx, keys+" sends the request under the cursor", "--fg-muted", 12, false, false)
				}),
				layout.Rigid(func(gtx C) D {
					return b.send.Layout(gtx, a.kit, controls.ButtonProps{Label: "Send", Icon: "play", Variant: controls.Primary, Size: controls.SM})
				}),
			)
		})
	})
}

// ---- the response tab ----

type responseTab struct {
	a    *Area
	path string

	cancel, curl, save, saveNotice controls.Button
	ask                            controls.Button
	history                        controls.Select
	headersOpen                    bool
	headersToggle                  widget.Clickable
	headersList                    widget.List

	body   *editor.Editor
	bodyID string // the response the body editor shows
}

func newResponseTab(a *Area, path string) *responseTab {
	t := &responseTab{a: a, path: path}
	t.headersList.Axis = layout.Vertical
	return t
}

// Dispose forgets the file's responses (and cancels its request).
func (t *responseTab) Dispose() { t.a.tabClosed(t.path) }

func (t *responseTab) Focus() {
	if t.body != nil {
		t.body.Focus()
	}
}

func (t *responseTab) FocusScope() shell.Scope {
	if t.body != nil && t.body.Focused() {
		return shell.ScopeEditor
	}
	return 0
}

// bodyEditor is the read-only editor of r's body, made once per response.
func (t *responseTab) bodyEditor(r *httpfile.Response) *editor.Editor {
	if t.body == nil || t.bodyID != r.ID {
		s := t.a.s
		ed := editor.New(editor.Config{Theme: s.Theme, Face: s.MonoFace, Shaper: s.MonoShaper, Glyphs: s.Glyphs,
			Highlighter: syntax.ForFile(BodyLanguagePath(r.Kind))})
		ed.ReadOnly = true
		ed.SetText(r.Body)
		ed.Changed()
		t.body, t.bodyID = ed, r.ID
	}
	return t.body
}

func (t *responseTab) Layout(gtx C) D {
	a := t.a
	v := a.view(t.path)
	// After a failed send the previous response would look like its result:
	// the error is shown alone.
	shown := v.response
	if v.err != "" {
		shown = nil
	}
	t.handle(v, shown)
	fill(gtx, a.s.Color("--bg-editor"), image.Rectangle{Max: gtx.Constraints.Max})

	children := []layout.FlexChild{layout.Rigid(func(gtx C) D { return t.toolbar(gtx, v, shown) })}
	switch {
	case v.err != "":
		children = append(children, layout.Rigid(func(gtx C) D {
			return layout.UniformInset(16).Layout(gtx, func(gtx C) D {
				return a.kit.Text(gtx, v.err, controls.TextStyle{Color: a.s.Color("--danger"), Wrap: true})
			})
		}))
	case v.response == nil && v.pending == nil:
		msg := "No response yet. Put the cursor in a request and press " + a.s.FormatKeys("Mod+Enter") + " (or click Send in the bar above the editor)."
		children = append(children, layout.Rigid(func(gtx C) D {
			return layout.UniformInset(16).Layout(gtx, func(gtx C) D {
				return a.kit.Text(gtx, msg, controls.TextStyle{Color: a.s.Color("--fg-muted"), Wrap: true})
			})
		}))
	}
	if shown != nil {
		r := shown
		children = append(children, layout.Rigid(func(gtx C) D { return t.headers(gtx, r) }))
		children = append(children, layout.Rigid(func(gtx C) D { return t.notice(gtx, r) }))
		if r.Body != "" {
			ed := t.bodyEditor(r)
			children = append(children, layout.Flexed(1, func(gtx C) D { return ed.Layout(gtx) }))
		}
	}
	layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	return D{Size: gtx.Constraints.Max}
}

// handle runs the clicks of the last frame.
func (t *responseTab) handle(v *fileView, shown *httpfile.Response) {
	a := t.a
	if t.cancel.Clicked() {
		a.CancelRequest(t.path)
	}
	if m, ok := t.ask.ClickedWith(); ok {
		a.AskAgent(t.path, m.Contain(key.ModAlt)) // ⌥-click sends it right away (HttpResponseView.tsx)
	}
	if shown == nil {
		return
	}
	if t.curl.Clicked() {
		a.CopyResponseAsCurl(shown.ID)
	}
	if t.save.Clicked() || t.saveNotice.Clicked() {
		a.SaveBody(shown)
	}
	if t.history.Changed() && t.history.Value != shown.ID {
		a.ShowResponse(t.path, t.history.Value)
	}
}

func (t *responseTab) toolbar(gtx C, v *fileView, shown *httpfile.Response) D {
	a := t.a
	var items []layout.FlexChild
	switch {
	case v.pending != nil:
		p := v.pending
		elapsed := float64(gtx.Now.Sub(p.started)) / float64(time.Millisecond)
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(100 * time.Millisecond)})
		fg, bg := a.toneColors("")
		items = append(items,
			layout.Rigid(func(gtx C) D { return a.chip(gtx, "Sending", fg, bg) }),
			layout.Flexed(1, func(gtx C) D { return a.text(gtx, p.label, "", 12, true, false) }),
			layout.Rigid(func(gtx C) D { return a.text(gtx, FormatTime(elapsed), "--fg-muted", 12, false, false) }),
			layout.Rigid(func(gtx C) D {
				return t.cancel.Layout(gtx, a.kit, controls.ButtonProps{Label: "Cancel", Variant: controls.Ghost, Size: controls.SM})
			}),
		)
	case shown != nil:
		r := shown
		fg, bg := a.toneColors(StatusTone(r.Status))
		u := r.URL
		if r.FinalURL != "" && r.FinalURL != r.URL {
			u = r.FinalURL
		}
		items = append(items,
			layout.Rigid(func(gtx C) D { return a.chip(gtx, r.StatusText, fg, bg) }),
			layout.Flexed(1, func(gtx C) D { return a.text(gtx, r.Method+" "+u, "", 12, true, false) }),
			layout.Rigid(func(gtx C) D { return a.text(gtx, FormatTime(r.TimeMs), "--fg-muted", 12, false, false) }),
			layout.Rigid(func(gtx C) D { return a.text(gtx, FormatBytes(r.Size), "--fg-muted", 12, false, false) }),
		)
		if r.ContentType != "" {
			items = append(items, layout.Rigid(func(gtx C) D { return a.text(gtx, r.ContentType, "--fg-muted", 12, false, false) }))
		}
	default:
		items = append(items, grow())
	}
	if shown != nil && len(v.history) > 1 {
		opts := make([]controls.Option, len(v.history))
		for i, h := range v.history {
			opts[i] = controls.Option{Value: h.ID, Label: HistoryLabel(h), Hint: time.UnixMilli(h.At).Format("15:04:05")}
		}
		if !t.history.IsOpen() {
			t.history.Value = shown.ID
		}
		items = append(items, layout.Rigid(func(gtx C) D {
			return t.history.Layout(gtx, a.kit, controls.SelectProps{Options: opts, Label: "history", Size: controls.SM, Align: controls.AlignEnd})
		}))
	}
	if a.CanAskAgent(t.path) {
		items = append(items, layout.Rigid(func(gtx C) D {
			d := t.ask.Layout(gtx, a.kit, controls.ButtonProps{Label: "Ask agent", Variant: controls.Ghost, Size: controls.SM})
			if t.ask.Hovered() {
				a.s.Tooltip("Send the request as written (credential headers redacted, variables not filled in), the environment's name and the response or error to the agent chat (" + altName(a.s) + "-click sends right away)")
			}
			return d
		}))
	}
	if shown != nil {
		items = append(items, layout.Rigid(func(gtx C) D {
			return t.curl.Layout(gtx, a.kit, controls.ButtonProps{Label: "Copy as curl", Variant: controls.Ghost, Size: controls.SM})
		}))
		if shown.Size > 0 {
			items = append(items, layout.Rigid(func(gtx C) D {
				return t.save.Layout(gtx, a.kit, controls.ButtonProps{Label: "Save to file", Variant: controls.Ghost, Size: controls.SM})
			}))
		}
	}
	return a.borderBottom(gtx, "--bg", func(gtx C) D {
		return layout.Inset{Left: 8, Right: 8, Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
			return centered(gtx, gtx.Dp(32), func(gtx C) D { return row(gtx, 8, items...) })
		})
	})
}

// headers is the collapsible header list (<details class="http-headers">),
// at most 40% of the tab high.
func (t *responseTab) headers(gtx C, r *httpfile.Response) D {
	a := t.a
	maxH := gtx.Constraints.Max.Y * 2 / 5
	return a.borderBottom(gtx, "", func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				if t.headersToggle.Clicked(gtx) {
					t.headersOpen = !t.headersOpen
				}
				return hand.Layout(gtx, &t.headersToggle, func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Inset{Top: 5, Bottom: 5, Left: 12, Right: 12}.Layout(gtx, func(gtx C) D {
						icon := "chevronRight"
						if t.headersOpen {
							icon = "chevronDown"
						}
						return row(gtx, 4,
							layout.Rigid(func(gtx C) D { return a.kit.Icon(gtx, icon, 12, a.s.Color("--fg-muted")) }),
							layout.Rigid(func(gtx C) D { return a.text(gtx, "Headers", "", 12, false, false) }),
							layout.Rigid(func(gtx C) D {
								return a.text(gtx, "("+strconv.Itoa(len(r.Headers))+") · "+r.Proto, "--fg-muted", 12, false, false)
							}),
						)
					})
				})
			}),
			layout.Rigid(func(gtx C) D {
				if !t.headersOpen {
					return D{}
				}
				gtx.Constraints.Max.Y = max(maxH-gtx.Dp(24), gtx.Dp(40))
				return layout.Inset{Left: 26, Right: 12, Bottom: 8}.Layout(gtx, func(gtx C) D {
					return t.headersList.Layout(gtx, len(r.Headers), func(gtx C, i int) D {
						h := r.Headers[i]
						return row(gtx, 6,
							layout.Rigid(func(gtx C) D { return a.text(gtx, h.Name+":", "--syn-property", 12, true, false) }),
							layout.Flexed(1, func(gtx C) D {
								return a.kit.Text(gtx, h.Value, controls.TextStyle{Size: 12, Mono: true, Wrap: true})
							}),
						)
					})
				})
			}),
		)
	})
}

// notice is BodyNotice: no body, a binary body, or a cut one.
func (t *responseTab) notice(gtx C, r *httpfile.Response) D {
	a := t.a
	msg, muted, save := BodyNotice(r)
	if msg == "" {
		return D{}
	}
	c := ""
	if muted {
		c = "--fg-muted"
	}
	return a.borderBottom(gtx, "", func(gtx C) D {
		return layout.Inset{Top: 6, Bottom: 6, Left: 12, Right: 12}.Layout(gtx, func(gtx C) D {
			ch := []layout.FlexChild{layout.Rigid(func(gtx C) D { return a.text(gtx, msg, c, 12, false, false) })}
			if save {
				ch = append(ch, layout.Rigid(func(gtx C) D {
					return t.saveNotice.Layout(gtx, a.kit, controls.ButtonProps{Label: "Save to file", Variant: controls.Ghost, Size: controls.SM})
				}))
			}
			return row(gtx, 6, ch...)
		})
	})
}

// BodyNotice is the line above a body (BodyNotice in HttpResponseView.tsx):
// its text, whether it is muted, and whether it offers "Save to file".
func BodyNotice(r *httpfile.Response) (msg string, muted, save bool) {
	switch {
	case r.Kind == httpfile.KindEmpty:
		return "No body", true, false
	case r.Body == "":
		what := "Binary"
		if r.Kind == httpfile.KindImage {
			what = "Image"
		}
		ct := r.ContentType
		if ct == "" {
			ct = "unknown type"
		}
		return what + " body (" + ct + ", " + FormatBytes(r.Size) + ") —", true, true
	case r.Incomplete:
		return "The body is larger than the read limit; only the first " + FormatBytes(r.Size) + " were received.", false, true
	case r.Truncated:
		return "Showing the start of " + FormatBytes(r.Size) + ".", false, true
	}
	return "", false, false
}

// altName is the Alt key as the platform calls it (lib/platform.ts modifierName).
func altName(s *shell.Shell) string {
	if s.Mac {
		return "⌥"
	}
	return "Alt"
}
