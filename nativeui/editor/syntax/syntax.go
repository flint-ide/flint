// Package syntax is the editor's pluggable syntax highlighting: a
// Highlighter gives styled spans per line, and each span's Kind maps to one
// of Flint's --syn-* theme variables, the same ones the web editor's
// CodeMirror theme uses (frontend/src/lib/editorSetup.ts).
//
// Highlighters are incremental: the editor reports which lines an edit
// replaced (Changed) and asks for the lines it is about to draw (Update), so
// re-highlighting after a keystroke touches the changed lines and the lines
// whose start state changed, up to the end of the viewport only.
package syntax

import "flint/nativeui/editor/buffer"

// Kind is a token class.
type Kind uint8

// The token classes, one per --syn-* theme variable (settings.ThemeVariables
// in internal/settings/theme.go), plus Plain for text drawn in --fg.
const (
	Plain      Kind = iota // --fg
	Keyword                // --syn-keyword
	String                 // --syn-string
	Number                 // --syn-number (also booleans and null in the web editor)
	Comment                // --syn-comment
	Function               // --syn-function
	Type                   // --syn-type
	Property               // --syn-property
	Definition             // --syn-definition
	Punct                  // --syn-punct
	// NumKinds is the number of kinds.
	NumKinds
)

var themeVars = [NumKinds]string{
	Plain:      "--fg",
	Keyword:    "--syn-keyword",
	String:     "--syn-string",
	Number:     "--syn-number",
	Comment:    "--syn-comment",
	Function:   "--syn-function",
	Type:       "--syn-type",
	Property:   "--syn-property",
	Definition: "--syn-definition",
	Punct:      "--syn-punct",
}

// ThemeVar returns the theme variable that colours k ("--syn-keyword", or
// "--fg" for Plain and unknown kinds).
func (k Kind) ThemeVar() string {
	if k < NumKinds {
		return themeVars[k]
	}
	return "--fg"
}

// Span styles bytes [Start, End) of a line.
type Span struct {
	Start, End int32
	Kind       Kind
}

// Lines is the text a highlighter reads (a *buffer.Buffer satisfies it).
type Lines interface {
	LineCount() int
	Line(i int) string
}

// Highlighter produces spans for the lines of a document.
//
// The editor calls Reset when the whole text is replaced, Changed after
// every edit (once per buffer.Change, in the order given, with src already
// updated), Update before drawing, and Spans for each drawn line. A
// Highlighter is used by one editor on one goroutine.
type Highlighter interface {
	// Reset starts over on src.
	Reset(src Lines)
	// Changed records that an edit replaced lines.
	Changed(c buffer.Change)
	// Update brings the spans of lines up to and including upTo up to
	// date, and returns the number of lines it re-tokenized.
	Update(upTo int) int
	// Spans returns line's spans, sorted and not overlapping; bytes not
	// covered are Plain. The slice is valid until the next call to
	// Changed, Update or Reset. Lines not updated yet may return stale or
	// nil spans.
	Spans(line int) []Span
}

// None is a Highlighter that styles nothing.
type None struct{}

// Reset implements Highlighter.
func (None) Reset(Lines) {}

// Changed implements Highlighter.
func (None) Changed(buffer.Change) {}

// Update implements Highlighter.
func (None) Update(int) int { return 0 }

// Spans implements Highlighter.
func (None) Spans(int) []Span { return nil }
