package remoteproto

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"
	"unicode/utf8"
)

// Stage (c) of remote workspaces (docs/design/remote-workspaces-code.md):
// language servers and debugging on the machine. The daemon drives the
// language server and the debug adapter itself and relays only the typed,
// bounded results below; every path in them is relative to a hello folder.
// Everything here is additive within protocol 1.

// The language server methods (desktop → daemon).
const (
	MethodLSPOpen       = "lsp.open"
	MethodLSPChange     = "lsp.change"
	MethodLSPSaved      = "lsp.saved"
	MethodLSPClose      = "lsp.close"
	MethodLSPCompletion = "lsp.completion"
	MethodLSPHover      = "lsp.hover"
	MethodLSPDefinition = "lsp.definition"
	MethodLSPReferences = "lsp.references"
	MethodLSPFormat     = "lsp.format"
)

// The debugging methods (desktop → daemon).
const (
	MethodRunConfigs    = "run.configs"
	MethodDapStart      = "dap.start"
	MethodDapStop       = "dap.stop"
	MethodDapBreakpoint = "dap.setBreakpoints"
	MethodDapStep       = "dap.step"
	MethodDapThreads    = "dap.threads"
	MethodDapStack      = "dap.stack"
	MethodDapScopes     = "dap.scopes"
	MethodDapVariables  = "dap.variables"
	MethodDapEvaluate   = "dap.evaluate"
	MethodDapException  = "dap.exceptionInfo"
)

// The notifications (daemon → desktop).
const (
	NotifyDiagnostics = "lsp.diagnostics"
	NotifyLSPStatus   = "lsp.status"
	NotifyDapEvent    = "dap.event"
)

// LSPMethods and DebugMethods are the two halves of the stage (c) methods; a
// daemon lists them all in hello (CodeMethods) or none.
var (
	LSPMethods = []string{MethodLSPOpen, MethodLSPChange, MethodLSPSaved, MethodLSPClose, MethodLSPCompletion,
		MethodLSPHover, MethodLSPDefinition, MethodLSPReferences, MethodLSPFormat}
	DebugMethods = []string{MethodRunConfigs, MethodDapStart, MethodDapStop, MethodDapBreakpoint, MethodDapStep,
		MethodDapThreads, MethodDapStack, MethodDapScopes, MethodDapVariables, MethodDapEvaluate, MethodDapException}
	CodeMethods = slices.Concat(LSPMethods, DebugMethods)
)

// IsCodeMethod reports whether method is a stage (c) request.
func IsCodeMethod(method string) bool { return slices.Contains(CodeMethods, method) }

// CodeBusy: a per-session limit or the rate limit was hit; try again.
const CodeBusy = -32013

// Limits of the stage (c) methods (the table in the design document).
const (
	MaxCodeDocs        = 32
	MaxCodeServers     = 4
	ServerIdle         = 30 * time.Second
	MaxDebugSessions   = 1
	CodeRate           = 40 // requests per second per session, with a burst of as many
	MaxCompletionItems = 1000
	MaxLocations       = 1000
	MaxDiagnostics     = 1000
	MaxEdits           = 10000
	MaxHover           = 64 << 10
	MaxCodeText        = 4 << 10
	MaxCodeDoc         = 16 << 10
	MaxFrames          = 200
	MaxVariables       = 1000
	MaxExpression      = 4 << 10
	MaxBreakpointFiles = 1000
	MaxBreakpointLines = 1000
	DiagnosticsEvery   = 200 * time.Millisecond
	MaxOutputRate      = 1 << 20 // bytes per second per debug session
	MaxOutputChunk     = 64 << 10
	MaxDebugEvents     = 200 // events per second per debug session
	CodeWait           = 15 * time.Second
	ReferencesWait     = 60 * time.Second
	DebugStartWait     = 10 * time.Minute
	MaxThreads         = 1000
	MaxScopes          = 100
	MaxRunConfigs      = 500
	maxInt32           = math.MaxInt32
)

