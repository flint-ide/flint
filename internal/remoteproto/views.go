package remoteproto

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	as "flint/internal/agentsession"
)

// The narrow types the desktop decodes the commands' --json output into. A
// reply is data from a machine the user does not necessarily trust as much as
// their own: unknown fields are ignored, the size is bounded, every id must
// look like an id, every state must be a known one, and every string is
// cleaned of control and bidi characters and bounded (Sanitize). A reply that
// does not decode is an error, never a partial result.

// ErrUnderstand is what a reply that does not decode says.
var ErrUnderstand = errors.New("answered something this Flint does not understand: update one of them")

// Workflow is one entry of workflow list.
type Workflow struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	Problem     string `json:"problem"`
	Steps       []Step `json:"steps"`
}

// WorkflowList is workflow list --json.
type WorkflowList struct {
	Workflows  []Workflow `json:"workflows"`
	Problems   []string   `json:"problems"`
	Restricted bool       `json:"restricted"`
}

// Question is a permission question a chat or a run's step waits on.
type Question struct {
	Chat    string                `json:"chat"`
	Agent   string                `json:"agent,omitempty"`
	Request string                `json:"request"`
	Folder  string                `json:"folder,omitempty"`
	Title   string                `json:"title"`
	Kind    string                `json:"kind"`
	Input   string                `json:"input"`
	Since   int64                 `json:"since"`
	Options []as.PermissionOption `json:"options"`
}

// OutputFile is an attempt of a script step whose output is kept.
type OutputFile struct {
	Attempt int  `json:"attempt"`
	Kept    bool `json:"kept"`
}

// Step is a step of a workflow or a run.
type Step struct {
	ID       string       `json:"id"`
	Title    string       `json:"title"`
	Kind     string       `json:"kind"`
	Agent    string       `json:"agent"`
	Run      string       `json:"run"`
	State    string       `json:"state"`
	Attempts int          `json:"attempts"`
	Chat     string       `json:"chat"`
	Output   string       `json:"output"`
	Failures string       `json:"failures"`
	Skipped  bool         `json:"skipped"`
	Question *Question    `json:"question"`
	Outputs  []OutputFile `json:"outputs"`
}

// LogEntry is a line of a run's log.
type LogEntry struct {
	At   int64  `json:"at"`
	Step string `json:"step"`
	Text string `json:"text"`
}

