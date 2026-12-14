package todo

import (
	"image"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"

	ftodo "flint/internal/features/todo"
	isettings "flint/internal/settings"
	itodo "flint/internal/todo"
	"flint/nativeui/files"
	"flint/nativeui/settings"
	"flint/nativeui/settings/settingstest"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

func init() {
	RescanDelay = 10 * time.Millisecond
	isettings.Register(ftodo.Exclude)
}

type fake struct {
	mu    sync.Mutex
	scans [][]string
	res   itodo.Result
}

func (f *fake) Scan(ex []string) (itodo.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scans = append(f.scans, ex)
	return f.res, nil
}

func (f *fake) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.scans) }

var sample = []itodo.Item{
	{Root: "/w", Path: "a.go", Line: 3, Column: 4, Tag: "TODO", Text: "fix this"},
	{Root: "/w", Path: "b/c.go", Line: 9, Column: 1, Tag: "FIXME", Owner: "ann", Text: "later"},
	{Root: "/w", Path: "a.go", Line: 7, Column: 2, Tag: "BUG", Text: "crash"},
}

func TestTodoPanelScansWhileShown(t *testing.T) {
	s, h := shelltest.New(t, false)
	f := &fake{res: itodo.Result{Items: sample, Skipped: []string{"/w/node_modules"}}}
	var a *Area
	h.Do(func() { a = Install(s, f) })
	if _, ok := s.Commands.Get("view.todo"); !ok {
		t.Fatal("no view.todo command")
	}
	if c, _ := s.Commands.Get("view.todo"); c.Title != "TODO List" {
		t.Errorf("title %q", c.Title)
	}
	// Hidden: nothing is scanned, neither on settings nor on changes.
	st := ftodo.Exclude.With(isettings.Default(), []string{"docs"})
	s.Bus.Publish(settings.Changed{Settings: st})
	s.Bus.Publish(files.Changed{Paths: []string{"/w/a.go"}})
	time.Sleep(30 * time.Millisecond)
	if f.count() != 0 {
		t.Fatalf("scanned while hidden: %d", f.count())
	}
	h.Do(func() { a.p.SetActive(true) })
	h.Eventually(t, func() bool { return f.count() == 1 && len(a.Items()) == 3 && !a.Scanning() })
	if !reflect.DeepEqual(f.scans[0], []string{"docs"}) {
		t.Errorf("exclude %q", f.scans[0])
	}
	// A change in a skipped folder or .git does nothing; one in a file rescans after the delay.
	s.Bus.Publish(files.Changed{Paths: []string{"/w/node_modules/x.js", "/w/.git/HEAD"}})
	time.Sleep(30 * time.Millisecond)
	if f.count() != 1 {
		t.Fatalf("rescanned for ignored paths")
	}
	s.Bus.Publish(files.Changed{Paths: []string{"/w/a.go"}})
	h.Eventually(t, func() bool { return f.count() == 2 })
	// The same excludes again: no scan; others: a scan.
	s.Bus.Publish(settings.Changed{Settings: st})
	s.Bus.Publish(shell.WorkspaceChanged{})
	h.Eventually(t, func() bool { return f.count() == 3 })
	time.Sleep(20 * time.Millisecond)
	if f.count() != 3 {
		t.Fatalf("scans %d", f.count())
	}
	// Hidden again: changes are ignored.
	h.Do(func() { a.p.SetActive(false) })
	s.Bus.Publish(files.Changed{Paths: []string{"/w/a.go"}})
	time.Sleep(30 * time.Millisecond)
	if f.count() != 3 {
		t.Fatalf("scanned while hidden")
	}
}

