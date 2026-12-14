package agents

import (
	"slices"
	"strings"

	as "flint/internal/agentsession"
	"flint/nativeui/agents/agentreq"
	"flint/nativeui/extensions"
	"flint/nativeui/git"
	"flint/nativeui/shell"
)

// Requests from other areas (nativeui/agents/agentreq): hand a problem to
// the agent chat (lib/askAgent.ts) and open one agent task
// (store/agentTasks.ts openTask).

type (
	// AskRequest is agentreq.AskRequest.
	AskRequest = agentreq.AskRequest
	// OpenTaskRequest is agentreq.OpenTaskRequest.
	OpenTaskRequest = agentreq.OpenTaskRequest
)

// RedactContext is AgentChatAPI.RedactContext's argument and answer (main's
// ChatContext): the prompt and each attachment's path and text ("" when it
// has none).
type RedactContext struct {
	Prompt      string
	Attachments []RedactSnippet
}

// RedactSnippet is one attachment of a RedactContext.
type RedactSnippet struct {
	Path, Text string
}

// TaskMissing is the toast of an OpenTaskRequest whose task is not listed
// (features/projects/store.ts openItemTask).
const TaskMissing = "The agent task is not listed: its repository may not be open in this window"

func (a *Area) subscribeRequests() {
	s := a.s
	shell.Subscribe(s.Bus, a.Ask)
	shell.Subscribe(s.Bus, a.OpenTaskByID)
	// extensions:ask: askAgent({prompt, attachments}) (features/extensions/store.ts).
	shell.Subscribe(s.Bus, func(r extensions.AskRequest) {
		atts := make([]as.Attachment, len(r.Attachments))
		for i, p := range r.Attachments {
			atts[i] = as.Attachment{Path: p}
		}
		a.Ask(AskRequest{Prompt: r.Prompt, Attachments: atts})
	})
	// A commit, merge or checkout anywhere changes ahead/merged and the
	// counts (store/agentTasks.ts followTasks, git:changed).
	shell.Subscribe(s.Bus, func(git.Changed) {
		if a.followed == 0 {
			return
		}
		a.tasks.relist(a)
		a.tasks.recountAll(a)
	})
}

// ToRedactContext is what RedactContext takes for a prompt and attachments
// (lib/agentRedact.ts toChatContext).
func ToRedactContext(prompt string, atts []as.Attachment) RedactContext {
	out := RedactContext{Prompt: prompt, Attachments: make([]RedactSnippet, len(atts))}
	for i, at := range atts {
		out.Attachments[i] = RedactSnippet{Path: at.Path, Text: at.Text}
	}
	return out
}

// FromRedactContext merges RedactContext's answer back
// (lib/agentRedact.ts fromChatContext): a snippet whose text came back
// empty (a file that holds credentials) is attached by its path alone. An
// answer that does not line up with the input is refused (ok false).
func FromRedactContext(atts []as.Attachment, answer RedactContext) (string, []as.Attachment, bool) {
	if len(answer.Attachments) != len(atts) {
		return "", nil, false
	}
	out := make([]as.Attachment, len(atts))
	for i, at := range atts {
		if answer.Attachments[i].Path != at.Path {
			return "", nil, false
		}
		out[i] = at
		if at.Text == "" {
			continue
		}
		if t := answer.Attachments[i].Text; t != "" {
			out[i].Text = t
		} else {
			out[i] = as.Attachment{Path: at.Path}
		}
	}
	return answer.Prompt, out, true
}

// AppendToDraft adds text after a draft, a blank line between
// (lib/agentPrompt.ts appendToDraft).
func AppendToDraft(draft, text string) string {
	if strings.TrimSpace(text) == "" {
		return draft
	}
	if strings.TrimSpace(draft) == "" {
		return text
	}
	return strings.TrimRight(draft, " \t\r\n") + "\n\n" + text
}

// PickChat is the chat to write to: the active tab's, then the tabs used
// before it (back is oldest first), then the newest chat (order is oldest
// first), among the chats of cwds inside root ("": any)
// (lib/agentPrompt.ts pickChat). "" for none.
func PickChat(active string, back, order []string, cwds map[string]string, root string) string {
	var candidates []string
	tabs := append([]string{active}, reversed(back)...)
	for _, t := range tabs {
		if id := chatOfTab(t); id != "" {
			candidates = append(candidates, id)
		}
	}
	candidates = append(candidates, reversed(order)...)
	for _, id := range candidates {
		if cwd, ok := cwds[id]; ok && (root == "" || isWithin(root, cwd)) {
			return id
		}
	}
	return ""
}