// MethodWait is how long a stage (c) method may take.
func MethodWait(method string) time.Duration {
	switch method {
	case MethodLSPReferences:
		return ReferencesWait
	case MethodDapStart:
		return DebugStartWait
	}
	return CodeWait
}

// Server states of lsp.status (internal/lsp's State…, plus the desktop's own
// "disconnected").
const (
	StateStarting     = "starting"
	StateReady        = "ready"
	StateUnavailable  = "unavailable"
	StateFailed       = "failed"
	StateRestricted   = "restricted"
	StateDisconnected = "disconnected"
)

var lspStates = []string{StateStarting, StateReady, StateUnavailable, StateFailed, StateRestricted, StateDisconnected}

// The adapters a run configuration is debugged with.
const (
	AdapterDelve   = "dlv"
	AdapterDebugpy = "debugpy"
	AdapterJSDebug = "js-debug"
)

// Output categories of a debug output event.
var outputCategories = []string{"console", "stdout", "stderr", "important"}

// Steps of dap.step.
var stepActions = []string{"continue", "next", "stepIn", "stepOut", "pause"}

// CheckStepAction checks dap.step's action.
func CheckStepAction(a string) error {
	if !slices.Contains(stepActions, a) {
		return errors.New("unknown step action")
	}
	return nil
}

// HasLanguages reports that the daemon lists every language server method.
func (h HelloResult) HasLanguages() bool { return hasAll(h.Methods, LSPMethods) }

// HasDebug reports that the daemon lists every debugging method.
func (h HelloResult) HasDebug() bool { return hasAll(h.Methods, DebugMethods) }

func hasAll(have, need []string) bool {
	for _, m := range need {
		if !slices.Contains(have, m) {
			return false
		}
	}
	return true
}

// ---- shared shapes ----

// LSPPosition is a line and character, zero-based as in LSP.
type LSPPosition struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

// LSPRange is a half-open span.
type LSPRange struct {
	Start LSPPosition `json:"start"`
	End   LSPPosition `json:"end"`
}

// Check reports a negative or reversed range.
func (r LSPRange) Check() error {
	switch {
	case r.Start.Line < 0 || r.Start.Character < 0 || r.End.Line < 0 || r.End.Character < 0:
		return errors.New("negative position")
	case r.Start.Line > maxInt32 || r.End.Line > maxInt32 || r.Start.Character > maxInt32 || r.End.Character > maxInt32:
		return errors.New("position too large")
	case r.End.Line < r.Start.Line || (r.End.Line == r.Start.Line && r.End.Character < r.Start.Character):
		return errors.New("reversed range")
	}
	return nil
}

// TextEdit replaces Range with NewText.
type TextEdit struct {
	Range   LSPRange `json:"range"`
	NewText string   `json:"newText"`
}

// DocText is lsp.open's and lsp.change's params.
type DocText struct {
	Folder string `json:"folder"`
	Path   string `json:"path"`
	Text   string `json:"text"`
}

// Check checks the path and the text's size and encoding.
func (d DocText) Check() error {
	if d.Path == "" {
		return errors.New("a document needs a path")
	}
	if err := CheckPath(d.Path); err != nil {
		return err
	}
	if len(d.Text) > MaxEdit {
		return errors.New("document too large")
	}
	if !utf8.ValidString(d.Text) {
		return errors.New("document is not valid UTF-8")
	}
	return nil
}

// DocRef is lsp.saved's and lsp.close's params.
type DocRef struct {
	Folder string `json:"folder"`
	Path   string `json:"path"`
}

// Check checks the path.
func (d DocRef) Check() error {
	if d.Path == "" {
		return errors.New("a document needs a path")
	}
	return CheckPath(d.Path)
}

// DocPos is the position methods' params.
type DocPos struct {
	Folder    string `json:"folder"`
	Path      string `json:"path"`
	Line      int    `json:"line"`
	Character int    `json:"character"`
}

// Check checks the path and position.
func (d DocPos) Check() error {
	if err := (DocRef{Path: d.Path}).Check(); err != nil {
		return err
	}
	if d.Line < 0 || d.Character < 0 || d.Line > maxInt32 || d.Character > maxInt32 {
		return errors.New("position")
	}
	return nil
}

