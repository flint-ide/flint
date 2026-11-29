package main

import (
	"context"
	"strings"
	"testing"

	"flint/internal/lsp"
	"flint/internal/mcptools"
	"flint/internal/remoteproto"
	"flint/internal/runconfig"
)

func TestRemoteTextIsBinaryWhateverTheRemoteSaid(t *testing.T) {
	tests := []struct {
		name       string
		res        remoteproto.ReadResult
		data       string
		binary     bool
		readOnly   bool
		wantText   string
		wantNoVers bool
	}{
		{"text", remoteproto.ReadResult{Version: "sha256:" + strings.Repeat("a", 64), Size: 5}, "héllo", false, false, "héllo", false},
		{"invalid utf8 said text", remoteproto.ReadResult{Version: "sha256:" + strings.Repeat("a", 64), Size: 4}, "caf\xe9", true, false, "", true},
		{"nul said text", remoteproto.ReadResult{Version: "sha256:" + strings.Repeat("a", 64), Size: 3}, "a\x00b", true, false, "", true},
		{"said binary", remoteproto.ReadResult{Binary: true, Size: 3}, "", true, false, "", true},
		{"truncated cut at a boundary", remoteproto.ReadResult{Truncated: true, Size: 9999}, "ab\xc3", false, true, "ab", true},
		{"truncated, really binary", remoteproto.ReadResult{Truncated: true, Size: 9999}, "\xff\xfe\xfd\xfc\xfb", true, false, "", true},
	}
	for _, tc := range tests {
		f := remoteText(tc.res, []byte(tc.data))
		if f.Binary != tc.binary || f.ReadOnly != tc.readOnly || f.Content != tc.wantText || (tc.wantNoVers && f.Version != "") {
			t.Errorf("%s: %+v", tc.name, f)
		}
	}
}

func TestRemoteBindingsRefuseBeforeAnythingIsSent(t *testing.T) {
	// No hub at all: every binding fails on the machine, before a path matters.
	w := &RemoteWorkspaceAPI{app: &App{ctx: context.Background()}}
	v := "sha256:" + strings.Repeat("0", 64)
	checks := map[string]error{}
	_, checks["ListDir"] = w.ListDir("box", "/srv/a", "")
	_, checks["StatFile"] = w.StatFile("box", "/srv/a", "x")
	_, checks["ReadFile"] = w.ReadFile("box", "/srv/a", "x")
	_, checks["WriteFile"] = w.WriteFile("box", "/srv/a", "x", "y", v)
	_, checks["GitStatus"] = w.GitStatus("box", "/srv/a")
	_, checks["GitShow"] = w.GitShow("box", "/srv/a", "x")
	_, checks["GitCommit"] = w.GitCommit("box", "/srv/a", "m", []string{"x"})
	checks["StartSearch"] = w.StartSearch("box", "/srv/a", "s1", RemoteSearchOptions{Query: "q"})
	for name, err := range checks {
		if err == nil {
			t.Errorf("%s accepted an unknown machine", name)
		}
	}

	// Bad shapes are refused by the bindings themselves, whatever the machine.
	_, err := w.ReadFile("box", "/srv/a", "../x")
	if err == nil || !strings.Contains(err.Error(), "invalid path") {
		t.Errorf("traversal: %v", err)
	}
	for _, p := range []string{"/etc/passwd", `C:\x`, `a\b`, ".git/config", "a//b", "a/"} {
		if _, err := w.ReadFile("box", "/srv/a", p); err == nil || !strings.Contains(err.Error(), "invalid path") {
			t.Errorf("%q: %v", p, err)
		}
		if _, err := w.WriteFile("box", "/srv/a", p, "y", v); err == nil || !strings.Contains(err.Error(), "invalid path") {
			t.Errorf("write %q: %v", p, err)
		}
	}
	if _, err := w.WriteFile("box", "/srv/a", "x", strings.Repeat("a", remoteproto.MaxEdit+1), v); err == nil || !strings.Contains(err.Error(), remoteTooLargePrefix) {
		t.Errorf("oversized: %v", err)
	}
	if _, err := w.WriteFile("box", "/srv/a", "x", "caf\xe9", v); err == nil {
		t.Error("invalid UTF-8 accepted")
	}
	if _, err := w.WriteFile("box", "/srv/a", "x", "y", "md5:1"); err == nil {
		t.Error("a bad version accepted")
	}
	if _, err := w.GitCommit("box", "/srv/a", "m", []string{".git/hooks/x"}); err == nil || strings.Contains(err.Error(), "not available") {
		t.Errorf("git path: %v", err)
	}
	if _, err := w.GitCommit("box", "/srv/a", "", []string{"x"}); err == nil {
		t.Error("an empty message accepted")
	}
	if err := w.StartSearch("box", "/srv/a", "bad id!", RemoteSearchOptions{Query: "q"}); err == nil {
		t.Error("a bad search id accepted")
	}
	if err := w.StartSearch("box", "/srv/a", "s1", RemoteSearchOptions{Query: strings.Repeat("q", remoteproto.MaxQuery+1)}); err == nil {
		t.Error("a long query accepted")
	}
}

