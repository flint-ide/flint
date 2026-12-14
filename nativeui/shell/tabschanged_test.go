package shell

import "testing"

func TestTabsChangedPublished(t *testing.T) {
	s := newTestShell(t, false)
	n := 0
	SubscribeDirect(s.Bus, func(TabsChanged) { n++ })
	if _, err := s.RegisterTabKind(TabKind{ID: "file"}); err != nil {
		t.Fatal(err)
	}
	s.OpenTab(Tab{ID: "file:/a", Kind: "file", Content: &testContent{}})
	s.AddTab(Tab{ID: "file:/b", Kind: "file", Content: &testContent{}})
	if n != 2 {
		t.Fatalf("opened: %d", n)
	}
	s.ActivateTab("file:/b") // the same tabs: ActiveTabChanged only
	if n != 2 {
		t.Fatalf("activated: %d", n)
	}
	s.HideTab("file:/a")
	s.CloseTab("file:/b")
	if n != 4 {
		t.Fatalf("hidden and closed: %d", n)
	}
}
