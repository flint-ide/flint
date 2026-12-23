package codex

import "encoding/json"

// Method names of the Codex app-server protocol (v2, codex-cli 0.153).
const (
	methodInitialize    = "initialize"
	methodInitialized   = "initialized"
	methodThreadStart   = "thread/start"
	methodThreadResume  = "thread/resume"
	methodModelList     = "model/list"
	methodThreadFork    = "thread/fork"
	methodTurnStart     = "turn/start"
	methodTurnInterrupt = "turn/interrupt"

	notifTurnStarted       = "turn/started"
	notifTurnCompleted     = "turn/completed"
	notifItemStarted       = "item/started"
	notifItemCompleted     = "item/completed"
	notifAgentMessageDelta = "item/agentMessage/delta"
	notifPlanDelta         = "item/plan/delta"
	notifReasoningSummary  = "item/reasoning/summaryTextDelta"
	notifReasoningPart     = "item/reasoning/summaryPartAdded"
	notifReasoningText     = "item/reasoning/textDelta"
	notifCommandOutput     = "item/commandExecution/outputDelta"
	notifPatchUpdated      = "item/fileChange/patchUpdated"
	notifPlanUpdated       = "turn/plan/updated"
	notifTokenUsage        = "thread/tokenUsage/updated"
	notifError             = "error"
	notifRequestResolved   = "serverRequest/resolved"
	notifRateLimits        = "account/rateLimits/updated"

	reqCommandApproval = "item/commandExecution/requestApproval"
	reqFileApproval    = "item/fileChange/requestApproval"
	reqPermissions     = "item/permissions/requestApproval"
	reqUserInput       = "item/tool/requestUserInput"
	reqElicitation     = "mcpServer/elicitation/request"
	reqDynamicTool     = "item/tool/call"
)

// Approval decisions (CommandExecutionApprovalDecision / FileChangeApprovalDecision).
const (
	decisionAccept           = "accept"
	decisionAcceptForSession = "acceptForSession"
	decisionDecline          = "decline"
	decisionCancel           = "cancel"
)

// Default policies: the agent edits files inside the workspace and runs
// sandboxed commands without asking; it asks before escaping the sandbox.
const (
	DefaultApprovalPolicy = "on-request"
	DefaultSandbox        = "workspace-write"
)

// noisyNotifications are opted out of at initialize: Flint ignores them.
var noisyNotifications = []string{
	"hook/started", "hook/completed", "mcpServer/startupStatus/updated",
	"remoteControl/status/changed", "thread/status/changed", "turn/diff/updated",
	"skills/changed",
}

type clientInfo struct {
	Name    string `json:"name"`
	Title   string `json:"title"`
	Version string `json:"version"`
}

type initializeCapabilities struct {
	ExperimentalAPI           bool     `json:"experimentalApi"`
	RequestAttestation        bool     `json:"requestAttestation"`
	OptOutNotificationMethods []string `json:"optOutNotificationMethods,omitempty"`
}

type initializeParams struct {
	ClientInfo   clientInfo             `json:"clientInfo"`
	Capabilities initializeCapabilities `json:"capabilities"`
}

type threadStartParams struct {
	Cwd            string `json:"cwd"`
	Model          string `json:"model,omitempty"`
	ApprovalPolicy string `json:"approvalPolicy,omitempty"`
	Sandbox        string `json:"sandbox,omitempty"`
	// DeveloperInstructions are added to Codex's own instructions as a
	// developer message for the whole thread.
	DeveloperInstructions string `json:"developerInstructions,omitempty"`
}

// threadResumeParams reopens a stored thread; the policy fields mirror
// thread/start because a resumed thread does not keep them.
type threadResumeParams struct {
	ThreadID       string `json:"threadId"`
	Cwd            string `json:"cwd"`
	Model          string `json:"model,omitempty"`
	ApprovalPolicy string `json:"approvalPolicy,omitempty"`
	Sandbox        string `json:"sandbox,omitempty"`
	// DeveloperInstructions as in thread/start: a resumed thread is given
	// them again.
	DeveloperInstructions string `json:"developerInstructions,omitempty"`
	// ExcludeTurns skips sending the stored history back: Flint keeps its own transcript.
	ExcludeTurns bool `json:"excludeTurns,omitempty"`
}

