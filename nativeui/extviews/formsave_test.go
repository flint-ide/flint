package extviews

import (
	"strings"
	"testing"
)

// noteForm is the notes example's form tab: a title and a long multiline text
// that Save submits.
func noteForm(t *testing.T, title, text string, save bool) View {
	t.Helper()
	f := &Form{Submit: "Save", Save: save, Fields: []FormField{
		field2(t, "title", `{"type":"string","title":"Title","maxLength":200}`, false, title),
		field2(t, "text", `{"type":"string","title":"Text","maxLength":4096}`, true, text),
	}}
	f.Fields[1].Property.MaxLength = 262144 // what host.cleanField makes of maxLength 262144 on a multiline field
	return View{Kind: "form", Title: title, Form: f}
}

func field2(t *testing.T, id, schema string, multiline bool, value string) FormField {
	t.Helper()
	f := field(t, id, schema, func(f *FormField) { f.Multiline, f.Value = multiline, value })
	return f
}

func TestMultilineFieldHoldsUpTo262144(t *testing.T) {
	fv := newForm(noteForm(t, "n", "", true), callbacks{})
	title, text := fv.fields[0], fv.fields[1]
	if title.ed.MaxLen != 200 || title.ed.SingleLine != true {
		t.Errorf("title: MaxLen %d, single line %v", title.ed.MaxLen, title.ed.SingleLine)
	}
	if text.ed.MaxLen != 262144 || text.ed.SingleLine {
		t.Errorf("text: MaxLen %d, single line %v", text.ed.MaxLen, text.ed.SingleLine)
	}
	big := strings.Repeat("0123456789abcdef\n", 1500) // 25,500 characters: far past a one-line field's 4,096
	text.ed.SetText(big)
	if got := text.ed.Len(); got != len([]rune(big)) {
		t.Errorf("the editor kept %d of %d characters", got, len([]rune(big)))
	}
	if why := fieldError(text.f, valueOf(text.f, text.draft())); why != "" {
		t.Errorf("a long text is valid: %s", why)
	}
	layoutOnce(t, fv)
	// A multiline field without a maxLength, and a one-line field, stay at 4,096.
	for _, mk := range []FormField{
		field(t, "a", `{"type":"string"}`, func(f *FormField) { f.Multiline = true }),
		field(t, "b", `{"type":"string","maxLength":4096}`, nil),
	} {
		if got := editorLimit(mk); got != 4096 {
			t.Errorf("editorLimit(%v) = %d", mk.Property.Key, got)
		}
	}
	if got := editorLimit(field(t, "c", `{"type":"string","maxLength":4096}`, func(f *FormField) { f.Multiline = true; f.Property.MaxLength = 20000 })); got != 20000 {
		t.Errorf("a multiline field's maxLength 20000: %d", got)
	}
}

func TestFormSaveSubmitsAndClearsDirty(t *testing.T) {
	h := &fakeHost{result: FormResult{}}
	h.views = map[string]View{"": noteForm(t, "Welcome", "hello", true)}
	p := NewPanel(h, Spec{Ext: "example.notes", View: "example.notes.note", Title: "Note", Kind: "form", Key: "1"}, Options{Invalidate: func() {}})
	defer p.Close()
	waitView(t, p)
	layoutOnce(t, p)
	if p.Dirty() {
		t.Fatal("a form is clean as drawn")
	}
	fv := p.body.(*formView)
	fv.fields[1].ed.SetText("hello, world")
	if !p.Dirty() {
		t.Fatal("a changed value is dirty")
	}
	// The next answer shows the saved text.
	h.mu.Lock()
	h.views[""] = noteForm(t, "Welcome", "hello, world", true)
	h.mu.Unlock()
	if !p.Save() { // the Save shortcut
		t.Fatal("Save is taken by a form with save: true")
	}
	waitFor(t, "form/submit", func() bool { return h.count(func() int { return len(h.submits) }) == 1 })
	h.mu.Lock()
	got := h.submits[0]
	h.mu.Unlock()
	if got["title"] != "Welcome" || got["text"] != "hello, world" || len(got) != 2 {
		t.Errorf("values = %#v", got)
	}
	waitFor(t, "clean after an accepted submit", func() bool {
		layoutOnce(t, p)
		return !p.Dirty()
	})
	if p.body.(*formView) != fv {
		t.Error("the form's widgets are kept across the answer to a Save")
	}
	if fv.fields[1].ed.Text() != "hello, world" {
		t.Errorf("text = %q", fv.fields[1].ed.Text())
	}
}

func TestFormSaveRefusedAndNotTakenWithoutSave(t *testing.T) {
	// save: false (or absent) leaves the shortcut alone.
	fv := newForm(noteForm(t, "n", "t", false), callbacks{})
	if fv.save() {
		t.Error("a form without save takes the shortcut")
	}
	// A refused submit stays dirty and shows the reasons.
	h := &fakeHost{result: FormResult{Errors: map[string]string{"title": "is required"}}}
	h.views = map[string]View{"": noteForm(t, "n", "t", true)}
	p := NewPanel(h, Spec{Ext: "e", View: "v", Kind: "form", Key: "k"}, Options{Invalidate: func() {}})
	defer p.Close()
	waitView(t, p)
	layoutOnce(t, p)
	f := p.body.(*formView)
	f.fields[0].ed.SetText("changed")
	p.Save()
	waitFor(t, "the answer", func() bool { layoutOnce(t, p); return f.fields[0].srv == "is required" })
	if !p.Dirty() {
		t.Error("a refused Save leaves the form dirty")
	}
	// An invalid value is not sent at all.
	f.fields[0].ed.SetText("")
	f.fields[1].f.Required = true
	f.fields[1].ed.SetText("")
	n := h.count(func() int { return len(h.submits) })
	f.fields[0].f.Required = true
	p.Save()
	if h.count(func() int { return len(h.submits) }) != n {
		t.Error("required fields were checked before sending")
	}
	// A panel whose body is no form takes nothing.
	tp := newTestPanel(&fakeHost{views: map[string]View{"": mustDecode(t, docTree)}}, "tree")
	defer tp.Close()
	waitView(t, tp)
	if tp.Save() || tp.Dirty() {
		t.Error("a tree is never dirty and takes no Save")
	}
}

func TestFormRefreshKeepsDirtyFieldsAndUpdatesCleanOnes(t *testing.T) {
	fv := newForm(noteForm(t, "Old", "text", true), callbacks{})
	fv.fields[1].ed.SetText("typed") // the user edits the text
	fv.queue(noteForm(t, "New title", "text from the extension", true).Form)
	layoutOnce(t, fv)
	if fv.fields[0].ed.Text() != "New title" {
		t.Errorf("an unchanged field takes the extension's value: %q", fv.fields[0].ed.Text())
	}
	if fv.fields[1].ed.Text() != "typed" {
		t.Errorf("a changed field keeps what was typed: %q", fv.fields[1].ed.Text())
	}
	if !fv.Dirty() {
		t.Error("typed text still differs from the new baseline")
	}
	fv.fields[1].ed.SetText("text from the extension")
	if fv.Dirty() {
		t.Error("back to the drawn value")
	}
	// Other fields mean another form: not compatible.
	if fv.compatible(docForm(t).Form) {
		t.Error("different fields")
	}
}
