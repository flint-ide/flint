package agents

import (
	"slices"
	"strings"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/usage"
	"flint/nativeui/shell"
)

// The chats of the window (store/agentChat.ts): starting and adopting them,
// sending, stopping, answering questions, and applying the agents' events.

// session is one chat.
type session struct {
	a      *Area
	info   as.SessionInfo
	parent string
	chat   Chat
	// attachments go with the next message.
	attachments []as.Attachment
	// draftOpen is the draft flag last reported to Go (DraftChanged).
	draftOpen bool
	draftWait debounce
	budget    *BudgetStatus
	dismissed string // the alerts whose warning was closed (alertsKey)
	view      *chatView
	closed    bool
}

// Chat returns the transcript of a chat (tests, views); nil when unknown.
func (a *Area) Chat(id string) *Chat {
	if c := a.chats[id]; c != nil {
		return &c.chat
	}
	return nil
}

// Chats are the open chats' ids in the order they were opened.
func (a *Area) Chats() []string { return slices.Clone(a.order) }

// StartChat opens a conversation with agent in cwd in a new tab
// (store/agentChat.ts start); done, if set, gets the chat's id ("" when it
// could not start).
func (a *Area) StartChat(agent, cwd string, done ...func(id string)) {
	a.starting = agent
	shell.Go(a.s, func() (as.SessionInfo, error) { return a.b.Start(agent, cwd) }, func(info as.SessionInfo, err error) {
		a.starting = ""
		if err != nil {
			a.s.Toast("Could not start "+agent+": "+err.Error(), shell.ToastError)
			for _, f := range done {
				f("")
			}
			return
		}
		// The chat:opened event Go emits for it may have been adopted
		// already: Adopt ignores ids it has, so there is one tab either way.
		a.Adopt(info, "", false)
		for _, f := range done {
			f(info.ID)
		}
	})
}

// Adopt adds a chat Go opened and its tab; ids it has are ignored. With
// background the tab opens without taking focus (store/agentChat.ts adopt).
func (a *Area) Adopt(info as.SessionInfo, parent string, background bool) {
	if a.chats[info.ID] != nil {
		return
	}
	c := &session{a: a, info: info, parent: parent}
	c.view = newChatView(a, c)
	a.chats[info.ID] = c
	a.order = append(a.order, info.ID)
	tab := shell.Tab{ID: ChatTabID(info.ID), Kind: TabKind, Title: info.Agent, Tip: info.Cwd, Path: info.Cwd, Content: c.view}
	if background {
		a.s.AddTab(tab)
	} else {
		a.s.OpenTab(tab)
	}
	a.refreshBudget(info.ID)
}

// agentEvent applies an agent's event to its chat (agent:event).
func (a *Area) agentEvent(e as.Event) {
	c := a.chats[e.SessionID]
	if c == nil {
		return // closed meanwhile, or not this window's
	}
	wasBusy := c.chat.Busy
	if !c.chat.Apply(e) {
		return
	}
	if wasBusy && !c.chat.Busy {
		a.turnEnded(e.SessionID)
	}
	if e.Kind == as.KindPermission || e.Kind == as.KindTurnEnd {
		a.revealSettled()
	}
	a.s.Invalidate()
}

// turnEnded: a chat whose turn ended while its tab was not the open one is
// unseen (store/agents.ts refresh).
func (a *Area) turnEnded(id string) {
	a.unseen = NextUnseen(a.unseen, []string{id}, chatOfTab(a.s.ActiveTab()), a.liveKeys())
}

// SetDraft replaces the chat's draft (the composer's text).
func (a *Area) SetDraft(id, text string) {
	if c := a.chats[id]; c != nil {
		c.view.setDraft(text)
	}
}

// Send sends the chat's draft with its attachments (store/agentChat.ts
// send); nothing while a turn runs or the draft is empty.
func (a *Area) Send(id string) {
	c := a.chats[id]
	if c == nil || c.chat.Busy {
		return
	}
	text := strings.TrimSpace(c.view.draft())
	if text == "" {
		return
	}
	atts := c.attachments
	c.attachments = nil
	c.view.setDraft("")
	c.chat.AddUserMessage(text, atts)
	c.reportDraft()
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.Prompt(id, text, atts) }, func(_ struct{}, err error) {
		if err == nil || c.closed {
			return
		}
		c.chat.Apply(as.Event{SessionID: id, Kind: as.KindError, Text: err.Error()})
		c.chat.Apply(as.Event{SessionID: id, Kind: as.KindTurnEnd, StopReason: "error"})
	})
}

