package github

import (
	"image"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/nativeui/files"
	"flint/nativeui/hand"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// LogPage is how many lines the log tab draws at first: the end of the log,
// earlier pages on request (CILogView.tsx LOG_PAGE).
const LogPage = 1000

// logTab is the failed steps' log of a run (CILogView.tsx): read-only,
// file:line references that exist in the workspace open in the editor.
type logTab struct {
	a           *Area
	root        string
	runID       int64
	jobID       int64
	label       string
	log         *CILog
	lines       []string
	err         string
	shown       int
	seq         int
	rerun, load button
	earlier     button
	list        widget.List
	links       map[[2]int]*widget.Clickable
}

func newLogTab(a *Area, root string, runID, jobID int64, label string) *logTab {
	t := &logTab{a: a, root: root, runID: runID, jobID: jobID, label: label, links: map[[2]int]*widget.Clickable{}}
	t.list.Axis = layout.Vertical
	t.Reload()
	return t
}

func (t *logTab) rootDir() string { return t.root }

// Reload reads the log again.
func (t *logTab) Reload() {
	t.seq++
	seq := t.seq
	t.err, t.shown = "", LogPage
	a := t.a
	shell.Go(a.s, func() (CILog, error) { return a.b.CILog(t.root, t.runID, t.jobID) }, func(l CILog, err error) {
		if seq != t.seq {
			return
		}
		if err != nil {
			t.err = err.Error()
			return
		}
		if l.Files == nil {
			l.Files = map[string]string{}
		}
		t.log, t.lines = &l, logLines(l.Text)
		t.links = map[[2]int]*widget.Clickable{}
	})
}

// open opens a referenced file at its line (CILogView.tsx open).
func (t *logTab) open(l PathLink) {
	mapped := t.log.Files[l.Path]
	if mapped == "" {
		t.a.s.Toast(l.Path+" is not in this workspace", shell.ToastError)
		return
	}
	t.a.s.Bus.Publish(files.OpenFileRequest{Path: ResolvePath(t.root, mapped), Line: l.Line})
}

func (t *logTab) Layout(gtx C) D {
	a := t.a
	fill(gtx, a.s.Color("--bg-editor"), image.Rectangle{Max: gtx.Constraints.Max})
	kids := []layout.FlexChild{rigid(t.toolbar)}
	switch {
	case t.err != "":
		kids = append(kids, rigid(func(gtx C) D { return a.placeholder(gtx, t.err, "--danger") }))
	case t.log == nil:
		kids = append(kids, rigid(func(gtx C) D { return a.placeholder(gtx, "Loading the log…", "") }))
	default:
		kids = append(kids, layout.Flexed(1, t.text))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
}

func (t *logTab) toolbar(gtx C) D {
	a := t.a
	d := layout.Inset{Left: 10, Right: 6}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.Y = gtx.Dp(36)
		return hrow(gtx, 6,
			layout.Flexed(1, func(gtx C) D { return a.muted(gtx, t.label) }),
			rigid(func(gtx C) D {
				d, ok := t.rerun.layout(gtx, a, "Rerun failed jobs", controls.Ghost, false)
				if t.rerun.Hovered() {
					a.s.Tooltip("Re-run the failed jobs on GitHub (asks first)")
				}
				if ok {
					a.RerunFailed(t.root, t.runID, "run "+strconv.FormatInt(t.runID, 10))
				}
				return d
			}),
			rigid(func(gtx C) D {
				d, ok := t.load.layout(gtx, a, "Reload", controls.Ghost, false)
				if ok {
					t.Reload()
				}
				return d
			}))
	})
	fill(gtx, a.s.Color("--border"), image.Rect(0, d.Size.Y-max(gtx.Dp(1), 1), gtx.Constraints.Max.X, d.Size.Y))
	return d
}

// text draws the last t.shown lines, with "Show earlier lines" or the
// truncation note above them.
func (t *logTab) text(gtx C) D {
	a := t.a
	first := max(0, len(t.lines)-t.shown)
	n := len(t.lines) - first + 1
	return layout.Inset{Left: 12, Right: 12, Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
		return material.List(a.s.Mat, &t.list).Layout(gtx, n, func(gtx C, i int) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			if i == 0 {
				switch {
				case first > 0:
					d, ok := t.earlier.layout(gtx, a, "Show "+strconv.Itoa(min(LogPage, first))+" earlier lines ("+strconv.Itoa(first)+" hidden)", controls.Ghost, false)
					if ok {
						t.shown += LogPage
					}
					return d
				case t.log.Truncated:
					return a.text(gtx, "… the start of the log is left out (it was longer than Flint keeps)", txt{color: "--fg-muted", size: 12, mono: true, wrap: true})
				}
				return D{}
			}
			return t.line(gtx, first+i-1)
		})
	})
}

func (t *logTab) line(gtx C, n int) D {
	a := t.a
	s := t.lines[n]
	if strings.HasPrefix(s, "── ") {
		return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D {
			return a.text(gtx, s, txt{color: "--fg-muted", size: 12, mono: true, bold: true, wrap: true})
		})
	}
	var links []PathLink
	for _, l := range FindPathLinks(s) {
		if t.log.Files[l.Path] != "" {
			links = append(links, l)
		}
	}
	if len(links) == 0 {
		if s == "" {
			s = " "
		}
		return a.text(gtx, s, txt{size: 12, mono: true, wrap: true})
	}
	var kids []layout.FlexChild
	pos := 0
	for i, l := range links {
		if l.Start > pos {
			seg := s[pos:l.Start]
			kids = append(kids, rigid(func(gtx C) D { return a.text(gtx, seg, txt{size: 12, mono: true}) }))
		}
		key := [2]int{n, i}
		c := t.links[key]
		if c == nil {
			c = &widget.Clickable{}
			t.links[key] = c
		}
		seg, link := s[l.Start:l.End], l
		kids = append(kids, rigid(func(gtx C) D {
			if c.Clicked(gtx) {
				t.open(link)
			}
			d := hand.Layout(gtx, c, func(gtx C) D { return a.text(gtx, seg, txt{size: 12, mono: true, color: "--accent"}) })
			if c.Hovered() {
				a.s.Tooltip(t.log.Files[link.Path])
			}
			return d
		}))
		pos = l.End
	}
	if pos < len(s) {
		rest := s[pos:]
		kids = append(kids, layout.Flexed(1, func(gtx C) D { return a.text(gtx, rest, txt{size: 12, mono: true}) }))
	}
	return layout.Flex{}.Layout(gtx, kids...)
}

// logLines splits a log into lines with tabs expanded to 8-column stops:
// the UI font has no glyph for a tab. Path links are found on these lines.
func logLines(text string) []string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if !strings.Contains(l, "\t") {
			continue
		}
		var b strings.Builder
		col := 0
		for _, r := range l {
			if r == '\t' {
				n := 8 - col%8
				b.WriteString(strings.Repeat(" ", n))
				col += n
				continue
			}
			b.WriteRune(r)
			col++
		}
		lines[i] = b.String()
	}
	return lines
}
