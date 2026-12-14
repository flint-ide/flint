// Package markdown renders Markdown and images in Gio: the native port of
// the web UI's MarkdownPreview and ImageView (frontend/src/components/preview)
// and of the compact Markdown the web UI shows in pull request descriptions,
// review comments and thread replies.
//
// The web UI renders in Go (internal/preview: goldmark with the GFM
// extension, automatic heading ids, raw HTML dropped, dangerous link schemes
// dropped) and shows the HTML in a webview. Here the same goldmark parse
// feeds a block model (Doc, this file and parse.go: no Gio), which View lays
// out and draws itself:
//
//   - wrapped, styled text with selection across blocks and copy;
//   - links through a callback (View.OnLink), anchors scroll in the view;
//   - fenced code highlighted with nativeui/editor/syntax;
//   - tables, task lists, nested lists, quotes, headings, rules;
//   - images from relative paths inside the open folders, loaded off the UI
//     goroutine; remote images stay blocked until the user asks.
//
// ImageView (imageview.go) is the image tab: fit or zoom, checkerboard,
// keyboard and Ctrl+wheel zoom, formats from the Go standard library and
// golang.org/x/image.
package markdown

// Doc is a parsed Markdown document.
type Doc struct {
	Blocks []Block
	// Headings lists every heading in source order (also those inside quotes
	// and lists), the way the rendered h1…h6 elements are in the web UI.
	Headings []*Heading
}

// Block is one of Heading, Paragraph, CodeBlock, Quote, List, Table, Rule.
type Block interface{ isBlock() }

// Heading is an ATX or setext heading.
type Heading struct {
	Level   int    // 1…6
	ID      string // goldmark's automatic id, the target of "#id" links
	Line    int    // 1-based source line
	Inlines []Inline
}

// Paragraph is a paragraph, or the text of a tight list item.
type Paragraph struct {
	Line    int
	Tight   bool // text of a tight list item: no paragraph margins
	Inlines []Inline
}

// CodeBlock is an indented or fenced code block.
type CodeBlock struct {
	Line int
	Lang string // first word of the info string, lower case ("" when none)
	Text string // without the final newline
}

// Quote is a block quote.
type Quote struct{ Blocks []Block }

// TaskState is the state of a "[ ]" / "[x]" list item.
type TaskState uint8

// Task states.
const (
	NoTask TaskState = iota
	Unchecked
	Checked
)

// Item is one list item.
type Item struct {
	Task   TaskState
	Blocks []Block
}

// List is an ordered or unordered list.
type List struct {
	Ordered bool
	Start   int
	Tight   bool
	Items   []Item
}

// Align is a table column's alignment.
type Align uint8

// Column alignments.
const (
	AlignDefault Align = iota
	AlignLeft
	AlignCenter
	AlignRight
)

// Table is a GFM table. Rows have as many cells as Head (goldmark pads and
// cuts rows to the header).
type Table struct {
	Align []Align
	Head  [][]Inline
	Rows  [][][]Inline
}

// Rule is a thematic break.
type Rule struct{}

func (*Heading) isBlock()   {}
func (*Paragraph) isBlock() {}
func (*CodeBlock) isBlock() {}
func (*Quote) isBlock()     {}
func (*List) isBlock()      {}
func (*Table) isBlock()     {}
func (*Rule) isBlock()      {}

// InlineKind says what an Inline is.
type InlineKind uint8

// Inline kinds.
const (
	// Text is a run of text (a soft line break is a Text of one space).
	Text InlineKind = iota
	// Code is an inline code span.
	Code
	// Image is an image: Src, Text is its alt text.
	Image
	// Break is a hard line break.
	Break
)

// Inline is a run of inline content with one style.
type Inline struct {
	Kind   InlineKind
	Text   string
	Bold   bool
	Italic bool
	Strike bool
	// Link is the destination when the run is (inside) a link; empty for a
	// dropped one (a "javascript:" link is shown as plain text).
	Link string
	// Src is an image's address (Kind Image).
	Src string
}
