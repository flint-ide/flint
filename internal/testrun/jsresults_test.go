package testrun

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJSParser(t *testing.T) {
	root := jsProject(t, map[string]string{"src/a.test.js": "x\n"})
	file := filepath.Join(root, "src/a.test.js")
	line := func(format string, args ...any) string {
		return "\x1e" + strings.ReplaceAll(fmt.Sprintf(format, args...), "FILE", file) + "\n"
	}
	out := "PASS src/a.test.js\n" +
		line(`{"kind":"file","file":"FILE"}`) +
		"half a line" + line(`{"kind":"case","file":"FILE","path":["cart","adds"],"status":"passed","ms":2.5,"at":{"file":"FILE","line":3,"column":2}}`) +
		line(`{"kind":"case","file":"FILE","path":["cart","adds"],"status":"passed"}`) +
		line(`{"kind":"case","file":"FILE","path":["cart","empty","breaks"],"status":"failed","error":"\u001b[31mexpected 1\u001b[39m\n    at FILE:7:9","at":{"file":"FILE","line":7,"column":9}}`) +
		line(`{"kind":"case","file":"FILE","path":["cart","empty","breaks"],"status":"passed","again":true}`) +
		line(`{"kind":"case","file":"FILE","path":["later","one day"],"status":"skipped","note":"todo"}`) +
		line(`{"kind":"suite","file":"FILE","path":["hooks"],"status":"failed","error":"no database","at":{"file":"/not/there.js","line":1}}`) +
		line(`{"kind":"done","file":"FILE","status":"failed","ms":40}`) +
		line(`{"kind":"done","file":"FILE","project":"dom","status":"failed","error":"cannot find module"}`) +
		line(`{"kind":"file","file":"/elsewhere/b.test.js"}`) +
		line(`{"kind":"error","error":"unhandled"}`) +
		"\x1enot json\n"
	nodes, console := collect(NewJSParser(root, ""), out, 1)

	const top = "src/a.test.js"
	want := map[string]struct {
		kind   string
		test   string
		status Status
	}{
		top:                              {KindPackage, "", Failed},
		top + " › cart":                  {KindSuite, "cart", Passed},
		top + " › cart · adds":           {KindTest, "cart adds", Passed},
		top + " › cart · adds (2)":       {KindTest, "cart adds", Passed},
		top + " › cart › empty":          {KindSuite, "cart empty", Passed},
		top + " › cart › empty · breaks": {KindTest, "cart empty breaks", Passed},
		top + " › later":                 {KindSuite, "later", Skipped},
		top + " › later · one day":       {KindTest, "later one day", Skipped},
		top + " › hooks":                 {KindSuite, "hooks", Failed},
		top + " [dom]":                   {KindPackage, "", Failed},
		"Error outside the tests":        {KindPackage, "", Failed},
	}
	for id, w := range want {
		n, ok := nodes[id]
		if !ok || n.Kind != w.kind || n.Test != w.test || n.Status != w.status {
			t.Errorf("%s: %+v, want %+v", id, n, w)
		}
	}
	if len(nodes) != len(want)+1 { // the file that never finished
		t.Errorf("%d nodes: %v", len(nodes), nodes)
	}
	if n := nodes[top+" › cart · adds"]; n.ElapsedMs != 2.5 || n.File != file || n.Location == nil || n.Location.Line != 3 {
		t.Errorf("a result's details: %+v", n)
	}
	if n := nodes[top+" › hooks"]; n.Output != "no database" || n.Location != nil {
		t.Errorf("a location that doesn't exist: %+v", n)
	}
	if n := nodes[top+" › later · one day"]; n.Output != "todo" {
		t.Errorf("a skipped test's note: %+v", n)
	}
	if console != "PASS src/a.test.js\nhalf a line\x1enot json\n" {
		t.Errorf("console: %q", console)
	}
}

func TestJSParserFailureText(t *testing.T) {
	root := jsProject(t, map[string]string{"a.test.js": ""})
	file := filepath.Join(root, "a.test.js")
	nodes, _ := collect(NewJSParser(root, ""),
		"\x1e"+`{"kind":"case","file":"`+file+`","path":["x"],"status":"failed","error":"\u001b[31mexpected 1\u001b[39m","at":{"file":"`+file+`","line":7,"column":9}}`+"\n", 1)
	n := nodes["a.test.js · x"]
	if n.Status != Failed || n.Output != "expected 1" || n.Location == nil || *n.Location != (Location{Path: file, Line: 7, Column: 9}) {
		t.Errorf("failed test: %+v", n)
	}
	if f := nodes["a.test.js"]; f.Status != Failed {
		t.Errorf("a file the runner died in: %+v", f)
	}
}

// TestJSParserSomeTests: a run limited by name reports the other tests as
// skipped, and every file it looked into.
func TestJSParserSomeTests(t *testing.T) {
	root := jsProject(t, map[string]string{"a.test.js": "", "b.test.js": ""})
	msg := func(format, file string) string {
		return "\x1e" + fmt.Sprintf(format, filepath.Join(root, file)) + "\n"
	}
	out := msg(`{"kind":"file","file":"%s"}`, "a.test.js") +
		msg(`{"kind":"case","file":"%s","path":["cart","adds"],"status":"passed"}`, "a.test.js") +
		msg(`{"kind":"case","file":"%s","path":["cart","adds more"],"status":"skipped"}`, "a.test.js") +
		msg(`{"kind":"case","file":"%s","path":["other"],"status":"skipped"}`, "a.test.js") +
		msg(`{"kind":"done","file":"%s","status":"passed"}`, "a.test.js") +
		msg(`{"kind":"file","file":"%s"}`, "b.test.js") +
		msg(`{"kind":"case","file":"%s","path":["other"],"status":"skipped"}`, "b.test.js") +
		msg(`{"kind":"done","file":"%s","status":"skipped"}`, "b.test.js")
	nodes, _ := collect(NewJSParser(root, "^(?:cart adds)$"), out, 0)
	if len(nodes) != 3 || nodes["a.test.js › cart · adds"].Status != Passed || nodes["a.test.js › cart"].Status != Passed {
		t.Errorf("nodes: %+v", nodes)
	}
}

func TestJSParserMapsLinks(t *testing.T) {
	root := jsProject(t, map[string]string{"real/a.test.js": ""})
	link := filepath.Join(root, "link")
	if err := os.Symlink(filepath.Join(root, "real"), link); err != nil {
		t.Skip(err)
	}
	real, err := filepath.EvalSymlinks(link)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(real, "a.test.js")
	nodes, _ := collect(NewJSParser(link, ""), "\x1e"+`{"kind":"case","file":"`+file+`","path":["x"],"status":"passed","at":{"file":"`+file+`","line":1}}`+"\n", 0)
	n := nodes["a.test.js · x"]
	if want := filepath.Join(link, "a.test.js"); n.File != want || n.Location == nil || n.Location.Path != want {
		t.Errorf("node: %+v", n)
	}
}
