package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/codenav"
	"flint/internal/lsp"
	"flint/internal/mcpserver"
	"flint/internal/mcptools"
)

// Questions about code through the language servers (internal/codenav): the
// editor's Find Call Path, the agents' query_code and find_call_path and
// `flint code …` (docs/design/code-paths.md).
//
// A language server runs outside every sandbox and reads, and with some
// languages runs, the folder's code. So for an agent or the command line
// Flint asks none about a folder that isn't trusted, about a worktree a
// confined agent wrote, or for a confined agent; and where a confined chat may
// have written to the folder it starts none.

var (
	errCodeRestricted = errors.New("Restricted Mode: Flint answers no questions about the code of a folder you haven't trusted")
	errCodeSandboxed  = errors.New("Flint asks no language server about this folder: a confined agent wrote it, and a language server runs outside the sandbox. Search the files instead")
	errCodeConfined   = errors.New("Flint asks no language server for a sandboxed agent, because one runs outside the sandbox. Search the files with your own tools instead")
	errCodeRemote     = errors.New("Flint finds call paths only in folders on this computer")
)

// codeNav returns a codenav.Nav of root for a question from outside the
// editor, or why there is none. base is where its relative paths start.
func (a *App) codeNav(root, base string) (*codenav.Nav, error) {
	switch {
	case a.sandboxedWorktree(root):
		return nil, errCodeSandboxed
	case !a.isTrusted(root):
		return nil, errCodeRestricted
	}
	folder := codenav.Folder{Root: root, Server: a.serverFolder(root), Base: base, Allowed: a.codeFile}
	if a.inConfinedWorkspace(root) {
		folder.NoStart = "a confined agent may have written to this folder"
	}
	return codenav.New(a.lsp, folder)
}

// codeFile refuses files a confined agent wrote inside an open folder.
func (a *App) codeFile(path string) error {
	if a.sandboxedWorktree(filepath.Dir(path)) {
		return errCodeSandboxed
	}
	return nil
}

// serverFolder is the folder whose language servers answer about root: the
// open folder that holds it, whose servers may run already, else itself.
func (a *App) serverFolder(root string) string {
	open, err := a.rootOf(root)
	if err != nil || !a.runTrusted(open) {
		return root
	}
	if t, ok := taskContaining(a.taskStore(), cleanFolder(root)); ok && t.Worktree != cleanFolder(open) && inFolder(cleanFolder(open), t.Worktree) {
		return root // a worktree inside the open folder is a project of its own
	}
	return open
}

// offerCode reports whether a chat that starts in cwd is offered the code
// tools: they are on and a language server could answer.
func (a *App) offerCode(ctx context.Context, cwd string) bool {
	if !a.currentSettings().MCPServer.Tools.Code || as.Confined(ctx) {
		return false
	}
	nav, err := a.codeNav(cwd, "")
	if err != nil {
		return false
	}
	defer nav.Close()
	return nav.Available()
}

// withoutCode is a token filter without the code tools.
func withoutCode(allow func(string) bool) func(string) bool {
	return func(name string) bool {
		return !slices.Contains(mcptools.CodeNames, name) && (allow == nil || allow(name))
	}
}

// agentCode answers the agents' code tools. Whether it may is decided on
// every call: a folder may lose its trust while a chat runs.
type agentCode struct{ app *App }

func (c agentCode) nav(ctx context.Context, root string) (*codenav.Nav, error) {
	if c.app.chatSandboxes.sandbox(mcpserver.CallerFrom(ctx)) != nil {
		return nil, errCodeConfined
	}
	return c.app.codeNav(root, "")
}

func (c agentCode) Ask(ctx context.Context, root, query, symbol, file string, limit int) (codenav.Answer, error) {
	nav, err := c.nav(ctx, root)
	if err != nil {
		return codenav.Answer{}, err
	}
	defer nav.Close()
	return nav.Ask(ctx, query, symbol, file, limit)
}

func (c agentCode) FindPath(ctx context.Context, root, from, to string) (codenav.Path, error) {
	nav, err := c.nav(ctx, root)
	if err != nil {
		return codenav.Path{}, err
	}
	defer nav.Close()
	return nav.FindPath(ctx, codenav.End{Symbol: from}, codenav.End{Symbol: to}, codenav.DefaultLimits, nil)
}

// eventCallPath tells how far a FindCallPath is.
const eventCallPath = "lsp:callPath"

// CallPathProgress is sent with eventCallPath.
type CallPathProgress struct {
	ID        string `json:"id"`
	Functions int    `json:"functions"` // asked about so far
}

// CodePosition is where a function is, as the language servers count. Name is
// that of a symbol search's answer ("" for the name at the position itself).
type CodePosition struct {
	Path      string `json:"path"`
	Line      int    `json:"line"`
	Character int    `json:"character"`
	Name      string `json:"name"`
}

func (p CodePosition) end() codenav.End {
	return codenav.End{Symbol: p.Name, File: p.Path, Pos: &lsp.Position{Line: p.Line, Character: p.Character}}
}

// progressEvery bounds the progress events of a search.
const progressEvery = 100 * time.Millisecond

// FindCallPath looks for the chains of calls that lead from the function at
// one position to the one at another, both in the same open folder. The caller
// picks the id its progress (eventCallPath) comes with; a new search cancels
// the one before. The servers are those the editor uses.
func (l *LSPAPI) FindCallPath(id string, from, to CodePosition) (codenav.Path, error) {
	none := codenav.Path{Chains: [][]codenav.Step{}, Trails: []codenav.Trail{}, Ends: []codenav.Step{}, Notes: []string{}}
	if localPath(from.Path) != nil || localPath(to.Path) != nil {
		return none, errCodeRemote
	}
	root, err := l.app.rootOf(from.Path)
	if err != nil {
		return none, err
	}
	if other, err := l.app.rootOf(to.Path); err != nil || other != root {
		return none, fmt.Errorf("both functions must be in %s: no language server follows calls from one open folder into another", filepath.Base(root))
	}
	nav, err := codenav.New(l.app.lsp, codenav.Folder{Root: root, Server: root})
	if err != nil {
		return none, err
	}
	defer nav.Close()
	ctx, cancel := context.WithTimeout(l.app.ctx, mcptools.CallPathTimeout)
	l.pathMu.Lock()
	if l.pathCancel != nil {
		l.pathCancel()
	}
	l.pathID, l.pathCancel = id, cancel
	l.pathMu.Unlock()
	defer l.CancelCallPath(id)

	var last atomic.Int64
	p, err := nav.FindPath(ctx, from.end(), to.end(), codenav.DefaultLimits, func(functions, _ int) {
		now, before := time.Now().UnixMilli(), last.Load()
		if now-before >= progressEvery.Milliseconds() && last.CompareAndSwap(before, now) && ctx.Err() == nil {
			l.app.emit(eventCallPath, CallPathProgress{ID: id, Functions: functions})
		}
	})
	if err != nil {
		return none, errors.New(codenav.Explain(err))
	}
	return p, nil
}

// CancelCallPath stops the search id if it still runs.
func (l *LSPAPI) CancelCallPath(id string) {
	l.pathMu.Lock()
	defer l.pathMu.Unlock()
	if l.pathID == id && l.pathCancel != nil {
		l.pathCancel()
		l.pathCancel = nil
	}
}
