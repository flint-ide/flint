package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	as "flint/internal/agentsession"
	"flint/internal/agenttask"
	"flint/internal/cli"
	"flint/internal/features/workflows"
	"flint/internal/orchestrate"
)

// The commands that read and steer chats and stop tasks (`flint chat list`,
// show, send, stop; `flint task stop`): the pieces a remote workspace's panels
// need (docs/design/remote-workspaces.md, "New commands"), and a person at the
// daemon's terminal gets them too. A chat's transcript and the list of chats
// are not an agent's to read (Kind Acts, AgentRefused: the caller check
// refuses agents), as orchestration has its own tools and grants for that.

// chatLine is one chat as chat list --json shows it.
type chatLine struct {
	ID     string `json:"id"`
	Agent  string `json:"agent"`
	Folder string `json:"folder"`
	// State is working, waiting, idle, finished or failed (agenttask.Live).
	State string `json:"state"`
	Task  string `json:"task,omitempty"`
	// Stuck is what may mean that the agent is stuck (AgentChatAPI.Stuck).
	Stuck string `json:"stuck,omitempty"`
	// Last is the newest event number of the transcript, 0 without one.
	Last uint64 `json:"last"`
	// Live: the chat is open, so it takes messages.
	Live bool `json:"live"`
}

// chatShowView is chat show --json.
type chatShowView struct {
	Chat   string            `json:"chat"`
	Events []json.RawMessage `json:"events"`
	Last   uint64            `json:"last"`
	// Reset: events between --after and the oldest one kept were dropped, or
	// --after is ahead of the transcript: Events are all that is kept.
	Reset bool `json:"reset"`
	// More: the output was cut; ask again after the last event's number.
	More bool `json:"more"`
	// Earlier: the chat has no transcript from before this daemon started.
	Earlier bool `json:"earlier"`
}

func (c *AgentChatAPI) viewCommands() []cli.Command {
	chatArg := []cli.Arg{{Name: "chat", Max: 128}}
	return []cli.Command{
		{
			Path: "chat list", Summary: "List the agent chats of the folder", Kind: cli.Acts, Folder: true,
			Flags: []cli.Flag{{Name: "all", Usage: "the chats of every folder, not only this one and its tasks' worktrees"}},
			Help:  "Only a person in a terminal can list them: agents, and processes that did not come from a terminal, are refused.\nCHAT is the first 8 characters of the id, which the other chat commands take.",
			Run:   c.cliChatList,
		},
		{
			Path: "chat show", Summary: "Show a chat's events", Kind: cli.Acts, Args: chatArg,
			Flags: []cli.Flag{{Name: "after", Value: "<n>", Usage: "only the events after this number", Max: 20}},
			Help: "The events the chat view shows, from the transcript this daemon keeps (started with --allow-desktop;\n" +
				"it holds the newest 2,000 events and nothing from before the daemon started). At most 128 KiB.\n" +
				"With --json: the events, the newest number, and whether the transcript was reset or cut.",
			Run: c.cliChatShow,
		},
		{
			Path: "chat send", Summary: "Send a message to a chat", Kind: cli.Acts, Args: chatArg,
			Flags: []cli.Flag{
				{Name: "text", Value: "<text>", Usage: "the message", Required: true, File: true, Max: cli.MaxText},
				{Name: "image", Value: "<path>", Usage: "a PNG, JPEG, GIF or WebP image to send with it", Max: cli.MaxPath},
			},
			Help: "Like typing in the chat. Refused while the chat waits for a permission answer or works on the previous message.\n" +
				"An image is sent without its metadata (EXIF, GPS). Refused when the chat's agent takes none, or the image is over 3.75 MB or 8000 pixels a side.",
			Run: c.cliChatSend,
		},
		{
			Path: "chat stop", Summary: "End a chat and the agents it started", Kind: cli.Acts, Args: chatArg,
			Run: c.cliChatStop,
		},
	}
}

