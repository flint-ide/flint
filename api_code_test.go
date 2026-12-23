package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/cli"
	"flint/internal/codenav"
	"flint/internal/codenav/codenavtest"
	"flint/internal/lsp"
	"flint/internal/mcpserver"
	"flint/internal/settings"
)

var codeDemo = map[string]string{
	"main.go":      "package main\n\nfunc main() { open() }\n\nfunc open() { shop() }\n",
	"shop/shop.go": "package shop\n\nfunc shop() {}\n",
}

// writeCode writes codeDemo into dir.
func writeCode(t *testing.T, dir string) {
	t.Helper()
	for name, text := range codeDemo {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// withServers gives the app language servers, gated as NewApp gates them.
func withServers(t *testing.T, a *App) (log func() string) {
	t.Helper()
	log = codenavtest.Install(t, codenavtest.Full)
	a.lsp = lsp.NewManager()
	a.lsp.Trusted = a.runTrusted
	t.Cleanup(a.lsp.Shutdown)
	return log
}

const callsShop = "main.go:5  open  func open() { shop() }"

// The code tools are listed where a language server could answer, and only
// there.
func TestCodeToolsAreOffered(t *testing.T) {
	f := queueFixture(t, 0)
	log := withServers(t, f.app)
	f.app.mcp, f.app.mcpSources = newMCP(f.app)
	t.Cleanup(func() { _ = f.app.mcp.Close() })
	offered := func(ctx context.Context) bool {
		t.Helper()
		srv, ok := f.app.offerMCP(ctx, f.repo)
		if !ok {
			t.Fatal("no server")
		}
		defer srv.Release()
		_, body := mcpPost(t, srv.URL, srv.Token, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
		if !strings.Contains(body, "get_diagnostics") {
			t.Fatalf("tools/list: %s", body)
		}
		query, path := strings.Contains(body, `"query_code"`), strings.Contains(body, `"find_call_path"`)
		if query != path {
			t.Fatalf("one without the other: %s", body)
		}
		return query
	}
	if offered(t.Context()) {
		t.Error("offered without a file of a language")
	}
	writeCode(t, f.repo)
	if !offered(t.Context()) {
		t.Error("not offered")
	}
	if offered(as.WithConfiner(t.Context(), func(argv, env []string) ([]string, []string, error) { return argv, env, nil })) {
		t.Error("offered to a confined chat")
	}
	off := f.app.settings
	off.MCPServer.Tools.Code = false
	on := f.app.settings
	f.app.setSettingsForTest(off)
	if offered(t.Context()) {
		t.Error("offered while switched off")
	}
	f.app.setSettingsForTest(on)
	if log() != "" {
		t.Errorf("offering started a server:\n%s", log())
	}
	t.Setenv("PATH", t.TempDir())
	if offered(t.Context()) {
		t.Error("offered without a language server")
	}
}

func TestCodeToolsAnswerOnlyWhereTheyMay(t *testing.T) {
	f := newSandboxFixture(t)
	log := withServers(t, f.app)
	writeCode(t, f.repo)
	writeCode(t, f.task.Worktree)
	code := agentCode{f.app}
	ask := func(ctx context.Context, root string) (string, error) {
		a, err := code.Ask(ctx, root, codenav.Callers, "shop", "", 0)
		if _, pathErr := code.FindPath(ctx, root, "main", "shop"); err != nil && pathErr == nil {
			t.Errorf("a call path although %v", err)
		}
		return a.String(), err
	}
	if _, err := ask(t.Context(), f.task.Worktree); !errors.Is(err, errCodeSandboxed) {
		t.Errorf("a confined agent's worktree: %v", err)
	}
	if _, err := ask(t.Context(), filepath.Join(f.task.Worktree, "shop")); !errors.Is(err, errCodeSandboxed) {
		t.Errorf("a folder in it: %v", err)
	}
	f.app.chatSandboxes.m.Store("confined", &chatSandbox{})
	if _, err := ask(mcpserver.WithCaller(t.Context(), "confined"), f.repo); !errors.Is(err, errCodeConfined) {
		t.Errorf("a confined chat: %v", err)
	}
	if err := f.app.setTrust(f.repo, false); err != nil {
		t.Fatal(err)
	}
	if _, err := ask(t.Context(), f.repo); !errors.Is(err, errCodeRestricted) {
		t.Errorf("Restricted Mode: %v", err)
	}
	if err := f.app.setTrust(f.repo, true); err != nil {
		t.Fatal(err)
	}
	// Confined chats may have written to the folder: only a server that runs.
	f.app.settings.AgentTasks.SandboxWorkspaceChats = settings.SandboxOn
	if _, err := ask(t.Context(), f.repo); !errors.Is(err, lsp.ErrNotRunning) {
		t.Errorf("a folder of confined chats: %v", err)
	}
	f.app.settings.AgentTasks.SandboxWorkspaceChats = settings.SandboxOff
	if log() != "" {
		t.Fatalf("a refused question started a server:\n%s", log())
	}

	got, err := ask(t.Context(), f.repo)
	if err != nil || !strings.Contains(got, callsShop) {
		t.Errorf("answer = %s, %v", got, err)
	}
	// The chat's own folder bounds the answer, though the server knows more.
	got, err = ask(t.Context(), filepath.Join(f.repo, "shop"))
	if err != nil || strings.Contains(got, "main.go") || !strings.Contains(got, "1 outside it (not shown)") {
		t.Errorf("answer in shop = %s, %v", got, err)
	}
	if n := strings.Count(log(), "start"); n != 1 {
		t.Errorf("%d servers for one open folder", n)
	}
}

func TestCodeCommands(t *testing.T) {
	f, reg := cliApp(t)
	withServers(t, f.app)
	writeCode(t, f.repo)
	run := func(dir string, args ...string) cli.Response {
		t.Helper()
		return cli.Dispatch(t.Context(), reg, cli.Request{Args: args, Cwd: dir}, func() cli.Caller { return cli.Caller{Agent: true, What: "claude"} })
	}
	for _, tt := range []struct {
		dir  string
		args []string
		exit int
		want string
	}{
		{f.repo, []string{"code", "callers", "shop"}, 0, callsShop},
		{f.repo, []string{"code", "usages", "shop", "--limit", "1"}, 0, "usages: 1\n" + callsShop},
		{filepath.Join(f.repo, "shop"), []string{"code", "symbols", "shop.go"}, 0, "shop/shop.go:3  shop  func shop() {}"},
		{filepath.Join(f.repo, "shop"), []string{"code", "definition", "main.go:5"}, 0, callsShop},
		{f.repo, []string{"code", "path", "main", "shop"}, 0, "→ shop (shop/shop.go:3)  called at main.go:5"},
		{f.repo, []string{"code", "path", "shop", "main"}, 1, "No chain of calls found from shop to main"},
		{f.repo, []string{"code", "usages", "nowhere"}, 1, "contains nowhere"},
		{f.repo, []string{"code", "usages", "shop", "--limit", "0"}, 2, "--limit must be"},
		{t.TempDir(), []string{"code", "usages", "shop"}, 1, "is not in a folder open in Flint"},
	} {
		res := run(tt.dir, tt.args...)
		if out := res.Stdout + res.Stderr; res.Exit != tt.exit || !strings.Contains(out, tt.want) {
			t.Errorf("%q: exit %d\n%s\nwant %d, %q", tt.args, res.Exit, out, tt.exit, tt.want)
		}
	}

	var p codenav.Path
	res := run(f.repo, "code", "path", "main", "shop", "--json")
	if err := json.Unmarshal([]byte(res.Stdout), &p); err != nil || len(p.Chains) != 1 || len(p.Chains[0]) != 3 || p.Chains[0][2].Path != "shop/shop.go" {
		t.Errorf("--json: %v\n%s", err, res.Stdout)
	}
	writeTwice := filepath.Join(f.repo, "again.go")
	if err := os.WriteFile(writeTwice, []byte("package main\n\nfunc shop() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.app.lsp.Shutdown()
	withServers(t, f.app) // the fake reads the folder once
	var many codenav.Ambiguous
	res = run(f.repo, "code", "callers", "shop", "--json")
	if err := json.Unmarshal([]byte(res.Stdout), &many); err != nil || res.Exit != 1 || many.Total != 2 || len(many.Candidates) != 2 {
		t.Errorf("ambiguous: %v\n%+v", err, res)
	}
	if err := f.app.setTrust(f.repo, false); err != nil {
		t.Fatal(err)
	}
	if res := run(f.repo, "code", "usages", "shop"); res.Exit != 1 || !strings.Contains(res.Stderr, "Restricted Mode") {
		t.Errorf("Restricted Mode: %+v", res)
	}
}

func TestFindCallPath(t *testing.T) {
	f := queueFixture(t, 0)
	withServers(t, f.app)
	writeCode(t, f.repo)
	heard := make(chan CallPathProgress, 100)
	f.app.emitHook = func(name string, data ...any) {
		if name == eventCallPath {
			heard <- data[0].(CallPathProgress)
		}
	}
	api := &LSPAPI{app: f.app}
	from := CodePosition{Path: filepath.Join(f.repo, "main.go"), Line: 2, Character: 5}
	to := CodePosition{Path: filepath.Join(f.repo, "shop", "shop.go"), Line: 2, Character: 5}
	p, err := api.FindCallPath("one", from, to)
	if err != nil || len(p.Chains) != 1 || p.From.Name != "main" || p.To.Name != "shop" {
		t.Fatalf("path = %+v, %v", p, err)
	}
	if got := <-heard; got.ID != "one" || got.Functions == 0 {
		t.Errorf("progress = %+v", got)
	}
	other := t.TempDir()
	for _, tt := range []struct {
		from, to CodePosition
		want     string
	}{
		{CodePosition{Path: "flint-remote://box/x/main.go"}, to, "only in folders on this computer"},
		{from, CodePosition{Path: filepath.Join(other, "x.go")}, "both functions must be in proj"},
		{CodePosition{Path: filepath.Join(other, "x.go")}, to, "outside"},
		{CodePosition{Path: from.Path, Line: 1}, to, "This is not a function"},
	} {
		if p, err := api.FindCallPath("two", tt.from, tt.to); err == nil || !strings.Contains(err.Error(), tt.want) || p.Chains == nil {
			t.Errorf("%+v: %v, want %q", tt.from, err, tt.want)
		}
	}
}

// Cancelling stops the search it names, not one started since.
func TestCancelCallPath(t *testing.T) {
	f := queueFixture(t, 0)
	f.app.lsp = lsp.NewManager()
	t.Cleanup(f.app.lsp.Shutdown)
	codenavtest.Install(t, codenavtest.Hang)
	writeCode(t, f.repo)
	api := &LSPAPI{app: f.app}
	from := CodePosition{Path: filepath.Join(f.repo, "main.go"), Line: 2, Character: 5}
	to := CodePosition{Path: filepath.Join(f.repo, "shop", "shop.go"), Line: 2, Character: 5}
	ended := make(chan error, 1)
	run := func(id string) {
		go func() { _, err := api.FindCallPath(id, from, to); ended <- err }()
		for running := false; !running; time.Sleep(time.Millisecond) {
			api.pathMu.Lock()
			running = api.pathID == id
			api.pathMu.Unlock()
		}
	}
	run("one")
	run("two")
	if err := <-ended; err == nil || !strings.Contains(err.Error(), "canceled") {
		t.Errorf("the first search ended with %v", err)
	}
	api.CancelCallPath("one")
	select {
	case err := <-ended:
		t.Fatalf("the second search ended with the first: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	api.CancelCallPath("two")
	if err := <-ended; err == nil {
		t.Error("the second search was not cancelled")
	}
}
