package main

// A small hand-written Go tokenizer with per-line state, so re-highlighting
// after an edit only re-tokenizes the changed lines plus the lines whose start
// state changed (an opened block comment or raw string cascades), and only up
// to the end of the viewport (the rest is done lazily when scrolled into view).
// This is the same strategy CodeMirror's incremental Lezer parse uses in spirit
// (re-parse near the change, stop at the viewport), but far less capable: no
// syntax tree, so no folding ranges, bracket matching or structural selection.

type Kind uint8

const (
	KPlain Kind = iota
	KKeyword
	KType
	KString
	KNumber
	KComment
	KFunc
	KPunct
	numKinds
)

type Token struct {
	Start, End int32
	Kind       Kind
}

type lexState uint8

const (
	stNormal lexState = iota
	stBlockComment
	stRawString
)

type lineInfo struct {
	tokens     []Token
	start, end lexState
	dirty      bool
}

type Highlighter struct {
	buf   *Buffer
	lines []lineInfo
	// minCheck is the first line whose tokens or start state may be stale;
	// lines before it are known good. len(lines) when everything is good.
	minCheck int
	// maxDirty is the last line explicitly marked dirty by an edit.
	maxDirty int
}

func NewHighlighter(b *Buffer) *Highlighter {
	h := &Highlighter{buf: b, lines: make([]lineInfo, len(b.Lines))}
	for i := range h.lines {
		h.lines[i].dirty = true
	}
	h.maxDirty = len(h.lines) - 1
	return h
}

// Changed splices the per-line info after a buffer edit.
func (h *Highlighter) Changed(c EditResult) {
	if c.NewCount != c.OldCount {
		n := make([]lineInfo, c.NewCount)
		tail := h.lines[c.Line+c.OldCount:]
		if c.NewCount < c.OldCount {
			h.lines = append(h.lines[:c.Line+c.NewCount], tail...)
		} else {
			grown := make([]lineInfo, 0, len(h.lines)+c.NewCount-c.OldCount)
			grown = append(grown, h.lines[:c.Line]...)
			grown = append(grown, n...)
			grown = append(grown, tail...)
			h.lines = grown
		}
		if h.maxDirty >= c.Line+c.OldCount {
			h.maxDirty += c.NewCount - c.OldCount
		}
	}
	for i := c.Line; i < c.Line+c.NewCount; i++ {
		h.lines[i].dirty = true
	}
	if c.Line < h.minCheck {
		h.minCheck = c.Line
	}
	if e := c.Line + c.NewCount - 1; e > h.maxDirty {
		h.maxDirty = e
	}
}

// Update re-tokenizes what is stale up to and including line upTo. It returns
// the number of lines tokenized.
func (h *Highlighter) Update(upTo int) int {
	if upTo >= len(h.lines) {
		upTo = len(h.lines) - 1
	}
	n := 0
	i := h.minCheck
	for ; i <= upTo; i++ {
		var start lexState
		if i > 0 {
			start = h.lines[i-1].end
		}
		li := &h.lines[i]
		if !li.dirty && li.start == start {
			if i > h.maxDirty {
				// Converged: nothing after this line can be stale.
				i = len(h.lines)
				break
			}
			continue
		}
		li.tokens, li.end = tokenizeLine(h.buf.Lines[i], start, li.tokens[:0])
		li.start = start
		li.dirty = false
		n++
	}
	h.minCheck = i
	if h.minCheck >= len(h.lines) {
		h.maxDirty = -1
	}
	return n
}

func (h *Highlighter) Tokens(line int) []Token { return h.lines[line].tokens }

var goKeywords = map[string]bool{
	"break": true, "case": true, "chan": true, "const": true, "continue": true, "default": true,
	"defer": true, "else": true, "fallthrough": true, "for": true, "func": true, "go": true,
	"goto": true, "if": true, "import": true, "interface": true, "map": true, "package": true,
	"range": true, "return": true, "select": true, "struct": true, "switch": true, "type": true, "var": true,
	"true": true, "false": true, "nil": true, "iota": true,
}

var goTypes = map[string]bool{
	"bool": true, "byte": true, "complex64": true, "complex128": true, "error": true, "float32": true,
	"float64": true, "int": true, "int8": true, "int16": true, "int32": true, "int64": true, "rune": true,
	"string": true, "uint": true, "uint8": true, "uint16": true, "uint32": true, "uint64": true,
	"uintptr": true, "any": true, "comparable": true,
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

func isIdent(c byte) bool { return isIdentStart(c) || (c >= '0' && c <= '9') }

func tokenizeLine(s string, st lexState, out []Token) ([]Token, lexState) {
	i := 0
	emit := func(a, b int, k Kind) {
		if b > a {
			out = append(out, Token{int32(a), int32(b), k})
		}
	}
	switch st {
	case stBlockComment:
		j := indexFrom(s, 0, "*/")
		if j < 0 {
			emit(0, len(s), KComment)
			return out, stBlockComment
		}
		emit(0, j+2, KComment)
		i = j + 2
	case stRawString:
		j := indexByteFrom(s, 0, '`')
		if j < 0 {
			emit(0, len(s), KString)
			return out, stRawString
		}
		emit(0, j+1, KString)
		i = j + 1
	}
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t':
			i++
		case c == '/' && i+1 < len(s) && s[i+1] == '/':
			emit(i, len(s), KComment)
			return out, stNormal
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			j := indexFrom(s, i+2, "*/")
			if j < 0 {
				emit(i, len(s), KComment)
				return out, stBlockComment
			}
			emit(i, j+2, KComment)
			i = j + 2
		case c == '`':
			j := indexByteFrom(s, i+1, '`')
			if j < 0 {
				emit(i, len(s), KString)
				return out, stRawString
			}
			emit(i, j+1, KString)
			i = j + 1
		case c == '"' || c == '\'':
			j := i + 1
			for j < len(s) && s[j] != c {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			if j < len(s) {
				j++
			} else {
				j = len(s)
			}
			emit(i, j, KString)
			i = j
		case c >= '0' && c <= '9' || (c == '.' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9'):
			j := i + 1
			for j < len(s) && (isIdent(s[j]) || s[j] == '.') {
				j++
			}
			emit(i, j, KNumber)
			i = j
		case isIdentStart(c):
			j := i + 1
			for j < len(s) && isIdent(s[j]) {
				j++
			}
			w := s[i:j]
			k := KPlain
			switch {
			case goKeywords[w]:
				k = KKeyword
			case goTypes[w]:
				k = KType
			case j < len(s) && s[j] == '(':
				k = KFunc
			}
			emit(i, j, k)
			i = j
		default:
			j := i + 1
			for j < len(s) && isPunct(s[j]) && !(s[j] == '/' && j+1 < len(s) && (s[j+1] == '/' || s[j+1] == '*')) {
				j++
			}
			emit(i, j, KPunct)
			i = j
		}
	}
	return out, stNormal
}

func isPunct(c byte) bool {
	return c != ' ' && c != '\t' && !isIdent(c) && c != '"' && c != '\'' && c != '`'
}

func indexFrom(s string, from int, sub string) int {
	for i := from; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func indexByteFrom(s string, from int, c byte) int {
	for i := from; i < len(s); i++ {
		if s[i] == c {
			return i
		}
	}
	return -1
}