// threadForkParams copies a stored thread through LastTurnID, inclusive, into
// a new one. An app-server from before lastTurnId ignores it and copies the
// whole thread, so the answer's turns are checked (handshake); ExcludeTurns
// is therefore left out.
type threadForkParams struct {
	ThreadID              string `json:"threadId"`
	LastTurnID            string `json:"lastTurnId"`
	Cwd                   string `json:"cwd"`
	Model                 string `json:"model,omitempty"`
	ApprovalPolicy        string `json:"approvalPolicy,omitempty"`
	Sandbox               string `json:"sandbox,omitempty"`
	DeveloperInstructions string `json:"developerInstructions,omitempty"`
}

// threadStartResponse is also the thread/resume and thread/fork response.
type threadStartResponse struct {
	Thread struct {
		ID string `json:"id"`
		// Turns are the thread's stored turns, on thread/fork.
		Turns []struct {
			ID string `json:"id"`
		} `json:"turns"`
	} `json:"thread"`
	Model string `json:"model"`
	Cwd   string `json:"cwd"`
}

// textInput is a UserInput item of text.
type textInput struct {
	Type         string `json:"type"` // "text"
	Text         string `json:"text"`
	TextElements []any  `json:"text_elements"`
}

// imageInput is a picture as a data URL. The localImage variant would name a
// file the app-server reads itself, which a confined one may not.
type imageInput struct {
	Type string `json:"type"` // "image"
	URL  string `json:"url"`
}

type modelListParams struct {
	Cursor        string `json:"cursor,omitempty"`
	Limit         int    `json:"limit"`
	IncludeHidden bool   `json:"includeHidden"`
}

type modelListResponse struct {
	Data []struct {
		ID    string `json:"id"`
		Model string `json:"model"`
		// InputModalities is absent before Codex reported it.
		InputModalities []string `json:"inputModalities"`
	} `json:"data"`
	NextCursor string `json:"nextCursor"`
}

type turnStartParams struct {
	ThreadID string `json:"threadId"`
	Input    []any  `json:"input"` // UserInput: textInput or imageInput
}

type turnInfo struct {
	ID     string `json:"id"`
	Status string `json:"status"` // completed | interrupted | failed | inProgress
	Error  *struct {
		Message           string `json:"message"`
		AdditionalDetails string `json:"additionalDetails"`
	} `json:"error"`
}

type turnStartResponse struct {
	Turn turnInfo `json:"turn"`
}

type turnInterruptParams struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
}

// envelope holds the routing fields shared by thread-scoped notifications.
type envelope struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
	ItemID   string `json:"itemId"`
}

type turnNotification struct {
	ThreadID string   `json:"threadId"`
	Turn     turnInfo `json:"turn"`
}

type itemNotification struct {
	ThreadID string     `json:"threadId"`
	TurnID   string     `json:"turnId"`
	Item     threadItem `json:"item"`
}

type deltaNotification struct {
	envelope
	Delta        string `json:"delta"`
	SummaryIndex int    `json:"summaryIndex"`
}

type patchUpdatedNotification struct {
	envelope
	Changes []fileUpdateChange `json:"changes"`
}

type planUpdatedNotification struct {
	envelope
	Plan []struct {
		Step   string `json:"step"`
		Status string `json:"status"` // pending | inProgress | completed
	} `json:"plan"`
}

// tokenBreakdown is one usage figure. InputTokens includes the cached and
// cache-written parts.
type tokenBreakdown struct {
	InputTokens           int `json:"inputTokens"`
	CachedInputTokens     int `json:"cachedInputTokens"`
	CacheWriteInputTokens int `json:"cacheWriteInputTokens"`
	OutputTokens          int `json:"outputTokens"`
}

