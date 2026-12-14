package syntax

// Python tokenizes Python the way @codemirror/lang-python colours it:
// keywords (and print) are Keyword, True/False/None Number, def names
// Function, class names Type, calls Function, "x." members Property
// (Function when called), "#" comments, numbers, strings with prefixes
// (r, b, u, f, rb, ...) and triple-quoted strings across lines. Escapes
// inside strings stay Plain like in the web theme. f-string replacement
// fields are not highlighted as code (the whole f-string is String).
type Python struct{}

// NewPython returns an incremental highlighter for Python source.
func NewPython() *Incremental { return NewIncremental(Python{}) }

// States: 0 normal, 1 inside """ ... """, 2 inside ”' ... ”' (the string's
// prefix: bit 2 set for raw strings, where backslashes are no escapes).
const (
	pyNormal = 0
	pyTripD  = 1
	pyTripS  = 2
	pyRaw    = 4
)

var pyKeywords = wordSet(`and as assert async await break class continue def del elif else except finally for from
global if import in is lambda nonlocal not or pass raise return try while with yield print`)

// TokenizeLine implements Tokenizer.
func (Python) TokenizeLine(s string, st State, out []Span) ([]Span, State) {
	l := lexer{s: s, out: out}
	i := 0
	if st&3 != pyNormal {
		var ok bool
		i, ok = pyTriple(&l, 0, st&3, st&pyRaw != 0)
		if !ok {
			return l.out, st
		}
	}
	prev := byte('n') // 'n' start/operator, 'o' operand, 'd' after "."
	prevWord := ""
	first := true
	for i < len(s) {
		c := s[i]
		switch {
		case isSpace(c):
			i++
		case c == '#':
			l.add(i, len(s), Comment)
			return l.out, pyNormal
		case c == '"' || c == '\'':
			e, ns := pyString(&l, i, i, false)
			if ns != 0 {
				return l.out, ns
			}
			i, prev = e, 'o'
		case isDigit(c) || (c == '.' && i+1 < len(s) && isDigit(s[i+1]) && prev != 'o'):
			e := numEnd(s, i)
			l.add(i, e, Number)
			i, prev = e, 'o'
		case isIdentStart(c):
			e := identEnd(s, i, false)
			w := s[i:e]
			if e < len(s) && (s[e] == '"' || s[e] == '\'') && pyPrefix(w) {
				e2, ns := pyString(&l, i, e, hasRaw(w))
				if ns != 0 {
					return l.out, ns
				}
				i, prev = e2, 'o'
				break
			}
			k, np := pyWord(s, e, w, prev, prevWord, first)
			l.add(i, e, k)
			i, prev, prevWord = e, np, w
		case c == '.':
			l.add(i, i+1, Punct)
			i, prev, prevWord = i+1, 'd', ""
		case c == ')' || c == ']' || c == '}':
			l.add(i, i+1, Punct)
			i, prev, prevWord = i+1, 'o', ""
		case c == '@' && first:
			i, prev = i+1, 'n' // decorator mark is plain (meta)
		default:
			l.add(i, i+1, Punct)
			i, prev, prevWord = i+1, 'n', ""
		}
		first = false
	}
	return l.out, pyNormal
}

func pyPrefix(w string) bool {
	if len(w) > 2 {
		return false
	}
	for i := 0; i < len(w); i++ {
		switch w[i] {
		case 'r', 'R', 'b', 'B', 'u', 'U', 'f', 'F':
		default:
			return false
		}
	}
	return true
}

func hasRaw(w string) bool {
	for i := 0; i < len(w); i++ {
		if w[i] == 'r' || w[i] == 'R' {
			return true
		}
	}
	return false
}

// pyString lexes a string whose prefix starts at from and whose opening
// quote is at q. It returns the end, or a non-zero state when a triple
// quoted string continues on the next line.
func pyString(l *lexer, from, q int, raw bool) (int, State) {
	s := l.s
	quote := s[q]
	if q+2 < len(s) && s[q+1] == quote && s[q+2] == quote {
		st := State(pyTripD)
		if quote == '\'' {
			st = pyTripS
		}
		if raw {
			st |= pyRaw
		}
		l.add(from, q+3, String)
		e, ok := pyTriple(l, q+3, st&3, raw)
		if !ok {
			return len(s), st
		}
		return e, 0
	}
	// single-quoted: ends at the quote or the end of the line; a trailing
	// backslash continues it, which is not tracked.
	seg := from
	j := q + 1
	for j < len(s) {
		switch {
		case s[j] == '\\' && !raw:
			l.add(seg, j, String)
			j = escEnd(s, j)
			seg = j
			continue
		case s[j] == quote:
			l.add(seg, j+1, String)
			return j + 1, 0
		}
		j++
	}
	l.add(seg, len(s), String)
	return len(s), 0
}

// pyTriple lexes the body of a triple-quoted string from i; it reports
// whether the closing quotes were found, and returns the index after them.
func pyTriple(l *lexer, i int, kind State, raw bool) (int, bool) {
	s := l.s
	quote := byte('"')
	if kind == pyTripS {
		quote = '\''
	}
	seg := i
	for j := i; j < len(s); {
		switch {
		case s[j] == '\\' && !raw:
			l.add(seg, j, String)
			j = escEnd(s, j)
			seg = j
		case s[j] == quote && j+2 < len(s) && s[j+1] == quote && s[j+2] == quote:
			l.add(seg, j+3, String)
			return j + 3, true
		default:
			j++
		}
	}
	l.add(seg, len(s), String)
	return len(s), false
}

func pyWord(s string, e int, w string, prev byte, prevWord string, first bool) (Kind, byte) {
	if prev == 'd' {
		if n := skipSpaces(s, e); n < len(s) && s[n] == '(' {
			return Function, 'o'
		}
		return Property, 'o'
	}
	switch w {
	case "True", "False", "None":
		return Number, 'o'
	}
	if prevWord == "def" {
		return Function, 'o'
	}
	if prevWord == "class" {
		return Type, 'o'
	}
	if pyKeywords[w] {
		return Keyword, 'n'
	}
	if first && (w == "match" || w == "case") {
		if n := skipSpaces(s, e); n > e && n < len(s) && s[n] != '=' && s[n] != '.' && s[n] != ',' && s[n] != ')' {
			return Keyword, 'n'
		}
	}
	if n := skipSpaces(s, e); n < len(s) && s[n] == '(' && n == e {
		return Function, 'o'
	}
	return Plain, 'o'
}
