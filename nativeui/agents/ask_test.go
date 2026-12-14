package agents

import (
	"errors"
	"slices"
	"testing"

	as "flint/internal/agentsession"
	"flint/nativeui/extensions"
	"flint/nativeui/git"
)

func TestAppendToDraftAndPickChat(t *testing.T) {
	if got := AppendToDraft("hi  \n", "fix"); got != "hi\n\nfix" {
		t.Errorf("%q", got)
	}
	if AppendToDraft("", "fix") != "fix" || AppendToDraft("d", " ") != "d" {
		t.Error("empty cases")
	}
	cwds := map[string]string{"a": "/p", "b": "/q/sub", "c": "/p/x"}
	if got := PickChat("chat:b", []string{"chat:a"}, []string{"a", "b", "c"}, cwds, "/p"); got != "a" {
		t.Errorf("back history first: %q", got)
	}
	if got := PickChat("file:/p/f", nil, []string{"a", "b", "c"}, cwds, "/p"); got != "c" {
		t.Errorf("newest of the root: %q", got)
	}
	if got := PickChat("chat:b", nil, []string{"a", "b"}, cwds, ""); got != "b" {
		t.Errorf("active, any root: %q", got)
	}
	if got := PickChat("", nil, []string{"a"}, cwds, "/r"); got != "" {
		t.Errorf("none: %q", got)
	}
}

func TestFromRedactContext(t *testing.T) {
	in := []as.Attachment{{Path: "/p/a"}, {Path: "/p/b", Text: "key=1", StartLine: 2, EndLine: 3}, {Path: "/p/c", Text: "x", StartLine: 1, EndLine: 1}}
	prompt, out, ok := FromRedactContext(in, RedactContext{Prompt: "P", Attachments: []RedactSnippet{{"/p/a", ""}, {"/p/b", ""}, {"/p/c", "y"}}})
	if !ok || prompt != "P" || out[0] != in[0] || out[1] != (as.Attachment{Path: "/p/b"}) || out[2].Text != "y" || out[2].StartLine != 1 {
		t.Errorf("%v %q %+v", ok, prompt, out)
	}
	if _, _, ok := FromRedactContext(in, RedactContext{Attachments: []RedactSnippet{{"/p/a", ""}}}); ok {
		t.Error("length mismatch accepted")
	}
	if _, _, ok := FromRedactContext(in[:1], RedactContext{Attachments: []RedactSnippet{{"/p/z", ""}}}); ok {
		t.Error("path mismatch accepted")
	}
}

func TestAskStartsAChatWithThePreferredAgentAndFillsTheDraft(t *testing.T) {
	s, h, a, b := setup(t)
	var got string
	done := false
	h.Do(func() {
		if !s.Bus.Publish(AskRequest{Prompt: "Fix it", Attachments: []as.Attachment{{Path: "/p/a.go", StartLine: 1, EndLine: 2, Text: "x"}},
			Done: func(id string) { got, done = id, true }}) {
			t.Error("no subscriber")
		}
	})
	h.Eventually(t, func() bool { return done })
	if got != "s1" || !b.has("RedactContext Fix it") || !b.has("Start codex /p") {
		t.Fatalf("chat %q calls %v", got, b.calls)
	}
	h.Do(func() {
		c := a.chats["s1"]
		if c.view.draft() != "Fix it" || len(c.attachments) != 1 || s.ActiveTab() != ChatTabID("s1") {
			t.Errorf("draft %q atts %v active %s", c.view.draft(), c.attachments, s.ActiveTab())
		}
		// A second ask goes to the same chat, after the draft, and sends.
		a.Ask(AskRequest{Prompt: "And this", Send: true})
	})
	h.Eventually(t, func() bool { return b.has("Prompt s1 Fix it\n\nAnd this [/p/a.go]") })
	if b.count("Start ") != 1 {
		t.Error(b.calls)
	}
}

func TestAskLimitedToAnAgent(t *testing.T) {
	s, h, a, b := setup(t)
	id := startChat(t, h, a) // claude in /p
	done := 0
	h.Do(func() {
		a.Ask(AskRequest{Prompt: "p", Agent: "claude", Done: func(x string) {
			if x != id {
				t.Errorf("chat %q", x)
			}
			done++
		}})
	})
	h.Eventually(t, func() bool { return done == 1 })
	h.Do(func() {
		a.Ask(AskRequest{Prompt: "p", Agent: "codex", Done: func(string) { done++ }})
	})
	h.Eventually(t, func() bool { return done == 2 })
	if !b.has("Start codex /p") {
		t.Error(b.calls)
	}
	h.Do(func() {
		a.Ask(AskRequest{Prompt: "p", Agent: "gemini", Done: func(x string) {
			if x != "" {
				t.Errorf("chat %q", x)
			}
			done++
		}})
	})
	h.Eventually(t, func() bool { return done == 3 })
	h.Do(func() {
		if !slices.Contains(s.Toasts(), "This is for gemini, which isn't installed") {
			t.Error(s.Toasts())
		}
	})
}

