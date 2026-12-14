package extensions

import (
	"testing"

	"flint/internal/extensions/host"
	"flint/internal/extensions/manifest"
	"flint/nativeui/session"
	"flint/nativeui/session/sessiontest"
	"flint/nativeui/shell/shelltest"
)

func TestSessionTabViews(t *testing.T) {
	s, h := shelltest.New(t, false)
	b := &fakeBackend{}
	b.set([]host.Info{{ID: "acme.x", Name: "Acme", Enabled: true, TabViews: []manifest.TabView{
		{ID: "acme.x.issue", Title: "Issue", View: "table", Restore: true},
		{ID: "acme.x.tmp", Title: "Tmp", View: "table"},
	}}})
	rec := sessiontest.Record(s)
	var a *Area
	h.Do(func() { a = Install(s, b) })
	rec.Wait(t, h, 1, 0)
	issue := `{"kind":"contrib","view":"acme.x.issue","key":"42","title":"Issue 42","data":{"n":42}}`
	other := `{"kind":"contrib","view":"other.y.view","key":"k","title":"Other"}`
	var ids []string
	// Restored before the extensions load: shown as not available until
	// they do.
	h.Do(func() {
		ids = rec.Restore(s, []string{issue, other, `{"kind":"contrib","view":"projects.board","key":"k","title":"T"}`}, session.Folders{}, 0)
	})
	if ids[0] != ContribTabID("acme.x.issue", "42") || ids[1] != ContribTabID("other.y.view", "k") || ids[2] != "" {
		t.Fatalf("ids %q", ids)
	}
	h.Do(func() {
		if a.tabs[ids[0]].panel != nil {
			t.Error("a panel before the extension is known")
		}
		// Not offered (not loaded yet): not saved.
		if got := rec.Save(s, session.Folders{}); len(got) != 0 {
			t.Errorf("saved %q", got)
		}
		a.Start()
	})
	h.Eventually(t, func() bool { return a.loaded && a.tabs[ids[0]].panel != nil })
	h.Do(func() {
		s.Bus.Publish(OpenTab{Extension: "acme.x", View: "acme.x.tmp", Key: "1", Title: "Tmp"})
	})
	h.Eventually(t, func() bool { return a.tabs[ContribTabID("acme.x.tmp", "1")] != nil })
	h.Do(func() {
		got := rec.Save(s, session.Folders{})
		if len(got) != 1 || got[0] != issue {
			t.Errorf("saved %q", got)
		}
	})
	if extensionOf("acme.x.issue") != "acme.x" || extensionOf("acme.issue") != "" || extensionOf("Bad.x.y") != "" {
		t.Error("extensionOf")
	}
}
