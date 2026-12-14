//go:build !windows

package main

import (
	"image"
	"os"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"flint/nativeui/editor"
	"flint/nativeui/editor/buffer"
	"flint/nativeui/theme"
)

// The editor-feature test hook: with SHELLDEMO_EDFEAT set, the first file
// given after the folder opens at start, with made-up data fed in the way
// Flint's language server, git and debugger ports will feed it. Values:
// "vim" turns Vim mode on; anything else ("1") leaves it off. Nothing here
// talks to a backend.
//
//	SHELLDEMO_EDFEAT=1 shelldemo dir dir/file.go
func edfeatMode() string { return os.Getenv("SHELLDEMO_EDFEAT") }

func edfeat(ed *editor.Editor) {
	mode := edfeatMode()
	if mode == "" {
		return
	}
	ed.SetVimMode(mode == "vim")
	lines := strings.Split(ed.Text(), "\n")
	// Diagnostics on the first identifier-ish runs of two lines.
	var ds []editor.Diagnostic
	for l, sev := range map[int]editor.Severity{min(3, len(lines)-1): editor.SeverityError, min(6, len(lines)-1): editor.SeverityWarning} {
		s := lines[l]
		from := len(s) - len(strings.TrimLeft(s, " \t"))
		if from == len(s) {
			continue
		}
		ds = append(ds, editor.Diagnostic{From: buffer.Pos{Line: l, Col: from}, To: buffer.Pos{Line: l, Col: len(s)},
			Severity: sev, Source: "demo", Message: "made-up diagnostic for the screenshot"})
	}
	ed.SetDiagnostics(ds)
	ed.SetGitMarks([]editor.GitMark{{Line: 1, Kind: editor.LineAdded}, {Line: 2, Kind: editor.LineAdded}, {Line: 5, Kind: editor.LineModified}, {Line: 8, Kind: editor.LineDeleted}})
	ed.SetBreakpointColumn(true)
	ed.SetBreakpoints([]int{4})
	ed.Hooks.ToggleBreakpoint = func(l int) {
		bps := ed.Breakpoints()
		for i, b := range bps {
			if b == l {
				ed.SetBreakpoints(append(bps[:i], bps[i+1:]...))
				return
			}
		}
		ed.SetBreakpoints(append(bps, l))
	}
	ed.Hooks.Complete = func(p buffer.Pos, explicit bool) {
		from := p
		s := strings.Split(ed.Text(), "\n")[p.Line]
		for from.Col > 0 && isIdent(s[from.Col-1]) {
			from.Col--
		}
		ed.ShowCompletions(from, []editor.CompletionItem{
			{Label: "Println", Type: "function", Detail: "func(a ...any) (n int, err error)", Info: "Println formats using the default formats for its operands and writes to standard output."},
			{Label: "Printf", Type: "function", Detail: "func(format string, a ...any) (n int, err error)"},
			{Label: "Print", Type: "function", Detail: "func(a ...any) (n int, err error)"},
			{Label: "Sprintf", Type: "function", Detail: "func(format string, a ...any) string"},
			{Label: "Stringer", Type: "interface", Detail: "interface"},
			{Label: "Errorf", Type: "function", Detail: "func(format string, a ...any) error"},
		}, false)
	}
	ed.Hooks.Signature = func(p buffer.Pos, explicit bool) {
		ed.ShowSignature(&editor.SignatureHelp{Signatures: []editor.Signature{{
			Label:      "Println(a ...any) (n int, err error)",
			Parameters: []editor.SignatureParam{{Start: 8, End: 16}},
		}}})
	}
}

func isIdent(b byte) bool {
	return b == '_' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
}

// vimStatus lays the editor out above a one-line status bar holding the Vim
// mode, the way Flint's status bar shows lib/vimMode.ts's label.
func vimStatus(gtx layout.Context, th *theme.Theme, sh *text.Shaper, ed *editor.Editor, label string) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, ed.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			h := gtx.Dp(22)
			gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, h))
			fill(gtx, th.Color("--bg-sidebar"))
			defer op.Offset(image.Pt(gtx.Dp(8), gtx.Dp(3))).Push(gtx.Ops).Pop()
			m := op.Record(gtx.Ops)
			paint.ColorOp{Color: th.Color("--fg-muted")}.Add(gtx.Ops)
			c := m.Stop()
			widget.Label{MaxLines: 1}.Layout(gtx, sh, font.Font{}, unit.Sp(12), "-- "+label+" --", c)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}))
}
