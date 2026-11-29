package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/cli"
	"flint/internal/features/workflows"
)

// The agent chats' commands of the flint command line (`flint chat …`):
// the permission questions agents wait on, listed and answered
// (docs/design/unattended-runs.md, "The command line"). Listing and
// denying need a human caller (Kind Acts: the caller classification refuses
// agents, detached and unknown callers; a list of every chat's questions,
// with their folders and inputs, is not an agent's to read); allowing is a human decision asked in Flint's own dialog (the
// daemon: on its console). This file is the only caller of Manager.Answer.

// minIDPrefix is the shortest prefix of a chat's or a request's id the
// commands take.
const minIDPrefix = 8

func (c *AgentChatAPI) cliCommands() []cli.Command {
	idArgs := []cli.Arg{{Name: "chat", Max: 128}, {Name: "request", Max: 256}}
	return []cli.Command{
		{
			Path: "chat questions", Summary: "List the permission questions agents wait on", Kind: cli.Acts,
			Help: "Only a person in a terminal can list them: agents, and processes that did not come from a terminal, are refused.\n" +
				"CHAT and REQUEST are the first 8 characters of the ids, which chat allow and chat deny take.\n" +
				"With --json: the full ids, the tool call's kind, its input (redacted) and the options.",
			Run: c.cliQuestions,
		},
		{
			Path: "chat deny", Summary: "Refuse an agent's permission question", Kind: cli.Acts, Args: idArgs,
			Help: "Only a person in a terminal can answer: agents, and processes that did not come from a terminal, are refused.",
			Run:  func(_ context.Context, call *cli.Call) (cli.Result, error) { return c.cliAnswer(call, false) },
		},
		{
			Path: "chat allow", Summary: "Allow an agent's permission question once", Kind: cli.Acts, Args: idArgs, Human: true,
			Help: "Flint asks you first in its own dialog (the daemon: on its console), with the tool call and its folder;\n" +
				"the command waits for your answer. It allows this one call, never \"always\".",
			Ask: c.cliAllowQuestion,
			Run: func(_ context.Context, call *cli.Call) (cli.Result, error) { return c.cliAnswer(call, true) },
		},
	}
}

// questionLine is one open question as chat questions --json shows it.
type questionLine struct {
	Chat    string                `json:"chat"`
	Agent   string                `json:"agent"`
	Request string                `json:"request"`
	Folder  string                `json:"folder"`
	Title   string                `json:"title"`
	Kind    string                `json:"kind"`
	Input   string                `json:"input"`
	Since   int64                 `json:"since"`
	Options []as.PermissionOption `json:"options"`
}

func (c *AgentChatAPI) questions() []as.Question {
	if c.app.agentMgr == nil {
		return nil
	}
	return c.app.agentMgr.Questions()
}

func (c *AgentChatAPI) cliQuestions(context.Context, *cli.Call) (cli.Result, error) {
	qs := c.questions()
	lines := make([]questionLine, 0, len(qs))
	rows := make([][]string, 0, len(qs))
	now := time.Now()
	for _, q := range qs {
		cq := chatQuestion(q)
		lines = append(lines, questionLine{
			Chat: q.SessionID, Agent: q.Agent, Request: q.Request.ID, Folder: q.Cwd, Title: cq.Title, Kind: cq.Kind,
			Input: cq.Input, Since: q.Since, Options: q.Request.Options,
		})
		rows = append(rows, []string{
			workflows.ShortID(q.SessionID), q.Agent, workflows.ShortID(q.Request.ID), waitedFor(now, q.Since),
			fmt.Sprintf("%s   (%s)", cq.Title, homeShort(q.Cwd)),
		})
	}
	if len(rows) == 0 {
		return cli.Result{Text: "No agent waits for an answer.", JSON: lines}, nil
	}
	return cli.Result{Text: cli.Table([]string{"CHAT", "AGENT", "REQUEST", "WAITING", "WHAT"}, rows), JSON: lines}, nil
}

