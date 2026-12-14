package httpclient

import (
	"errors"
	"image"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"flint/internal/httpfile"
	"flint/internal/workspace"
	"flint/nativeui/editor"
	"flint/nativeui/editor/buffer"
	"flint/nativeui/files"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

type fake struct {
	mu        sync.Mutex
	calls     []string
	targets   []httpfile.Target
	opts      []SendOptions
	cancelled []string
	sendErr   error
	block     chan struct{} // Send waits for it when set
	resp      map[string]*httpfile.Response
	history   []httpfile.Response
	envs      []string
	listed    []workspace.Entry
	written   map[string]string
}

func newFake() *fake {
	return &fake{resp: map[string]*httpfile.Response{}, written: map[string]string{}}
}

func (f *fake) log(c string) {
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.mu.Unlock()
}

func (f *fake) called(c string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.calls, c)
}

func (f *fake) Outline(text string) httpfile.Outline {
	f.log("Outline")
	return httpfile.OutlineOf(text)
}
func (f *fake) Environments(string) ([]string, error) {
	f.log("Environments")
	return f.envs, nil
}

func (f *fake) Send(id string, t httpfile.Target, o SendOptions) (*httpfile.Response, error) {
	f.mu.Lock()
	f.calls = append(f.calls, "Send")
	f.targets, f.opts = append(f.targets, t), append(f.opts, o)
	block, err := f.block, f.sendErr
	f.mu.Unlock()
	if block != nil {
		<-block
	}
	if err != nil {
		return nil, err
	}
	r := &httpfile.Response{ID: "r-" + id, File: t.Path, Method: "GET", URL: "http://x/a", Status: 200, StatusText: "200 OK",
		Kind: "json", Body: "{}", Size: 2, Headers: []httpfile.Header{{Name: "A", Value: "b"}}}
	f.mu.Lock()
	f.resp[r.ID] = r
	f.history = append([]httpfile.Response{*r}, f.history...)
	f.mu.Unlock()
	return r, nil
}

func (f *fake) Cancel(id string) {
	f.mu.Lock()
	f.cancelled = append(f.cancelled, id)
	f.mu.Unlock()
}

func (f *fake) History(string) []httpfile.Response {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.history)
}

func (f *fake) Response(id string) (*httpfile.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r := f.resp[id]; r != nil {
		return r, nil
	}
	return nil, errors.New("gone")
}

func (f *fake) AgentReport(t httpfile.Target, id, errText string) (string, error) {
	f.mu.Lock()
	f.targets = append(f.targets, t)
	f.mu.Unlock()
	f.log("AgentReport " + id + " " + errText)
	return "REPORT", nil
}
func (f *fake) CurlOf(id string) (string, error) { f.log("CurlOf " + id); return "curl x", nil }
func (f *fake) Curl(t httpfile.Target, _ SendOptions) (string, error) {
	f.mu.Lock()
	f.targets = append(f.targets, t)
	f.mu.Unlock()
	f.log("Curl")
	return "curl y", nil
}
func (f *fake) ClearCookies(p string) { f.log("ClearCookies " + p) }
func (f *fake) SaveBody(id, name string) (string, error) {
	f.log("SaveBody " + id + " " + name)
	return "/tmp/" + name, nil
}
func (f *fake) ListDir(string) ([]workspace.Entry, error) { return f.listed, nil }
func (f *fake) CreateFile(dir, name string) (string, error) {
	f.log("CreateFile " + name)
	return dir + "/" + name, nil
}
func (f *fake) WriteFile(p, c string) error {
	f.mu.Lock()
	f.written[p] = c
	f.mu.Unlock()
	return nil
}

const reqFile = "/p/api.http"

const reqText = "### one\nGET http://x/a\n\n### two\nPOST http://x/b\n\nbody\n"

type dummy struct{}

func (dummy) Layout(gtx layout.Context) layout.Dimensions { return layout.Dimensions{} }

