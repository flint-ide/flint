package agents

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	as "flint/internal/agentsession"
	"flint/nativeui/files"
	sess "flint/nativeui/session"
	"flint/nativeui/shell"
)

// The chats' part of the session (store/session.ts captureTab and apply,
// kind "chat"; store/agentChat.ts restore, wake and syncWithGo): a chat in
// the workspace is saved with its agent, engine, folder, model, draft and
// its recent transcript (lib/sessionSnapshot.ts trimChat), and whether its
// tab was settled. It comes back dormant: its transcript is shown idle and
// the agent is reconnected with the next message (Resume, or a new
// conversation that says so when the agent can't find it). A restored chat
// Go still has open is live again, and the open permission questions Go
// keeps show with their buttons. A task whose chat tab is gone reopens its
// conversation the same way (lib/agentTasks.ts resumableChat).

// ResumeBackend is implemented by a Backend that can reconnect chats; without
// it a restored chat continues in a new conversation.
type ResumeBackend interface {
	// Resume reopens a conversation of an earlier run (AgentChatAPI.Resume);
	// the returned id may differ from sessionID.
	Resume(agent, cwd, sessionID, engine string) (as.SessionInfo, error)
	// Live lists the chats open in this process (AgentChatAPI.Live).
	Live() []LiveChat
	// Questions are the open permission questions of every chat
	// (AgentChatAPI.Questions).
	Questions() []as.Question
}

// LiveChat mirrors main's LiveChat.
type LiveChat struct {
	ID   string
	Busy bool
}

// QuestionsChanged: an open permission question came or went
// (chat:questions).
type QuestionsChanged struct{}

// lid is the chat an agent's session id belongs to; rid the agent's session
// id of a chat, for calls about it.
func (a *Area) lid(id string) string {
	if l, ok := a.local[id]; ok {
		return l
	}
	return id
}

func (a *Area) rid(id string) string {
	if r, ok := a.remote[id]; ok {
		return r
	}
	return id
}

func (a *Area) link(local, remote string) {
	if local == remote {
		return
	}
	a.remote[local] = remote
	a.local[remote] = local
}

func (a *Area) unlink(local string) {
	delete(a.local, a.rid(local))
	delete(a.remote, local)
}

// chatChanged: something the session saves of a chat changed.
func (a *Area) chatChanged() { a.s.Bus.Publish(sess.Changed{}) }

func (a *Area) publishSession() {
	a.s.Bus.Publish(sess.Kind{Saved: "chat", Tab: TabKind, Save: a.saveChat, Restore: a.restoreTab})
	a.s.Bus.Publish(sess.Part{Save: func(s *sess.Snapshot, _ sess.Folders) {
		for _, id := range a.order {
			if c := a.chats[id]; c != nil && c.dormant {
				if s.Dormant == nil {
					s.Dormant = map[string]bool{}
				}
				s.Dormant[id] = true
			}
		}
	}})
}

func (a *Area) saveChat(tab *shell.Tab, f sess.Folders) func() any {
	id := chatOfTab(tab.ID)
	c := a.chats[id]
	if c == nil || !f.Inside(c.info.Cwd) {
		return nil
	}
	v := sess.ChatTab{Kind: "chat", Title: tab.Title, Settled: slices.Contains(a.settled, id),
		Chat: sess.SavedChat{ID: id, Agent: c.info.Agent, Engine: c.info.Engine, Cwd: c.info.Cwd, Model: c.info.Model,
			Chat: c.savedState(), Draft: c.view.draft(), Shortened: c.shortened}}
	return func() any { return v }
}

// savedState is the transcript as saved (trimChat), made again only when
// the chat changed.
func (c *session) savedState() sess.ChatState {
	if c.saved == nil || c.savedVersion != c.chat.Version {
		st := sess.TrimChat(SavedState(&c.chat))
		c.saved, c.savedVersion = &st, c.chat.Version
	}
	return *c.saved
}

func (a *Area) restoreTab(raw json.RawMessage, _ any, f sess.Folders) string {
	var t sess.ChatTab
	if !sess.Decode(raw, &t) || t.Chat.ID == "" {
		return ""
	}
	id := a.restoreChat(t.Chat)
	if t.Settled && !slices.Contains(a.restored, id) {
		// Hidden once the active tab is chosen: a settled tab is never
		// the one shown.
		a.restored = append(a.restored, id)
		if len(a.restored) == 1 && !a.s.Bus.Publish(sess.AfterRestore{Root: f.Root(), Run: a.settleRestored}) {
			a.settleRestored()
		}
	}
	return ChatTabID(id)
}

// settleRestored hides the settled chats restored, but the active tab
// (HideTab refuses the last one drawn).
func (a *Area) settleRestored() {
	ids := a.restored
	a.restored = nil
	for _, id := range ids {
		tab := ChatTabID(id)
		if a.chats[id] == nil || tab == a.s.ActiveTab() {
			continue
		}
		if a.s.HideTab(tab) && !slices.Contains(a.settled, id) {
			a.settled = append(a.settled, id)
		}
	}
}