// FormatParams is lsp.format's.
type FormatParams struct {
	Folder       string `json:"folder"`
	Path         string `json:"path"`
	TabSize      int    `json:"tabSize"`
	InsertSpaces bool   `json:"insertSpaces"`
}

// Check checks the path and tab size.
func (d FormatParams) Check() error {
	if err := (DocRef{Path: d.Path}).Check(); err != nil {
		return err
	}
	if d.TabSize < 0 || d.TabSize > 64 {
		return errors.New("tab size")
	}
	return nil
}

// LSPStatus is a language server's state for one language of a folder.
type LSPStatus struct {
	Language string `json:"language"`
	State    string `json:"state"`
	Message  string `json:"message,omitempty"`
}

// Check checks a status.
func (s LSPStatus) Check() error {
	if len(s.Language) > 64 || !slices.Contains(lspStates, s.State) || len(s.Message) > MaxMessageText || !utf8.ValidString(s.Language+s.Message) {
		return errors.New("language status")
	}
	return nil
}

// OpenResult is lsp.open's: Served is false when the machine has no server
// for the file (then Status says why, if it can).
type OpenResult struct {
	Served bool      `json:"served"`
	Status LSPStatus `json:"status"`
}

// Check checks a reply.
func (r OpenResult) Check() error {
	if r.Status.State == "" && r.Status.Language == "" && r.Status.Message == "" {
		return nil
	}
	return r.Status.Check()
}

// CompletionItem is the part of a completion Flint's editor uses.
type CompletionItem struct {
	Label         string    `json:"label"`
	Kind          int       `json:"kind"`
	Detail        string    `json:"detail"`
	Documentation string    `json:"documentation"`
	InsertText    string    `json:"insertText"`
	FilterText    string    `json:"filterText"`
	SortText      string    `json:"sortText"`
	Edit          *TextEdit `json:"edit,omitempty"`
}

// CompletionResult is lsp.completion's.
type CompletionResult struct {
	Incomplete bool             `json:"incomplete"`
	Items      []CompletionItem `json:"items"`
}

// Check validates a reply, cutting a list that is too long.
func (r *CompletionResult) Check() error {
	if len(r.Items) > MaxCompletionItems {
		r.Items, r.Incomplete = r.Items[:MaxCompletionItems], true
	}
	for i := range r.Items {
		it := &r.Items[i]
		if it.Kind < 0 || it.Kind > 1000 || !utf8.ValidString(it.Label+it.Detail+it.Documentation+it.InsertText+it.FilterText+it.SortText) {
			return errors.New("completion item")
		}
		// Everything is stripped, not refused, of control characters other
		// than tab and newline and of bidi and other format characters
		// (CleanText): insertText and edit text reach the document, where a
		// hidden or reordering character would be a trojan-source attack.
		it.Label, it.Detail, it.InsertText = Cut(CleanText(it.Label), MaxCodeText), Cut(CleanText(it.Detail), MaxCodeText), Cut(CleanText(it.InsertText), MaxCodeDoc)
		it.FilterText, it.SortText = Cut(CleanText(it.FilterText), MaxCodeText), Cut(CleanText(it.SortText), MaxCodeText)
		it.Documentation = Cut(CleanText(it.Documentation), MaxCodeDoc)
		if it.Edit != nil {
			if it.Edit.Range.Check() != nil || len(it.Edit.NewText) > MaxCodeDoc || !utf8.ValidString(it.Edit.NewText) {
				return errors.New("completion edit")
			}
			it.Edit.NewText = CleanText(it.Edit.NewText)
		}
	}
	return nil
}

// HoverResult is lsp.hover's.
type HoverResult struct {
	Text string `json:"text"`
}

// Check cuts the text.
func (r *HoverResult) Check() error {
	if !utf8.ValidString(r.Text) {
		return errors.New("hover text")
	}
	r.Text = Cut(CleanText(r.Text), MaxHover)
	return nil
}

