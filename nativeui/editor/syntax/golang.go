package syntax

import "strings"

// Go is a small hand-written Go tokenizer with per-line state (from the
// phase-0 spike). It knows keywords, predeclared types, strings (including
// multi-line raw strings), numbers, comments (including multi-line block
// comments), calls (an identifier before "(" is a Function) and
// punctuation. It does not tell definitions or properties apart, so it never
// produces Definition or Property.
type Go struct{}

// NewGo returns an incremental highlighter for Go source.
func NewGo() *Incremental { return NewIncremental(Go{}) }

// The Go tokenizer's states at line ends.
const (
	goNormal State = iota
	goBlockComment
	goRawString
)

// TokenizeLine implements Tokenizer.
func (Go) TokenizeLine(s string, st State, out []Span) ([]Span, State) {
	return tokenizeGo(s, st, out)
}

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

func tokenizeGo(s string, st State, out []Span) ([]Span, State) {
	i := 0
	emit := func(a, b int, k Kind) {
		if b > a {
			out = append(out, Span{int32(a), int32(b), k})
		}
	}
	switch st {
	case goBlockComment:
		j := indexFrom(s, 0, "*/")
		if j < 0 {
			emit(0, len(s), Comment)
			return out, goBlockComment
		}
		emit(0, j+2, Comment)
		i = j + 2
	case goRawString:
		j := indexByteFrom(s, 0, '`')
		if j < 0 {
			emit(0, len(s), String)
			return out, goRawString
		}
		emit(0, j+1, String)
		i = j + 1
	}
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t':
			i++
		case c == '/' && i+1 < len(s) && s[i+1] == '/':
			emit(i, len(s), Comment)
			return out, goNormal
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			j := indexFrom(s, i+2, "*/")
			if j < 0 {
				emit(i, len(s), Comment)
				return out, goBlockComment
			}
			emit(i, j+2, Comment)
			i = j + 2
		case c == '`':
			j := indexByteFrom(s, i+1, '`')
			if j < 0 {
				emit(i, len(s), String)
				return out, goRawString
			}
			emit(i, j+1, String)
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
			emit(i, j, String)
			i = j
		case c >= '0' && c <= '9' || (c == '.' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9'):
			j := i + 1
			for j < len(s) && (isIdent(s[j]) || s[j] == '.') {
				j++
			}
			emit(i, j, Number)
			i = j
		case isIdentStart(c):
			j := i + 1
			for j < len(s) && isIdent(s[j]) {
				j++
			}
			w := s[i:j]
			k := Plain
			switch {
			case goKeywords[w]:
				k = Keyword
			case goTypes[w]:
				k = Type
			case j < len(s) && s[j] == '(':
				k = Function
			}
			emit(i, j, k)
			i = j
		default:
			j := i + 1
			for j < len(s) && isPunct(s[j]) && !(s[j] == '/' && j+1 < len(s) && (s[j+1] == '/' || s[j+1] == '*')) {
				j++
			}
			emit(i, j, Punct)
			i = j
		}
	}
	return out, goNormal
}

func isPunct(c byte) bool {
	return c != ' ' && c != '\t' && !isIdent(c) && c != '"' && c != '\'' && c != '`'
}

func indexFrom(s string, from int, sub string) int {
	if from > len(s) {
		return -1
	}
	if i := strings.Index(s[from:], sub); i >= 0 {
		return from + i
	}
	return -1
}

func indexByteFrom(s string, from int, c byte) int {
	if from > len(s) {
		return -1
	}
	if i := strings.IndexByte(s[from:], c); i >= 0 {
		return from + i
	}
	return -1
}
