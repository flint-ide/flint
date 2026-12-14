package remote

import (
	"testing"

	"flint/nativeui/session"
	"flint/nativeui/session/sessiontest"
	"flint/nativeui/shell/shelltest"
)

func TestSessionRemoteFileTabs(t *testing.T) {
	s, h := shelltest.New(t, false)
	rec := sessiontest.Record(s)
	h.Do(func() { Install(s, &fake{content: "x\n", version: "v1", statVer: "v1"}) })
	rec.Wait(t, h, 1, 0)
	saved := `{"kind":"remote-file","machine":"box","folder":"/srv/app","path":"main.go"}`
	var ids []string
	h.Do(func() {
		ids = rec.Restore(s, []string{saved, `{"kind":"remote-file","machine":"bad machine!","folder":"rel","path":"x"}`}, session.Folders{}, -1)
	})
	uri := URI(Address{Machine: "box", Folder: "/srv/app", Path: "main.go"})
	if ids[0] != FileTabID(uri) || ids[1] != "" {
		t.Fatalf("ids %q", ids)
	}
	h.Do(func() {
		if got := rec.Save(s, session.Folders{}); len(got) != 1 || got[0] != saved {
			t.Errorf("saved %q", got)
		}
	})
}