// Location is a range in a file of the folder.
type Location struct {
	Path    string   `json:"path"`
	Range   LSPRange `json:"range"`
	Preview string   `json:"preview"`
}

// LocationsResult is lsp.definition's and lsp.references'. Outside counts the
// results the daemon dropped because they were not in the folder.
type LocationsResult struct {
	Locations []Location `json:"locations"`
	Outside   int        `json:"outside"`
	Truncated bool       `json:"truncated"`
}

// Check validates a reply: an invalid location makes it not understood.
func (r *LocationsResult) Check() error {
	if len(r.Locations) > MaxLocations {
		r.Locations, r.Truncated = r.Locations[:MaxLocations], true
	}
	if r.Outside < 0 {
		return errors.New("outside count")
	}
	for i := range r.Locations {
		l := &r.Locations[i]
		if l.Path == "" || CheckPath(l.Path) != nil || l.Range.Check() != nil || !utf8.ValidString(l.Preview) {
			return errors.New("location")
		}
		l.Preview = Cut(CleanText(l.Preview), MaxCodeText)
	}
	return nil
}

// FormatResult is lsp.format's.
type FormatResult struct {
	Edits []TextEdit `json:"edits"`
}

// Check validates the edits: their count and the bytes of new text.
func (r *FormatResult) Check() error {
	if len(r.Edits) > MaxEdits {
		return errors.New("too many edits")
	}
	total := 0
	for _, e := range r.Edits {
		if e.Range.Check() != nil || !utf8.ValidString(e.NewText) {
			return errors.New("edit")
		}
		total += len(e.NewText)
	}
	if total > MaxEdit {
		return errors.New("edits too large")
	}
	return nil
}

// Diagnostic is a problem a language server reported.
type Diagnostic struct {
	Range    LSPRange `json:"range"`
	Severity int      `json:"severity"` // 1 error, 2 warning, 3 info, 4 hint
	Message  string   `json:"message"`
	Source   string   `json:"source"`
}