// Cancel interrupts the running turn.
func (a *Area) Cancel(id string) {
	go func() {
		if err := a.b.Cancel(id); err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		}
	}()
}

// Respond answers a permission request; the answer shows at once.
func (a *Area) Respond(id, requestID, optionID, optionName string) {
	c := a.chats[id]
	if c == nil {
		return
	}
	c.chat.AnswerPermission(requestID, optionName)
	go func() {
		if err := a.b.Respond(id, requestID, optionID); err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		}
	}()
}

// Attach adds a file (or a part of one) to the next message; the same
// attachment twice is kept once.
func (a *Area) Attach(id string, at as.Attachment) {
	c := a.chats[id]
	if c == nil {
		return
	}
	if slices.ContainsFunc(c.attachments, func(x as.Attachment) bool {
		return x.Path == at.Path && x.StartLine == at.StartLine && x.EndLine == at.EndLine
	}) {
		return
	}
	c.attachments = append(c.attachments, at)
}

// Detach removes an attachment.
func (a *Area) Detach(id string, i int) {
	if c := a.chats[id]; c != nil && i >= 0 && i < len(c.attachments) {
		c.attachments = slices.Delete(c.attachments, i, i+1)
	}
}

// requestClose asks before a working agent is stopped (EditorArea.tsx).
func (c *session) requestClose(close func()) {
	if !c.chat.Busy {
		close()
		return
	}
	c.a.s.Confirm("The agent is still working. Stop it and close the chat?", "Stop", func(ok bool) {
		if ok {
			close()
		}
	})
}

// dispose stops the chat's agent and forgets the chat (store/agentChat.ts
// stop).
func (c *session) dispose() {
	a, id := c.a, c.info.ID
	c.closed = true
	delete(a.chats, id)
	a.order = slices.DeleteFunc(a.order, func(x string) bool { return x == id })
	a.unseen = slices.DeleteFunc(a.unseen, func(x string) bool { return x == id })
	a.unsettle(id)
	go func() { _ = a.b.Stop(id) }()
}

// reportDraft tells Go, once the flag has held for 300 ms, whether the chat
// has a draft: another agent's message is refused meanwhile
// (lib/draftReport.ts).
func (c *session) reportDraft() {
	c.draftWait.run(c.a.s, 300*time.Millisecond, func() {
		open := strings.TrimSpace(c.view.draft()) != ""
		if c.closed || open == c.draftOpen {
			return
		}
		c.draftOpen = open
		id := c.info.ID
		go func() { _ = c.a.b.DraftChanged(id, open) }()
	})
}

// --- budgets (store/usage.ts) ---

func alertsKey(alerts []usage.Alert) string {
	var parts []string
	for _, al := range alerts {
		parts = append(parts, al.Scope+"/"+al.Key+"/"+al.Kind+"/"+ftoa(al.Limit)+"/"+btoa(al.Overridden))
	}
	return strings.Join(parts, "|")
}

func (a *Area) refreshBudget(id string) {
	shell.Go(a.s, func() (BudgetStatus, error) { return a.b.Budget(id), nil }, func(b BudgetStatus, _ error) {
		if c := a.chats[id]; c != nil {
			c.budget = &b
		}
	})
}

// ContinueOverBudget lets new turns run although a budget is spent.
func (a *Area) ContinueOverBudget(id string) {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.Override(id) }, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		}
		a.refreshBudget(id)
	})
}

func (a *Area) usageChanged() {
	a.usage.wait.run(a.s, 250*time.Millisecond, func() {
		a.usage.version++
		a.usagePanel.reload()
		for _, id := range a.order {
			a.refreshBudget(id)
		}
	})
	if a.followed > 0 {
		a.tasks.relist(a) // a turn's usage arrives after its end
	}
}

// usageAlert: in front, a toast (store/usage.ts; the notification for a
// window in the background is the alerts' part, not ported).
func (a *Area) usageAlert(e UsageAlert) {
	a.refreshBudget(e.SessionID)
	a.s.Toast("Agent budget: "+AlertText(e.Alert, e.TaskTitle), shell.ToastInfo)
}
