package projects

import (
	"image"
	"sync"
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	fp "flint/internal/features/projects"
	"flint/internal/features/workflows"
	"flint/nativeui/app"
	"flint/nativeui/files"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

func init() { refreshDelay = 5 * time.Millisecond }

// fake is the backend; methods a test doesn't set panic (nil Backend).
type fake struct {
	Backend
	mu      sync.Mutex
	loads   int
	project fp.Project
	status  []string
	items   []fp.NewItemRequest
	imports [][]int
}

func (f *fake) Projects() []fp.ProjectInfo {
	return []fp.ProjectInfo{{Path: "/p", Name: "Shop", Trusted: true}}
}

func (f *fake) Load(folder string) (fp.Project, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loads++
	return f.project, nil
}

func (f *fake) SetStatus(folder, id, status string) (fp.ItemView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = append(f.status, id+"="+status)
	return fp.ItemView{ID: id, Status: status}, nil
}

func (f *fake) NewItemWith(folder string, req fp.NewItemRequest) (fp.ItemView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.items = append(f.items, req)
	return fp.ItemView{ID: "x", Path: "/p/items/x.md"}, nil
}

func (f *fake) Workflows(dir string) (workflows.Listing, bool, error) {
	return workflows.Listing{Workflows: []workflows.WorkflowView{{Name: "review", Steps: []workflows.StepView{{}}}, {Name: "bad", Problem: "broken"}}}, true, nil
}

func (f *fake) IssueSources(folder string) (fp.IssueSources, error) {
	return fp.IssueSources{Sources: []fp.Source{{Repo: "web", Problem: "no remote"}, {Repo: "api", Space: "acme/api"}}, MaxResults: 2}, nil
}

func (f *fake) PreviewIssues(folder string, q fp.IssueQuery) (fp.IssuePreview, error) {
	return fp.IssuePreview{Repo: q.Repo, Issues: []fp.IssueRow{{Number: 1, Title: "a"}, {Number: 2, Title: "b", ImportedAs: "b"}, {Number: 3, Title: "c", State: "closed"}}}, nil
}

func (f *fake) ImportIssues(folder, repo string, numbers []int) (fp.ImportResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.imports = append(f.imports, numbers)
	return fp.ImportResult{Created: []fp.ImportedIssue{{}}}, nil
}

func (f *fake) count() int { f.mu.Lock(); defer f.mu.Unlock(); return f.loads }

func draw(w interface{ Layout(C) D }) {
	gtx := layout.Context{Ops: new(op.Ops), Constraints: layout.Exact(image.Pt(900, 700))}
	w.Layout(gtx)
}

func sampleProject() fp.Project {
	return fp.Project{Path: "/p", Name: "Shop", Trusted: true,
		Repositories: []fp.RepositoryView{{Name: "api", URL: "https://example.invalid/api.git"}},
		Items: []fp.ItemView{
			{ID: "one", Title: "One", Status: "todo", Path: "/p/items/one.md"},
			{ID: "two", Title: "Two", Status: "doing", Path: "/p/items/two.md"},
		},
		Problems: []fp.Problem{{File: "items/bad.md", Reason: "no front matter"}}}
}

func TestProjectsPanelFollowsAndDraws(t *testing.T) {
	s, h := shelltest.New(t, false)
	f := &fake{project: sampleProject()}
	var a *Area
	h.Do(func() { a = Install(s, f) })
	for _, id := range []string{"projects.open", "projects.new", "projects.newItem", "projects.plan", "projects.board", "projects.importIssues", "projects.refreshIssues"} {
		if _, ok := s.Commands.Get(id); !ok {
			t.Errorf("no command %s", id)
		}
	}
	// Hidden: events read nothing.
	s.Bus.Publish(Changed{Folder: "/p"})
	time.Sleep(20 * time.Millisecond)
	if f.count() != 0 {
		t.Fatal("read while hidden")
	}
	h.Do(func() { a.panel.SetActive(true) })
	h.Eventually(t, func() bool { return a.Selected() == "/p" && a.Project("/p") != nil })
	n := f.count()
	s.Bus.Publish(Changed{Folder: "/p"})
	s.Bus.Publish(files.Changed{Paths: []string{"/p/items/one.md"}})
	h.Eventually(t, func() bool { return f.count() > n })
	h.Do(func() { draw(a.panel) })

	// The status menu sets the status.
	h.Do(func() {
		menu := a.statusMenu("/p", a.Project("/p").Items[0], false)
		for _, m := range menu {
			if m.Label == "Done" {
				m.Run()
			}
		}
	})
	h.Eventually(t, func() bool { f.mu.Lock(); defer f.mu.Unlock(); return len(f.status) == 1 && f.status[0] == "one=done" })

	// The board opens in a tab, draws and stops following when closed.
	h.Do(func() {
		a.ShowBoard()
		if _, ok := s.Tab(BoardTabID("/p")); !ok {
			t.Error("no board tab")
		}
		draw(a.boards["/p"])
		s.CloseTab(BoardTabID("/p"))
		if len(a.boards) != 0 {
			t.Error("board still followed")
		}
	})
}

func TestProjectsNewItemAndImport(t *testing.T) {
	s, h := shelltest.New(t, false)
	f := &fake{project: sampleProject()}
	var opened []files.OpenFileRequest
	var mu sync.Mutex
	shell.Subscribe(s.Bus, func(r files.OpenFileRequest) { mu.Lock(); opened = append(opened, r); mu.Unlock() })
	var a *Area
	h.Do(func() {
		a = Install(s, f)
		a.panel.SetActive(true)
	})
	h.Eventually(t, func() bool { return a.Selected() == "/p" })
	h.Do(func() {
		a.OpenNewItem("/p", "panel")
		if a.Dialog() != "newItem" {
			t.Errorf("dialog %q", a.Dialog())
		}
	})
	h.Do(func() {
		a.CreateItem("/p", "  Rate limit ", "review", func(err string) {
			if err != "" {
				t.Error(err)
			}
		})
	})
	h.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(opened) == 1 })
	if opened[0].Path != "/p/items/x.md" || f.items[0] != (fp.NewItemRequest{Title: "Rate limit", Workflow: "review"}) {
		t.Fatalf("opened %+v items %+v", opened, f.items)
	}
	if o := WorkflowOptions([]workflows.WorkflowView{{Name: "a", Steps: []workflows.StepView{{}}}, {Name: "b"}}); o[0].Disabled || !o[1].Disabled {
		t.Errorf("options %+v", o)
	}

	h.Do(func() {
		a.CloseDialog()
		a.OpenImportIssues("/p", "panel")
		if a.Dialog() != "importIssues" {
			t.Errorf("dialog %q", a.Dialog())
		}
		a.ImportIssues("/p", "api", []int{1, 3}, func(err string) {
			if err != "" {
				t.Error(err)
			}
		})
	})
	h.Eventually(t, func() bool { f.mu.Lock(); defer f.mu.Unlock(); return len(f.imports) == 1 })
	// The three dialogs draw (after their backend calls answered).
	var ms []shell.Modal
	h.Do(func() {
		d := &dialog{folder: "/p"}
		ms = []shell.Modal{a.newProjectModal(d), a.newItemModal(d), a.importModal(d)}
	})
	time.Sleep(20 * time.Millisecond)
	h.Do(func() {
		for _, m := range ms {
			gtx := layout.Context{Ops: new(op.Ops), Constraints: layout.Exact(image.Pt(520, 700))}
			m.Content(gtx)
		}
	})
	if q, msg := IssueQueryOf(IssueFields{Repo: "api", State: "open", Labels: "a, b", Assignee: "bad name"}); msg == "" || len(q.Labels) != 2 {
		t.Errorf("query %+v %q", q, msg)
	}
	rows := []fp.IssueRow{{Number: 1}, {Number: 2, ImportedAs: "x"}, {Number: 3}, {Number: 4}}
	if sel := ToggleAll(nil, rows, 2); len(sel) != 2 || sel[1] != 3 {
		t.Errorf("toggle all %v", sel)
	}
}

func TestProjectsNotices(t *testing.T) {
	s, h := shelltest.New(t, false)
	var done []app.WorkDone
	var mu sync.Mutex
	shell.Subscribe(s.Bus, func(w app.WorkDone) { mu.Lock(); done = append(done, w); mu.Unlock() })
	var a *Area
	h.Do(func() { a = Install(s, &fake{project: sampleProject()}) })
	s.Bus.Publish(CloneProgress{Project: "/p", Repo: "api", Destination: "/src/api", Progress: "Receiving 10%"})
	h.Eventually(t, func() bool { c := a.clones["/p"]; return c != nil && c.Progress != "" })
	s.Bus.Publish(CloneDone{Project: "/p", Repo: "api", Done: true, Error: "exit 128"})
	h.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(done) == 1 && a.clones["/p"] == nil })
	s.Bus.Publish(Review{Project: "/p", ID: "one", Title: "One"})
	h.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(done) == 2 })
}
