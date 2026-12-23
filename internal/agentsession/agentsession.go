// Package agentsession is the agent-neutral model of a coding-agent conversation.
// Drivers (Claude Code stream-json, Codex app-server, ACP agents) translate their
// native protocols into these events so Flint has one agent panel for all of them.
// The shapes deliberately mirror ACP's session/update so ACP maps 1:1.
package agentsession

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
)

// Event kinds.
const (
	KindMessageChunk      = "message_chunk"      // assistant text (streamed)
	KindThoughtChunk      = "thought_chunk"      // reasoning / thinking text
	KindUserMessage       = "user_message"       // echo of what was sent (e.g. replayed history)
	KindTurnStart         = "turn_start"         // a prompt turn began (Manager.Prompt, whoever sent it)
	KindToolCall          = "tool_call"          // a tool call started
	KindToolCallUpdate    = "tool_call_update"   // status/output/diff of an existing tool call
	KindPlan              = "plan"               // the agent's current plan (full replacement)
	KindPermission        = "permission_request" // the agent asks before doing something
	KindPermissionSettled = "permission_settled" // a pending request was answered or withdrawn
	KindTurnEnd           = "turn_end"           // the prompt turn finished
	KindError             = "error"              // non-fatal problem worth showing
	KindNotice            = "notice"             // a note from Flint shown in the chat (a refused connection); never counts as the agent failing
	KindUsage             = "usage"              // token / cost accounting, if the agent reports it
	KindUsageCall         = "usage_call"         // tokens of one model call as it streams, an increment (Usage.CostUSD is 0); counted, never shown
	KindPlanLimits        = "plan_limits"        // what is used of the plan's windows, as the engine reports it (PlanLimits); recorded, never shown in the chat
)

// Tool kinds (ACP vocabulary) drive the icon and how the UI renders details.
const (
	ToolRead    = "read"
	ToolEdit    = "edit"
	ToolDelete  = "delete"
	ToolMove    = "move"
	ToolSearch  = "search"
	ToolExecute = "execute"
	ToolThink   = "think"
	ToolFetch   = "fetch"
	ToolOther   = "other"
)

// Tool call statuses.
const (
	StatusPending    = "pending"
	StatusInProgress = "in_progress"
	StatusCompleted  = "completed"
	StatusFailed     = "failed"
)

// Permission option kinds.
const (
	AllowOnce    = "allow_once"
	AllowAlways  = "allow_always"
	RejectOnce   = "reject_once"
	RejectAlways = "reject_always"
)

// Stop reasons for KindTurnEnd.
const (
	StopEndTurn   = "end_turn"
	StopCancelled = "cancelled"
	StopMaxTokens = "max_tokens"
	StopRefusal   = "refusal"
	StopError     = "error"
)

// Event is one update streamed to the UI. Only the fields relevant to Kind are set.
type Event struct {
	SessionID string `json:"sessionId"`
	// Seq numbers events per session (from 1) so the UI can restore order when the
	// transport delivers them out of order (Wails' dev server does).
	Seq        uint64             `json:"seq"`
	Kind       string             `json:"kind"`
	Text       string             `json:"text,omitempty"`
	ToolCall   *ToolCall          `json:"toolCall,omitempty"`
	Plan       []PlanEntry        `json:"plan,omitempty"`
	Permission *PermissionRequest `json:"permission,omitempty"`
	// RequestID identifies the permission request a KindPermissionSettled refers to.
	RequestID  string `json:"requestId,omitempty"`
	StopReason string `json:"stopReason,omitempty"`
	Usage      *Usage `json:"usage,omitempty"`
	// Origin is set on a KindUserMessage that did not come from the person
	// at the keyboard but from another chat (orchestration): the UI shows it
	// as "from <agent>". Messages typed in the chat itself carry none.
	Origin *Origin `json:"origin,omitempty"`
	// Attachments are what a KindUserMessage was sent with, when Flint says.
	Attachments []Attachment `json:"attachments,omitempty"`
	// Turn is, on a KindTurnStart, the id Flint gives the turn: the UI keeps
	// it with the message the turn answers (Turn.ID).
	Turn string `json:"turn,omitempty"`
	// Position is set by a Forker on KindTurnEnd: the point the conversation
	// is at now, which Fork takes. "" when the agent did not say.
	Position string `json:"-"`
	// PlanLimits is set on KindPlanLimits, which never reaches the UI.
	PlanLimits *PlanLimits `json:"planLimits,omitempty"`
}

// Origin says which chat sent a message that did not come from the web view.
type Origin struct {
	SessionID string `json:"sessionId"`
	Agent     string `json:"agent"`
	Role      string `json:"role,omitempty"`
}