// waitedFor is how long a question has waited, in the largest whole unit.
func waitedFor(now time.Time, sinceMS int64) string {
	d := now.Sub(time.UnixMilli(sinceMS))
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", max(int(d.Seconds()), 0))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh", int(d.Hours()))
}

// homeShort writes the home folder as ~.
func homeShort(p string) string {
	home, _ := os.UserHomeDir()
	return tildePath(p, home)
}

// resolveQuestion finds the open question named by a chat id (or a unique
// prefix of at least 8 characters) and a request id (the same, within
// that chat).
func resolveQuestion(qs []as.Question, chat, request string) (as.Question, error) {
	match := func(id, arg string) bool { return id == arg || len(arg) >= minIDPrefix && strings.HasPrefix(id, arg) }
	var chats []string
	for _, q := range qs {
		if match(q.SessionID, chat) && !slices.Contains(chats, q.SessionID) {
			chats = append(chats, q.SessionID)
		}
	}
	switch {
	case len(chats) == 0 && len(chat) < minIDPrefix:
		return as.Question{}, fmt.Errorf("no open question in chat %s: give its id or at least %d characters of it (flint chat questions)", chat, minIDPrefix)
	case len(chats) == 0:
		return as.Question{}, fmt.Errorf("no open question in chat %s (answered meanwhile, or its turn ended)", chat)
	case len(chats) > 1:
		return as.Question{}, fmt.Errorf("%s names several chats: %s", chat, strings.Join(chats, ", "))
	}
	var found []as.Question
	for _, q := range qs {
		if q.SessionID == chats[0] && match(q.Request.ID, request) {
			found = append(found, q)
		}
	}
	switch len(found) {
	case 0:
		return as.Question{}, fmt.Errorf("no open question %s in chat %s (answered meanwhile, or its turn ended)", request, chats[0])
	case 1:
		return found[0], nil
	}
	ids := make([]string, len(found))
	for i, q := range found {
		ids[i] = q.Request.ID
	}
	return as.Question{}, fmt.Errorf("%s names several requests: %s", request, strings.Join(ids, ", "))
}

// cliAllowQuestion is chat allow's question: who asks to do what, where.
// It ends (Done) when the question goes away, answered elsewhere.
func (c *AgentChatAPI) cliAllowQuestion(ctx context.Context, call *cli.Call) (cli.Question, error) {
	q, err := resolveQuestion(c.questions(), call.Arg(0), call.Arg(1))
	if err != nil {
		return cli.Question{}, err
	}
	cq := chatQuestion(q)
	var b strings.Builder
	fmt.Fprintf(&b, "Chat %s in %s\n", q.SessionID, q.Cwd)
	if cq.Kind != "" {
		fmt.Fprintf(&b, "Kind: %s\n", cq.Kind)
	}
	if cq.Input != "" {
		b.WriteString("Input:\n" + cq.Input + "\n")
	}
	b.WriteString("\nThis allows this one call.")
	done := make(chan struct{})
	go func() {
		c.app.agentMgr.WaitQuestion(ctx, q.SessionID, q.Request.ID)
		close(done)
	}()
	return cli.Question{
		Title: fmt.Sprintf("Allow %s to %s?", q.Agent, cq.Title), Message: b.String(), OK: "Allow",
		Key: fmt.Sprintf("%s/%s/%d", q.SessionID, q.Request.ID, q.Since), Done: done,
	}, nil
}

// cliAnswer answers the question chat request names: allow once, or deny.
func (c *AgentChatAPI) cliAnswer(call *cli.Call, allow bool) (cli.Result, error) {
	if c.app.agentMgr == nil {
		return cli.Result{}, errors.New("agent chats are not available")
	}
	q, err := resolveQuestion(c.questions(), call.Arg(0), call.Arg(1))
	if err != nil {
		return cli.Result{}, err
	}
	if err := c.app.agentMgr.Answer(q.SessionID, q.Request.ID, allow); err != nil {
		return cli.Result{}, err
	}
	text := "Denied."
	if allow {
		text = "Allowed once."
	}
	return cli.Result{Text: text, JSON: map[string]any{"chat": q.SessionID, "request": q.Request.ID, "allowed": allow}}, nil
}