// DiagnosticsNotice is the lsp.diagnostics notification.
type DiagnosticsNotice struct {
	Folder      string       `json:"folder"`
	Path        string       `json:"path"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}

// Check validates a notice, cutting a list that is too long and dropping
// strings' excess; an invalid entry makes the notice invalid.
func (n *DiagnosticsNotice) Check() error {
	if n.Path == "" || CheckPath(n.Path) != nil {
		return errors.New("diagnostics path")
	}
	if len(n.Diagnostics) > MaxDiagnostics {
		n.Diagnostics = n.Diagnostics[:MaxDiagnostics]
	}
	for i := range n.Diagnostics {
		d := &n.Diagnostics[i]
		if d.Range.Check() != nil || d.Severity < 1 || d.Severity > 4 || !utf8.ValidString(d.Message+d.Source) {
			return errors.New("diagnostic")
		}
		d.Message, d.Source = Cut(CleanText(d.Message), MaxCodeText), Cut(CleanText(d.Source), 200)
	}
	return nil
}

// StatusNotice is the lsp.status notification.
type StatusNotice struct {
	Folder   string `json:"folder"`
	Language string `json:"language"`
	State    string `json:"state"`
	Message  string `json:"message,omitempty"`
}

// Check validates and cleans a notice.
func (n *StatusNotice) Check() error {
	if err := (LSPStatus{Language: n.Language, State: n.State, Message: n.Message}).Check(); err != nil {
		return err
	}
	n.Message = Cut(CleanText(n.Message), MaxMessageText)
	return nil
}

// ---- debugging ----

// RunConfig is one run configuration as the machine reads it.
type RunConfig struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Detected bool   `json:"detected"`
	// Debug is the adapter the configuration is debugged with (AdapterDelve,
	// AdapterDebugpy, AdapterJSDebug), "" when it cannot be; Why says why.
	Debug string `json:"debug"`
	Why   string `json:"why,omitempty"`
}

// RunConfigsResult is run.configs'.
type RunConfigsResult struct {
	Configs []RunConfig `json:"configs"`
	Error   string      `json:"error,omitempty"`
}

// Check validates and cleans a reply.
func (r *RunConfigsResult) Check() error {
	if len(r.Configs) > MaxRunConfigs {
		return errors.New("too many configurations")
	}
	for i := range r.Configs {
		c := &r.Configs[i]
		if c.ID == "" || len(c.ID) > 200 || len(c.Name) > 200 || len(c.Type) > 32 ||
			(c.Debug != "" && !slices.Contains([]string{AdapterDelve, AdapterDebugpy, AdapterJSDebug}, c.Debug)) {
			return errors.New("run configuration")
		}
		c.ID, c.Name, c.Type, c.Why = CleanText(c.ID), CleanText(c.Name), CleanText(c.Type), Cut(CleanText(c.Why), MaxMessageText)
	}
	r.Error = Cut(CleanText(r.Error), MaxMessageText)
	return nil
}

// BreakpointLine is a line breakpoint (1-based).
type BreakpointLine struct {
	Line int `json:"line"`
}

// CheckBreakpoints checks breakpoints by relative path.
func CheckBreakpoints(bps map[string][]BreakpointLine) error {
	if len(bps) > MaxBreakpointFiles {
		return errors.New("too many files with breakpoints")
	}
	for p, lines := range bps {
		if p == "" {
			return errors.New("breakpoint path")
		}
		if err := CheckPath(p); err != nil {
			return err
		}
		if err := CheckBreakpointLines(lines); err != nil {
			return err
		}
	}
	return nil
}

// CheckBreakpointLines checks the lines of one file.
func CheckBreakpointLines(lines []BreakpointLine) error {
	if len(lines) > MaxBreakpointLines {
		return errors.New("too many breakpoints in a file")
	}
	for _, l := range lines {
		if l.Line < 1 || l.Line > maxInt32 {
			return errors.New("breakpoint line")
		}
	}
	return nil
}

// DebugStartParams is dap.start's: a configuration of the machine by id.
type DebugStartParams struct {
	Folder      string                      `json:"folder"`
	Session     string                      `json:"session"`
	Config      string                      `json:"config"`
	Breakpoints map[string][]BreakpointLine `json:"breakpoints"`
}

// Check checks the ids and the breakpoints.
func (p DebugStartParams) Check() error {
	if !ValidID(p.Session) || p.Config == "" || len(p.Config) > 200 {
		return errors.New("session or configuration id")
	}
	return CheckBreakpoints(p.Breakpoints)
}

// DebugStartResult is dap.start's.
type DebugStartResult struct {
	Adapter string `json:"adapter"`
}

// Check checks the reply.
func (r DebugStartResult) Check() error {
	if r.Adapter != "" && !slices.Contains([]string{AdapterDelve, AdapterDebugpy, AdapterJSDebug}, r.Adapter) {
		return errors.New("adapter")
	}
	return nil
}

// SessionParams names a debug session.
type SessionParams struct {
	Session string `json:"session"`
}

// Check checks the id.
func (p SessionParams) Check() error {
	if !ValidID(p.Session) {
		return errors.New("session id")
	}
	return nil
}

// BreakpointsParams is dap.setBreakpoints'.
type BreakpointsParams struct {
	Session     string           `json:"session"`
	Folder      string           `json:"folder"`
	Path        string           `json:"path"`
	Breakpoints []BreakpointLine `json:"breakpoints"`
}

// Check checks the id, path and lines.
func (p BreakpointsParams) Check() error {
	if !ValidID(p.Session) || p.Path == "" {
		return errors.New("session or path")
	}
	if err := CheckPath(p.Path); err != nil {
		return err
	}
	return CheckBreakpointLines(p.Breakpoints)
}

// Breakpoint is the adapter's answer for one breakpoint.
type Breakpoint struct {
	ID       int    `json:"id,omitempty"`
	Verified bool   `json:"verified"`
	Line     int    `json:"line,omitempty"`
	Message  string `json:"message,omitempty"`
}

func (b *Breakpoint) check() error {
	if b.ID < 0 || b.ID > maxInt32 || b.Line < 0 || b.Line > maxInt32 || !utf8.ValidString(b.Message) {
		return errors.New("breakpoint")
	}
	b.Message = Cut(CleanText(b.Message), MaxCodeText)
	return nil
}

// BreakpointsResult is dap.setBreakpoints'.
type BreakpointsResult struct {
	Breakpoints []Breakpoint `json:"breakpoints"`
}

// Check validates a reply.
func (r *BreakpointsResult) Check() error {
	if len(r.Breakpoints) > MaxBreakpointLines {
		return errors.New("too many breakpoints")
	}
	for i := range r.Breakpoints {
		if err := r.Breakpoints[i].check(); err != nil {
			return err
		}
	}
	return nil
}

// StepParams is dap.step's.
type StepParams struct {
	Session string `json:"session"`
	Action  string `json:"action"`
	Thread  int    `json:"thread"`
}

// Check checks the params.
func (p StepParams) Check() error {
	if !ValidID(p.Session) || p.Thread < 0 || p.Thread > maxInt32 {
		return errors.New("session or thread")
	}
	return CheckStepAction(p.Action)
}

// ThreadParams names a thread of a session (dap.threads has none).
type ThreadParams struct {
	Session string `json:"session"`
	Thread  int    `json:"thread"`
}

// Check checks the params.
func (p ThreadParams) Check() error {
	if !ValidID(p.Session) || p.Thread < 0 || p.Thread > maxInt32 {
		return errors.New("session or thread")
	}
	return nil
}

// Thread is a thread of the program.
type Thread struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// ThreadsResult is dap.threads'.
type ThreadsResult struct {
	Threads []Thread `json:"threads"`
}

// Check validates a reply.
func (r *ThreadsResult) Check() error {
	if len(r.Threads) > MaxThreads {
		return errors.New("too many threads")
	}
	for i := range r.Threads {
		t := &r.Threads[i]
		if t.ID < 0 || t.ID > maxInt32 || !utf8.ValidString(t.Name) {
			return errors.New("thread")
		}
		t.Name = Cut(CleanText(t.Name), MaxCodeText)
	}
	return nil
}

// Frame is a stack frame; Path is relative to the folder, "" for a frame
// outside it.
type Frame struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	Path   string `json:"path,omitempty"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
}

