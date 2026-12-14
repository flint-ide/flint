package session

import (
	"encoding/json"
	"testing"

	"flint/internal/restore"
)

// The window fits the session to Limit; it must be the limit Go enforces.
func TestLimitMatchesRestore(t *testing.T) {
	if Limit != restore.MaxSize {
		t.Errorf("Limit = %d, restore.MaxSize = %d", Limit, restore.MaxSize)
	}
	if Budget >= Limit {
		t.Errorf("Budget %d leaves no margin under Limit %d", Budget, Limit)
	}
}

func TestParse(t *testing.T) {
	for _, raw := range []string{"", "{", `{"version":2,"tabs":[]}`, `{"version":1}`} {
		if Parse(raw) != nil {
			t.Errorf("parsed %q", raw)
		}
	}
	s := Parse(`{"version":1,"tabs":[{"kind":"file","path":"/a"},{"kind":"run"},3,` +
		`{"kind":"contrib","view":"pub.ext.view","key":"k","title":"T"},{"kind":"contrib","view":"release-notes","key":"v1","title":"N"},` +
		`{"kind":"contrib","view":"pub.ext.view","key":"","title":"T"}],` +
		`"roots":["/b",1,"rel"],"runConfigs":{"/a":"go","rel":"x","/b":""},"runConfig":"old","breakpoints":{"/a/x.go":[2,1.5,0,"3"],"rel":[1]}}`)
	if s == nil || s.Active != -1 || len(s.Tabs) != 2 || KindOf(s.Tabs[1]) != "contrib" || ViewOf(s.Tabs[1]) != "pub.ext.view" {
		t.Fatalf("parsed %+v", s)
	}
	if len(s.Roots) != 1 || s.Roots[0] != "/b" || len(s.RunConfigs) != 1 || s.RunConfigs["/a"] != "go" || s.RunConfig != "old" {
		t.Errorf("roots %v, run %v %q", s.Roots, s.RunConfigs, s.RunConfig)
	}
	if len(s.Breakpoints) != 1 || len(s.Breakpoints["/a/x.go"]) != 1 {
		t.Errorf("breakpoints %v", s.Breakpoints)
	}
	if s := Parse(`{"version":1,"active":4,"tabs":[]}`); s == nil || s.Active != 4 {
		t.Errorf("active kept as saved: %+v", s)
	}
}

func TestFolders(t *testing.T) {
	f := Folders{Roots: []string{"/p", "/q/"}}
	if f.Root() != "/p" || !f.Has("/q/") || f.Has("/x") {
		t.Error("Has")
	}
	for p, want := range map[string]bool{"/p": true, "/p/a": true, "/pa": false, "/q/b": true, "/": false} {
		if f.Inside(p) != want {
			t.Errorf("Inside(%q)", p)
		}
	}
	raw, _ := json.Marshal(TerminalTab{Kind: "terminal", Title: "t", Cwd: "/p"})
	var tt TerminalTab
	if !Decode(raw, &tt) || tt.Cwd != "/p" || string(raw) != `{"kind":"terminal","title":"t","cwd":"/p","output":""}` {
		t.Errorf("terminal %s", raw)
	}
}
