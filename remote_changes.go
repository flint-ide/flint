package main

import (
	as "flint/internal/agentsession"
	"flint/internal/features/workflows"
	"flint/internal/remoteproto"
)

// What changed, for the remote workspaces' sessions (docs/design/remote-
// workspaces.md, "Remote daemon changes"): App.emit tells the feed about a
// fixed list of the core's events, and nothing else. No payload crosses the
// wire: the desktop reads again through the commands, which already redact
// what they must.

// remoteFeed is set by the headless daemon started with --allow-desktop.
// (Declared on App in app.go.)

// observeRemote maps one event to a topic of remote.changed. It does nothing
// when no feed exists.
func (a *App) observeRemote(name string, data []any) {
	f := a.remoteFeed.Load()
	if f == nil {
		return
	}
	if c, ok := remoteTopic(name, data); ok {
		f.Publish(c)
	}
}

// remoteTopic is the topic of an event, ok false for any event the remote
// workspace has no use for.
func remoteTopic(name string, data []any) (remoteproto.Changed, bool) {
	switch name {
	case workflows.EventChanged:
		return remoteproto.Changed{Runs: true}, true
	case eventTasksChanged:
		return remoteproto.Changed{Tasks: true}, true
	case eventChatQuestions:
		return remoteproto.Changed{Questions: true}, true
	case eventChatOpened:
		return remoteproto.Changed{Chats: true}, true
	case eventAgentEvent:
		if len(data) == 1 {
			if e, ok := data[0].(as.Event); ok && e.SessionID != "" && e.Seq > 0 && e.Kind != "" {
				return remoteproto.Changed{ChatSeqs: map[string]uint64{e.SessionID: e.Seq}}, true
			}
		}
	}
	return remoteproto.Changed{}, false
}