// setup installs the area with a .http file tab and its editor.
func setup(t *testing.T) (*shell.Shell, *shelltest.Host, *fake, *Area, *editor.Editor) {
	t.Helper()
	s, h := shelltest.New(t, false)
	f := newFake()
	var a *Area
	var ed *editor.Editor
	h.Do(func() {
		a = Install(s, f)
		n := 0
		a.newID = func() string { n++; return "id" + string(rune('0'+n)) }
		if _, err := s.RegisterTabKind(shell.TabKind{ID: files.TabKind}); err != nil {
			t.Fatal(err)
		}
		s.SetWorkspace(shell.Workspace{Roots: []string{"/p"}})
		ed = editor.New(editor.Config{Theme: s.Theme})
		ed.SetText(reqText)
		s.OpenTab(shell.Tab{ID: files.TabID(reqFile), Kind: files.TabKind, Title: "api.http", Path: reqFile, Content: dummy{}})
		s.Bus.Publish(files.EditorOpened{Path: reqFile, Editor: ed})
	})
	h.Eventually(t, func() bool { he := a.editors[reqFile]; return he != nil && len(he.marks) == 2 })
	return s, h, f, a, ed
}

func run(t *testing.T, s *shell.Shell, h *shelltest.Host, id string) {
	t.Helper()
	var ok bool
	h.Do(func() {
		cmd, found := s.Commands.Get(id)
		ok = found && shell.Available(cmd)
		if ok {
			cmd.Run()
		}
	})
	if !ok {
		t.Fatalf("%s is not available", id)
	}
}

func available(s *shell.Shell, h *shelltest.Host, id string) bool {
	var ok bool
	h.Do(func() {
		cmd, found := s.Commands.Get(id)
		ok = found && shell.Available(cmd)
	})
	return ok
}

func toasted(s *shell.Shell, h *shelltest.Host, t *testing.T, want string) {
	t.Helper()
	h.Eventually(t, func() bool {
		return slices.ContainsFunc(s.Toasts(), func(m string) bool { return strings.Contains(m, want) })
	})
}

func TestSendAtCursorShowsTheResponse(t *testing.T) {
	s, h, f, a, ed := setup(t)
	h.Do(func() {
		a.SelectEnvironment(reqFile, "dev")
		var ops op.Ops
		a.layoutBar(layout.Context{Ops: &ops, Now: time.Now(), Constraints: layout.Exact(image.Pt(900, 40))})
	})
	// The cursor on line 6 (body of "two").
	h.Do(func() { moveTo(ed, 5) })
	f.mu.Lock()
	f.block = make(chan struct{})
	f.mu.Unlock()
	run(t, s, h, "http.send")
	h.Eventually(t, func() bool { return s.ActiveTab() == TabID(reqFile) && a.view(reqFile).pending != nil })
	h.Do(func() {
		if p := a.view(reqFile).pending; p.label != "two — POST http://x/b" {
			t.Errorf("label %q", p.label)
		}
		layoutTab(t, s)
	})
	close(f.block)
	h.Eventually(t, func() bool { v := a.view(reqFile); return v.pending == nil && v.response != nil })
	f.mu.Lock()
	tg, o := f.targets[0], f.opts[0]
	f.mu.Unlock()
	if tg.Path != reqFile || tg.Line != 6 || tg.Env != "dev" || tg.Text != reqText || !o.FollowRedirects {
		t.Errorf("target %+v opts %+v", tg, o)
	}
	h.Do(func() {
		if len(a.view(reqFile).history) != 1 {
			t.Error("history not loaded")
		}
		layoutTab(t, s)
	})
}

func moveTo(ed *editor.Editor, line int) {
	c := ed.Doc().PrimaryCursor()
	c.Head.Line, c.Head.Col = line, 0
	c.Anchor = c.Head
	ed.Doc().SetCursors([]buffer.Cursor{c}, 0)
}

// layoutTab draws the active tab once, without a window.
func layoutTab(t *testing.T, s *shell.Shell) {
	t.Helper()
	tab, ok := s.Tab(s.ActiveTab())
	if !ok {
		t.Fatal("no active tab")
	}
	var ops op.Ops
	gtx := layout.Context{Ops: &ops, Now: time.Now(), Constraints: layout.Exact(image.Pt(900, 600))}
	tab.Content.Layout(gtx)
}

