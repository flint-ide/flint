package files

import (
	"sync"
	"testing"

	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

func TestFileEditorEvents(t *testing.T) {
	s, h := shelltest.New(t, false)
	b := &fakeBackend{written: map[string]string{}, trusted: true, files: map[string]string{"/p/a.go": "package a\n"}}
	h.Do(func() { Install(s, b) })
	var mu sync.Mutex
	var got []string
	note := func(v string) { mu.Lock(); got = append(got, v); mu.Unlock() }
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(got) }
	shell.Subscribe(s.Bus, func(e EditorOpened) {
		if e.Editor == nil || e.Editor.Text() != "package a\n" {
			t.Errorf("opened %+v", e)
		}
		note("opened " + e.Path)
	})
	shell.Subscribe(s.Bus, func(e Saved) { note("saved " + e.Path + " " + e.Text) })
	shell.Subscribe(s.Bus, func(e EditorClosed) { note("closed " + e.Path) })

	s.Bus.Publish(OpenFileRequest{Path: "/p/a.go"})
	h.Eventually(t, func() bool { return count() == 1 })
	s.Bus.Publish(OpenFileRequest{Path: "/p/a.go"}) // already open: no second event
	h.Do(func() {
		tab, _ := s.Tab(TabID("/p/a.go"))
		tab.Content.(shell.Saver).Save(nil)
	})
	h.Eventually(t, func() bool { return count() == 2 })
	h.Do(func() { s.CloseTab(TabID("/p/a.go")) })
	h.Eventually(t, func() bool { return count() == 3 })
	mu.Lock()
	defer mu.Unlock()
	want := []string{"opened /p/a.go", "saved /p/a.go package a\n", "closed /p/a.go"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("events %q, want %q", got, want)
		}
	}
}
