package agents

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	as "flint/internal/agentsession"
	"flint/internal/fuzzy"
	"flint/internal/prompts"
	"flint/nativeui/editor"
	"flint/nativeui/editor/buffer"
	"flint/nativeui/files"
	"flint/nativeui/shell"
)

func (f *fakeBackend) ListPrompts(root string) (PromptLibrary, error) {
	f.record("ListPrompts %s", root)
	f.mu.Lock()
	defer f.mu.Unlock()
	return PromptLibrary{Prompts: f.prompts, Problems: []string{"bad.md: no"}, PersonalDir: "/cfg/prompts"}, nil
}

func (f *fakeBackend) ExpandPrompt(root, name string, in PromptInput) (string, error) {
	f.record("ExpandPrompt %s %s %s %v", root, name, in.File, in.Args)
	if f.expand != nil {
		return f.expand(root, name, in)
	}
	return "expanded " + name, nil
}

func (f *fakeBackend) CreatePrompt(root string, personal bool, name string) (string, error) {
	f.record("CreatePrompt %s %v %s", root, personal, name)
	if !ValidPromptName(name) {
		return "", fmt.Errorf("invalid prompt name %q", name)
	}
	return root + "/.flint/prompts/" + name + ".md", nil
}

func (f *fakeBackend) FindFiles(roots []string, q string, limit int) (fuzzy.Result, error) {
	f.record("FindFiles %v %s %d", roots, q, limit)
	f.mu.Lock()
	defer f.mu.Unlock()
	return fuzzy.Result{Matches: f.found}, nil
}

var testPrompts = []prompts.Prompt{
	{Name: "review", Description: "Review the diff", Source: prompts.SourceBuiltin},
	{Name: "test", Description: "Write tests", Args: []string{"focus"}, Source: prompts.SourcePersonal},
	{Name: "codexonly", Description: "for review", Agent: "codex", Source: prompts.SourceProject, Untrusted: true},
}

func TestPromptLibraryLogic(t *testing.T) {
	for draft, want := range map[string]string{"/": "", "/rev": "rev", "/compact focus": "!", "x/": "!", "": "!", "/a\nb": "!"} {
		q, ok := SlashQuery(draft)
		if (want == "!") == ok || (ok && q != want) {
			t.Errorf("SlashQuery(%q) = %q %v", draft, q, ok)
		}
	}
	names := func(ps []prompts.Prompt) []string {
		var out []string
		for _, p := range ps {
			out = append(out, p.Name)
		}
		return out
	}
	if got := names(MatchPrompts(testPrompts, "REV", "claude", "claude")); !reflect.DeepEqual(got, []string{"review"}) {
		t.Errorf("claude: %v", got)
	}
	if got := names(MatchPrompts(testPrompts, "rev", "", "")); !reflect.DeepEqual(got, []string{"review", "codexonly"}) {
		t.Errorf("any agent: %v", got)
	}
	if got := names(MatchPrompts(testPrompts, "", "reviewer", "codex")); len(got) != 3 {
		t.Errorf("a defined agent on codex: %v", got)
	}
	if SourceLabel(testPrompts[0]) != "built-in" || SourceLabel(testPrompts[1]) != "personal" || SourceLabel(testPrompts[2]) != "untrusted repo" {
		t.Error("SourceLabel")
	}
	if !ValidPromptName("review-api_2") || ValidPromptName("-x") || ValidPromptName("a b") || ValidPromptName(strings.Repeat("a", 65)) {
		t.Error("ValidPromptName")
	}
	ds := []editor.Diagnostic{{From: buffer.Pos{Line: 1, Col: 6}, Severity: editor.SeverityError, Source: "gopls", Message: "bad\nthing"},
		{From: buffer.Pos{Line: 0, Col: 0}, Severity: editor.SeverityHint, Message: "h"}}
	if got := ProblemsText("x\n€€ y", ds); got != "- 2:3 error (gopls): bad\n  thing\n- 1:1 hint: h" {
		t.Errorf("ProblemsText %q", got)
	}
}

func TestMentionLogic(t *testing.T) {
	tok, ok := MentionQueryAt([]rune("see @src/ma x"), 12)
	if ok {
		t.Errorf("after a space: %+v", tok)
	}
	tok, ok = MentionQueryAt([]rune("see @src/ma.go x"), 11)
	if !ok || tok != (MentionToken{Start: 4, End: 14, Query: "src/ma"}) {
		t.Errorf("token %+v %v", tok, ok)
	}
	if _, ok := MentionQueryAt([]rune("me@host"), 7); ok {
		t.Error("an e-mail address")
	}
	if tok, ok := MentionQueryAt([]rune("(@a"), 3); !ok || tok.Query != "a" {
		t.Error("after a bracket")
	}
	text, caret := RemoveMention([]rune("see @src/ma.go x"), MentionToken{Start: 4, End: 14})
	if string(text) != "see x" || caret != 4 {
		t.Errorf("removed %q %d", string(text), caret)
	}
	items := FileMentionItems([]fuzzy.Match{{Path: "a/b.go"}, {Path: "a/b.go"}, {Path: "web/c.ts", Root: "/w", Offset: 4}, {Path: "top.md"}}, "/p")
	want := []FileMention{{ID: "/p/a/b.go", Label: "b.go", Detail: "a"}, {ID: "/w/c.ts", Label: "c.ts"}, {ID: "/p/top.md", Label: "top.md"}}
	if !reflect.DeepEqual(items, want) {
		t.Errorf("items %+v", items)
	}
}