func (b tokenBreakdown) minus(o tokenBreakdown) tokenBreakdown {
	return tokenBreakdown{
		InputTokens:           max(b.InputTokens-o.InputTokens, 0),
		CachedInputTokens:     max(b.CachedInputTokens-o.CachedInputTokens, 0),
		CacheWriteInputTokens: max(b.CacheWriteInputTokens-o.CacheWriteInputTokens, 0),
		OutputTokens:          max(b.OutputTokens-o.OutputTokens, 0),
	}
}

type tokenUsageNotification struct {
	envelope
	TokenUsage struct {
		Total tokenBreakdown `json:"total"`
		// Last is the most recent model call: its input is the context fill.
		Last               tokenBreakdown `json:"last"`
		ModelContextWindow int            `json:"modelContextWindow"`
	} `json:"tokenUsage"`
}

type errorNotification struct {
	envelope
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
	WillRetry bool `json:"willRetry"`
}

// rateLimitsNotification is a rolling update of the plan's usage windows. It is
// sparse: a window that is null is not known now, which clears nothing.
type rateLimitsNotification struct {
	RateLimits struct {
		LimitID   string           `json:"limitId"`
		LimitName string           `json:"limitName"`
		Primary   *rateLimitWindow `json:"primary"`
		Secondary *rateLimitWindow `json:"secondary"`
		// Reached says which limit refuses more, "" when none does.
		Reached string `json:"rateLimitReachedType"`
	} `json:"rateLimits"`
}

type rateLimitWindow struct {
	UsedPercent *float64 `json:"usedPercent"`
	Minutes     int      `json:"windowDurationMins"`
	ResetsAt    int64    `json:"resetsAt"` // unix seconds
}

type requestResolvedNotification struct {
	ThreadID  string          `json:"threadId"`
	RequestID json.RawMessage `json:"requestId"`
}

// threadItem is the union of ThreadItem variants; fields not used by a
// variant stay zero.
type threadItem struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	// agentMessage / plan
	Text string `json:"text"`
	// reasoning
	Summary []string `json:"summary"`
	Content []string `json:"content"`
	// commandExecution
	Command          string          `json:"command"`
	Cwd              string          `json:"cwd"`
	Status           string          `json:"status"`
	AggregatedOutput *string         `json:"aggregatedOutput"`
	ExitCode         *int            `json:"exitCode"`
	CommandActions   []commandAction `json:"commandActions"`
	// fileChange
	Changes []fileUpdateChange `json:"changes"`
	// mcpToolCall / dynamicToolCall
	Server    string          `json:"server"`
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
	Result    *struct {
		Content []json.RawMessage `json:"content"`
	} `json:"result"`
	ItemError *struct {
		Message string `json:"message"`
	} `json:"error"`
	ContentItems []json.RawMessage `json:"contentItems"`
	Success      *bool             `json:"success"`
	// webSearch
	Query string `json:"query"`
	// imageView
	Path string `json:"path"`
}

// resultContent are the content blocks of an MCP call's result.
func (it threadItem) resultContent() []json.RawMessage {
	if it.Result == nil {
		return nil
	}
	return it.Result.Content
}

type commandAction struct {
	Type string `json:"type"`
	Path string `json:"path"`
}

type fileUpdateChange struct {
	Path string `json:"path"`
	Kind struct {
		Type     string `json:"type"` // add | delete | update
		MovePath string `json:"move_path"`
	} `json:"kind"`
	Diff string `json:"diff"`
}

type commandApprovalParams struct {
	envelope
	Command string `json:"command"`
	Cwd     string `json:"cwd"`
	Reason  string `json:"reason"`
}

type fileApprovalParams struct {
	envelope
	Reason    string `json:"reason"`
	GrantRoot string `json:"grantRoot"`
}

type permissionsApprovalParams struct {
	envelope
	Reason      string                     `json:"reason"`
	Permissions map[string]json.RawMessage `json:"permissions"`
}

type decisionResponse struct {
	Decision string `json:"decision"`
}

type permissionsResponse struct {
	Permissions map[string]json.RawMessage `json:"permissions"`
	Scope       string                     `json:"scope"` // turn | session
}
