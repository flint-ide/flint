package editor

// Signature help (lib/lsp.ts signatureField and signatureTooltip): after a
// trigger character is typed (( and , until the server names its own,
// SetSignatureTriggers), while it is open and the cursor moves, and on
// Mod-Shift-Space, the editor asks Hooks.Signature; the host answers with
// ShowSignature. The tooltip sits above the cursor: the signature with the
// active parameter in --accent (bold in the web UI, which has a bold face),
// "n/m" when there are overloads, and the parameter's (or signature's)
// documentation below a --border line in --fg-muted. Escape closes it.

import (
	"strconv"
	"strings"

	"gioui.org/layout"

	"flint/nativeui/editor/buffer"
)

// SignatureHelp is the language server's answer (internal/lsp SignatureHelp).
type SignatureHelp struct {
	Signatures      []Signature
	ActiveSignature int
	ActiveParameter int
}

// Signature is one overload; parameter offsets are byte offsets into Label
// (the host converts LSP's UTF-16 offsets).
type Signature struct {
	Label         string
	Documentation string
	Parameters    []SignatureParam
}

// SignatureParam is one parameter's place in the label.
type SignatureParam struct {
	Start, End    int
	Documentation string
}

type sigState struct {
	help     *SignatureHelp
	pos      buffer.Pos
	asked    bool
	askedAt  buffer.Pos
	triggers string
	version  uint64
}

// SetSignatureTriggers replaces the characters after which signature help
// is asked for (the server's own, lib/lsp.ts triggers).
func (e *Editor) SetSignatureTriggers(chars []string) {
	e.sig.triggers = strings.Join(chars, "")
}

func (e *Editor) sigTriggers() string {
	if e.sig.triggers == "" {
		return "(,"
	}
	return e.sig.triggers
}

// ShowSignature answers Hooks.Signature for the position last asked about;
// nil (or no signatures) closes the tooltip. An answer for a position the
// cursor has left is dropped.
func (e *Editor) ShowSignature(help *SignatureHelp) {
	if help == nil || len(help.Signatures) == 0 {
		e.sig.help = nil
		return
	}
	h := e.doc.PrimaryCursor().Head
	if e.sig.asked && e.sig.askedAt != h {
		return
	}
	cp := *help
	e.sig.help, e.sig.pos = &cp, h
}

// SignatureShown returns the shown signature's label, its active parameter,
// and false when none is shown.
func (e *Editor) SignatureShown() (label, active string, ok bool) {
	s := e.sig.help
	if s == nil {
		return "", "", false
	}
	sig := s.Signatures[0]
	if s.ActiveSignature >= 0 && s.ActiveSignature < len(s.Signatures) {
		sig = s.Signatures[s.ActiveSignature]
	}
	b, a, _ := signatureParts(sig, s.ActiveParameter)
	_ = b
	return sig.Label, a, true
}

// signatureParts splits a label around its active parameter (lib/lspText.ts).
func signatureParts(sig Signature, active int) (before, act, after string) {
	if active < 0 || active >= len(sig.Parameters) {
		return sig.Label, "", ""
	}
	p := sig.Parameters[active]
	if p.End <= p.Start || p.End > len(sig.Label) || p.Start < 0 {
		return sig.Label, "", ""
	}
	return sig.Label[:p.Start], sig.Label[p.Start:p.End], sig.Label[p.End:]
}

func (e *Editor) typedSignature(s string) {
	if e.Hooks.Signature == nil || s == "" {
		return
	}
	if strings.ContainsRune(e.sigTriggers(), []rune(s)[len([]rune(s))-1]) {
		h := e.doc.PrimaryCursor().Head
		e.sig.asked, e.sig.askedAt = true, h
		e.Hooks.Signature(h, false)
	}
}

// sigFollow keeps an open tooltip in step with the cursor.
func (e *Editor) sigFollow() {
	if e.sig.help == nil || e.Hooks.Signature == nil {
		return
	}
	h := e.doc.PrimaryCursor().Head
	if h != e.sig.askedAt {
		e.sig.asked, e.sig.askedAt = true, h
		e.Hooks.Signature(h, false)
	}
}

func (e *Editor) drawSignature(gtx layout.Context) {
	s := e.sig.help
	if s == nil {
		return
	}
	sig := s.Signatures[0]
	if s.ActiveSignature >= 0 && s.ActiveSignature < len(s.Signatures) {
		sig = s.Signatures[s.ActiveSignature]
	}
	fg, muted, acc := e.th.Color("--fg"), e.th.Color("--fg-muted"), e.th.Color("--accent")
	before, active, after := signatureParts(sig, s.ActiveParameter)
	segs := []popSeg{{text: expandTabs(before, e.tabWidth), c: fg}}
	if active != "" {
		segs = append(segs, popSeg{text: active, c: acc}, popSeg{text: expandTabs(after, e.tabWidth), c: fg})
	}
	if len(s.Signatures) > 1 {
		segs = append(segs, popSeg{text: "  " + strconv.Itoa(s.ActiveSignature+1) + "/" + strconv.Itoa(len(s.Signatures)), c: muted})
	}
	lines := []popLine{{segs: segs}}
	doc := sig.Documentation
	if s.ActiveParameter >= 0 && s.ActiveParameter < len(sig.Parameters) && sig.Parameters[s.ActiveParameter].Documentation != "" {
		doc = sig.Parameters[s.ActiveParameter].Documentation
	}
	if doc != "" {
		cols := int(640 * e.pxPerDp / e.ls.cellW)
		lines = append(lines, popLine{sep: true})
		dl := wrapText(stripFences(doc), cols, e.tabWidth)
		if maxRows := int(120 * e.pxPerDp / e.lineH); len(dl) > maxRows {
			dl = append(dl[:max(1, maxRows-1)], "…")
		}
		for _, l := range dl {
			lines = append(lines, popLine{segs: []popSeg{{text: l, c: muted}}})
		}
	}
	r := e.PosRect(e.sig.pos)
	box, _ := e.drawPopup(gtx.Ops, lines, float32(r.Min.X), float32(r.Min.Y), true, 10*e.pxPerDp, 5*e.pxPerDp, 0)
	e.popups = append(e.popups, popupArea{r: box, kind: popSignature})
}