// ToolCall describes something the agent does. Updates carry the ID plus changed fields.
type ToolCall struct {
	ID     string `json:"id"`
	Title  string `json:"title,omitempty"`
	Kind   string `json:"kind,omitempty"`
	Status string `json:"status,omitempty"`
	// Paths touched by the call (absolute when the agent provides them).
	Paths []string `json:"paths,omitempty"`
	// Input is the raw tool input, pretty JSON or a command line, for the details view.
	Input string `json:"input,omitempty"`
	// Output is (possibly truncated) textual output, e.g. a command's stdout.
	Output string `json:"output,omitempty"`
	// Images are pictures the call returned (a screenshot, an image file).
	Images []Image `json:"images,omitempty"`
	// Diffs are file edits proposed or made by the call.
	Diffs []Diff `json:"diffs,omitempty"`
	// Grants are the tool sets (ToolSetEdit, ToolSetWeb) a permission
	// request would widen the agent's sandbox with for the rest of its
	// session (a Codex grant root or permissions request; Paths are the
	// granted roots). Such a request is answered automatically only under
	// "approve everything", never in a chat whose profile narrows approvals.
	Grants []string `json:"-"`
}

// Diff is a file edit. OldText is empty for new files.
type Diff struct {
	Path    string `json:"path"`
	OldText string `json:"oldText"`
	NewText string `json:"newText"`
}

// PlanEntry is one item of the agent's plan / todo list.
type PlanEntry struct {
	Content  string `json:"content"`
	Status   string `json:"status"`   // pending | in_progress | completed
	Priority string `json:"priority"` // high | medium | low (optional)
}

// PermissionRequest asks the user (or an auto-approve policy) to decide.
type PermissionRequest struct {
	ID       string             `json:"id"`
	ToolCall ToolCall           `json:"toolCall"`
	Options  []PermissionOption `json:"options"`
	// FlintTool and FlintArgs are set by a driver that knows the request is
	// for a tool of Flint's own MCP server (MCPServerName): the tool's name
	// there and the call's raw arguments. The manager uses them for the
	// tools that act (actions.go); they are not sent to the UI.
	FlintTool string          `json:"-"`
	FlintArgs json.RawMessage `json:"-"`
}

// PermissionOption is one answer to a PermissionRequest.
type PermissionOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"` // AllowOnce | AllowAlways | RejectOnce | RejectAlways
}

// Usage reports consumption, when known.
type Usage struct {
	InputTokens  int     `json:"inputTokens"`
	OutputTokens int     `json:"outputTokens"`
	CostUSD      float64 `json:"costUsd"`
	// ContextTokens is the context fill after the turn (the last model call's
	// input incl. cache) and ContextWindow the model's limit; zero when unknown.
	ContextTokens int `json:"contextTokens,omitempty"`
	ContextWindow int `json:"contextWindow,omitempty"`
	// CacheReadTokens and CacheWriteTokens are the part of InputTokens read
	// from or written to the prompt cache, when the agent reports them.
	CacheReadTokens  int `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens int `json:"cacheWriteTokens,omitempty"`
	// CacheWrite1hTokens is the part of CacheWriteTokens written with the
	// one-hour cache lifetime, when the agent reports the split (the rest
	// is the five-minute lifetime, or unsplit).
	CacheWrite1hTokens int `json:"cacheWrite1hTokens,omitempty"`
	// Model is the model that answered the turn, when the agent says.
	Model string `json:"model,omitempty"`
	// Models splits the turn by model when the agent reports that (Claude
	// Code's sub-agents may use another model); empty otherwise.
	Models []ModelUsage `json:"models,omitempty"`
}

// ModelUsage is one model's part of a turn. InputTokens includes the cache.
type ModelUsage struct {
	Model            string `json:"model"`
	InputTokens      int    `json:"inputTokens"`
	OutputTokens     int    `json:"outputTokens"`
	CacheReadTokens  int    `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens int    `json:"cacheWriteTokens,omitempty"`
	// CacheWrite1hTokens is the one-hour part of CacheWriteTokens, when split.
	CacheWrite1hTokens int     `json:"cacheWrite1hTokens,omitempty"`
	CostUSD            float64 `json:"costUsd"`
}

// PlanLimits is what an engine said about the usage windows of the plan its
// user is signed in with. Only what it said: a figure it leaves out is
// unknown, not zero.
type PlanLimits struct {
	Engine string `json:"engine"` // the driver's own name
	// At is when it said so (unix seconds): the background host hands events
	// on later, when a window opens again.
	At      int64        `json:"at"`
	Windows []PlanWindow `json:"windows"`
}

// PlanWindow is one usage window of a plan ("5 hours", "a week for Opus").
type PlanWindow struct {
	// ID names the window to its engine; the next report of it has the same.
	ID string `json:"id"`
	// Minutes is how long the window is, 0 when the engine does not say.
	Minutes int `json:"minutes,omitempty"`
	// Scope is what a window that is not for everything is for ("Opus").
	Scope string `json:"scope,omitempty"`
	// Used is the part used in percent, nil when not reported.
	Used *float64 `json:"used,omitempty"`
	// ResetsAt is when it starts again (unix seconds), 0 when not reported.
	ResetsAt int64 `json:"resetsAt,omitempty"`
	// Status is the provider's own word on it, "" when it said none or the
	// window is fine.
	Status string `json:"status,omitempty"`
}

// Plan window statuses.
const (
	PlanLow     = "low"     // the provider warns that it is nearly used up
	PlanReached = "reached" // the provider refuses more in it
)

