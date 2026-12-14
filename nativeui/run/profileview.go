package run

import (
	"fmt"
	"image"
	"image/color"
	"path"
	"strconv"
	"strings"

	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"

	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// profileView is a profile tab (components/profile/ProfileView.tsx and
// TopTable.tsx, with ui/src/FlameGraph.tsx): a flame graph or the top
// table of one profile file.
type profileView struct {
	a   *Area
	doc *profileDoc

	mode         controls.Segment
	fileSel      controls.Select
	typeSel      controls.Select
	search       controls.Input
	resetB, rawB controls.Button
	query        string
	focus        []int
	searchCache  Search
	searchFor    string
	searchReport *Report
	flame        flameWidget
	top          topTable
}

func newProfileView(a *Area, doc *profileDoc) *profileView {
	v := &profileView{a: a, doc: doc}
	v.mode.Value = "flame"
	v.flame.list.Axis = layout.Vertical
	v.top.list.Axis = layout.Vertical
	v.top.sort = "flat"
	v.top.rows = clicks{}
	v.top.hl = map[string]*controls.IconButton{}
	return v
}

// reportChanged: a new report has another tree; zoom paths don't carry
// over.
func (v *profileView) reportChanged() { v.focus = nil }

// Dispose deletes the profile's temporary files.
func (v *profileView) Dispose() { v.a.closeProfile(v.doc.id) }

func (v *profileView) searchResult() Search {
	r := v.doc.report
	if r != v.searchReport || v.query != v.searchFor {
		v.searchReport, v.searchFor = r, v.query
		if r == nil {
			v.searchCache = Search{Matched: map[*Frame]bool{}}
		} else {
			v.searchCache = SearchFrames(&r.Root, v.query)
		}
	}
	return v.searchCache
}

// openSource opens a function's source, when it has an absolute path.
func (v *profileView) openSource(name, file string, line int) {
	if !strings.HasPrefix(file, "/") {
		v.a.s.Toast("No source location for "+name, shell.ToastInfo)
		return
	}
	v.a.openFile(file, line)
}

func (v *profileView) Layout(gtx C) D {
	a := v.a
	shell.Fill(gtx, a.s.Color("--bg-editor"), image.Rectangle{Max: gtx.Constraints.Max})
	if v.search.Changed() {
		v.query = v.search.Text()
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(v.layoutToolbar),
		layout.Flexed(1, v.layoutBody),
	)
}

func (v *profileView) layoutToolbar(gtx C) D {
	a, doc := v.a, v.doc
	r := doc.report
	kids := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			d := v.mode.Layout(gtx, a.kit, controls.SegmentProps{Options: []controls.SegmentOption{
				{Value: "flame", Label: "Flame Graph"}, {Value: "top", Label: "Top"}}})
			return d
		}),
		gap(8),
	}
	if len(doc.files) > 1 {
		opts := make([]controls.Option, len(doc.files))
		for i, f := range doc.files {
			opts[i] = controls.Option{Value: strconv.Itoa(i), Label: f.label}
		}
		v.fileSel.Value = strconv.Itoa(doc.file)
		kids = append(kids, layout.Rigid(func(gtx C) D {
			d := v.fileSel.Layout(gtx, a.kit, controls.SelectProps{Options: opts, Size: controls.SM})
			if v.fileSel.Changed() {
				i, _ := strconv.Atoi(v.fileSel.Value)
				a.selectProfileFile(doc, i)
			}
			return d
		}), gap(8))
	}
	if r != nil && len(r.SampleTypes) > 1 {
		opts := make([]controls.Option, len(r.SampleTypes))
		for i, t := range r.SampleTypes {
			opts[i] = controls.Option{Value: t, Label: t}
		}
		v.typeSel.Value = r.SampleType
		kids = append(kids, layout.Rigid(func(gtx C) D {
			d := v.typeSel.Layout(gtx, a.kit, controls.SelectProps{Options: opts, Size: controls.SM})
			if v.typeSel.Changed() {
				a.selectSampleType(doc, v.typeSel.Value)
			}
			return d
		}), gap(8))
	}
	kids = append(kids, layout.Rigid(func(gtx C) D {
		gtx.Constraints.Max.X = gtx.Dp(200)
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return v.search.Layout(gtx, a.kit, controls.InputProps{Size: controls.SM, Placeholder: "Search functions", Icon: "search"})
	}), gap(8))
	if v.query != "" && r != nil && v.mode.Value == "flame" {
		res := v.searchResult()
		text := "no match"
		if len(res.Matched) > 0 {
			text = Percent(res.Total, r.Total) + " matched"
		}
		kids = append(kids, layout.Rigid(func(gtx C) D { return a.label(gtx, text, "--fg-muted", textSize) }), gap(8))
	}
	if v.mode.Value == "flame" {
		kids = append(kids, layout.Rigid(func(gtx C) D {
			ok, d := a.button(gtx, &v.resetB, "Reset Zoom", controls.Ghost, len(v.focus) == 0, "Reset zoom (Esc)")
			if ok {
				v.focus = nil
			}
			return d
		}))
	}
	kids = append(kids, grow())
	if r != nil {
		kids = append(kids, layout.Rigid(func(gtx C) D {
			s := ""
			if z := FrameAt(&r.Root, v.focus); z != nil && len(v.focus) > 0 {
				s = z.Name[strings.LastIndexByte(z.Name, '/')+1:] + " · "
			}
			s += r.SampleType + " " + FormatValue(r.Total, r.Unit)
			if r.DurationNs > 0 {
				s += " in " + FormatValue(r.DurationNs, "nanoseconds")
			}
			d := a.label(gtx, s, "--fg-muted", textSize)
			return d
		}), gap(8))
	}
	if doc.file < len(doc.files) {
		f := doc.files[doc.file]
		kids = append(kids, layout.Rigid(func(gtx C) D {
			ok, d := a.button(gtx, &v.rawB, "Raw .pprof", controls.Ghost, false, "Raw profile: "+f.path+" (go tool pprof)")
			if ok {
				p := f.path
				a.s.OpenMenu([]shell.MenuItem{
					{Label: "Copy Path", Hint: p, Run: func() { a.s.CopyText(p); a.s.Toast("Copied "+p, shell.ToastInfo) }},
					{Label: "Reveal in " + fileManagerName(a.s.Mac), Run: func() {
						shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.Reveal(p) }, func(_ struct{}, err error) {
							if err != nil {
								a.s.Toast(err.Error(), shell.ToastError)
							}
						})
					}},
				})
			}
			return d
		}))
	}
	return a.toolbar(gtx, kids...)
}