// StackResult is dap.stack's.
type StackResult struct {
	Frames []Frame `json:"frames"`
}

// Check validates a reply.
func (r *StackResult) Check() error {
	if len(r.Frames) > MaxFrames {
		return errors.New("too many frames")
	}
	for i := range r.Frames {
		f := &r.Frames[i]
		if f.ID < 0 || f.ID > maxInt32 || f.Line < 0 || f.Line > maxInt32 || f.Column < 0 || f.Column > maxInt32 ||
			CheckPath(f.Path) != nil || !utf8.ValidString(f.Name) {
			return errors.New("frame")
		}
		f.Name = Cut(CleanText(f.Name), MaxCodeText)
	}
	return nil
}

// FrameParams is dap.scopes'.
type FrameParams struct {
	Session string `json:"session"`
	Frame   int    `json:"frame"`
}

// Check checks the params.
func (p FrameParams) Check() error {
	if !ValidID(p.Session) || p.Frame < -1 || p.Frame > maxInt32 {
		return errors.New("session or frame")
	}
	return nil
}

// Scope is a group of variables of a frame.
type Scope struct {
	Name      string `json:"name"`
	Ref       int    `json:"ref"`
	Expensive bool   `json:"expensive,omitempty"`
}

// ScopesResult is dap.scopes'.
type ScopesResult struct {
	Scopes []Scope `json:"scopes"`
}

// Check validates a reply.
func (r *ScopesResult) Check() error {
	if len(r.Scopes) > MaxScopes {
		return errors.New("too many scopes")
	}
	for i := range r.Scopes {
		s := &r.Scopes[i]
		if s.Ref < 0 || s.Ref > maxInt32 || !utf8.ValidString(s.Name) {
			return errors.New("scope")
		}
		s.Name = Cut(CleanText(s.Name), MaxCodeText)
	}
	return nil
}

