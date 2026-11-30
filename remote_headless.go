//go:build headless

package main

import (
	"context"
	"log/slog"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/cli"
	"flint/internal/cli/clisock"
	"flint/internal/diag"
	"flint/internal/remotecode"
	"flint/internal/remotefs"
	"flint/internal/remoteproto"
	"flint/internal/remotesession"
)

// The daemon's side of remote workspaces (docs/design/remote-workspaces.md):
// with --allow-desktop the command line's socket accepts a session from the
// bridge ssh started, answers it with the command line's own commands, keeps
// chat transcripts, and keeps an open permission question for the desktop to
// answer when there is no console.

// remoteTree is the process table ViaSSH reads; tests replace it with a fake
// that puts an sshd above the bridge.
var remoteTree clisock.Tree = clisock.SystemTree{}

// remoteServesFiles is false in tests that stand for a daemon older than
// stage (b): it serves runs, tasks and chats, and lists no file methods.
var remoteServesFiles = true

// remoteServesCode is false in tests that stand for a daemon older than
// stage (c): it lists no language server or debugging methods.
var remoteServesCode = true

// Timings of the open questions kept for a desktop; tests shorten them.
var (
	// desktopGrace is how long a question stays open after the last desktop
	// session closed: it covers a reconnect.
	desktopGrace = 60 * time.Second
	desktopPoll  = time.Second
)

// remoteOptions fills the socket's remote session options: a session when
// the daemon was started with --allow-desktop, else the sentence that says
// how to start it.
func (a *App) remoteOptions(reg *cli.Registry, o *clisock.Options) {
	if !headless.allowDesktop {
		o.RemoteOff = clisock.RefusedNoFlag
		return
	}
	a.transcript.Store(newTranscripts(func(id string) bool {
		if a.agentMgr == nil {
			return false
		}
		_, open := a.agentMgr.Live()[id]
		return open
	}))
	feed := remotesession.NewFeed(func(n int) { slog.Info("remote sessions", "open", n) })
	a.remoteFeed.Store(feed)
	o.RemoteWho = func(pid int) (cli.Caller, error) { return clisock.ViaSSH(pid, remoteTree, a.callerFacts()) }
	var files remotesession.Files
	if remoteServesFiles {
		files = remotefs.New(remotefs.Config{Trusted: a.isTrusted})
	}
	var code func(notify func(string, any)) remotesession.CodeService
	if remoteServesCode {
		code = func(notify func(string, any)) remotesession.CodeService {
			return remotecode.New(remotecode.Config{Notify: notify, Languages: a.remoteLanguages, Debugger: remoteDebugger{a}})
		}
	}
	o.Remote = func(open clisock.RemoteOpen) clisock.RemoteSession {
		return remotesession.New(remotesession.Config{
			RPC: open.RPC, Hangup: open.Hangup, Who: open.Who, Feed: feed, Files: files, Code: code,
			Hello: a.remoteHello,
			Dispatch: func(ctx context.Context, req cli.Request, env cli.Env) cli.Response {
				return cli.DispatchWith(ctx, reg, req, env)
			},
		})
	}
}

// remoteHello is what the daemon tells a desktop: its version, its folders
// and whether each is trusted, and whether it has a console.
func (a *App) remoteHello() remoteproto.HelloResult {
	h := remoteproto.HelloResult{Version: diag.Version(version), Console: headless.console != nil}
	for _, f := range a.projectRoots() {
		h.Folders = append(h.Folders, remoteproto.Folder{Path: f, Trusted: a.isTrusted(f)})
	}
	return h
}

// holdForDesktop keeps an open permission question for a desktop session to
// answer, when there is no console: it returns true when a session is open.
// The question is refused after the last session was gone for desktopGrace,
// and left alone when it was answered meanwhile (the desktop's Deny, or
// elsewhere).
func (a *App) holdForDesktop(session string, req as.PermissionRequest, title string) bool {
	feed := a.remoteFeed.Load()
	if feed.Count() == 0 {
		return false
	}
	go func() {
		ctx, cancel := context.WithCancel(a.quitContext())
		defer cancel()
		gone := a.questionGone(ctx, session, req.ID)
		var absent time.Time
		tick := time.NewTicker(desktopPoll)
		defer tick.Stop()
		for {
			select {
			case <-gone:
				return
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			if feed.Count() > 0 {
				absent = time.Time{}
				continue
			}
			if absent.IsZero() {
				absent = time.Now()
			}
			if time.Since(absent) >= desktopGrace {
				headlessNotice("refused an agent's permission request (no one to ask): %s", title)
				a.refusePermission(session, req)
				return
			}
		}
	}()
	return true
}