// fileManagerName is lib/platform.ts fileManagerName (Linux: "File Manager").
func fileManagerName(mac bool) string {
	if mac {
		return "Finder"
	}
	return "File Manager"
}

func (v *profileView) layoutBody(gtx C) D {
	a, doc := v.a, v.doc
	r := doc.report
	msg := func(s, col string) D {
		return layout.UniformInset(16).Layout(gtx, func(gtx C) D { return a.label(gtx, s, col, textSize) })
	}
	switch {
	case doc.err != "":
		return msg(doc.err, "--danger")
	case r == nil:
		if doc.loading {
			return msg("Loading profile…", "--fg-muted")
		}
		return D{Size: gtx.Constraints.Max}
	case r.Total == 0:
		return msg("The profile has no samples (the program was idle, or ran too briefly).", "--fg-muted")
	case v.mode.Value == "flame":
		return v.flame.layout(gtx, v)
	}
	return v.top.layout(gtx, v)
}

// ---------- flame graph ----------

// flameWidget is FlameGraph: an icicle graph, the root on top. A click
// zooms into a frame, Escape resets, a Mod-click or double-click opens
// the source.
type flameWidget struct {
	list   widget.List
	click  gesture.Click
	hover  image.Point
	inside bool
}

func (f *flameWidget) layout(gtx C, v *profileView) D {
	a := v.a
	r := v.doc.report
	px := gtx.Metric.PxPerDp
	width := float32(gtx.Constraints.Max.X) / px
	rects := LayoutFlame(&r.Root, v.focus, width)
	rows := LayoutDepth(rects)
	search := v.searchResult()
	searching := len(search.Matched) > 0
	pal := DarkFlame
	if !a.s.Theme.Dark {
		pal = LightFlame
	}
	height := int(float32(rows*FlameRow) * px)

	// Keys: Escape resets the zoom.
	for {
		e, ok := gtx.Event(key.FocusFilter{Target: f}, key.Filter{Focus: f, Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, ok := e.(key.Event); ok && ke.State == key.Press && len(v.focus) > 0 {
			v.focus = nil
		}
	}
	return f.list.List.Layout(gtx, 1, func(gtx C, _ int) D {
		size := image.Pt(gtx.Constraints.Max.X, max(height, 1))
		at := func(p image.Point) (FrameRect, bool) {
			return HitTest(rects, float32(p.X)/px, float32(p.Y)/px, FlameRow)
		}
		for {
			e, ok := f.click.Update(gtx.Source)
			if !ok {
				break
			}
			if e.Kind != gesture.KindClick {
				continue
			}
			gtx.Execute(key.FocusCmd{Tag: f})
			hit, ok := at(e.Position)
			if !ok {
				continue
			}
			open := e.Modifiers.Contain(key.ModShortcut) || e.NumClicks == 2
			switch {
			case open:
				v.openSource(hit.Frame.Name, hit.Frame.File, hit.Frame.Line)
			case !samePath(hit.Path, v.focus):
				v.focus = hit.Path
			}
		}
		for {
			e, ok := gtx.Event(pointer.Filter{Target: f, Kinds: pointer.Move | pointer.Enter | pointer.Leave})
			if !ok {
				break
			}
			if pe, ok := e.(pointer.Event); ok {
				f.inside = pe.Kind != pointer.Leave
				f.hover = pe.Position.Round()
			}
		}
		var hovered *FrameRect
		if f.inside {
			if h, ok := at(f.hover); ok {
				hovered = &h
			}
		}
		rowPx := float32(FlameRow) * px
		for _, rc := range rects {
			x0 := rc.X * px
			y0 := float32(rc.Depth) * rowPx
			w := max(rc.W*px-px, 0.5*px) // a 1px gap between neighbours
			rect := image.Rect(int(x0), int(y0), int(x0+w), int(y0+rowPx-px))
			matched := search.Matched[rc.Frame]
			col := FrameColor(rc.Frame.Name, pal)
			if matched {
				col = pal.Match
			}
			fillAlpha(gtx, col, FrameAlpha(searching, matched, rc.Ancestor), rect)
			if rc.W > 24 {
				charW := float32(6.2) // 11 px UI text
				label := FitLabel(ShortName(rc.Frame.Name), int((rc.W-8)/charW))
				if label != "" {
					offset(gtx, int(x0+4*px), int(y0+(rowPx-11*px*1.3)/2), func(gtx C) D {
						gtx.Constraints = layout.Exact(image.Pt(int(w-6*px), int(rowPx)))
						gtx.Constraints.Min = image.Point{}
						return a.kit.Text(gtx, label, controls.TextStyle{Size: smallSize, Color: pal.Text})
					})
				}
			}
		}
		if hovered != nil {
			x0 := hovered.X * px
			y0 := float32(hovered.Depth) * rowPx
			w := max(hovered.W*px-2*px, px)
			outline(gtx, image.Rect(int(x0+0.5*px), int(y0+0.5*px), int(x0+w), int(y0+rowPx-1.5*px)), px, a.s.Color("--fg"))
			a.s.Tooltip(frameTip(hovered.Frame, r.Root.Total, v, r.Unit, a.s.Mac))
		}
		defer clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops).Pop()
		f.click.Add(gtx.Ops)
		event.Op(gtx.Ops, f)
		return D{Size: size}
	})
}

// frameTip is the hover's details (FrameDetails).
func frameTip(fr *Frame, rootTotal int64, v *profileView, unit string, mac bool) string {
	var b strings.Builder
	b.WriteString(fr.Name)
	if fr.File != "" {
		b.WriteString("\n" + fr.File)
		if fr.Line > 0 {
			fmt.Fprintf(&b, ":%d", fr.Line)
		}
	}
	fmt.Fprintf(&b, "\nTotal %s  %s", FormatValue(fr.Total, unit), Percent(fr.Total, rootTotal))
	if len(v.focus) > 0 {
		if z := FrameAt(&v.doc.report.Root, v.focus); z != nil {
			fmt.Fprintf(&b, " · %s of zoom", Percent(fr.Total, z.Total))
		}
	}
	fmt.Fprintf(&b, "\nSelf %s  %s", FormatValue(fr.Self, unit), Percent(fr.Self, rootTotal))
	mod := "Ctrl"
	if mac {
		mod = "⌘"
	}
	b.WriteString("\nClick to zoom · " + mod + "-click or double-click opens the source")
	return b.String()
}

func samePath(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// outline strokes a rectangle w px wide.
func outline(gtx C, ri image.Rectangle, w float32, nc color.NRGBA) {
	wi := max(int(w), 1)
	shell.Fill(gtx, nc, image.Rect(ri.Min.X, ri.Min.Y, ri.Max.X, ri.Min.Y+wi))
	shell.Fill(gtx, nc, image.Rect(ri.Min.X, ri.Max.Y-wi, ri.Max.X, ri.Max.Y))
	shell.Fill(gtx, nc, image.Rect(ri.Min.X, ri.Min.Y, ri.Min.X+wi, ri.Max.Y))
	shell.Fill(gtx, nc, image.Rect(ri.Max.X-wi, ri.Min.Y, ri.Max.X, ri.Max.Y))
}

// ---------- top table ----------

// topTable is TopTable: the top functions by flat or cumulative value.
type topTable struct {
	list widget.List
	sort TopSort
	head [6]widget.Clickable
	rows clicks
	hl   map[string]*controls.IconButton
}

var topColumns = []struct {
	key   TopSort
	label string
	width unit.Dp // 0: the rest
	tip   string
}{
	{"flat", "Flat", 84, "Value spent in the function itself"},
	{"", "Flat %", 64, ""},
	{"cum", "Cum", 84, "Value of the function and everything it called"},
	{"", "Cum %", 64, ""},
	{"name", "Function", 0, ""},
	{"", "Location", 180, ""},
}

func (t *topTable) layout(gtx C, v *profileView) D {
	a := v.a
	r := v.doc.report
	q := strings.ToLower(strings.TrimSpace(v.query))
	var shown []TopEntry
	for _, e := range r.Top {
		if q == "" || strings.Contains(strings.ToLower(e.Name), q) {
			shown = append(shown, e)
		}
	}
	shown = SortTop(shown, t.sort)
	cells := func(gtx C, w func(i int) layout.Widget) D {
		var kids []layout.FlexChild
		for i, c := range topColumns {
			if c.width == 0 {
				kids = append(kids, layout.Flexed(1, w(i)))
			} else {
				width := c.width
				kids = append(kids, layout.Rigid(func(gtx C) D {
					gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(width), gtx.Constraints.Max.Y))
					return w(i)(gtx)
				}))
			}
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
	}
	header := func(gtx C) D {
		h := gtx.Dp(26)
		gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, h))
		shell.Fill(gtx, a.s.Color("--bg-sidebar"), image.Rectangle{Max: gtx.Constraints.Max})
		shell.Fill(gtx, a.s.Color("--border"), image.Rect(0, h-1, gtx.Constraints.Max.X, h))
		return cells(gtx, func(i int) layout.Widget {
			c := topColumns[i]
			return func(gtx C) D {
				col := "--fg-muted"
				if c.key != "" && c.key == t.sort {
					col = "--fg"
				}
				lbl := func(gtx C) D {
					return layout.Inset{Left: 8, Right: 8}.Layout(gtx, func(gtx C) D {
						gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
						return layout.W.Layout(gtx, func(gtx C) D { return a.bold(gtx, c.label, col, smallSize) })
					})
				}
				if c.key == "" {
					return lbl(gtx)
				}
				if t.head[i].Clicked(gtx) {
					t.sort = c.key
				}
				if t.head[i].Hovered() && c.tip != "" {
					a.s.Tooltip(c.tip)
				}
				return t.head[i].Layout(gtx, lbl)
			}
		})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(header),
		layout.Flexed(1, func(gtx C) D {
			if len(shown) == 0 {
				if q != "" {
					return a.placeholder(gtx, "No function matches")
				}
				return a.placeholder(gtx, "No samples")
			}
			return t.list.List.Layout(gtx, len(shown), func(gtx C, i int) D {
				return t.layoutRow(gtx, v, shown[i], r)
			})
		}),
	)
}

