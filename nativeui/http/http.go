// Package httpclient is the HTTP client of the native window: requests of
// .http / .rest files (IntelliJ's HTTP Client) sent from the file's editor,
// and a response tab per file with its history.
//
// Ported from store/httpClient.ts, lib/httpEditor.ts, lib/httpFiles.ts,
// components/http/HttpResponseView.tsx and the http.* commands of
// commands/featureCommands.ts. Requests go out only from Send (Mod+Enter,
// the bar's Send button, the palette). Responses stay in memory: the shown
// one here, a bounded history in Go (HTTPAPI).
package httpclient

import (
	"crypto/rand"
	"encoding/hex"
	"path/filepath"
	"strconv"
	"time"

	"gioui.org/io/key"

	"flint/internal/httpfile"
	"flint/internal/workspace"
	"flint/nativeui/agents/agentreq"
	"flint/nativeui/editor"
	"flint/nativeui/editor/buffer"
	"flint/nativeui/files"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// Backend is what the area calls: HTTPAPI's methods, and the three
// WorkspaceAPI methods "New HTTP Request File" needs.
type Backend interface {
	Outline(text string) httpfile.Outline
	Environments(path string) ([]string, error)
	Send(id string, target httpfile.Target, opts SendOptions) (*httpfile.Response, error)
	Cancel(id string)
	History(path string) []httpfile.Response
	Response(id string) (*httpfile.Response, error)
	CurlOf(id string) (string, error)
	Curl(target httpfile.Target, opts SendOptions) (string, error)
	ClearCookies(path string)
	SaveBody(id, suggestedName string) (string, error)
	// AgentReport describes a failed exchange for the agent: the request
	// as written (credential headers redacted), the environment's name and
	// the response or the error.
	AgentReport(target httpfile.Target, responseID, errText string) (string, error)

	ListDir(path string) ([]workspace.Entry, error)
	CreateFile(dir, name string) (string, error)
	WriteFile(path, content string) error
}

// SendOptions mirrors main.SendOptions (the response tab's toggles).
type SendOptions struct {
	FollowRedirects bool
	// TimeoutMs overrides the 30 s default (0 = default).
	TimeoutMs int
}

// AgentResponse is http:agent-response (main.HTTPAgentResponse): a response
// an agent's send_http_request tool got for File.
type AgentResponse struct{ File, ID string }

// TabKind is the kind of the response tabs ("http:<path>").
const TabKind = "http"

// TabID is the id of a file's response tab (httpTabId).
func TabID(path string) string { return "http:" + path }

// Cancelled is the error a cancelled send leaves (HTTP_CANCELLED in
// lib/failurePrompts.ts).
const Cancelled = "Request cancelled"

// outlineDebounce is how long after an edit the file is parsed again
// (lib/httpEditor.ts DEBOUNCE_MS).
const outlineDebounce = 300 * time.Millisecond

// pending is the request in flight of a file.
type pending struct {
	id, label string
	started   time.Time
}

// sent is the text and line of the last request sent from the response tab.
type sent struct {
	text string
	line int
}

// fileView is what a file's response tab shows (HttpView).
type fileView struct {
	pending  *pending
	response *httpfile.Response
	err      string
	history  []httpfile.Response
	sent     *sent
}

// httpEditor is a .http file's editor (from files.EditorOpened).
type httpEditor struct {
	path   string
	ed     *editor.Editor
	marks  []httpfile.Mark
	gen    int
	timer  *time.Timer
	closed bool
}

// Area is the HTTP client.
type Area struct {
	s   *shell.Shell
	b   Backend
	kit *controls.Kit

	views   map[string]*fileView   // by .http path, while its response tab is open
	envs    map[string]string      // selected environment by EnvDir ("" none)
	follow  bool                   // follow redirects
	editors map[string]*httpEditor // open .http editors by path
	tabs    map[string]*responseTab
	bar     bar

	// newID makes request ids (crypto/rand; tests may replace it).
	newID func() string
}

// Install registers the response tab kind, the http.* commands, the bar
// above .http editors and the bus subscriptions.
func Install(s *shell.Shell, b Backend) *Area {
	a := &Area{s: s, b: b, kit: controls.NewKit(s.Theme, s.UIShaper), views: map[string]*fileView{},
		envs: map[string]string{}, follow: true, editors: map[string]*httpEditor{}, tabs: map[string]*responseTab{}, newID: randomID}
	if _, err := s.RegisterTabKind(shell.TabKind{ID: TabKind, Icon: "updown"}); err != nil {
		panic(err)
	}
	s.Commands.RegisterAll(
		shell.Command{ID: "http.send", Title: "Send Request", Category: "HTTP Client", Keys: "Mod+Enter", Keywords: "rest api run execute http",
			When: func() bool { return a.activeEditor() != nil }, Run: a.SendAtCursor},
		shell.Command{ID: "http.askAgent", Title: "Ask Agent about HTTP Failure", Category: "Agent", Keywords: "claude codex request error status fix",
			When: func() bool { return a.CanAskAgent(a.activePath()) }, Run: func() {
				if p := a.activePath(); p != "" {
					a.AskAgent(p, false)
				}
			}},
		shell.Command{ID: "http.newFile", Title: "New HTTP Request File", Category: "HTTP Client", Keywords: "rest api client scratch .http",
			Run: a.NewFile},
		shell.Command{ID: "http.selectEnv", Title: "Select HTTP Environment", Category: "HTTP Client", Keywords: "env variables dev prod http-client.env.json",
			When: func() bool { return a.activePath() != "" }, Run: func() { a.PickEnvironment(a.activePath()) }},
		shell.Command{ID: "http.copyCurl", Title: "Copy Request as curl", Category: "HTTP Client", Keywords: "http shell command",
			When: func() bool { return a.activeEditor() != nil }, Run: a.CopyRequestAsCurl},
		shell.Command{ID: "http.followRedirects", Title: "Toggle HTTP Follow Redirects", Category: "HTTP Client", Keywords: "3xx location",
			When: func() bool { return a.activePath() != "" }, Run: func() {
				a.SetFollowRedirects(!a.follow)
				if a.follow {
					a.s.Toast("HTTP client follows redirects", shell.ToastInfo)
				} else {
					a.s.Toast("HTTP client stops at redirects", shell.ToastInfo)
				}
			}},
		shell.Command{ID: "http.clearCookies", Title: "Clear HTTP Cookies", Category: "HTTP Client", Keywords: "cookie jar session",
			When: func() bool { return a.activePath() != "" }, Run: func() { a.ClearCookies(a.activePath()) }},
	)
	s.AddBanner(50, a.layoutBar)
	shell.Subscribe(s.Bus, a.editorOpened)
	shell.Subscribe(s.Bus, a.editorEdited)
	shell.Subscribe(s.Bus, a.editorClosed)
	shell.Subscribe(s.Bus, a.agentResponse)
	return a
}

func randomID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (a *Area) view(path string) *fileView {
	if v := a.views[path]; v != nil {
		return v
	}
	return &fileView{}
}

func (a *Area) update(path string, f func(v *fileView)) {
	v := a.views[path]
	if v == nil {
		v = &fileView{}
		a.views[path] = v
	}
	f(v)
	a.s.Invalidate()
}

// Env is the environment selected for a request file ("" none) (envOf).
func (a *Area) Env(path string) string { return a.envs[EnvDir(path)] }

// SelectEnvironment selects env for the files of path's folder.
func (a *Area) SelectEnvironment(path, env string) {
	a.envs[EnvDir(path)] = env
	a.s.Invalidate()
}

// FollowRedirects reports the redirect setting.
func (a *Area) FollowRedirects() bool { return a.follow }

// SetFollowRedirects sets it.
func (a *Area) SetFollowRedirects(on bool) {
	a.follow = on
	a.bar.follow.Checked = on
	a.s.Invalidate()
}

func (a *Area) options() SendOptions { return SendOptions{FollowRedirects: a.follow} }

func (a *Area) target(path, text string, line int) httpfile.Target {
	return httpfile.Target{Path: path, Text: text, Line: line, Env: a.Env(path)}
}

// activeFile is the path of the active tab when it is a file tab of a
// request file.
func (a *Area) activeFile() string {
	t, ok := a.s.Tab(a.s.ActiveTab())
	if !ok || t.Kind != files.TabKind || !IsHTTPFile(t.Path) {
		return ""
	}
	return t.Path
}

// activeEditor is the active tab's .http editor (httpEditor() in
// featureCommands.ts).
func (a *Area) activeEditor() *httpEditor {
	if p := a.activeFile(); p != "" {
		return a.editors[p]
	}
	return nil
}

// activePath is the .http file of the active tab: the file itself or its
// response tab (httpPath() in featureCommands.ts).
func (a *Area) activePath() string {
	if t, ok := a.s.Tab(a.s.ActiveTab()); ok && t.Kind == TabKind {
		return t.Path
	}
	return a.activeFile()
}

// ---- the editors ----

func (a *Area) editorOpened(e files.EditorOpened) {
	if !IsHTTPFile(e.Path) {
		return
	}
	if old := a.editors[e.Path]; old != nil {
		a.drop(old)
	}
	he := &httpEditor{path: e.Path, ed: e.Editor}
	a.editors[e.Path] = he
	a.parse(he)
}

func (a *Area) editorEdited(e files.Edited) {
	he := a.editors[e.Path]
	if he == nil {
		return
	}
	if he.timer != nil {
		he.timer.Stop()
	}
	he.timer = time.AfterFunc(outlineDebounce, func() { a.s.Post(func() { a.parse(he) }) })
}

func (a *Area) editorClosed(e files.EditorClosed) {
	if he := a.editors[e.Path]; he != nil {
		a.drop(he)
		delete(a.editors, e.Path)
	}
}

func (a *Area) drop(he *httpEditor) {
	he.closed = true
	if he.timer != nil {
		he.timer.Stop()
	}
}

// parse finds the requests and parse errors in Go, off the UI goroutine;
// the errors become the editor's diagnostics (the outline plugin).
func (a *Area) parse(he *httpEditor) {
	if he.closed {
		return
	}
	he.gen++
	gen, text := he.gen, he.ed.Text()
	shell.Go(a.s, func() (httpfile.Outline, error) { return a.b.Outline(text), nil }, func(o httpfile.Outline, _ error) {
		if he.closed || gen != he.gen {
			return // a newer edit scheduled another run
		}
		he.marks = o.Requests
		buf := he.ed.Doc().Buffer()
		ds := make([]editor.Diagnostic, 0, len(o.Errors))
		for _, e := range o.Errors {
			if e.Line < 1 || e.Line > buf.LineCount() {
				continue
			}
			l := e.Line - 1
			ds = append(ds, editor.Diagnostic{From: buffer.Pos{Line: l}, To: buffer.Pos{Line: l, Col: buf.LineRunes(l)},
				Severity: editor.SeverityError, Message: e.Message, Source: "http"})
		}
		he.ed.SetDiagnostics(ds)
		a.drawMarks(he)
	})
}

// MarksOwner is the editor gutter marks owner of this area.
const MarksOwner = "http"

// drawMarks puts a ▶ next to each request; a click sends it (SendMarker).
func (a *Area) drawMarks(he *httpEditor) {
	lines := he.ed.Doc().Buffer().LineCount()
	ms := make([]editor.GutterMark, 0, len(he.marks))
	for _, m := range he.marks {
		if m.Line < 1 || m.Line > lines {
			continue
		}
		ms = append(ms, editor.GutterMark{Line: m.Line - 1, Shape: editor.MarkRun,
			Tooltip: "Send " + LabelOf(m) + " (" + a.s.FormatKeys("Mod+Enter") + ")",
			Click:   func(l int, _ key.Modifiers) { a.sendLine(he, l+1) }})
	}
	he.ed.SetGutterMarks(MarksOwner, ms)
	a.s.Invalidate()
}

// sendLine sends the request around a 1-based line (send).
func (a *Area) sendLine(he *httpEditor, line int) {
	label := "request"
	if m, ok := markAt(he.marks, line); ok {
		label = LabelOf(m)
	}
	a.Send(he.path, he.ed.Text(), line, label)
}

// LabelOf is how a request is named in the response tab while it is sent.
func LabelOf(m httpfile.Mark) string {
	if m.Name != "" {
		return m.Name + " — " + m.Method + " " + m.URL
	}
	return m.Method + " " + m.URL
}

// markAt is the request around a 1-based line: the last request line at or
// above it, else the first.
func markAt(marks []httpfile.Mark, line int) (httpfile.Mark, bool) {
	for i := len(marks) - 1; i >= 0; i-- {
		if marks[i].Line <= line {
			return marks[i], true
		}
	}
	if len(marks) > 0 {
		return marks[0], true
	}
	return httpfile.Mark{}, false
}

func cursorLine(ed *editor.Editor) int { return ed.Doc().PrimaryCursor().Head.Line + 1 }

// SendAtCursor sends the request under the active .http editor's cursor.
func (a *Area) SendAtCursor() {
	he := a.activeEditor()
	if he == nil {
		return
	}
	a.sendLine(he, cursorLine(he.ed))
}

// ---- sending ----

// Send sends the request whose block contains line (1-based) of text, the
// editor content of path, and shows the response in the file's response
// tab (sendRequest). One request per file at a time.
func (a *Area) Send(path, text string, line int, label string) {
	if p := a.view(path).pending; p != nil {
		id := p.id
		go a.b.Cancel(id)
	}
	id := a.newID()
	a.update(path, func(v *fileView) {
		v.pending = &pending{id: id, label: label, started: time.Now()}
		v.err, v.sent = "", &sent{text: text, line: line}
	})
	a.openTab(path, true)
	current := func() bool { p := a.view(path).pending; return p != nil && p.id == id }
	target, opts := a.target(path, text, line), a.options()
	type result struct {
		resp    *httpfile.Response
		history []httpfile.Response
	}
	shell.Go(a.s, func() (result, error) {
		r, err := a.b.Send(id, target, opts)
		if err != nil {
			return result{}, err
		}
		return result{r, a.b.History(path)}, nil
	}, func(r result, err error) {
		if !current() {
			return
		}
		a.update(path, func(v *fileView) {
			v.pending = nil
			if err != nil {
				v.err = err.Error()
				return
			}
			v.response, v.history = r.resp, r.history
		})
	})
}

// CancelRequest aborts path's request in flight.
func (a *Area) CancelRequest(path string) {
	p := a.view(path).pending
	if p == nil {
		return
	}
	id := p.id
	go a.b.Cancel(id)
	a.update(path, func(v *fileView) { v.pending, v.err = nil, Cancelled })
}

// ShowResponse shows a response of the file's history.
func (a *Area) ShowResponse(path, id string) {
	shell.Go(a.s, func() (*httpfile.Response, error) { return a.b.Response(id) }, func(r *httpfile.Response, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		if _, open := a.views[path]; open {
			a.update(path, func(v *fileView) { v.response, v.err = r, "" })
		}
	})
}

// agentResponse shows a response an agent's send_http_request got: the
// file's response tab shows it without taking the focus, and its history
// lists it. A request the user is sending for the file stays in front.
func (a *Area) agentResponse(e AgentResponse) {
	if !IsHTTPFile(e.File) {
		return
	}
	type result struct {
		resp    *httpfile.Response
		history []httpfile.Response
	}
	shell.Go(a.s, func() (result, error) {
		r, err := a.b.Response(e.ID)
		if err != nil {
			return result{}, err
		}
		return result{r, a.b.History(e.File)}, nil
	}, func(r result, err error) {
		if err != nil {
			return // the response is no longer kept: nothing to show
		}
		if a.view(e.File).pending != nil {
			a.update(e.File, func(v *fileView) { v.history = r.history })
			return
		}
		a.update(e.File, func(v *fileView) { v.response, v.history, v.err = r.resp, r.history, "" })
		a.openTab(e.File, false)
	})
}

// openTab opens path's response tab (openHttpResponse; addTab in the
// background when !activate).
func (a *Area) openTab(path string, activate bool) {
	id := TabID(path)
	if _, ok := a.s.Tab(id); ok {
		if activate {
			a.s.ActivateTab(id)
		}
		return
	}
	if _, ok := a.views[path]; !ok {
		a.views[path] = &fileView{}
	}
	t := newResponseTab(a, path)
	a.tabs[path] = t
	tab := shell.Tab{ID: id, Kind: TabKind, Title: "Response: " + filepath.Base(path), Tip: path, Path: path,
		Status: shell.DisplayPath(a.s.Workspace().Roots, path), Content: t}
	if activate {
		if ft := files.TabID(path); a.s.ActiveTab() != ft {
			if _, ok := a.s.Tab(ft); ok {
				a.s.ActivateTab(ft) // right after the file's own tab
			}
		}
		a.s.OpenTab(tab)
	} else {
		a.s.AddTab(tab)
	}
}

// tabClosed forgets the file's responses; the request in flight is
// cancelled (the useEditor subscription in store/httpClient.ts).
func (a *Area) tabClosed(path string) {
	if p := a.view(path).pending; p != nil {
		id := p.id
		go a.b.Cancel(id)
	}
	delete(a.views, path)
	delete(a.tabs, path)
}

// ---- copy, save, cookies, environments, new file ----

func (a *Area) copy(text, what string) {
	a.s.CopyText(text)
	a.s.Toast("Copied "+what, shell.ToastInfo)
}

// CopyResponseAsCurl copies the request behind a response as curl.
func (a *Area) CopyResponseAsCurl(id string) {
	shell.Go(a.s, func() (string, error) { return a.b.CurlOf(id) }, func(c string, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		a.copy(c, "as curl")
	})
}

// CopyRequestAsCurl copies the request under the active .http editor's
// cursor as curl, without sending it.
func (a *Area) CopyRequestAsCurl() {
	he := a.activeEditor()
	if he == nil {
		return
	}
	target, opts := a.target(he.path, he.ed.Text(), cursorLine(he.ed)), a.options()
	shell.Go(a.s, func() (string, error) { return a.b.Curl(target, opts) }, func(c string, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		a.copy(c, "as curl")
	})
}

// SaveBody saves a response's whole body (also when the tab shows only its
// start).
func (a *Area) SaveBody(r *httpfile.Response) {
	u := r.FinalURL
	if u == "" {
		u = r.URL
	}
	id, name := r.ID, SuggestedFileName(u, r.ContentType, r.Kind)
	shell.Go(a.s, func() (string, error) { return a.b.SaveBody(id, name) }, func(saved string, err error) {
		switch {
		case err != nil:
			a.s.Toast(err.Error(), shell.ToastError)
		case saved != "":
			a.s.Toast("Saved "+saved, shell.ToastInfo)
		}
	})
}

// ClearCookies forgets the cookies collected for path.
func (a *Area) ClearCookies(path string) {
	if path == "" {
		return
	}
	shell.Go(a.s, func() (struct{}, error) { a.b.ClearCookies(path); return struct{}{}, nil }, func(struct{}, error) {
		a.s.Toast("Cookies of this file cleared", shell.ToastInfo)
	})
}

// PickEnvironment opens the menu of the environments next to path at the
// pointer (pickEnvironment).
func (a *Area) PickEnvironment(path string) {
	if path == "" {
		return
	}
	shell.Go(a.s, func() ([]string, error) { return a.b.Environments(path) }, func(names []string, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		items := EnvironmentMenu(names, a.Env(path), func(env string) { a.SelectEnvironment(path, env) })
		a.s.OpenMenu(items)
	})
}

// EnvironmentMenu is the environment menu's items; the selected one is
// marked "✓" in its hint (shell.MenuItem has no checked state).
func EnvironmentMenu(names []string, selected string, pick func(string)) []shell.MenuItem {
	check := func(on bool) string {
		if on {
			return "✓"
		}
		return ""
	}
	items := []shell.MenuItem{{Label: "HTTP environment", Section: true},
		{Label: "No environment", Hint: check(selected == ""), Run: func() { pick("") }}}
	for _, n := range names {
		items = append(items, shell.MenuItem{Label: n, Hint: check(n == selected), Run: func() { pick(n) }})
	}
	if len(names) == 0 {
		items = append(items, shell.MenuItem{Label: "Define environments in http-client.env.json", Disabled: true})
	}
	return items
}

// NewFile creates requests.http (or requests-N.http) next to the active
// file, else in the active project, and opens it (newHttpFile).
func (a *Area) NewFile() {
	dir := ""
	if t, ok := a.s.Tab(a.s.ActiveTab()); ok && t.Kind == files.TabKind && shell.RootOf(a.s.Workspace().Roots, t.Path) != "" {
		dir = EnvDir(t.Path)
	} else {
		dir = a.s.ActiveRoot()
	}
	if dir == "" {
		a.s.Toast("Open a folder first", shell.ToastInfo)
		return
	}
	template := FileTemplate(a.s.FormatKeys("Mod+Enter"))
	shell.Go(a.s, func() (string, error) {
		entries, err := a.b.ListDir(dir)
		if err != nil {
			return "", err
		}
		taken := map[string]bool{}
		for _, e := range entries {
			taken[e.Name] = true
		}
		path, err := a.b.CreateFile(dir, FreeHTTPFileName(taken))
		if err != nil {
			return "", err
		}
		return path, a.b.WriteFile(path, template)
	}, func(path string, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		a.s.Bus.Publish(files.OpenFileRequest{Path: path, Line: 7})
	})
}

// HistoryLabel is a history entry's label in the response tab's select.
func HistoryLabel(h httpfile.Response) string {
	name := h.Name
	if name == "" {
		name = h.Method + " " + ShortURL(h.URL)
	}
	return strconv.Itoa(h.Status) + " " + name
}

// ---- Ask agent (store/httpClient.ts askAgentAboutHttp) ----

// Failed: the view shows a failure worth asking about, a send that failed
// (not a cancelled one) or a status ≥ 400 (lib/failurePrompts.ts
// httpFailed).
func Failed(errText string, r *httpfile.Response) bool {
	if errText != "" {
		return errText != Cancelled
	}
	return r != nil && r.Status >= 400
}

// FailurePrompt is the prompt around AgentReport's description of the
// exchange (lib/failurePrompts.ts httpFailurePrompt); status 0: no
// response.
func FailurePrompt(report string, status int) string {
	what := "This HTTP request failed"
	if status != 0 {
		what = "This HTTP request got an error response"
		if status >= 500 {
			what = "This HTTP request got a server error"
		}
	}
	return what + ". Find out why and tell me how to fix the request or the code that serves it. Do not send requests that change data without asking me.\n\n" + report
}

// CanAskAgent: path's response tab shows a failure the agent can look at
// (canAskAgentAboutHttp).
func (a *Area) CanAskAgent(path string) bool {
	v := a.views[path]
	return path != "" && v != nil && v.pending == nil && Failed(v.err, v.response) && (v.response != nil || v.sent != nil)
}

// AskAgent hands the shown failure of path's response tab to the agent
// chat; send sends it right away.
func (a *Area) AskAgent(path string, send bool) {
	if !a.CanAskAgent(path) {
		a.s.Toast("No failed request to ask about", shell.ToastInfo)
		return
	}
	v := a.views[path]
	// The editor's text when the file is open (the response may be from
	// history), else what was sent; with neither, "" makes AgentReport read
	// the saved file.
	text, line := "", 1
	if v.sent != nil {
		text, line = v.sent.text, v.sent.line
	}
	if he := a.editors[path]; he != nil {
		text = he.ed.Text()
	}
	var resp *httpfile.Response
	if v.err == "" {
		resp = v.response
	}
	id, status := "", 0
	if resp != nil {
		id, status = resp.ID, resp.Status
	}
	target, errText := a.target(path, text, line), v.err
	root := shell.RootOf(a.s.Workspace().Roots, path)
	shell.Go(a.s, func() (string, error) { return a.b.AgentReport(target, id, errText) }, func(report string, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		a.s.Bus.Publish(agentreq.AskRequest{Prompt: FailurePrompt(report, status), Send: send, Root: root})
	})
}
