// Package agentreq holds the requests other areas of the native window
// publish on the bus for the agents area (nativeui/agents serves them). It
// is a leaf package so that any area can import it without importing the
// agents area, and without import cycles (agents imports files, git,
// extensions …).
package agentreq

import (
	"strings"

	as "flint/internal/agentsession"
)

// AskRequest hands a problem to the agent chat: the web UI's askAgent
// (lib/askAgent.ts). The prompt and the attachments' texts are redacted
// first (AgentChatAPI.RedactContext); the chat is the active or most
// recently used one of Root's project, or a new one there with the
// preferred agent. Prompt is added after what the draft already holds, the
// attachments are attached and the chat is shown.
type AskRequest struct {
	// Prompt is the message text.
	Prompt string
	// Attachments are files or line ranges sent along.
	Attachments []as.Attachment
	// Send sends it right away instead of leaving it in the draft; a busy
	// agent keeps it in the draft.
	Send bool
	// Root is the workspace folder the request is about; its chats are
	// preferred. "": the folder of the first attachment, else the active
	// tab's folder.
	Root string
	// Agent, when set, is the only agent that will do; a new chat with it
	// is started if none fits.
	Agent string
	// Done, if set, gets the chat's id ("" when none could be opened),
	// on the UI goroutine.
	Done func(chat string)
}

// OpenTaskRequest opens one agent task: its chat, or a new chat in its
// worktree (store/agentTasks.ts openTask). The tasks are listed again
// when ID is not known yet.
type OpenTaskRequest struct {
	ID string
	// Missing is the toast shown when the task is not listed (the web UI's
	// callers each word it); "" uses a default.
	Missing string
}

// Fenced is text as a fenced Markdown block, the fence longer than any run
// of backticks inside (lib/agentPrompt.ts fenced).
func Fenced(text, lang string) string {
	longest, run := 0, 0
	for _, r := range text {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", max(3, longest+1))
	return fence + lang + "\n" + text + "\n" + fence
}

// Cut is s cut at max characters, with … when cut (lib/failurePrompts.ts
// cut; characters here are runes, the web UI's UTF-16 units).
func Cut(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
