package main

import (
	"context"

	as "flint/internal/agentsession"
	"flint/internal/feature"
	"flint/internal/git"
	"flint/internal/redact"
)

// maxEventPrompt bounds the prompt a feature hears with a turn's start.
const maxEventPrompt = 4000

// notePrompt remembers the message the chat's next turn answers, redacted,
// for the turn's ChatEvent.
func (a *App) notePrompt(id, text string) {
	// Redacted before it is cut, so a cut never hides what gives a secret away.
	a.chatPrompts.Store(id, cutText(redact.Secrets(text), maxEventPrompt))
}

// featureChatEvent hands the features what an agent chat did
// (feature.Instance.ChatEvent).
func (a *App) featureChatEvent(e as.Event) {
	switch e.Kind {
	case as.KindTurnStart, as.KindTurnEnd, as.KindToolCall, as.KindToolCallUpdate, as.KindPermission, as.KindPermissionSettled:
	default:
		return
	}
	c, ok := a.usageChats.get(e.SessionID)
	if !ok {
		return
	}
	ev := feature.ChatEvent{Chat: e.SessionID, Agent: c.agent, Cwd: c.cwd, Event: e}
	if e.Kind == as.KindTurnStart {
		if p, ok := a.chatPrompts.LoadAndDelete(e.SessionID); ok {
			ev.Prompt = p.(string)
		}
	}
	store := a.taskStore()
	for _, id := range store.ChatTasks(cleanFolder(c.cwd)) {
		if _, t, ok := store.Find(id); ok {
			ev.Tasks = append(ev.Tasks, feature.ChatTask{ID: t.ID, Title: t.Title, Branch: t.Branch, Worktree: t.Worktree})
		}
	}
	a.features.ChatEvent(ev)
}

// committed tells the features about a commit Flint made for the user
// (feature.Instance.Committed): it isn't an agent's.
func (a *App) committed(ctx context.Context, r *git.Repo, rev string) {
	if hash, err := r.Resolve(ctx, rev); err == nil {
		a.features.Committed(r.Root, hash)
	}
}

// turnStarting lets the features note what a turn is about to change
// (feature.Instance.TurnStarting); the agent waits for it.
func (a *App) turnStarting(ctx context.Context, t as.Turn) {
	turn := feature.ChatTurn{Turn: t}
	if c, ok := a.usageChats.get(t.Session); ok && c.chat != t.Session {
		turn.Continues = c.chat
	}
	a.features.TurnStarting(ctx, turn)
}
