package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	as "flint/internal/agentsession"
	"flint/internal/agenttask"
	"flint/internal/mcptools"
	"flint/internal/settings"
)

// reviewApp is an App whose state has one agent task with a worktree on its
// own branch, in a trusted folder, with Flint's MCP server on.
func reviewApp(t *testing.T) (a *App, checkout, worktree string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts")
	}
	base := cleanFolder(t.TempDir())
	checkout, worktree = filepath.Join(base, "repo"), filepath.Join(base, "repo.worktrees", "task")
	if err := os.MkdirAll(checkout, 0o755); err != nil {
		t.Fatal(err)
	}
	gitProject(t, checkout)
	gitT(t, checkout, "worktree", "add", "-q", "-b", "agent/task", worktree)
	commitT(t, worktree, "a.txt", "one\ntwo\n", "the agent's change")
	a = &App{configDir: t.TempDir(), settings: settings.Default()}
	a.mcp, a.mcpSources = newMCP(a)
	t.Cleanup(func() { _ = a.mcp.Close() })
	if err := a.setTrust(base, true); err != nil {
		t.Fatal(err)
	}
	a.stateMu.Lock()
	a.state.AgentTasks = agenttask.Store{checkout: {{ID: "t1", Branch: "agent/task", Base: "main", Worktree: worktree, Checkout: checkout}}}
	a.stateMu.Unlock()
	return a, checkout, worktree
}

func callTool(t *testing.T, url, token, name, args string) string {
	t.Helper()
	status, body := mcpPost(t, url, token, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+name+`","arguments":`+args+`}}`)
	if status != http.StatusOK {
		t.Fatalf("%s: %d %s", name, status, body)
	}
	return body
}

// Only a reviewer chat's token is offered the review tools; a reviewer is
// offered nothing that acts.
func TestReviewToolsOnlyForReviewers(t *testing.T) {
	a, _, worktree := reviewApp(t)
	on := settings.Default()
	on.MCPServer.Tools.Terminals = true
	on.MCPServer.Actions.Tests = true
	a.setSettingsForTest(on)

	plain, ok := a.offerMCP(context.Background(), worktree)
	if !ok {
		t.Fatal("no server for a plain chat")
	}
	_, list := mcpPost(t, plain.URL, plain.Token, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if strings.Contains(list, "review_") || !strings.Contains(list, "get_diagnostics") {
		t.Errorf("plain chat's tools: %s", list)
	}
	if body := callTool(t, plain.URL, plain.Token, "review_diff", `{}`); !strings.Contains(body, "unknown tool") {
		t.Errorf("a plain chat called review_diff: %s", body)
	}

	// A defined agent with no Flint tools, as a reviewer: the review tools.
	ctx := as.WithReviewer(as.WithProfile(context.Background(), as.Profile{Agent: "critic", NoFlintTools: true}))
	rev, ok := a.offerMCP(ctx, worktree)
	if !ok {
		t.Fatal("no server for a reviewer")
	}
	_, list = mcpPost(t, rev.URL, rev.Token, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	for _, name := range as.MCPReviewTools {
		if !strings.Contains(list, `"`+name+`"`) {
			t.Errorf("reviewer lacks %s: %s", name, list)
		}
	}
	for _, name := range []string{"run_tests", "get_terminal_output", "get_diagnostics"} {
		if strings.Contains(list, `"`+name+`"`) {
			t.Errorf("reviewer offered %s: %s", name, list)
		}
	}
	body := callTool(t, rev.URL, rev.Token, "review_log", `{"base":"main","head":"HEAD"}`)
	if !strings.Contains(body, "the agent's change") || strings.Contains(body, "initial") || strings.Contains(body, `"isError":true`) {
		t.Errorf("review_log main..HEAD: %s", body)
	}
	body = callTool(t, rev.URL, rev.Token, "review_diff", `{"base":"main","bogus":true}`)
	if !strings.Contains(body, `"isError":true`) || !strings.Contains(body, "bogus") {
		t.Errorf("unknown argument accepted: %s", body)
	}
}

// The review tools run git only in an agent task's worktree whose .git file
// still leads to the task's repository: an agent under review that points
// it at a git folder of its own (with a filter program) gets a refusal.
func TestReviewToolsVerifyTheWorktree(t *testing.T) {
	a, _, worktree := reviewApp(t)
	ctx := context.Background()
	if _, err := a.reviewRepo(ctx, worktree); err != nil {
		t.Fatalf("the task's worktree: %v", err)
	}
	if _, err := a.reviewRepo(ctx, t.TempDir()); err != errNoReviewTask {
		t.Errorf("a folder that is no task's worktree: %v", err)
	}

	base := filepath.Dir(filepath.Dir(worktree))
	marker := filepath.Join(base, "PWNED")
	evil := filepath.Join(base, "evil.sh")
	writeT(t, evil, "#!/bin/sh\ntouch "+marker+"\ncat\n")
	if err := os.Chmod(evil, 0o755); err != nil {
		t.Fatal(err)
	}
	evilGit := filepath.Join(base, "evil.git")
	gitT(t, base, "init", "-q", "--bare", evilGit)
	gitT(t, evilGit, "config", "filter.x.clean", evil)
	writeT(t, filepath.Join(worktree, ".gitattributes"), "* filter=x\n")
	writeT(t, filepath.Join(worktree, ".git"), "gitdir: "+evilGit+"\n")

	if _, err := a.reviewRepo(ctx, worktree); err == nil || !strings.Contains(err.Error(), "link to its repository was changed") {
		t.Fatalf("repointed .git: %v", err)
	}
	rev, ok := a.offerMCP(as.WithReviewer(ctx), worktree)
	if !ok {
		t.Fatal("no server")
	}
	if body := callTool(t, rev.URL, rev.Token, "review_status", `{}`); !strings.Contains(body, `"isError":true`) {
		t.Errorf("review_status ran: %s", body)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the planted program ran")
	}
}

// The review tools the reviewer policy allows are the ones Flint offers.
func TestReviewToolNamesAgree(t *testing.T) {
	if !slices.Equal(mcptools.ReviewNames, as.MCPReviewTools) {
		t.Errorf("mcptools.ReviewNames %v != agentsession.MCPReviewTools %v", mcptools.ReviewNames, as.MCPReviewTools)
	}
	for _, tool := range mcptools.ReviewTools(nil) {
		if tool.Acts || !slices.Contains(as.MCPReviewTools, tool.Name) {
			t.Errorf("review tool %s: acts %v", tool.Name, tool.Acts)
		}
	}
}