func TestTodoGroupingFilterAndOpen(t *testing.T) {
	fs := GroupTodos(sample, nil, "")
	if len(fs) != 2 || fs[0].Path != "a.go" || len(fs[0].Items) != 2 {
		t.Fatalf("groups %+v", fs)
	}
	if fs := GroupTodos(sample, map[string]bool{"FIXME": true}, ""); len(fs) != 1 || fs[0].Path != "b/c.go" {
		t.Fatalf("tag filter %+v", fs)
	}
	if fs := GroupTodos(sample, nil, " ANN "); len(fs) != 1 {
		t.Fatalf("owner query %+v", fs)
	}
	if fs := GroupTodos(sample, nil, "b/c"); len(fs) != 1 {
		t.Fatalf("path query %+v", fs)
	}
	if c := CountTags(sample); c["TODO"] != 1 || c["BUG"] != 1 || c["HACK"] != 0 {
		t.Fatalf("counts %v", c)
	}
	if AffectsTodos("/w/vendor/x.go", nil) || !AffectsTodos("/w/x.go", []string{"/w/x"}) || AffectsTodos("/w/dep/a", []string{"/w/dep"}) {
		t.Fatal("affectsTodos")
	}

	s, h := shelltest.New(t, false)
	var got []files.OpenFileRequest
	var mu sync.Mutex
	shell.Subscribe(s.Bus, func(r files.OpenFileRequest) { mu.Lock(); got = append(got, r); mu.Unlock() })
	var a *Area
	h.Do(func() {
		a = Install(s, &fake{})
		a.ToggleTag("BUG")
		a.ToggleTag("BUG")
		a.ToggleTag("TODO")
		a.items = sample
		if fs := a.Files(); len(fs) != 1 || len(fs[0].Items) != 1 {
			t.Errorf("files %+v", fs)
		}
		a.Open(sample[0])
	})
	h.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(got) == 1 })
	if want := (files.OpenFileRequest{Path: "/w/a.go", Line: 3, From: 3, To: 7}); got[0] != want {
		t.Fatalf("open %+v", got[0])
	}
	// The panel draws.
	h.Do(func() {
		gtx := layout.Context{Ops: new(op.Ops), Constraints: layout.Exact(image.Pt(300, 600))}
		a.p.Layout(gtx)
	})
	if !slices.Equal(Tags, []string{"TODO", "FIXME", "HACK", "XXX", "BUG"}) {
		t.Fatal("tags")
	}
}

func (f *fake) AutoExcluded() []string { return []string{"node_modules", ".venv"} }

// Settings ▸ TODO List: listed at 130, opened by OpenRequest, reading and
// writing "todoExclude".
func TestTodoSettingsPage(t *testing.T) {
	s, h := shelltest.New(t, false)
	sa, b := settingstest.Install(t, s, h, ftodo.Exclude.With(isettings.Default(), []string{"docs"}))
	var a *Area
	var r input.Router
	h.Do(func() { a = Install(s, &fake{}) })
	h.Do(func() {
		got := sa.Pages()
		if i := slices.Index(got, SettingsPage); i < 0 || got[i-1] != "ci" || got[i+1] != "keymap" {
			t.Errorf("TODO List not between CI and Keymap: %v", got)
		}
		s.Bus.Publish(settings.OpenRequest{Page: SettingsPage})
	})
	h.Eventually(t, func() bool { return len(a.auto) == 2 })
	h.Do(func() {
		settingstest.Frame(s, &r)
		f := sa.PageForm(SettingsPage)
		if _, msg := editExclude(f, "docs", "docs\n!keep\na,b"); msg != "Not allowed: !keep, a,b (no leading ! or commas)" {
			t.Errorf("invalid lines: %q", msg)
		}
		if save, _ := editExclude(f, "docs", " docs \n\n"); save != nil {
			t.Error("unchanged patterns saved")
		}
		save, msg := editExclude(f, "docs", "docs\n*.min.js\ndocs")
		if save == nil || msg != "" {
			t.Fatalf("valid patterns refused: %q", msg)
		}
		save()
	})
	b.Saved(t, h, func(st isettings.Settings) bool {
		return slices.Equal(ftodo.Exclude.Get(st), []string{"docs", "*.min.js"})
	})
	h.Do(func() { settingstest.Frame(s, &r) })
}
