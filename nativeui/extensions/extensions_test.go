package extensions

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"

	"flint/internal/extensions/host"
	"flint/internal/extensions/manifest"
	fext "flint/internal/features/extensions"
	"flint/nativeui/extviews"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

type fakeBackend struct {
	mu        sync.Mutex
	list      []host.Info
	pending   InstallRequest
	installed []string
	calls     []string
	srcs      []fext.SourceStatus
	saved     fext.Settings
	host      func(string) extviews.Host
}

func (f *fakeBackend) List() []host.Info {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.list)
}
func (f *fakeBackend) PendingInstall() InstallRequest { return f.pending }
func (f *fakeBackend) Install(dir string) (*host.Info, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.installed = append(f.installed, dir)
	if dir == "/bad" {
		return nil, errors.New("no manifest")
	}
	return &host.Info{Name: "Stats", Version: "1.2.0"}, nil
}
func (f *fakeBackend) ViewHost(id string) extviews.Host {
	if f.host != nil {
		return f.host(id)
	}
	return nopHost{}
}

func (f *fakeBackend) set(list []host.Info) {
	f.mu.Lock()
	f.list = list
	f.mu.Unlock()
}

type nopHost struct{}

func (nopHost) ResolveView(context.Context, string, string, json.RawMessage, string) (extviews.View, error) {
	return extviews.View{}, errors.New("not here")
}
func (nopHost) ViewAction(context.Context, string, string, string, string) error  { return nil }
func (nopHost) ViewControl(context.Context, string, string, string, string) error { return nil }
func (nopHost) Execute(context.Context, string, json.RawMessage) error            { return nil }
func (nopHost) SubmitForm(context.Context, string, string, map[string]any) (extviews.FormResult, error) {
	return extviews.FormResult{}, nil
}
func (nopHost) SetViewVisible(string, string, bool) error { return nil }

func info(id, name string, enabled bool, panels ...manifest.Panel) host.Info {
	return host.Info{ID: id, Name: name, Enabled: enabled, Panels: panels}
}

func TestPanelsFollowTheList(t *testing.T) {
	s, h := shelltest.New(t, false)
	b := &fakeBackend{pending: InstallRequest{Dir: "/ext"}}
	b.set([]host.Info{
		info("a.stats", "Stats", true, manifest.Panel{ID: "a.stats.top", Title: "Top", Icon: "sum", Order: 5, View: "table"},
			manifest.Panel{ID: "a.stats.odd", Title: "Odd", Icon: "no-such-icon", Order: 1, View: "list"}),
		info("b.off", "Off", false, manifest.Panel{ID: "b.off.p", Title: "P", View: "tree"}),
	})
	var a *Area
	h.Do(func() {
		a = Install(s, b)
		s.AddPanel(shell.SidePanel{ID: "files", Title: "Files", Order: 10})
		a.Start()
	})
	h.Eventually(t, func() bool { return len(a.Panels()) == 2 })
	h.Do(func() {
		if got := s.Panels(); !reflect.DeepEqual(got, []string{"files", "a.stats.odd", "a.stats.top"}) {
			t.Errorf("activity bar %v", got)
		}
		cmd, ok := s.Commands.Get("view.a.stats.top")
		if !ok || cmd.Title != "Show Top" || cmd.Category != "Stats" {
			t.Errorf("show command %+v", cmd)
		}
		cmd.Run()
		if id, _ := s.ActivePanel(); id != "a.stats.top" {
			t.Errorf("shown %s", id)
		}
	})
	// The pending install runs after the list (store.ts).
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), "Installed Stats 1.2.0") })

	b.set([]host.Info{info("a.stats", "Stats", true, manifest.Panel{ID: "a.stats.top", Title: "Top", Icon: "sum", Order: 5, View: "table"})})
	s.Bus.Publish(Changed{})
	h.Eventually(t, func() bool { return len(a.Panels()) == 1 })
	h.Do(func() {
		if _, ok := s.Commands.Get("view.a.stats.odd"); ok || slices.Contains(s.Panels(), "a.stats.odd") {
			t.Error("a panel gone from the list stays")
		}
	})
}

func TestMessagesAndInstallRequests(t *testing.T) {
	s, h := shelltest.New(t, false)
	b := &fakeBackend{}
	h.Do(func() { Install(s, b) })
	s.Bus.Publish(Message{Name: "Stats", Type: "error", Message: "boom"})
	s.Bus.Publish(InstallRequest{Error: "not a folder"})
	s.Bus.Publish(InstallRequest{Dir: "/bad"})
	h.Eventually(t, func() bool { return len(s.Toasts()) == 3 })
	want := []string{"Stats: boom", "Not installed: not a folder", "Not installed: no manifest"}
	if got := s.Toasts(); !reflect.DeepEqual(got, want) {
		t.Fatalf("toasts %q, want %q", got, want)
	}
}

// A panel's activity-bar icon is the manifest's when Flint has that name (the
// web UI's isIconName), else the puzzle piece (features/extensions/model.ts).
func TestPanelIconIsTheManifestsOrPuzzle(t *testing.T) {
	for in, want := range map[string]string{"ship": "ship", "helm": "helm", "cloud": "cloud", "sum": "sum", "nope": "puzzle", "": "puzzle"} {
		if got := iconOr(in); got != want {
			t.Errorf("iconOr(%q) = %q, want %q", in, got, want)
		}
	}
}