// chatIDs are the chats this Flint knows: open ones and those with a
// transcript.
func (c *AgentChatAPI) chatIDs() []string {
	a := c.app
	var ids []string
	if a.orch != nil {
		for _, n := range a.orch.All() {
			ids = append(ids, n.ID)
		}
	}
	more := a.transcript.Load().ids()
	if a.agentMgr != nil {
		for id := range a.agentMgr.Live() {
			more = append(more, id)
		}
	}
	for _, id := range more {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// resolveChat finds the chat a full id or a prefix of at least 8 characters
// names.
func resolveChat(ids []string, arg string) (string, error) {
	var found []string
	for _, id := range ids {
		if id == arg || len(arg) >= minIDPrefix && strings.HasPrefix(id, arg) {
			found = append(found, id)
		}
	}
	switch {
	case len(found) == 1:
		return found[0], nil
	case len(found) > 1:
		return "", fmt.Errorf("%s names several chats: %s", arg, strings.Join(found, ", "))
	case len(arg) < minIDPrefix:
		return "", fmt.Errorf("no chat %s: give its id or at least %d characters of it (flint chat list)", arg, minIDPrefix)
	}
	return "", fmt.Errorf("no chat %s (it was stopped, or this Flint started after it)", arg)
}

// under reports whether p is dir or inside it.
func under(p, dir string) bool {
	if p == "" || dir == "" {
		return false
	}
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// chatInFolder: the chat works in folder or in a worktree of one of the
// tasks of a repository checked out there.
func (a *App) chatInFolder(cwd, folder string) bool {
	if under(cwd, folder) {
		return true
	}
	for _, tasks := range a.taskStore() {
		for _, t := range tasks {
			if (t.Checkout == folder || under(t.Checkout, folder) || under(folder, t.Checkout)) && under(cwd, t.Worktree) {
				return true
			}
		}
	}
	return false
}

// taskOfChat maps chats to their tasks.
func (a *App) taskOfChat() map[string]string {
	out := map[string]string{}
	for _, tasks := range a.taskStore() {
		for _, t := range tasks {
			for _, s := range a.tasks.Sessions(t.ID) {
				out[s] = t.ID
			}
		}
	}
	return out
}

func (c *AgentChatAPI) cliChatList(_ context.Context, call *cli.Call) (cli.Result, error) {
	a := c.app
	tr := a.transcript.Load()
	taskOf := a.taskOfChat()
	live := map[string]bool{}
	if a.agentMgr != nil {
		live = a.agentMgr.Live()
	}
	lines := []chatLine{}
	rows := [][]string{}
	notices := ""
	for _, id := range c.chatIDs() {
		l := chatLine{ID: id, State: agenttask.Idle, Task: taskOf[id], Stuck: a.stuckText(id), Last: tr.last(id)}
		_, l.Live = live[id]
		if a.orch != nil {
			if n, ok := a.orch.Get(id); ok {
				l.Agent, l.Folder = n.Agent, n.Cwd
				if n.Live.State != "" {
					l.State = n.Live.State
				}
			}
		}
		if !call.Bool("all") && !a.chatInFolder(l.Folder, call.Folder) {
			continue
		}
		lines = append(lines, l)
		rows = append(rows, []string{workflows.ShortID(id), l.Agent, l.State, l.Task, homeShort(l.Folder)})
		if l.Stuck != "" {
			notices += fmt.Sprintf("%s: %s %s\n", workflows.ShortID(id), l.Agent, l.Stuck)
		}
	}
	if len(rows) == 0 {
		return cli.Result{Text: "No agent chats.", JSON: lines}, nil
	}
	return cli.Result{Text: cli.Table([]string{"CHAT", "AGENT", "STATE", "TASK", "FOLDER"}, rows) + notices, JSON: lines}, nil
}

func (c *AgentChatAPI) cliChatShow(_ context.Context, call *cli.Call) (cli.Result, error) {
	id, err := resolveChat(c.chatIDs(), call.Arg(0))
	if err != nil {
		return cli.Result{}, err
	}
	after, err := call.Int("after", 0, 0, 1<<62)
	if err != nil {
		return cli.Result{}, err
	}
	tr := c.app.transcript.Load()
	events, reset, more, ok := tr.after(id, uint64(after))
	if !ok {
		if tr == nil {
			return cli.Result{}, errors.New("this Flint keeps no chat transcripts (the headless daemon does with --allow-desktop)")
		}
		return cli.Result{}, errors.New("no events of this chat since this Flint started")
	}
	view := chatShowView{Chat: id, Events: events, Last: tr.last(id), Reset: reset, More: more,
		// The note is true when the transcript does not reach back to the chat's
		// first event: events were dropped, or the daemon started after the chat.
		Earlier: reset || tr.oldest(id) > 1}
	if view.Events == nil {
		view.Events = []json.RawMessage{}
	}
	return cli.Result{Text: transcriptText(events), JSON: view}, nil
}

// transcriptText prints the assistant's text and the tools' titles.
func transcriptText(events []json.RawMessage) string {
	var b strings.Builder
	for _, raw := range events {
		var e as.Event
		if json.Unmarshal(raw, &e) != nil {
			continue
		}
		switch {
		case e.Kind == as.KindMessageChunk:
			b.WriteString(e.Text)
		case e.Kind == as.KindUserMessage:
			b.WriteString("\n> " + e.Text + "\n")
			for _, at := range e.Attachments {
				b.WriteString("> [" + at.Path + "]\n")
			}
		case e.Kind == as.KindToolCall && e.ToolCall != nil && e.ToolCall.Title != "":
			b.WriteString("\n[" + e.ToolCall.Title + "]\n")
		case e.Kind == as.KindTurnEnd:
			b.WriteString("\n")
		}
	}
	return b.String()
}

func (c *AgentChatAPI) cliChatSend(_ context.Context, call *cli.Call) (cli.Result, error) {
	a := c.app
	if a.agentMgr == nil {
		return cli.Result{}, errors.New("agent chats are not available")
	}
	id, err := resolveChat(c.chatIDs(), call.Arg(0))
	if err != nil {
		return cli.Result{}, err
	}
	text := call.String("text")
	if strings.TrimSpace(text) == "" {
		return cli.Result{}, cli.Usagef("--text is empty")
	}
	if _, open := a.agentMgr.Live()[id]; !open {
		return cli.Result{}, errors.New("the chat is not open any more")
	}
	if n, ok := a.orchNode(id); ok && n.Live.State == agenttask.Waiting {
		return cli.Result{}, errors.New("the chat waits for a permission answer: answer it first (flint chat questions)")
	}
	if a.agentMgr.Busy(id) {
		return cli.Result{}, as.ErrBusy
	}
	if err := a.usageGate(id); err != nil {
		return cli.Result{}, err
	}
	var attachments, shown []as.Attachment
	if path := call.String("image"); path != "" {
		img, err := imageFile(call.Path(path))
		if err != nil {
			return cli.Result{}, err
		}
		attachments = []as.Attachment{{Path: filepath.Base(path), Image: img}}
		if attachments, err = a.withImages(id, attachments); err != nil {
			return cli.Result{}, err // before it is announced
		}
		shown = []as.Attachment{{Path: filepath.Base(path)}} // the transcript keeps its name only
	}
	// The window's chat shows what it sent itself; a transcript has none to
	// show, so the message is announced into it.
	if an, ok := a.agents.(announcer); ok && a.transcript.Load() != nil {
		if err := an.Announce(id, as.Event{Kind: as.KindUserMessage, Text: text, Attachments: shown}); err != nil {
			return cli.Result{}, err
		}
	}
	if err := a.promptChat(id, text, attachments, true, nil); err != nil {
		return cli.Result{}, err
	}
	return cli.Result{Text: "Sent.", JSON: map[string]any{"chat": id}}, nil
}

func (c *AgentChatAPI) cliChatStop(_ context.Context, call *cli.Call) (cli.Result, error) {
	id, err := resolveChat(c.chatIDs(), call.Arg(0))
	if err != nil {
		return cli.Result{}, err
	}
	if err := c.app.stopChatTree(id); err != nil {
		return cli.Result{}, err
	}
	return cli.Result{Text: "Stopped.", JSON: map[string]any{"chat": id}}, nil
}

// cliStop is task stop: the Stop button of the panel, which ends the task's
// running chats and keeps the worktree and the task.
func (t *TaskAPI) cliStop(_ context.Context, c *cli.Call) (cli.Result, error) {
	task, err := t.task(c.Arg(0))
	if err != nil {
		return cli.Result{}, err
	}
	a := t.app
	if a.agentMgr == nil {
		return cli.Result{}, errors.New("agent chats are not available")
	}
	stopped := 0
	var errs []error
	for _, s := range a.tasks.Sessions(task.ID) {
		if _, open := a.agentMgr.Live()[s]; !open {
			continue
		}
		stopped++
		if err := a.stopChatTree(s); err != nil {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return cli.Result{}, err
	}
	a.tasksChanged()
	return cli.Result{Text: fmt.Sprintf("Stopped %d chat(s) of task %s; its worktree is kept.", stopped, task.ID), JSON: map[string]any{"task": task.ID, "stopped": stopped}}, nil
}

// orchNode is the registry's record of a chat (not ok before the registry
// exists).
func (a *App) orchNode(id string) (n orchestrate.Node, ok bool) {
	if a.orch == nil {
		return n, false
	}
	return a.orch.Get(id)
}