func TestAskRedactionFailureAddsNothing(t *testing.T) {
	s, h, a, b := setup(t)
	b.redact = func(RedactContext) (RedactContext, error) { return RedactContext{}, errors.New("boom") }
	done := false
	h.Do(func() { a.Ask(AskRequest{Prompt: "p", Done: func(string) { done = true }}) })
	h.Eventually(t, func() bool { return done })
	h.Do(func() {
		if len(a.Chats()) != 0 || !slices.Contains(s.Toasts(), "Could not redact the context for the agent: boom") {
			t.Error(a.Chats(), s.Toasts())
		}
	})
}

func TestExtensionAskRequest(t *testing.T) {
	s, h, a, _ := setup(t)
	h.Do(func() {
		if !s.Bus.Publish(extensions.AskRequest{Extension: "x.y", Prompt: "Look", Attachments: []string{"/p/f.txt"}}) {
			t.Error("no subscriber")
		}
	})
	h.Eventually(t, func() bool { return len(a.Chats()) == 1 && a.chats["s1"].view.draft() == "Look" })
	h.Do(func() {
		if atts := a.chats["s1"].attachments; len(atts) != 1 || atts[0].Path != "/p/f.txt" {
			t.Error(atts)
		}
	})
}

func TestOpenTaskRequest(t *testing.T) {
	s, h, a, b := setup(t)
	b.mu.Lock()
	b.tasks = []TaskView{{ID: "t1", Agent: "claude", Worktree: "/w/t1", State: "working"}}
	b.mu.Unlock()
	// Not listed yet: listed again, then its chat starts in the worktree.
	h.Do(func() { s.Bus.Publish(OpenTaskRequest{ID: "t1"}) })
	h.Eventually(t, func() bool { return b.has("Start claude /w/t1") })
	h.Eventually(t, func() bool { return len(a.Chats()) == 1 })
	// Known with a chat: that chat is shown, none is started.
	h.Do(func() {
		s.Bus.Publish(OpenTaskRequest{ID: "t1"})
		if s.ActiveTab() != ChatTabID("s1") || b.count("Start ") != 1 {
			t.Error(s.ActiveTab(), b.calls)
		}
		s.Bus.Publish(OpenTaskRequest{ID: "gone", Missing: "Run's task is gone"})
	})
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), "Run's task is gone") })
	h.Do(func() { s.Bus.Publish(OpenTaskRequest{ID: "gone"}) })
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), TaskMissing) })
}

func TestGitChangedRelistsWhileFollowed(t *testing.T) {
	s, h, a, b := setup(t)
	h.Do(func() { s.Bus.Publish(git.Changed{Root: "/p"}) })
	h.Do(func() {})
	if b.has("ListAll") {
		t.Error("listed while no panel follows the tasks", b.calls)
	}
	b.mu.Lock()
	b.tasks = []TaskView{{ID: "t1", Agent: "claude", Worktree: "/w/t1", State: "working"}}
	b.mu.Unlock()
	h.Do(func() { a.follow(true) })
	h.Eventually(t, func() bool { return b.count("ListAll") == 1 && b.count("Changes t1") == 1 })
	h.Do(func() { s.Bus.Publish(git.Changed{Root: "/p"}) })
	h.Eventually(t, func() bool { return b.count("ListAll") == 2 && b.count("Changes t1") == 2 })
}

func TestAskAboutAFailedTask(t *testing.T) {
	_, h, a, b := setup(t)
	task := TaskView{ID: "t1", Title: "T", Agent: "claude", Worktree: "/w/t1", State: "failed", Error: "boom"}
	h.Do(func() { a.AskAboutTask(task) })
	h.Eventually(t, func() bool { c := a.chats["s1"]; return c != nil && c.view.draft() == FailurePrompt(task) })
	if b.count("Start ") != 1 || !b.has("Start claude /w/t1") {
		t.Error(b.calls)
	}
}