// A remote document must never reach a binding that acts on this machine.
func TestLocalPathRefusesRemoteDocuments(t *testing.T) {
	uri := "flint-remote://box/0/src/main.go"
	for _, p := range []string{uri, "FLINT-REMOTE://box/0/x", " flint-remote:x", "", "relative/path.go", "src/main.go", "./x"} {
		if localPath(p) == nil {
			t.Errorf("localPath(%q) accepted", p)
		}
	}
	for _, p := range []string{"/home/me/project/main.go", "/tmp/x"} {
		if err := localPath(p); err != nil {
			t.Errorf("localPath(%q) = %v", p, err)
		}
	}

	// Each binding: refused or dropped, and nothing of the App is touched (a
	// zero App would panic if a language server, shell or process were reached).
	app := &App{ctx: context.Background()}
	lspAPI := &LSPAPI{app: app}
	if st := lspAPI.Open("/home/me/project", uri, "package main"); st != (lsp.Status{}) {
		t.Errorf("LSP Open: %+v", st)
	}
	lspAPI.Open(uri, "/home/me/project/x.go", "x")
	lspAPI.Change(uri, "x")
	lspAPI.Saved(uri)
	lspAPI.Close(uri)

	if err := (&TerminalAPI{app: app}).Start("t1", uri, 80, 24, nil); err == nil {
		t.Error("TerminalAPI.Start accepted a remote folder")
	}
	if _, err := (&RunAPI{app: app}).Configs(uri); err == nil {
		t.Error("RunAPI.Configs accepted a remote root")
	}
	if err := (&RunAPI{app: app}).Start("r1", uri, runconfig.Config{}, 80, 24); err == nil {
		t.Error("RunAPI.Start accepted a remote root")
	}
	ws := &WorkspaceAPI{app: app}
	if _, err := ws.ReadFile(uri); err == nil {
		t.Error("WorkspaceAPI.ReadFile accepted a remote document")
	}
	if err := ws.WriteFile(uri, "x"); err == nil {
		t.Error("WorkspaceAPI.WriteFile accepted a remote document")
	}
	if _, err := ws.ListDir(uri); err == nil {
		t.Error("WorkspaceAPI.ListDir accepted a remote document")
	}
	if _, err := (&GitAPI{app: app}).Status(uri); err == nil {
		t.Error("GitAPI.Status accepted a remote directory")
	}

	snap := localEditor(mcptools.EditorSnapshot{
		Files:     []mcptools.OpenFile{{Path: "/home/me/a.go"}, {Path: uri, Dirty: true}},
		Active:    uri,
		Selection: &mcptools.Selection{Text: "secret remote text"},
	})
	if len(snap.Files) != 1 || snap.Files[0].Path != "/home/me/a.go" || snap.Active != "" || snap.Selection != nil {
		t.Errorf("snapshot = %+v", snap)
	}
	keep := localEditor(mcptools.EditorSnapshot{Files: []mcptools.OpenFile{{Path: "/home/me/a.go"}}, Active: "/home/me/a.go", Selection: &mcptools.Selection{Text: "x"}})
	if keep.Active != "/home/me/a.go" || keep.Selection == nil {
		t.Errorf("a local snapshot was changed: %+v", keep)
	}
}