// restoreChat re-creates a chat from a snapshot without starting its agent
// (store/agentChat.ts restore): its tab opens in the background. It returns
// the chat's id; a chat already open is kept as it is.
func (a *Area) restoreChat(sv sess.SavedChat) string {
	if id := a.lid(sv.ID); a.chats[id] != nil {
		return id
	}
	c := a.addChat(as.SessionInfo{ID: sv.ID, Agent: sv.Agent, Engine: sv.Engine, Cwd: sv.Cwd, Model: sv.Model}, "", true)
	c.dormant = true
	// An unknown value (a file written by hand) reads as the stronger note.
	switch sv.Shortened {
	case "":
	case sess.ShortenedDetails:
		c.shortened = sess.ShortenedDetails
	default:
		c.shortened = sess.ShortenedMessages
	}
	// A restored transcript is idle: nothing runs and unanswered questions
	// expired.
	c.chat = ChatFromSaved(sv.Chat)
	c.chat.Busy = false
	c.chat.Settle()
	c.chat.Version++
	c.view.setDraft(sv.Draft)
	a.scheduleSync() // it may still be open in Go, waiting for an answer
	return sv.ID
}

// ResumableChat is a task's remembered conversation as a chat to reopen
// (resumableChat); false before the task had a chat.
func ResumableChat(t TaskView) (sess.SavedChat, bool) {
	if t.Session == "" {
		return sess.SavedChat{}, false
	}
	return sess.SavedChat{ID: t.Session, Agent: t.Agent, Engine: t.Engine, Cwd: t.Worktree}, true
}

// ShortenedNotice is the line over a transcript that was shortened to fit
// the session file.
func ShortenedNotice(shortened, agent string) string {
	if shortened == sess.ShortenedDetails {
		return "Long messages and tool output were cut and diffs left out here, to keep the saved session under 4 MB; " + agent + " still has them."
	}
	return "Earlier messages were not kept here, to keep the saved session under 4 MB; " + agent + " still remembers them."
}

// wake reconnects a dormant chat (store/agentChat.ts wake): its
// conversation is resumed, or a new one started (and the chat says so) when
// the agent can't find it any more. done gets the error when neither works.
func (a *Area) wake(c *session, done func(error)) {
	a.waking++
	agent, cwd, id, engine := c.info.Agent, c.info.Cwd, c.info.ID, c.info.Engine
	rb, _ := a.b.(ResumeBackend)
	type woken struct {
		info    as.SessionInfo
		resumed error
	}
	shell.Go(a.s, func() (woken, error) {
		var w woken
		if rb != nil {
			w.info, w.resumed = rb.Resume(agent, cwd, id, engine)
		} else {
			w.resumed = errors.New("resuming is not available")
		}
		if w.resumed == nil {
			return w, nil
		}
		info, err := a.b.Start(agent, cwd)
		w.info = info
		return w, err
	}, func(w woken, err error) {
		a.waking--
		defer a.releaseHeld()
		if err != nil {
			done(err)
			return
		}
		if c.closed {
			go func() { _ = a.b.Stop(w.info.ID) }() // closed meanwhile: nobody uses it
			return
		}
		if w.resumed != nil {
			c.chat.AddError(fmt.Sprintf("Could not resume the earlier conversation (%s); continuing in a new one that does not see the messages above.", w.resumed))
		}
		a.link(id, w.info.ID)
		// What the agent runs in now, not what it ran in before the
		// restart.
		info := w.info
		info.ID, info.Agent, info.Cwd = id, agent, cwd
		if info.Engine == "" {
			info.Engine = c.info.Engine
		}
		if info.Model == "" {
			info.Model = c.info.Model
		}
		c.info = info
		c.dormant = false
		a.refreshBudget(id)
		a.chatChanged()
		done(nil)
	})
}

// releaseHeld adopts the chats Go opened while a reconnection ran, once none
// runs: the ones it linked are known by then.
func (a *Area) releaseHeld() {
	if a.waking > 0 {
		return
	}
	held := a.held
	a.held = nil
	for _, e := range held {
		a.Adopt(e.Info, e.Parent, e.Background)
	}
}

// chatOpened adopts a chat Go opened; a task's folder is shown first (as
// Open does), so its tab is not left without its project.
func (a *Area) chatOpened(e ChatOpened) {
	if e.TaskID != "" && a.chats[a.lid(e.Info.ID)] == nil {
		a.showFolder(e.Info.Cwd)
	}
	a.Adopt(e.Info, e.Parent, e.Background)
}

// showFolder attaches a task's folder to the workspace unless a workspace
// folder already holds it (store/agentTasks.ts showFolder).
func (a *Area) showFolder(path string) {
	if path == "" {
		return
	}
	for _, r := range a.s.Workspace().Roots {
		if isWithin(r, path) {
			return
		}
	}
	a.s.Bus.Publish(files.AddRootRequest{Path: path})
}

