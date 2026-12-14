package run

import (
	"strings"
	"testing"

	"gioui.org/io/key"

	"flint/internal/runconfig"
	"flint/internal/testrun"
	"flint/nativeui/editor"
	"flint/nativeui/files"
	"flint/nativeui/shell"
)

func TestGoMainLine(t *testing.T) {
	if got := GoMainLine("package main\n\nimport \"fmt\"\n\nfunc main() {\n}\n"); got != 5 {
		t.Fatalf("line %d", got)
	}
	if GoMainLine("package lib\n\nfunc main() {}\n") != 0 || GoMainLine("package main\n\nfunc mainly() {}\n") != 0 {
		t.Fatal("not a program")
	}
	if !IsGoProgramFile("/r/main.go") || IsGoProgramFile("/r/main_test.go") || IsGoProgramFile("/r/a.py") {
		t.Fatal("IsGoProgramFile")
	}
}

func TestMainConfigFor(t *testing.T) {
	saved := []runconfig.Config{{ID: "srv", Name: "Server", Type: runconfig.TypeGo, Package: "./cmd/srv"}}
	if c, ok := MainConfigFor("/r", "/r/cmd/srv/main.go", saved); !ok || c.ID != "srv" {
		t.Fatalf("existing: %+v", c)
	}
	c, ok := MainConfigFor("/r", "/r/cmd/tool/main.go", saved)
	if !ok || c.ID != "detected:go-main:./cmd/tool" || c.Name != "tool" || c.Package != "." || c.Cwd != "cmd/tool" {
		t.Fatalf("new: %+v", c)
	}
	if c, _ := MainConfigFor("/r/app", "/r/app/main.go", nil); c.Name != "app" || c.Cwd != "" || c.ID != "detected:go-main:." {
		t.Fatalf("root: %+v", c)
	}
	if _, ok := MainConfigFor("/r", "/elsewhere/main.go", nil); ok {
		t.Fatal("outside")
	}
}

func TestTestMarksInTheGutter(t *testing.T) {
	s, h, a, f := setup(t)
	f.marks = []testrun.Mark{{Line: 1, Kind: "file"}, {Line: 3, Kind: "test", Name: "TestA"}}
	const p = "/r/p/x_test.go"
	var ed *editor.Editor
	h.Do(func() {
		if _, err := s.RegisterTabKind(shell.TabKind{ID: files.TabKind}); err != nil {
			t.Fatal(err)
		}
		ed = openEditor(s, p, "package p\n\nfunc TestA(t *testing.T) {\n}\n")
	})
	h.Eventually(t, func() bool { return len(ed.GutterMarks(MarksOwner)) == 2 })
	h.Do(func() {
		ms := ed.GutterMarks(MarksOwner)
		if ms[0].Line != 0 || ms[0].Shape != editor.MarkRun || ms[1].Line != 2 || !strings.HasPrefix(ms[1].Tooltip, "Run TestA (") {
			t.Errorf("marks %+v", ms)
		}
		if !strings.HasPrefix(ms[0].Tooltip, "Run tests in file (Alt-click: whole package, Shift-click: debug") {
			t.Errorf("file tooltip %q", ms[0].Tooltip)
		}
		ms[1].Click(0, 0)
	})
	h.Eventually(t, func() bool { return len(f.called("StartTests")) == 1 })
	if got := f.called("StartTests")[0]; got != "StartTests id1 go [/r/p]  [TestA]" {
		t.Fatalf("test click %q", got)
	}
	// Results change the mark.
	h.Do(func() {
		s.Bus.Publish(Event{ID: "id1", Tests: []testrun.Node{{ID: "n1", Test: "TestA", Status: testrun.Failed, Dir: "/r/p"}}})
	})
	h.Do(func() {
		m := ed.GutterMarks(MarksOwner)[1]
		if m.Shape != editor.MarkFailed || m.Color != "--danger" || !strings.Contains(m.Tooltip, "last run: failed") {
			t.Errorf("after the run %+v", m)
		}
		// Alt-click on the file mark: the package; Shift: debug.
		ed.GutterMarks(MarksOwner)[0].Click(0, key.ModAlt)
	})
	h.Eventually(t, func() bool { return len(f.called("StartTests")) == 2 })
	if got := f.called("StartTests")[1]; got != "StartTests id2 go [/r/p]  []" {
		t.Fatalf("package %q", got)
	}
	h.Do(func() {
		if m := ed.GutterMarks(MarksOwner)[1]; m.Shape != editor.MarkRun {
			t.Errorf("a new run resets the marks: %+v", m)
		}
		ed.GutterMarks(MarksOwner)[1].Click(0, key.ModShift)
	})
	h.Eventually(t, func() bool { return len(f.called("DebugStartTest")) == 1 })
	// Edits find the marks again; closing forgets the editor.
	n := len(f.called("TestMarks"))
	h.Do(func() { s.Bus.Publish(files.Edited{Path: p, Editor: ed}) })
	h.Eventually(t, func() bool { return len(f.called("TestMarks")) > n })
	h.Do(func() {
		s.Bus.Publish(files.EditorClosed{Path: p})
	})
	h.Do(func() {
		if a.markEds[p] != nil {
			t.Error("still tracked")
		}
	})
}