func TestRunAndNewPrompt(t *testing.T) {
	s, h, a, b := setupWith(t, func(b *fakeBackend) { b.prompts = testPrompts })
	h.Do(func() {
		if !s.Commands.Run("agent.runPrompt") {
			t.Error("agent.runPrompt did not run")
		}
	})
	h.Eventually(t, func() bool { return len(s.PickerItems()) == 3 })
	h.Do(func() {
		it := s.PickerItems()[0]
		if it.Label != "/codexonly" || it.Detail != "for review · codex only · untrusted repo" {
			t.Errorf("row %+v", it)
		}
		s.SetPickerQuery("/rev")
	})
	h.Eventually(t, func() bool { return len(s.PickerItems()) == 2 })
	// codexonly: a chat with codex gets the filled-in prompt in its draft.
	h.Do(func() { s.PickRow(1) })
	h.Eventually(t, func() bool { return len(a.Chats()) == 1 })
	id := a.Chats()[0]
	h.Eventually(t, func() bool { return a.chats[id].view.draft() == "expanded codexonly" })
	if !b.has("ExpandPrompt /p codexonly") || !b.has("Start codex /p") {
		t.Error(b.calls)
	}
	// A prompt with args asks for them first.
	h.Do(func() {
		a.choosePrompt(testPrompts[1], func(args map[string]string) { a.RunPromptInChat(testPrompts[1], args) }, nil)
	})
	h.Eventually(t, func() bool { return a.Dialog() == "args" })
	h.Do(func() { a.closeDlg() })

	// New Prompt…
	var opened []string
	shell.Subscribe(s.Bus, func(r files.OpenFileRequest) { opened = append(opened, r.Path) })
	h.Do(func() { s.Commands.Run("agent.newPrompt") })
	h.Eventually(t, func() bool { return a.Dialog() == "prompt" })
	var ok bool
	h.Do(func() { a.CreatePrompt("/p", false, "review-api", func(x bool) { ok = x }) })
	h.Eventually(t, func() bool { return ok && len(opened) == 1 && opened[0] == "/p/.flint/prompts/review-api.md" })
	h.Do(func() { a.CreatePrompt("/p", false, "-bad", func(x bool) { ok = x }) })
	h.Eventually(t, func() bool { return !ok && len(s.Toasts()) > 0 })
}

func TestEditorInput(t *testing.T) {
	s, h, a, _ := setup(t)
	h.Do(func() {
		_, _ = s.RegisterTabKind(shell.TabKind{ID: "file"})
		_, _ = s.RegisterTabKind(shell.TabKind{ID: "file2"})
		s.OpenTab(shell.Tab{ID: "file:/p/a.go", Kind: "file", Path: "/p/a.go"})
		s.OpenTab(shell.Tab{ID: "other", Kind: "file2"})
		if got := LastFileTab(s); got != "file:/p/a.go" {
			t.Errorf("LastFileTab %q", got)
		}
		if in := a.editorInput(map[string]string{"x": "1"}); in.File != "/p/a.go" || in.Args["x"] != "1" {
			t.Errorf("input %+v", in)
		}
	})
}

func TestSlashAndMentionPickers(t *testing.T) {
	_, h, a, b := setupWith(t, func(b *fakeBackend) {
		b.prompts = testPrompts
		b.found = []fuzzy.Match{{Path: "src/main.go"}, {Path: "src/main_test.go"}}
	})
	id := startChat(t, h, a)
	v := func() *chatView { return a.chats[id].view }
	// "/": the library is read; matches for claude; Enter fills the draft.
	h.Do(func() { v().setDraft("/"); v().refreshPopups(true) })
	h.Eventually(t, func() bool { return v().slashShown() })
	h.Do(func() {
		if got := len(v().slashMatches()); got != 2 {
			t.Errorf("matches %d", got)
		}
		v().onPopupKey(keyNext)
		v().onPopupKey(keyNext) // stays on the last
		if v().slash.cursor != 1 {
			t.Errorf("cursor %d", v().slash.cursor)
		}
		v().onPopupKey(keyPrev)
		v().onPopupKey(keyPick)
	})
	h.Eventually(t, func() bool { return v().draft() == "expanded review" })
	// Esc: the draft goes as typed.
	h.Do(func() { v().setDraft("/compact"); v().refreshPopups(true) })
	h.Eventually(t, func() bool { return v().slash.lib != nil })
	h.Do(func() {
		if v().onPopupKey(keyPick) {
			t.Error("no match took Enter")
		}
		v().setDraft("/re")
		v().refreshPopups(true)
		if !v().onPopupKey(keyClose) || v().slashShown() || v().onPopupKey(keyPick) {
			t.Error("Esc did not close the picker")
		}
	})

	// "@": a debounced search; keys wait for it; Enter attaches the file.
	h.Do(func() {
		v().setDraft("look at @mai please")
		v().editor.SetCaret(12, 12)
		v().refreshPopups(true)
		if !v().mention.open || !v().onPopupKey(keyPick) || len(a.chats[id].attachments) != 0 {
			t.Error("a pending search did not swallow Enter")
		}
	})
	h.Eventually(t, func() bool { return len(v().mention.items) == 2 })
	if !b.has("FindFiles [/p] mai 20") {
		t.Error(b.calls)
	}
	h.Do(func() {
		v().refreshPopups(true)
		v().onPopupKey(keyPrev) // wraps to the last
		v().onPopupKey(keyPick)
		atts := a.chats[id].attachments
		if len(atts) != 1 || atts[0] != (as.Attachment{Path: "/p/src/main_test.go"}) || v().draft() != "look at please" {
			t.Errorf("attached %+v draft %q", atts, v().draft())
		}
		v().refreshPopups(true)
		if v().mention.open {
			t.Error("the picker stayed open")
		}
		// Not focused: no picker.
		v().setDraft("@x")
		v().editor.SetCaret(2, 2)
		v().refreshPopups(false)
		if v().mention.open {
			t.Error("open without the focus")
		}
	})
}