// scheduleSync brings the chats in line with Go soon.
func (a *Area) scheduleSync() {
	a.syncWait.run(a.s, 50*time.Millisecond, a.syncWithGo)
}

// syncWithGo: a dormant chat Go still has open is live again (busy as Go
// says), and the open permission questions show in the live chats, also
// those asked while nothing listened (syncWithGo).
func (a *Area) syncWithGo() {
	rb, ok := a.b.(ResumeBackend)
	if !ok || len(a.chats) == 0 {
		return
	}
	type state struct {
		live      []LiveChat
		questions []as.Question
	}
	shell.Go(a.s, func() (state, error) { return state{rb.Live(), rb.Questions()}, nil }, func(st state, _ error) {
		changed := false
		for _, id := range a.order {
			c := a.chats[id]
			if c == nil {
				continue
			}
			remote := a.rid(id)
			if c.dormant {
				if i := slices.IndexFunc(st.live, func(l LiveChat) bool { return l.ID == remote }); i >= 0 {
					c.dormant = false
					c.chat.Busy = st.live[i].Busy
					c.chat.Version++
					c.reportDraft()
					changed = true
				}
			}
			if !c.dormant && c.chat.MergeQuestions(remote, st.questions) {
				changed = true
			}
		}
		if changed {
			a.revealSettled()
			a.chatChanged()
			a.s.Invalidate()
		}
	})
}

// MergeQuestions shows the open questions Go keeps for the chat's session
// remote (mergeQuestions): one it lacks is added, one it settled without an
// answer is open again. It reports whether the chat changed.
func (c *Chat) MergeQuestions(remote string, questions []as.Question) bool {
	changed := false
	for _, q := range questions {
		if q.SessionID != remote || q.Request.ID == "" {
			continue
		}
		i := slices.IndexFunc(c.Items, func(it *Item) bool { return it.Type == ItemPermission && it.Request.ID == q.Request.ID })
		switch {
		case i < 0:
			c.Items = append(c.Items, &Item{Type: ItemPermission, Request: q.Request})
			changed = true
		case c.Items[i].Settled && c.Items[i].Answer == "":
			c.Items[i].Settled = false
			c.Items[i].Version++
			changed = true
		}
	}
	if changed {
		c.Version++
	}
	return changed
}

var itemTypes = map[ItemType]string{ItemUser: "user", ItemAssistant: "assistant", ItemThought: "thought", ItemTool: "tool",
	ItemPermission: "permission", ItemError: "error", ItemEnd: "end"}

// SavedState is a chat's transcript as the web UI's ChatState.
func SavedState(c *Chat) sess.ChatState {
	out := sess.ChatState{Plan: slices.Clone(c.Plan), Busy: c.Busy, Items: make([]sess.ChatItem, 0, len(c.Items))}
	if c.usage != nil {
		u := *c.usage
		out.Usage = &u
	}
	if c.Totals != (Totals{}) {
		t := c.Totals
		out.Totals = &sess.ChatTotals{InputTokens: t.InputTokens, OutputTokens: t.OutputTokens, CostUSD: t.CostUSD,
			ContextTokens: t.ContextTokens, ContextWindow: t.ContextWind}
	}
	for _, it := range c.Items {
		s := sess.ChatItem{Type: itemTypes[it.Type], Text: it.Text(), Attachments: it.Attachments, From: it.From,
			Call: it.Call, Request: it.Request, Settled: it.Settled, StopReason: it.StopReason, Usage: it.Usage}
		if it.Type == ItemPermission && it.Answer != "" {
			answer := it.Answer
			s.Answer = &answer
		}
		out.Items = append(out.Items, s)
	}
	return out
}

// ChatFromSaved is a chat from a saved transcript; items of a type it does
// not know are left out.
func ChatFromSaved(s sess.ChatState) Chat {
	c := Chat{Plan: s.Plan, Busy: s.Busy}
	if s.Usage != nil {
		u := *s.Usage
		c.usage = &u
	}
	if t := s.Totals; t != nil {
		c.Totals = Totals{InputTokens: t.InputTokens, OutputTokens: t.OutputTokens, CostUSD: t.CostUSD,
			ContextTokens: t.ContextTokens, ContextWind: t.ContextWindow}
	}
	for _, si := range s.Items {
		var typ ItemType
		for k, v := range itemTypes {
			if v == si.Type {
				typ = k
			}
		}
		if typ == 0 {
			continue
		}
		it := newText(typ, si.Text)
		it.Attachments, it.From, it.Call, it.Request, it.Settled, it.StopReason, it.Usage =
			si.Attachments, si.From, si.Call, si.Request, si.Settled, si.StopReason, si.Usage
		if si.Answer != nil {
			it.Answer = *si.Answer
		}
		c.Items = append(c.Items, it)
	}
	return c
}