func (t *topTable) layoutRow(gtx C, v *profileView, e TopEntry, r *Report) D {
	a := v.a
	g := t.rows.get(e.Name)
	hl := t.hl[e.Name]
	if hl == nil {
		hl = new(controls.IconButton)
		t.hl[e.Name] = hl
	}
	loc := ""
	if e.File != "" {
		loc = path.Base(e.File)
		if e.Line > 0 {
			loc += ":" + strconv.Itoa(e.Line)
		}
	}
	values := []string{FormatValue(e.Flat, r.Unit), Percent(e.Flat, r.Total), FormatValue(e.Cum, r.Unit), Percent(e.Cum, r.Total), "", loc}
	n, d := a.row(gtx, g, false, func(gtx C) D {
		var kids []layout.FlexChild
		for i, c := range topColumns {
			i := i
			w := func(gtx C) D {
				return layout.Inset{Left: 8, Right: 8}.Layout(gtx, func(gtx C) D {
					switch i {
					case 4:
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx C) D { return a.mono(gtx, ShortName(e.Name), "--fg", textSize) }),
							layout.Rigid(func(gtx C) D {
								if !g.Hovered() && !hl.Hovered() {
									return D{}
								}
								gtx.Constraints.Max = image.Pt(gtx.Dp(22), gtx.Dp(rowH))
								ok, d := a.iconButton(gtx, hl, "search", "Highlight in the flame graph", false)
								if ok {
									v.search.SetText(e.Name)
									v.query = e.Name
									v.mode.Value = "flame"
								}
								return d
							}))
					case 1, 3, 5:
						return a.label(gtx, values[i], "--fg-muted", textSize)
					}
					return a.label(gtx, values[i], "--fg", textSize)
				})
			}
			if c.width == 0 {
				kids = append(kids, layout.Flexed(1, w))
			} else {
				width := c.width
				kids = append(kids, layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Dp(width)
					gtx.Constraints.Max.X = gtx.Dp(width)
					return w(gtx)
				}))
			}
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
	})
	if g.Hovered() {
		a.s.Tooltip(e.Name)
	}
	if n > 0 {
		v.openSource(e.Name, e.File, e.Line)
	}
	return d
}
