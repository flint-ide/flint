package diff

import "flint/nativeui/editor/syntax"

// highlighterFor picks the syntax highlighter for a file, as the editor
// does (syntax.ForFile: the web editor's language choice).
func highlighterFor(path string) syntax.Highlighter { return syntax.ForFile(path) }

// staticLines is a text that doesn't change, highlighted lazily: Reset
// once, then Update up to the lines about to be drawn.
type staticLines struct {
	lines []string
	hl    syntax.Highlighter
}

func (s *staticLines) LineCount() int    { return len(s.lines) }
func (s *staticLines) Line(i int) string { return s.lines[i] }

func newStatic(lines []string, hl syntax.Highlighter) *staticLines {
	s := &staticLines{lines: lines, hl: hl}
	hl.Reset(s)
	return s
}
