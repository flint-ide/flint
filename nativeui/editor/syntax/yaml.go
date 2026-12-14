package syntax

// YAML tokenizes YAML like @codemirror/lang-yaml in Flint's theme: mapping
// keys Property, quoted scalars String, the header of a block scalar (| or >)
// String, "#" comments, anchors and aliases (&a, *a) Definition, tags (!!str)
// Type, directives (%YAML) Keyword, and "- ? : , [ ] { }" Punct. Plain
// scalars (including numbers and booleans), the text of block scalars and
// "---" document marks are Plain, as in the web theme. Block scalars and
// quoted scalars continue across lines; flow collections are only followed
// within one line (a [ or { left open at the end of a line is not carried
// over).
type YAML struct{}

// NewYAML returns an incremental highlighter for YAML source.
func NewYAML() *Incremental { return NewIncremental(YAML{}) }

// State: bits 0-1 the mode (0 normal, 1 block scalar, 2 inside "…", 3 inside
// '…'); for a block scalar the bits above are the parent's indent + 1.
const (
	ymlNormal = 0
	ymlBlock  = 1
	ymlDQ     = 2
	ymlSQ     = 3
)

// TokenizeLine implements Tokenizer.
func (YAML) TokenizeLine(s string, st State, out []Span) ([]Span, State) {
	l := lexer{s: s, out: out}
	i := 0
	switch st & 3 {
	case ymlBlock:
		ind := skipSpaces(s, 0)
		if ind >= len(s) { // blank line
			return l.out, st
		}
		if ind > int(st>>2)-1 {
			return l.out, st
		}
	case ymlDQ, ymlSQ:
		q := byte('"')
		if st&3 == ymlSQ {
			q = '\''
		}
		e, ok := ymlQuoted(&l, 0, q, true)
		if !ok {
			return l.out, st
		}
		i = e
	}
	if i == 0 {
		if hasPrefix(s, 0, "---") || hasPrefix(s, 0, "...") {
			if len(s) == 3 || isSpace(s[3]) {
				i = 3 // document mark: Plain
			}
		} else if s != "" && s[0] == '%' {
			e := 1
			for e < len(s) && !isSpace(s[e]) {
				e++
			}
			l.add(0, e, Keyword)
			i = e
		}
	}
	flow := 0
	// column of the innermost node that owns a block scalar on this line
	owner := -1
	lineStart := true
	for i < len(s) {
		c := s[i]
		switch {
		case isSpace(c):
			i++
			continue
		case c == '#' && (i == 0 || isSpace(s[i-1])):
			l.add(i, len(s), Comment)
			return l.out, ymlNormal
		case (c == '-' || c == '?') && (i+1 >= len(s) || isSpace(s[i+1])) && flow == 0:
			l.add(i, i+1, Punct)
			owner = i
			i++
			continue
		case c == '[' || c == '{':
			flow++
			l.add(i, i+1, Punct)
			i++
		case c == ']' || c == '}':
			flow = max(flow-1, 0)
			l.add(i, i+1, Punct)
			i++
		case c == ',' && flow > 0:
			l.add(i, i+1, Punct)
			i++
		case c == '&' || c == '*':
			e := i + 1
			for e < len(s) && !isSpace(s[e]) && !(flow > 0 && (s[e] == ',' || s[e] == ']' || s[e] == '}')) {
				e++
			}
			l.add(i, e, Definition)
			i = e
		case c == '!':
			e := i + 1
			for e < len(s) && !isSpace(s[e]) && !(flow > 0 && (s[e] == ',' || s[e] == ']' || s[e] == '}')) {
				e++
			}
			l.add(i, e, Type)
			i = e
		case (c == '|' || c == '>') && flow == 0 && ymlBlockHeader(s, i):
			e := i + 1
			for e < len(s) && (s[e] == '+' || s[e] == '-' || isDigit(s[e])) {
				e++
			}
			l.add(i, e, String)
			i = e
			// the rest of the line may only hold a comment
			if k := skipSpaces(s, i); k < len(s) && s[k] == '#' {
				l.add(k, len(s), Comment)
			}
			parent := owner
			if parent < 0 {
				parent = skipSpaces(s, 0)
			}
			return l.out, ymlBlock | State(parent+1)<<2
		case c == '"' || c == '\'':
			e, ok := ymlQuoted(&l, i, c, false)
			if !ok {
				if c == '"' {
					return l.out, ymlDQ
				}
				return l.out, ymlSQ
			}
			// a quoted key: "a": 1
			if n := skipSpaces(s, e); n < len(s) && s[n] == ':' && (n+1 >= len(s) || isSpace(s[n+1]) || flow > 0) {
				for k := len(l.out) - 1; k >= 0 && int(l.out[k].Start) >= i; k-- {
					l.out[k].Kind = Property
				}
				if lineStart {
					owner = i
				}
				l.add(n, n+1, Punct)
				e = n + 1
			}
			i = e
		default:
			// plain scalar: a key when a ": " follows before a comment
			e, key := ymlPlain(s, i, flow > 0)
			if e == i {
				e = i + 1
			}
			if key {
				k := e
				for k > i && isSpace(s[k-1]) {
					k--
				}
				l.add(i, k, Property)
				if lineStart {
					owner = i
				}
				l.add(e, e+1, Punct)
				e++
			}
			i = e
		}
		lineStart = false
	}
	return l.out, ymlNormal
}

// ymlBlockHeader reports whether the "|" or ">" at s[i] starts a block
// scalar: only modifiers and a comment follow.
func ymlBlockHeader(s string, i int) bool {
	e := i + 1
	for e < len(s) && (s[e] == '+' || s[e] == '-' || isDigit(s[e])) {
		e++
	}
	e = skipSpaces(s, e)
	return e >= len(s) || (s[e] == '#' && e > i+1 && isSpace(s[e-1]))
}

// ymlQuoted lexes a quoted scalar from i; cont means i is a continuation line.
func ymlQuoted(l *lexer, i int, q byte, cont bool) (int, bool) {
	s := l.s
	j := i
	if !cont {
		j++
	}
	for j < len(s) {
		switch {
		case s[j] == '\\' && q == '"':
			j += 2
			continue
		case s[j] == q:
			if q == '\'' && j+1 < len(s) && s[j+1] == '\'' {
				j += 2
				continue
			}
			l.add(i, j+1, String)
			return j + 1, true
		}
		j++
	}
	l.add(i, len(s), String)
	return len(s), false
}

// ymlPlain scans a plain scalar from i: it returns its end (before a
// "colon + space" or a " #" or the end of the line) and whether it is a key.
func ymlPlain(s string, i int, flow bool) (int, bool) {
	for j := i; j < len(s); j++ {
		c := s[j]
		switch {
		case c == ':' && (j+1 >= len(s) || isSpace(s[j+1]) || (flow && (s[j+1] == ',' || s[j+1] == ']' || s[j+1] == '}'))):
			return j, j > i
		case c == '#' && j > i && isSpace(s[j-1]):
			return j, false
		case flow && (c == ',' || c == ']' || c == '}'):
			return j, false
		}
	}
	return len(s), false
}