// Attachment is extra context sent with a prompt (a file or a selection).
type Attachment struct {
	Path string `json:"path"`
	// Text, when set, is the attached content (e.g. the selected lines); otherwise
	// the agent is told about the file and reads it itself.
	Text      string `json:"text,omitempty"`
	StartLine int    `json:"startLine,omitempty"` // 1-based, for selections
	EndLine   int    `json:"endLine,omitempty"`
	// Image makes the attachment a picture the model sees; Path is then only
	// its name and Text is not used.
	Image *Image `json:"image,omitempty"`
}

// Image is a picture in a chat: one the user sent, or one a tool returned.
type Image struct {
	// ID names it in Flint's store (internal/chatimage), which the window
	// reads it from; "" when Flint did not keep it.
	ID     string `json:"id"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	// Mime and Data are the picture itself, for the engine. They stay in Go:
	// events, saved sessions and the wire carry the ID alone.
	Mime string `json:"-"`
	Data []byte `json:"-"`
}

// Base64 is the picture as every engine's protocol takes it. A picture
// without its data is an error, never a message sent without it.
func (i *Image) Base64() (string, error) {
	if len(i.Data) == 0 || i.Mime == "" {
		return "", errors.New("the image could not be read, so the message was not sent")
	}
	return base64.StdEncoding.EncodeToString(i.Data), nil
}

// ImageTaker is implemented by drivers whose engine can take pictures.
type ImageTaker interface {
	// RefusesImages says why the session's engine, its version or its model
	// takes no pictures; "" when it does.
	RefusesImages(ctx context.Context, sessionID string) string
}

// ToolImage is a picture a tool returned, from the base64 its protocol
// carries; ok is false for anything that is none.
func ToolImage(data string) (img Image, ok bool) {
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(raw) == 0 {
		return Image{}, false
	}
	return Image{Data: raw}, true
}

// SessionInfo is returned when a session starts.
type SessionInfo struct {
	ID string `json:"id"`
	// Agent is the name the session was started under: "claude", "codex", a
	// custom agent's id or a defined agent's name.
	Agent string `json:"agent"`
	// Engine is the program that runs it: the driver's own name ("claude",
	// "codex" or the custom agent's id). It equals Agent except for a defined
	// agent, whose conversation resumes on this engine.
	Engine string `json:"engine"`
	Model  string `json:"model,omitempty"`
	Cwd    string `json:"cwd"`
	// Profile is what a defined agent's chat may do (Profile); nil for none.
	Profile *Profile `json:"profile,omitempty"`
	// Sandbox is set when the agent runs in the operating system's sandbox
	// (WithConfiner); nil means it is not confined.
	Sandbox *SandboxView `json:"sandbox,omitempty"`
	// Unconfined is set for a chat that runs without a sandbox because the
	// user allowed it on Windows ("Windows: no sandbox"); UnconfinedNotes
	// are the confinement settings that are not enforced for it. Never set
	// on macOS and Linux.
	Unconfined      string   `json:"unconfined,omitempty"`
	UnconfinedNotes []string `json:"unconfinedNotes,omitempty"`
}

// Sink receives events; drivers must call it sequentially per session (in order).
type Sink func(Event)

// Driver runs one agent backend. Implementations must be safe for concurrent use.
type Driver interface {
	// Start opens a new conversation in cwd. Events for it are delivered to sink.
	Start(ctx context.Context, cwd string, sink Sink) (SessionInfo, error)
	// Prompt sends a user message and blocks until the turn ends (a KindTurnEnd event
	// is emitted before it returns). Cancelling ctx cancels the turn.
	Prompt(ctx context.Context, sessionID, text string, attachments []Attachment) (stopReason string, err error)
	// Cancel interrupts the running turn, if any.
	Cancel(sessionID string) error
	// Respond answers a pending permission request with one of its option IDs.
	Respond(sessionID, requestID, optionID string) error
	// Stop ends a session and its agent process.
	Stop(sessionID string) error
	// Close stops every session.
	Close() error
}

// Resumer is implemented by drivers that can reopen a conversation from an
// earlier run (so a restarted Flint continues where it left off).
type Resumer interface {
	// Resume reopens session sessionID in cwd. The returned ID may differ when
	// the agent forks the conversation.
	Resume(ctx context.Context, cwd, sessionID string, sink Sink) (SessionInfo, error)
}

// Forker is implemented by drivers that can open a copy of a conversation
// that ends at an earlier point. The conversation it copies stays as it is.
type Forker interface {
	// Fork opens a new conversation in cwd that holds what sessionID held at
	// position (the Event.Position of one of its turn ends), and nothing
	// after it. It fails rather than open one that holds more.
	Fork(ctx context.Context, cwd, sessionID, position string, sink Sink) (SessionInfo, error)
}

// Turn is a turn about to start (Manager.SetTurnHook).
type Turn struct {
	// ID is Event.Turn of its turn_start.
	ID string
	// Session is the chat, with its agent's name, engine and folders.
	Session, Agent, Engine, Cwd string
	Folders                     []string
	// First: the conversation is empty before it.
	First bool
}
