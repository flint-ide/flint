// Package ext decodes the view models of Flint's extension protocol
// (site/extensions/protocol.md, view/resolve).
package ext

import (
	"encoding/json"
	"fmt"
)

// Action is an entry of a context menu, sent back as view/action.
type Action struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Command is one of the extension's commands, run on click.
type Command struct {
	ID   string          `json:"id"`
	Args json.RawMessage `json:"args,omitempty"`
}

// Item is a tree or list node.
type Item struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Description string   `json:"description"`
	Tooltip     string   `json:"tooltip"`
	Icon        string   `json:"icon"`
	HasChildren bool     `json:"hasChildren"`
	Actions     []Action `json:"actions"`
	Command     *Command `json:"command"`
}

// Column of a table view.
type Column struct {
	ID     string            `json:"id"`
	Title  string            `json:"title"`
	Type   string            `json:"type"` // text, number, date, badge
	Align  string            `json:"align"`
	Badges map[string]string `json:"badges"`
}

// Row of a table view; cells hold strings, numbers or booleans.
type Row struct {
	ID      string         `json:"id"`
	Cells   map[string]any `json:"cells"`
	Command *Command       `json:"command"`
	Actions []Action       `json:"actions"`
}

// Sort is the order a table is first shown in.
type Sort struct {
	Column     string `json:"column"`
	Descending bool   `json:"descending"`
}

// Field of a form: a settings-schema property plus id, value, required, multiline, secret, placeholder.
type Field struct {
	ID          string   `json:"id"`
	Type        string   `json:"type"` // string, integer, number, boolean, array
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Enum        []string `json:"enum"`
	Default     any      `json:"default"`
	Value       any      `json:"value"`
	Minimum     *float64 `json:"minimum"`
	Maximum     *float64 `json:"maximum"`
	MaxLength   int      `json:"maxLength"`
	Pattern     string   `json:"pattern"`
	Format      string   `json:"format"`
	Items       *struct {
		Type string `json:"type"`
	} `json:"items"`
	Required    bool   `json:"required"`
	Multiline   bool   `json:"multiline"`
	Secret      bool   `json:"secret"`
	Placeholder string `json:"placeholder"`
}

// Axis of a chart.
type Axis struct {
	Type  string   `json:"type"` // x: number, date, category
	Label string   `json:"label"`
	Min   *float64 `json:"min"`
	Max   *float64 `json:"max"`
}

// Series of a chart; points are [x, y] pairs.
type Series struct {
	ID     string  `json:"id"`
	Label  string  `json:"label"`
	Points [][]any `json:"points"`
}

// View is every kind of answer to view/resolve; only the fields of Kind are used.
type View struct {
	Kind string `json:"kind"`
	// tree, list
	Items []Item `json:"items"`
	// message (also the buttons of a message)
	Text    string   `json:"text"`
	Actions []Action `json:"actions"`
	// table
	Columns []Column `json:"columns"`
	Rows    []Row    `json:"rows"`
	Sort    *Sort    `json:"sort"`
	// form
	ID          string  `json:"id"`
	Description string  `json:"description"`
	Submit      string  `json:"submit"`
	Fields      []Field `json:"fields"`
	// chart
	Type   string   `json:"type"`
	Title  string   `json:"title"`
	X      Axis     `json:"x"`
	Y      Axis     `json:"y"`
	Series []Series `json:"series"`
}

// SubmitResult is the answer to form/submit.
type SubmitResult struct {
	Errors  map[string]string `json:"errors"`
	Error   string            `json:"error"`
	Message string            `json:"message"`
}

// Host is what a rendered view calls back into (the JSON-RPC connection in a real Flint).
type Host struct {
	Resolve    func(parent string) View                 // view/resolve with parent
	Action     func(item, action string)                // view/action
	Command    func(c Command)                          // run a command
	Submit     func(values map[string]any) SubmitResult // form/submit
	Log        func(format string, args ...any)
	Invalidate func() // asks the window for another frame (Gio is immediate-mode: state changed off the UI goroutine)
}

func (h Host) invalidate() {
	if h.Invalidate != nil {
		h.Invalidate()
	}
}

func (h Host) logf(f string, a ...any) {
	if h.Log != nil {
		h.Log(f, a...)
	}
}

// Decode parses one view model.
func Decode(b []byte) (View, error) {
	var v View
	if err := json.Unmarshal(b, &v); err != nil {
		return v, fmt.Errorf("view model: %w", err)
	}
	return v, nil
}
