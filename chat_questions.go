package main

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/cli"
	"flint/internal/feature"
	"flint/internal/git"
	"flint/internal/redact"
)

// Open permission questions (docs/design/unattended-runs.md, "Questions
// that stay"): the session manager keeps them; a page that connects later
// asks for them (AgentChatAPI.Questions, on every "chat:questions"), the run
// tab shows a step's (featureHost.ChatQuestions) and the command line lists
// and answers them (cli_chat.go).

// eventChatQuestions tells the pages that the open questions changed; it
// carries nothing: they ask AgentChatAPI.Questions.
const eventChatQuestions = "chat:questions"

// maxQuestionInput bounds a question's input outside its chat.
const maxQuestionInput = 1500

// LiveChat is a chat open in this process.
type LiveChat struct {
	ID   string `json:"id"`
	Busy bool   `json:"busy"`
}

// Questions are the open permission questions of every chat, oldest first:
// a page that opened after a question was asked shows it with its buttons
// (they answer through Respond).
func (c *AgentChatAPI) Questions() []as.Question {
	if c.app.agentMgr == nil {
		return []as.Question{}
	}
	qs := c.app.agentMgr.Questions()
	if qs == nil {
		qs = []as.Question{}
	}
	return qs
}

// Live lists the chats open in this process and whether each works, so a
// page restores a chat that is still open as live instead of dormant.
func (c *AgentChatAPI) Live() []LiveChat {
	out := []LiveChat{}
	if c.app.agentMgr == nil {
		return out
	}
	for id, busy := range c.app.agentMgr.Live() {
		out = append(out, LiveChat{ID: id, Busy: busy})
	}
	slices.SortFunc(out, func(x, y LiveChat) int { return cmp.Compare(x.ID, y.ID) })
	return out
}

// ChatQuestions are the open questions of one chat for the run tab:
// redacted, bounded, one line of title.
func (h featureHost) ChatQuestions(chat string) []feature.ChatQuestion {
	if h.a.agentMgr == nil || chat == "" {
		return nil
	}
	var out []feature.ChatQuestion
	for _, q := range h.a.agentMgr.Questions() {
		if q.SessionID == chat {
			out = append(out, chatQuestion(q))
		}
	}
	return out
}

// chatQuestion is q as shown outside its chat: the title on one line, the
// input redacted and cut, the options as they are.
func chatQuestion(q as.Question) feature.ChatQuestion {
	tc := q.Request.ToolCall
	out := feature.ChatQuestion{
		Request: q.Request.ID, Title: questionTitle(q), Kind: tc.Kind, Input: questionInput(tc.Input), Since: q.Since,
		Options: make([]feature.ChatQuestionOption, len(q.Request.Options)),
	}
	for i, o := range q.Request.Options {
		out.Options[i] = feature.ChatQuestionOption{ID: o.ID, Name: o.Name, Kind: o.Kind}
	}
	return out
}

// questionTitle is the tool call's title on one line, redacted.
func questionTitle(q as.Question) string {
	t := strings.Join(strings.Fields(cli.Clean(redact.String(q.Request.ToolCall.Title))), " ")
	return shortText(cmp.Or(t, "use a tool"), 200)
}

// questionInput is a tool call's input redacted, cleaned and cut.
func questionInput(in string) string {
	in = strings.TrimSpace(cli.Clean(redact.String(in)))
	if len(in) > maxQuestionInput {
		in = strings.ToValidUTF8(in[:maxQuestionInput], "") + "…"
	}
	return in
}

// reviewGitRisks reads git's configuration for a reviewer chat's git
// command (agentsession.ReviewGitRisks).
func reviewGitRisks(ctx context.Context, dir string) (as.GitRisks, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	r, err := git.ReviewRisks(ctx, dir)
	return as.GitRisks{Program: r.Program, ShowSignature: r.ShowSignature, FSMonitor: r.FSMonitor}, err
}

// questionGone is a channel closed when the open question requestID of
// chat session goes (answered, settled, its turn over) or ctx ends; nil
// when there is no such question to watch.
func (a *App) questionGone(ctx context.Context, session, requestID string) <-chan struct{} {
	if a.agentMgr == nil {
		return nil
	}
	if _, ok := a.agentMgr.Question(session, requestID); !ok {
		return nil
	}
	gone := make(chan struct{})
	go func() {
		a.agentMgr.WaitQuestion(ctx, session, requestID)
		close(gone)
	}()
	return gone
}
