package scratch

import (
	"time"

	"flint/internal/scratch"
	"flint/nativeui/editor"
	"flint/nativeui/editor/syntax"
	"flint/nativeui/shell"
)

// languageFile is the file name a scratchpad's kind is highlighted as
// (ScratchView.tsx languageFor).
func languageFile(kind scratch.Kind) string {
	switch kind {
	case scratch.Markdown:
		return "x.md"
	case scratch.SQL:
		return "x.sql"
	}
	return "x.txt"
}

// pad is a scratchpad's tab (ScratchView.tsx): its text in an editor,
// saved once typing pauses, on Mod+S and when the tab closes.
type pad struct {
	a  *Area
	sc scratch.Scratch
	ed *editor.Editor

	loaded bool
	dirty  bool
	timer  *time.Timer
	saving bool // a save runs; another one follows it when again is set
	again  bool
	done   []func(error)
}

func newPad(a *Area, sc scratch.Scratch) *pad {
	p := &pad{a: a, sc: sc}
	s := a.s
	p.ed = editor.New(editor.Config{Theme: s.Theme, Face: s.MonoFace, Shaper: s.MonoShaper, Glyphs: s.Glyphs,
		Highlighter: syntax.ForFile(languageFile(sc.Kind))})
	shell.Go(s, func() (string, error) { return a.b.Content(sc.ID) }, func(text string, err error) {
		if err != nil {
			s.Toast(err.Error(), shell.ToastError)
			return
		}
		p.ed.SetText(text)
		p.ed.Changed() // loading isn't an edit
		p.loaded = true
	})
	return p
}

func (p *pad) Layout(gtx C) D {
	if !p.loaded {
		return p.a.s.Label(gtx, "Loading…", "--fg-muted")
	}
	d := p.ed.Layout(gtx)
	if p.ed.Changed() {
		p.dirty = true
		p.a.s.SetTabDirty(TabID(p.sc.ID), true)
		p.stopTimer()
		p.timer = time.AfterFunc(AutosaveDelay, func() { p.a.s.Post(func() { p.Save(nil) }) })
	}
	return d
}

func (p *pad) stopTimer() {
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
}

// Save stores the text (Mod+S, the autosave). Saves run one at a time, in
// order: one asked while another runs follows it with the latest text.
func (p *pad) Save(done func(error)) {
	p.stopTimer()
	if done != nil {
		p.done = append(p.done, done)
	}
	if p.saving {
		p.again = true
		return
	}
	if !p.loaded {
		p.finish(nil)
		return
	}
	p.saving = true
	text := p.ed.Text()
	p.dirty = false
	a := p.a
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.Save(p.sc.ID, text) }, func(_ struct{}, err error) {
		p.saving = false
		if err != nil {
			p.dirty = true
			a.s.Toast("Save failed: "+err.Error(), shell.ToastError)
		} else if p.ed.Text() == text {
			a.s.SetTabDirty(TabID(p.sc.ID), false)
		}
		if p.again {
			p.again = false
			p.Save(nil)
			return
		}
		p.finish(err)
	})
}

func (p *pad) finish(err error) {
	done := p.done
	p.done = nil
	for _, d := range done {
		d(err)
	}
}

// flushNow writes unsaved edits at once (quitting).
func (p *pad) flushNow() {
	if !p.dirty || !p.loaded {
		return
	}
	p.stopTimer()
	if err := p.a.b.Save(p.sc.ID, p.ed.Text()); err == nil {
		p.dirty = false
	}
}

// Dispose flushes pending edits when the tab closes.
func (p *pad) Dispose() {
	if p.dirty {
		p.Save(nil)
	}
	p.stopTimer()
}

func (p *pad) Focus() { p.ed.Focus() }

func (p *pad) FocusScope() shell.Scope {
	if p.ed.Focused() {
		return shell.ScopeEditor
	}
	return 0
}