// RefParams is dap.variables'.
type RefParams struct {
	Session string `json:"session"`
	Ref     int    `json:"ref"`
}

// Check checks the params.
func (p RefParams) Check() error {
	if !ValidID(p.Session) || p.Ref < 0 || p.Ref > maxInt32 {
		return errors.New("session or reference")
	}
	return nil
}

// Variable is one value; a non-zero Ref means it has children.
type Variable struct {
	Name         string `json:"name"`
	Value        string `json:"value"`
	Type         string `json:"type,omitempty"`
	EvaluateName string `json:"evaluateName,omitempty"`
	Ref          int    `json:"ref"`
}

// VariablesResult is dap.variables'.
type VariablesResult struct {
	Variables []Variable `json:"variables"`
	Truncated bool       `json:"truncated"`
}

// Check validates a reply.
func (r *VariablesResult) Check() error {
	if len(r.Variables) > MaxVariables {
		r.Variables, r.Truncated = r.Variables[:MaxVariables], true
	}
	for i := range r.Variables {
		v := &r.Variables[i]
		if v.Ref < 0 || v.Ref > maxInt32 || !utf8.ValidString(v.Name+v.Value+v.Type+v.EvaluateName) {
			return errors.New("variable")
		}
		v.Name, v.Value, v.Type, v.EvaluateName = Cut(CleanText(v.Name), MaxCodeText), Cut(CleanText(v.Value), MaxCodeText),
			Cut(CleanText(v.Type), MaxCodeText), Cut(CleanText(v.EvaluateName), MaxCodeText)
	}
	return nil
}

// EvaluateParams is dap.evaluate's.
type EvaluateParams struct {
	Session    string `json:"session"`
	Expression string `json:"expression"`
	Frame      int    `json:"frame"`
}

// Check checks the params.
func (p EvaluateParams) Check() error {
	if !ValidID(p.Session) || p.Frame < -1 || p.Frame > maxInt32 {
		return errors.New("session or frame")
	}
	if len(p.Expression) > MaxExpression || !utf8.ValidString(p.Expression) {
		return errors.New("expression too long")
	}
	return nil
}

// EvaluateResult is dap.evaluate's.
type EvaluateResult struct {
	Result string `json:"result"`
	Type   string `json:"type,omitempty"`
	Ref    int    `json:"variablesReference"`
}

// Check validates a reply.
func (r *EvaluateResult) Check() error {
	if r.Ref < 0 || r.Ref > maxInt32 || !utf8.ValidString(r.Result+r.Type) {
		return errors.New("evaluate result")
	}
	r.Result, r.Type = Cut(CleanText(r.Result), MaxCodeText), Cut(CleanText(r.Type), MaxCodeText)
	return nil
}

// ExceptionResult is dap.exceptionInfo's.
type ExceptionResult struct {
	ExceptionID string `json:"exceptionId"`
	Description string `json:"description,omitempty"`
	BreakMode   string `json:"breakMode"`
}

// Check validates a reply.
func (r *ExceptionResult) Check() error {
	if !utf8.ValidString(r.ExceptionID + r.Description + r.BreakMode) {
		return errors.New("exception")
	}
	r.ExceptionID, r.Description, r.BreakMode = Cut(CleanText(r.ExceptionID), MaxCodeText), Cut(CleanText(r.Description), MaxCodeText), Cut(CleanText(r.BreakMode), 64)
	return nil
}

// DebugEvent is the dap.event notification: the daemon's rebuilt event.
type DebugEvent struct {
	Session string          `json:"session"`
	Seq     uint64          `json:"seq"`
	Name    string          `json:"name"`
	Body    json.RawMessage `json:"body,omitempty"`
}