func reversed(s []string) []string {
	out := slices.Clone(s)
	slices.Reverse(out)
	return out
}

// Ask hands a problem to the agent chat (lib/askAgent.ts askAgent).
func (a *Area) Ask(r AskRequest) {
	done := func(id string) {
		if r.Done != nil {
			r.Done(id)
		}
	}
	in := ToRedactContext(r.Prompt, r.Attachments)
	shell.Go(a.s, func() (RedactContext, error) { return a.b.RedactContext(in) }, func(answer RedactContext, err error) {
		if err != nil {
			a.s.Toast("Could not redact the context for the agent: "+err.Error(), shell.ToastError)
			done("")
			return
		}
		prompt, atts, ok := FromRedactContext(r.Attachments, answer)
		if !ok {
			a.s.Toast("Could not redact the context for the agent: nothing was added to the chat", shell.ToastError)
			done("")
			return
		}
		root := r.Root
		if root == "" {
			if len(atts) > 0 {
				root = shell.RootOf(a.s.Workspace().Roots, atts[0].Path)
			} else {
				root = a.s.ActiveRoot()
			}
		}
		a.targetChat(root, r.Agent, func(id string) {
			c := a.chats[id]
			if c == nil {
				done("")
				return
			}
			a.SetDraft(id, AppendToDraft(c.view.draft(), prompt))
			for _, at := range atts {
				a.Attach(id, at)
			}
			c.reportDraft()
			a.unsettle(id)
			a.s.ActivateTab(ChatTabID(id))
			if r.Send {
				if c.chat.Busy {
					a.s.Toast(c.info.Agent+" is still working — your message waits in the draft", shell.ToastInfo)
				} else {
					a.Send(id)
				}
			}
			done(id)
		})
	})
}

// targetChat is the chat Ask writes to, started with the preferred agent
// when none fits (askAgent.ts targetChat); then gets "" when none could be
// opened.
func (a *Area) targetChat(root, only string, then func(id string)) {
	cwds := map[string]string{}
	for id, c := range a.chats {
		engine := c.info.Engine
		if engine == "" {
			engine = c.info.Agent
		}
		// A prompt limited to claude also fits a chat with a defined agent
		// that runs on Claude Code.
		if only == "" || c.info.Agent == only || engine == only {
			cwds[id] = c.info.Cwd
		}
	}
	if id := PickChat(a.s.ActiveTab(), a.s.BackHistory(), a.order, cwds, root); id != "" {
		then(id)
		return
	}
	if only != "" && !slices.Contains(a.agents, only) {
		a.s.Toast("This is for "+only+", which isn't installed", shell.ToastError)
		then("")
		return
	}
	agent := only
	if agent == "" {
		agent = a.preferred
	}
	if agent == "" && len(a.agents) > 0 {
		agent = a.agents[0]
	}
	if agent == "" {
		a.s.Toast("No agent installed: install claude or codex, or add one in Settings ▸ Agents", shell.ToastError)
		then("")
		return
	}
	a.StartChat(agent, root, then)
}

// OpenTaskByID opens one agent task (features/projects/store.ts
// openItemTask, features/workflows/store.ts openTask): listed again when
// not known yet.
func (a *Area) OpenTaskByID(r OpenTaskRequest) {
	find := func() (TaskView, bool) {
		i := slices.IndexFunc(a.tasks.list, func(t TaskView) bool { return t.ID == r.ID })
		if i < 0 {
			return TaskView{}, false
		}
		return a.tasks.list[i], true
	}
	open := func() bool {
		t, ok := find()
		if ok {
			a.OpenTask(t)
		}
		return ok
	}
	if open() {
		return
	}
	a.LoadTasks(false, func() {
		if !open() {
			missing := r.Missing
			if missing == "" {
				missing = TaskMissing
			}
			a.s.Toast(missing, shell.ToastError)
		}
	})
}