func TestMainMarkInTheGutter(t *testing.T) {
	s, h, a, f := setup(t)
	const p = "/r/cmd/srv/main.go"
	var ed *editor.Editor
	h.Do(func() {
		if _, err := s.RegisterTabKind(shell.TabKind{ID: files.TabKind}); err != nil {
			t.Fatal(err)
		}
		ed = openEditor(s, p, "package main\n\nfunc main() {\n}\n")
	})
	h.Do(func() {
		ms := ed.GutterMarks(MarksOwner)
		if len(ms) != 1 || ms[0].Line != 2 || ms[0].Tooltip != "Run program (Shift-click: debug, right click: more)" {
			t.Errorf("marks %+v", ms)
		}
		menu := a.MainMenu(p)
		var labels []string
		for _, m := range menu {
			labels = append(labels, m.Label)
		}
		if got := strings.Join(labels, "|"); got != "Run 'Server'|Debug 'Server'||Edit Run Configuration 'Server'…" {
			t.Errorf("menu %q", got)
		}
		ms[0].Click(0, 0)
	})
	h.Eventually(t, func() bool { return len(f.called("Start ")) == 1 })
	if got := f.called("Start ")[0]; !strings.HasPrefix(got, "Start id1 /r srv") {
		t.Fatalf("run %q", got)
	}
	// Removing func main removes the mark.
	h.Do(func() {
		ed.SetText("package main\n")
		s.Bus.Publish(files.Edited{Path: p, Editor: ed})
	})
	h.Do(func() {
		if ms := ed.GutterMarks(MarksOwner); len(ms) != 0 {
			t.Errorf("marks %+v", ms)
		}
		// Outside the workspace: no menu.
		if len(a.MainMenu("/elsewhere/main.go")) != 0 {
			t.Error("menu outside the workspace")
		}
	})
}

func TestTreeMenuEntries(t *testing.T) {
	_, h, a, f := setup(t)
	labels := func(items []shell.MenuItem) string {
		var out []string
		for _, it := range items {
			if it.Separator {
				out = append(out, "-")
			} else {
				out = append(out, it.Label+"("+it.Hint+")")
			}
		}
		return strings.Join(out, "|")
	}
	h.Do(func() {
		if got := labels(a.treeMenu([]files.TreeTarget{{Path: "/r/p/x_test.go"}})); got != "Run Tests(x_test.go)|Debug Tests(x_test.go)|Profile Tests(x_test.go)" {
			t.Errorf("go test file %q", got)
		}
		if got := labels(a.treeMenu([]files.TreeTarget{{Path: "/r/a.test.ts"}})); got != "Run Tests(a.test.ts)|Debug Tests(a.test.ts)|-|Debug File(js-debug)" {
			t.Errorf("js test file %q", got)
		}
		if got := labels(a.treeMenu([]files.TreeTarget{{Path: "/r/app.py"}})); got != "-|Debug File(debugpy)" {
			t.Errorf("python %q", got)
		}
		if a.treeMenu([]files.TreeTarget{{Path: "/r/main.go"}}) != nil || a.treeMenu([]files.TreeTarget{{Path: "/r/p", IsDir: true}}) != nil {
			t.Error("no entries")
		}
		a.treeMenu([]files.TreeTarget{{Path: "/r/p/x_test.go"}})[0].Run()
	})
	h.Eventually(t, func() bool { return len(f.called("StartTests")) == 1 })
	if got := f.called("StartTests")[0]; got != "StartTests id1 go [/r/p] /r/p/x_test.go []" {
		t.Fatalf("run tests %q", got)
	}
}