// Typed bodies of the events the daemon relays.
type (
	// StoppedBody is "stopped"'s.
	StoppedBody struct {
		Reason            string `json:"reason"`
		ThreadID          int    `json:"threadId"`
		AllThreadsStopped bool   `json:"allThreadsStopped"`
		Text              string `json:"text,omitempty"`
	}
	// ContinuedBody is "continued"'s.
	ContinuedBody struct {
		ThreadID            int  `json:"threadId"`
		AllThreadsContinued bool `json:"allThreadsContinued"`
	}
	// OutputBody is "output"'s.
	OutputBody struct {
		Category string `json:"category"`
		Output   string `json:"output"`
	}
	// BreakpointBody is "breakpoint"'s; a breakpoint event carries no path
	// across the wire.
	BreakpointBody struct {
		Reason     string     `json:"reason"`
		Breakpoint Breakpoint `json:"breakpoint"`
	}
	// ExitedBody is "exited"'s.
	ExitedBody struct {
		ExitCode int `json:"exitCode"`
	}
	// EndedBody is "ended"'s: the daemon's own last event of a session.
	EndedBody struct {
		Reason string `json:"reason"`
	}
)

// Event names the daemon relays.
const (
	EventStopped    = "stopped"
	EventContinued  = "continued"
	EventOutput     = "output"
	EventBreakpoint = "breakpoint"
	EventExited     = "exited"
	EventTerminated = "terminated"
	EventEnded      = "ended"
)

// NewDebugEvent builds an event from a typed body.
func NewDebugEvent(session string, seq uint64, name string, body any) DebugEvent {
	ev := DebugEvent{Session: session, Seq: seq, Name: name}
	if body != nil {
		ev.Body, _ = json.Marshal(body)
	}
	return ev
}

// Clean decodes the event's body into its typed form, checks it and
// re-encodes it: only the typed fields survive, whoever built the event. An
// unknown event or an invalid body is an error and is dropped by the caller.
func (e DebugEvent) Clean() (DebugEvent, error) {
	if !ValidID(e.Session) {
		return DebugEvent{}, errors.New("event session")
	}
	var body any
	var err error
	switch e.Name {
	case EventStopped:
		var b StoppedBody
		if err = decodeBody(e.Body, &b); err == nil {
			if b.ThreadID < 0 || b.ThreadID > maxInt32 || !utf8.ValidString(b.Reason+b.Text) {
				err = errors.New("stopped")
			}
			b.Reason, b.Text = Cut(CleanText(b.Reason), 200), Cut(CleanText(b.Text), MaxCodeText)
			body = b
		}
	case EventContinued:
		var b ContinuedBody
		if err = decodeBody(e.Body, &b); err == nil {
			if b.ThreadID < 0 || b.ThreadID > maxInt32 {
				err = errors.New("continued")
			}
			body = b
		}
	case EventOutput:
		var b OutputBody
		if err = decodeBody(e.Body, &b); err == nil {
			if !slices.Contains(outputCategories, b.Category) || len(b.Output) > MaxOutputChunk || !utf8.ValidString(b.Output) {
				err = errors.New("output")
			}
			b.Output = CleanOutput(b.Output)
			body = b
		}
	case EventBreakpoint:
		var b BreakpointBody
		if err = decodeBody(e.Body, &b); err == nil {
			if err = b.Breakpoint.check(); err == nil {
				b.Reason = Cut(CleanText(b.Reason), 64)
				body = b
			}
		}
	case EventExited:
		var b ExitedBody
		if err = decodeBody(e.Body, &b); err == nil {
			body = b
		}
	case EventTerminated:
		body = nil
	case EventEnded:
		var b EndedBody
		if err = decodeBody(e.Body, &b); err == nil {
			b.Reason = Cut(CleanText(b.Reason), MaxMessageText)
			body = b
		}
	default:
		err = fmt.Errorf("unknown event %q", Cut(CleanText(e.Name), 40))
	}
	if err != nil {
		return DebugEvent{}, err
	}
	return NewDebugEvent(e.Session, e.Seq, e.Name, body), nil
}

func decodeBody(raw json.RawMessage, v any) error {
	if len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, v)
}

// CleanOutput removes what must not reach the debug console from a
// program's output: control and bidi characters other than newline and tab,
// and invalid UTF-8 (CleanText).
func CleanOutput(s string) string { return CleanText(s) }