func TestSendFailureAndCancel(t *testing.T) {
	s, h, f, a, _ := setup(t)
	f.mu.Lock()
	f.sendErr = errors.New("connection refused")
	f.mu.Unlock()
	run(t, s, h, "http.send")
	h.Eventually(t, func() bool { return a.view(reqFile).err == "connection refused" })
	h.Do(func() { layoutTab(t, s) })

	f.mu.Lock()
	f.sendErr, f.block = nil, make(chan struct{})
	f.mu.Unlock()
	h.Do(func() { s.ActivateTab(files.TabID(reqFile)) })
	run(t, s, h, "http.send")
	h.Eventually(t, func() bool { return a.view(reqFile).pending != nil })
	// A second send cancels the first.
	h.Do(func() { s.ActivateTab(files.TabID(reqFile)) })
	run(t, s, h, "http.send")
	h.Eventually(t, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return slices.Contains(f.cancelled, "id2")
	})
	h.Do(func() { a.CancelRequest(reqFile) })
	h.Eventually(t, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return slices.Contains(f.cancelled, "id3")
	})
	h.Do(func() {
		if v := a.view(reqFile); v.pending != nil || v.err != Cancelled {
			t.Errorf("after cancel: %+v", v)
		}
	})
	close(f.block)
	time.Sleep(20 * time.Millisecond)
	h.Do(func() {
		if a.view(reqFile).response != nil {
			t.Error("a cancelled request's answer was shown")
		}
	})
}

func TestClosingTheTabForgetsAndCancels(t *testing.T) {
	s, h, f, a, _ := setup(t)
	f.mu.Lock()
	f.block = make(chan struct{})
	f.mu.Unlock()
	defer close(f.block)
	run(t, s, h, "http.send")
	h.Eventually(t, func() bool { return a.view(reqFile).pending != nil })
	h.Do(func() { s.CloseTab(TabID(reqFile)) })
	h.Eventually(t, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return slices.Contains(f.cancelled, "id1")
	})
	h.Do(func() {
		if _, ok := a.views[reqFile]; ok {
			t.Error("view kept")
		}
	})
}

func TestAgentResponseOpensInTheBackground(t *testing.T) {
	s, h, f, a, _ := setup(t)
	f.resp["agent"] = &httpfile.Response{ID: "agent", File: reqFile, Status: 500, StatusText: "500 Internal Server Error", Kind: "text", Body: "boom", Size: 4}
	f.history = []httpfile.Response{*f.resp["agent"]}
	h.Do(func() { s.Bus.Publish(AgentResponse{File: "/p/x.go", ID: "agent"}) })
	h.Do(func() { s.Bus.Publish(AgentResponse{File: reqFile, ID: "agent"}) })
	h.Eventually(t, func() bool { _, ok := s.Tab(TabID(reqFile)); return ok })
	h.Do(func() {
		if s.ActiveTab() != files.TabID(reqFile) {
			t.Error("the agent's response took the focus")
		}
		if v := a.view(reqFile); v.response == nil || v.response.ID != "agent" || len(v.history) != 1 {
			t.Errorf("view %+v", v)
		}
		if _, ok := s.Tab(TabID("/p/x.go")); ok {
			t.Error("a non-.http file got a tab")
		}
	})
	// A gone response shows nothing.
	h.Do(func() { s.Bus.Publish(AgentResponse{File: "/p/other.http", ID: "nope"}) })
	time.Sleep(20 * time.Millisecond)
	h.Do(func() {
		if _, ok := s.Tab(TabID("/p/other.http")); ok {
			t.Error("tab for a gone response")
		}
	})
}

func TestHistoryCurlSaveCookies(t *testing.T) {
	s, h, f, a, _ := setup(t)
	f.resp["old"] = &httpfile.Response{ID: "old", File: reqFile, URL: "http://x/items/7", ContentType: "application/json", Kind: "json", Body: "[]", Size: 2}
	run(t, s, h, "http.send")
	h.Eventually(t, func() bool { return a.view(reqFile).response != nil })
	h.Do(func() { a.ShowResponse(reqFile, "old") })
	h.Eventually(t, func() bool { return a.view(reqFile).response.ID == "old" })
	h.Do(func() { a.CopyResponseAsCurl("old") })
	toasted(s, h, t, "Copied as curl")
	h.Do(func() { a.SaveBody(a.view(reqFile).response) })
	toasted(s, h, t, "Saved /tmp/7.json")
	if !f.called("SaveBody old 7.json") {
		t.Error(f.calls)
	}
	run(t, s, h, "http.clearCookies") // from the response tab
	toasted(s, h, t, "Cookies of this file cleared")
	if !f.called("ClearCookies " + reqFile) {
		t.Error(f.calls)
	}
	h.Do(func() { a.ShowResponse(reqFile, "gone") })
	toasted(s, h, t, "gone")
}