// Run is a workflow run.
type Run struct {
	ID          string     `json:"id"`
	Workflow    string     `json:"workflow"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Task        string     `json:"task"`
	Dir         string     `json:"dir"`
	Agent       string     `json:"agent"`
	Origin      string     `json:"origin"`
	State       string     `json:"state"`
	Error       string     `json:"error"`
	Current     int        `json:"current"`
	Paused      bool       `json:"paused"`
	TaskState   string     `json:"taskState"`
	Queued      bool       `json:"queued"`
	NeedsUser   bool       `json:"needsUser"`
	Actions     []string   `json:"actions"`
	Steps       []Step     `json:"steps"`
	Log         []LogEntry `json:"log"`
	Created     int64      `json:"created"`
	Updated     int64      `json:"updated"`
}

// Task is an agent task.
type Task struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Prompt   string `json:"prompt"`
	Agent    string `json:"agent"`
	Branch   string `json:"branch"`
	Base     string `json:"base"`
	Worktree string `json:"worktree"`
	Checkout string `json:"checkout"`
	State    string `json:"state"`
	Error    string `json:"error"`
	Stale    bool   `json:"stale"`
	Blocked  string `json:"blocked"`
	Session  string `json:"session"`
	Created  int64  `json:"createdAt"`
}

// Chat is a chat of the folder (chat list).
type Chat struct {
	ID     string `json:"id"`
	Agent  string `json:"agent"`
	Folder string `json:"folder"`
	State  string `json:"state"`
	Task   string `json:"task,omitempty"`
	Last   uint64 `json:"last"`
	Live   bool   `json:"live"`
}

// ChatEvents is chat show --json.
type ChatEvents struct {
	Chat    string     `json:"chat"`
	Events  []as.Event `json:"events"`
	Last    uint64     `json:"last"`
	Reset   bool       `json:"reset"`
	More    bool       `json:"more"`
	Earlier bool       `json:"earlier"`
}

// StepOutput is run log --json.
type StepOutput struct {
	Run     string `json:"run"`
	Step    string `json:"step"`
	Attempt int    `json:"attempt"`
	Cut     bool   `json:"cut"`
	Text    string `json:"text"`
}

// The states a reply may carry.
var (
	runStates   = []string{"running", "waiting", "failed", "paused", "done", "stopped"}
	stepStates  = []string{"", "pending", "running", "done", "failed"}
	taskStates  = []string{"queued", "idle", "working", "waiting", "finished", "failed"}
	chatStates  = []string{"", "idle", "working", "waiting", "finished", "failed"}
	stepKinds   = []string{"", "agent", "script", "review", "gate"}
	runActions  = []string{"approve", "sendBack", "recheck", "retry", "skip", "pause", "resume", "stop", "remove"}
	eventKinds  = []string{as.KindMessageChunk, as.KindThoughtChunk, as.KindUserMessage, as.KindTurnStart, as.KindToolCall, as.KindToolCallUpdate, as.KindPlan, as.KindPermission, as.KindPermissionSettled, as.KindTurnEnd, as.KindError, as.KindNotice, as.KindUsage}
	optionKinds = []string{"", as.AllowOnce, as.AllowAlways, as.RejectOnce, as.RejectAlways}
)

// Decode reads the --json output of a command into v, bounded, then
// sanitizes and checks it.
func Decode(stdout string, v any) error {
	if len(stdout) > MaxMessage {
		return ErrUnderstand
	}
	dec := json.NewDecoder(strings.NewReader(stdout))
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%w (%v)", ErrUnderstand, err)
	}
	if dec.More() {
		return ErrUnderstand
	}
	Sanitize(v)
	if err := validate(v); err != nil {
		return fmt.Errorf("%w (%v)", ErrUnderstand, err)
	}
	return nil
}

func validate(v any) error {
	switch x := v.(type) {
	case *[]Run:
		if len(*x) > MaxItems {
			return errors.New("too many runs")
		}
		for i := range *x {
			if err := (*x)[i].Check(); err != nil {
				return err
			}
		}
	case *Run:
		return x.Check()
	case *WorkflowList:
		if len(x.Workflows) > MaxItems {
			return errors.New("too many workflows")
		}
		for _, w := range x.Workflows {
			if !ValidName(w.Name) {
				return fmt.Errorf("workflow name %q", Cut(w.Name, 40))
			}
		}
	case *[]Task:
		if len(*x) > MaxItems {
			return errors.New("too many tasks")
		}
		for _, t := range *x {
			if err := t.Check(); err != nil {
				return err
			}
		}
	case *Task:
		return x.Check()
	case *[]Chat:
		if len(*x) > MaxItems {
			return errors.New("too many chats")
		}
		for _, c := range *x {
			if !ValidID(c.ID) || (c.Task != "" && !ValidID(c.Task)) || !slices.Contains(chatStates, c.State) {
				return fmt.Errorf("chat %q", Cut(c.ID, 40))
			}
		}
	case *[]Question:
		if len(*x) > MaxItems {
			return errors.New("too many questions")
		}
		for i := range *x {
			if err := (*x)[i].Check(); err != nil {
				return err
			}
		}
	case *ChatEvents:
		return x.Check()
	case *StepOutput:
		if !ValidID(x.Run) {
			return errors.New("run id")
		}
	}
	return nil
}

// Check validates a run's ids and states.
func (r Run) Check() error {
	if !ValidID(r.ID) || (r.Task != "" && !ValidID(r.Task)) {
		return fmt.Errorf("run id %q", Cut(r.ID, 40))
	}
	if !slices.Contains(runStates, r.State) {
		return fmt.Errorf("run state %q", Cut(r.State, 40))
	}
	for _, a := range r.Actions {
		if !slices.Contains(runActions, a) {
			return fmt.Errorf("run action %q", Cut(a, 40))
		}
	}
	if len(r.Steps) > MaxItems || len(r.Log) > MaxItems {
		return errors.New("too many steps")
	}
	for i := range r.Steps {
		s := &r.Steps[i]
		if !slices.Contains(stepStates, s.State) || !slices.Contains(stepKinds, s.Kind) {
			return fmt.Errorf("step state %q", Cut(s.State, 40))
		}
		if s.Chat != "" && !ValidID(s.Chat) {
			return errors.New("step chat id")
		}
		if s.Question != nil {
			if err := s.Question.Check(); err != nil {
				return err
			}
		}
	}
	return nil
}

// Check validates a task.
func (t Task) Check() error {
	if !ValidID(t.ID) || !slices.Contains(taskStates, t.State) {
		return fmt.Errorf("task %q", Cut(t.ID, 40))
	}
	return nil
}

// Check validates a question.
func (q Question) Check() error {
	if !ValidID(q.Chat) || !ValidID(q.Request) {
		return fmt.Errorf("question ids %q %q", Cut(q.Chat, 40), Cut(q.Request, 40))
	}
	if len(q.Options) > 16 {
		return errors.New("too many options")
	}
	for _, o := range q.Options {
		if !slices.Contains(optionKinds, o.Kind) || len(o.ID) > 256 {
			return errors.New("option")
		}
	}
	return nil
}

// Check validates a chat's events.
func (c ChatEvents) Check() error {
	if !ValidID(c.Chat) {
		return errors.New("chat id")
	}
	if len(c.Events) > MaxItems*4 {
		return errors.New("too many events")
	}
	for _, e := range c.Events {
		if !slices.Contains(eventKinds, e.Kind) {
			return fmt.Errorf("event kind %q", Cut(e.Kind, 40))
		}
		if e.SessionID != c.Chat {
			return errors.New("event of another chat")
		}
	}
	return nil
}

// DecodeRuns reads run list --json.
func DecodeRuns(stdout string) ([]Run, error) {
	var v []Run
	err := Decode(stdout, &v)
	return v, err
}

// Sanitize cleans every string reachable from v (a pointer): control
// characters other than tab and newline, bidi controls and invalid UTF-8 are
// removed, and a string is cut at MaxField bytes.
func Sanitize(v any) { sanitize(reflect.ValueOf(v)) }

func sanitize(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			sanitize(v.Elem())
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				sanitize(v.Field(i))
			}
		}
	case reflect.Slice, reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return
		}
		for i := 0; i < v.Len(); i++ {
			sanitize(v.Index(i))
		}
	case reflect.Map:
		for _, k := range v.MapKeys() {
			e := v.MapIndex(k)
			if e.Kind() == reflect.String {
				v.SetMapIndex(k, reflect.ValueOf(CleanText(e.String())))
			}
		}
	case reflect.String:
		if v.CanSet() {
			v.SetString(CleanText(v.String()))
		}
	}
}

// CleanText removes what must not reach a screen from text of a remote
// machine and bounds it.
func CleanText(s string) string {
	if len(s) > MaxField {
		s = Cut(s, MaxField)
	}
	clean := true
	for _, r := range s {
		if bad(r) {
			clean = false
			break
		}
	}
	if clean && utf8.ValidString(s) {
		return s
	}
	var b bytes.Buffer
	for _, r := range s {
		if !bad(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func bad(r rune) bool {
	switch {
	case r == '\n' || r == '\t':
		return false
	case r == utf8.RuneError:
		return true
	}
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == ' ' || r == ' '
}
