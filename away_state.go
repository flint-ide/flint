package main

import (
	"context"
	"time"

	"flint/internal/away"
	"flint/internal/usage"
)

// "Since you last looked" for a chat (docs/design/limits-and-progress.md):
// the window says when the user leaves a chat and when they are back, by its
// id only. A run's tab does the same in the workflows feature.

// Left says that the user stopped looking at the chat.
func (c *AgentChatAPI) Left(id string) { c.app.leaveChat(id, time.Now()) }

func (a *App) leaveChat(id string, now time.Time) {
	chat, ok := a.usageChats.get(id)
	if !ok {
		return
	}
	l := away.Leave(now, a.chatUsed(chat))
	a.away.Set(id, l)
	if a.agentMgr != nil && a.agentMgr.Busy(id) {
		l.Read(a.ctx, a.chatFolders(chat.cwd))
	} // else its next turn does (observeProgress)
}

// Back says that the user looks at the chat again and returns what happened
// since Left, nil when that is nothing worth a line.
func (c *AgentChatAPI) Back(ctx context.Context, id string) *away.Since {
	return c.app.backAtChat(ctx, id, time.Now())
}

func (a *App) backAtChat(ctx context.Context, id string, now time.Time) *away.Since {
	l := a.away.Take(id)
	chat, ok := a.usageChats.get(id)
	if l == nil || !ok {
		return nil
	}
	s := l.Since(ctx, now, a.chatUsed(chat), nil)
	if s != nil && a.agentMgr != nil {
		for _, q := range a.agentMgr.Questions() {
			if q.SessionID == id {
				s.Questions++
			}
		}
	}
	return s
}

func (a *App) chatUsed(c usageChat) usage.Totals {
	return a.usage.ChatTotals(c.chat, a.currentSettings().Usage.Prices)
}

// chatFolders are the folders a chat in cwd changes: cwd, or every worktree
// of a joint group in its lead's.
func (a *App) chatFolders(cwd string) func(context.Context) []string {
	return func(context.Context) []string {
		var out []string
		store := a.taskStore()
		for _, id := range a.tasksByFolder(cwd) {
			if _, t, ok := store.Find(id); ok && t.Worktree != "" {
				out = append(out, t.Worktree)
			}
		}
		if len(out) == 0 {
			out = []string{cwd}
		}
		return out
	}
}