func TestCopyRequestAsCurl(t *testing.T) {
	s, h, f, _, ed := setup(t)
	h.Do(func() { moveTo(ed, 1) })
	run(t, s, h, "http.copyCurl")
	toasted(s, h, t, "Copied as curl")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.targets[0].Line != 2 {
		t.Errorf("line %d", f.targets[0].Line)
	}
}

func TestEnvironmentsAndRedirects(t *testing.T) {
	s, h, f, a, _ := setup(t)
	f.envs = []string{"dev", "prod"}
	run(t, s, h, "http.selectEnv")
	h.Eventually(t, func() bool { return s.MenuOpen() })
	h.Do(func() {
		items := s.MenuItems()
		if len(items) != 4 || items[1].Hint != "✓" || items[3].Label != "prod" {
			t.Fatalf("menu %+v", items)
		}
		items[3].Run()
		if a.Env(reqFile) != "prod" || a.Env("/p/other.rest") != "prod" || a.Env("/q/x.http") != "" {
			t.Error("environment by folder")
		}
	})
	if m := EnvironmentMenu(nil, "", func(string) {}); !m[2].Disabled {
		t.Error("no environments hint")
	}
	run(t, s, h, "http.followRedirects")
	toasted(s, h, t, "stops at redirects")
	h.Do(func() {
		if a.FollowRedirects() {
			t.Error("still following")
		}
	})
}

func TestCommandsNeedARequestFile(t *testing.T) {
	s, h, _, _, _ := setup(t)
	h.Do(func() {
		s.OpenTab(shell.Tab{ID: files.TabID("/p/a.go"), Kind: files.TabKind, Path: "/p/a.go", Content: dummy{}})
	})
	for _, id := range []string{"http.send", "http.copyCurl", "http.selectEnv", "http.followRedirects", "http.clearCookies"} {
		if available(s, h, id) {
			t.Errorf("%s available on a .go file", id)
		}
	}
	if !available(s, h, "http.newFile") {
		t.Error("http.newFile")
	}
}

func TestParseErrorsBecomeDiagnostics(t *testing.T) {
	_, h, _, a, ed := setup(t)
	h.Do(func() {
		ed.SetText("GET http://x\nnot a header\n")
		a.s.Bus.Publish(files.Edited{Path: reqFile, Editor: ed})
	})
	h.Eventually(t, func() bool { return len(ed.Diagnostics()) > 0 })
	h.Do(func() { a.s.Bus.Publish(files.EditorClosed{Path: reqFile}) })
	h.Eventually(t, func() bool { return a.editors[reqFile] == nil })
}

func TestNewFile(t *testing.T) {
	s, h, f, _, _ := setup(t)
	f.listed = []workspace.Entry{{Name: "requests.http"}}
	var opened files.OpenFileRequest
	h.Do(func() { shell.Subscribe(s.Bus, func(r files.OpenFileRequest) { opened = r }) })
	run(t, s, h, "http.newFile")
	h.Eventually(t, func() bool { return opened.Path != "" })
	if opened.Path != "/p/requests-2.http" || opened.Line != 7 {
		t.Errorf("opened %+v", opened)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.Contains(f.written[opened.Path], "Ctrl+Enter") {
		t.Error(f.written)
	}
}

func TestGutterMarksSendTheirRequest(t *testing.T) {
	_, h, f, a, ed := setup(t)
	h.Do(func() {
		ms := ed.GutterMarks(MarksOwner)
		if len(ms) != 2 || ms[0].Line != 1 || ms[1].Line != 4 || ms[1].Shape != editor.MarkRun {
			t.Fatalf("marks %+v", ms)
		}
		if !strings.HasPrefix(ms[1].Tooltip, "Send two — POST http://x/b (") {
			t.Errorf("tooltip %q", ms[1].Tooltip)
		}
		ms[1].Click(ms[1].Line, 0)
	})
	h.Eventually(t, func() bool { v := a.view(reqFile); return v.pending == nil && v.response != nil })
	f.mu.Lock()
	tg := f.targets[0]
	f.mu.Unlock()
	if tg.Line != 5 {
		t.Errorf("sent line %d", tg.Line)
	}
}
