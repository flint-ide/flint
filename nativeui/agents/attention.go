package agents

import (
	"strings"

	as "flint/internal/agentsession"
	"flint/nativeui/app"
)

// What a chat's events mean for the user (lib/attention.ts chatSignals,
// lib/chatAnnouncer.ts, lib/approvalAlerts.ts): an approval request is a
// need until it is settled or its turn ends; a turn that ended is finished
// work. They reach the platform area's attention model (nativeui/app) on
// the bus, which notifies and keeps the Dock badge and the in-app notice.

// ChatInfo is what a chat's signals need to know of it.
type ChatInfo struct {
	Agent, Cwd string
	// Title is its tab's title; Parent the chat that started it ("" for
	// none).
	Title, Parent string
}

// ChatSignal is one thing a chat's event means: a need (Need set), a closed
// need (Closed), the end of the tab's needs (Ended) or finished work
// (Finished set).
type ChatSignal struct {
	Need     *app.Need
	Closed   string
	Ended    string
	Finished *app.Notice
}

// ApprovalKey is the key of a chat's approval request.
func ApprovalKey(sessionID, requestID string) string { return "chat:" + sessionID + "|" + requestID }

// TurnAfter is whether a chat is in a turn after an event of kind. Only
// turn_start opens one: history a resumed chat replays is not a turn.
func TurnAfter(inTurn bool, kind string) bool {
	switch kind {
	case as.KindTurnStart:
		return true
	case as.KindTurnEnd:
		return false
	}
	return inTurn
}

const maxApprovalBody = 140

// ApprovalNotice is the notification of one permission request: the text
// never carries more than the tool's title (approvalNotice).
func ApprovalNotice(agent, cwd string, req as.PermissionRequest) (title, body string) {
	what := req.ToolCall.Title
	if what == "" {
		what = req.ToolCall.Kind
	}
	if what == "" {
		what = "a tool call"
	}
	what = strings.Join(strings.Fields(what), " ")
	body = folderName(cwd) + ": " + what
	if r := []rune(body); len(r) > maxApprovalBody {
		body = string(r[:maxApprovalBody-1]) + "…"
	}
	return agent + " is waiting for your approval", body
}

// ChatSignals is what one event of a chat means for the user. inTurn is the
// chat's turn before the event (TurnAfter): a request outside a turn is
// replayed history, and so is a turn end without a turn. A child agent
// (Parent set) asks like any agent, but its turn ends are its parent's to
// hear.
func ChatSignals(sessionID string, e as.Event, inTurn bool, chat ChatInfo) []ChatSignal {
	tab := ChatTabID(sessionID)
	switch e.Kind {
	case as.KindPermission:
		if !inTurn || e.Permission == nil {
			return nil
		}
		title, body := ApprovalNotice(chat.Agent, chat.Cwd, *e.Permission)
		return []ChatSignal{{Need: &app.Need{Key: ApprovalKey(sessionID, e.Permission.ID), Kind: "approval", Title: title, Body: body,
			Tab: tab, InApp: chat.Agent + " is waiting for your approval in " + folderName(chat.Cwd)}}}
	case as.KindPermissionSettled:
		if e.RequestID == "" {
			return nil
		}
		return []ChatSignal{{Closed: ApprovalKey(sessionID, e.RequestID)}}
	case as.KindTurnEnd:
		out := []ChatSignal{{Ended: tab}}
		if inTurn && e.StopReason != as.StopCancelled && chat.Parent == "" {
			body := "The agent finished its turn"
			if e.StopReason == as.StopError {
				body = "The agent stopped with an error"
			}
			title := chat.Title
			if title == "" {
				title = chat.Agent
			}
			out = append(out, ChatSignal{Finished: &app.Notice{Title: title, Body: body, Tab: tab}})
		}
		return out
	}
	return nil
}

// announce tells the attention model what an event of chat c means
// (store/agentChat.ts announce); id is the chat's id in this window.
func (a *Area) announce(id string, c *session, e as.Event) {
	switch e.Kind {
	case as.KindTurnStart, as.KindTurnEnd, as.KindPermission, as.KindPermissionSettled:
	default:
		return
	}
	inTurn := c.inTurn
	c.inTurn = TurnAfter(inTurn, e.Kind)
	title := c.info.Agent
	if t, ok := a.s.Tab(ChatTabID(id)); ok && t.Title != "" {
		title = t.Title
	}
	for _, sig := range ChatSignals(id, e, inTurn, ChatInfo{Agent: c.info.Agent, Cwd: c.info.Cwd, Title: title, Parent: c.parent}) {
		switch {
		case sig.Need != nil:
			a.s.Bus.Publish(app.NeedOpened{Need: *sig.Need})
		case sig.Closed != "":
			a.s.Bus.Publish(app.NeedClosed{Key: sig.Closed})
		case sig.Ended != "":
			a.s.Bus.Publish(app.TabNeedsClosed{Tab: sig.Ended})
		case sig.Finished != nil:
			n := sig.Finished
			a.s.Bus.Publish(app.WorkDone{Title: n.Title, Body: n.Body, Tab: n.Tab})
		}
	}
}

// noteInChat shows a line of Flint's in a chat (attention:alert about a
// chat's tab: a notice that did not arrive, a first message that failed)
// (store/agentChat.ts noteInChat).
func (a *Area) noteInChat(e app.Alert) {
	sid, ok := strings.CutPrefix(e.Tab, "chat:")
	if !ok {
		return
	}
	id := a.lid(sid)
	c := a.chats[id]
	if c == nil {
		return
	}
	if c.chat.Apply(as.Event{SessionID: id, Kind: as.KindError, Text: e.Title + ": " + e.Body}) {
		a.chatChanged()
		a.s.Invalidate()
	}
}
