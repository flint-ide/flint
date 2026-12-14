package syntax

// Shell tokenizes shell scripts like CodeMirror's legacy "shell" mode (also
// used for Makefile and .gitignore): a few keywords, true/false, comments,
// strings (which continue across lines), $variables and NAME= assignments as
// Definition, --options as Property, numbers, and here-documents as String.
// Command names (the mode's "builtin" class) stay Plain, as in the web theme.
type Shell struct{}

// NewShell returns an incremental highlighter for shell source.
func NewShell() *Incremental { return NewIncremental(Shell{}) }

// States: 0 normal; 1 inside "…"; 2 inside '…'; 3 inside `…`; or, with bit
// 3 set, inside a here-document whose delimiter hashes to st>>4.
const (
	shNormal  = 0
	shDQuote  = 1
	shSQuote  = 2
	shBQuote  = 3
	shHeredoc = 8
)

var shKeywords = wordSet(`if then do else elif while until for in esac fi fin fil done exit set unset export function`)

func hashString(s string) State {
	h := uint32(2166136261)
	for i := 0; i < len(s); i++ {
		h = (h ^ uint32(s[i])) * 16777619
	}
	return State(h >> 4)
}

// TokenizeLine implements Tokenizer.
func (Shell) TokenizeLine(s string, st State, out []Span) ([]Span, State) {
	l := lexer{s: s, out: out}
	i := 0
	if st&shHeredoc != 0 {
		l.add(0, len(s), String)
		if hashString(s) == st>>4 {
			return l.out, shNormal
		}
		return l.out, st
	}
	if st != shNormal {
		var ok bool
		i, ok = shString(&l, 0, byte("?\"'`"[st&3]), true)
		if !ok {
			return l.out, st
		}
	}
	for i < len(s) {
		c := s[i]
		switch {
		case isSpace(c):
			i++
		case c == '\\':
			i = min(i+2, len(s))
		case c == '"' || c == '\'' || c == '`':
			var ok bool
			i, ok = shString(&l, i, c, false)
			if !ok {
				return l.out, State(strings4(c))
			}
		case c == '#':
			if i == 0 && len(s) > 1 && s[1] == '!' {
				i = len(s) // shebang: meta, Plain
				break
			}
			l.add(i, len(s), Comment)
			return l.out, shNormal
		case c == '$':
			i = shDollar(&l, i)
		case c == '+' || c == '=':
			l.add(i, i+1, Punct)
			i++
		case c == '-':
			e := i + 1
			if e < len(s) && s[e] == '-' {
				e++
			}
			for e < len(s) && isIdent(s[e]) {
				e++
			}
			l.add(i, e, Property)
			i = e
		case c == '<' && i+1 < len(s) && s[i+1] == '<':
			if i+2 < len(s) && s[i+2] == '<' { // here-string
				l.add(i, i+3, Punct)
				i += 3
				break
			}
			e := i + 2
			if e < len(s) && s[e] == '-' {
				e++
			}
			e = skipSpaces(s, e)
			d0 := e
			var delim string
			if e < len(s) && (s[e] == '\'' || s[e] == '"') {
				q := s[e]
				k := indexByteFrom(s, e+1, q)
				if k < 0 {
					k = len(s)
				}
				delim = s[e+1 : k]
				e = min(k+1, len(s))
			} else {
				for e < len(s) && !isSpace(s[e]) {
					e++
				}
				delim = s[d0:e]
			}
			l.add(i, e, String)
			// the rest of the line is ordinary shell, but the body follows
			rest := State(0)
			if delim != "" {
				rest = shHeredoc | hashString(delim)<<4
			}
			if e < len(s) {
				var o2 []Span
				o2, _ = (Shell{}).TokenizeLine(s[e:], shNormal, nil)
				for _, sp := range o2 {
					l.add(int(sp.Start)+e, int(sp.End)+e, sp.Kind)
				}
			}
			return l.out, rest
		case isDigit(c):
			e := i
			for e < len(s) && isDigit(s[e]) {
				e++
			}
			if e >= len(s) || !isIdent(s[e]) {
				l.add(i, e, Number)
				i = e
				break
			}
			i = shWord(&l, i)
		default:
			i = shWord(&l, i)
		}
	}
	return l.out, shNormal
}

func strings4(q byte) int {
	switch q {
	case '"':
		return shDQuote
	case '\'':
		return shSQuote
	}
	return shBQuote
}

// shWord lexes a word starting at s[i]: [\w-]+, as in the legacy mode.
func shWord(l *lexer, i int) int {
	s := l.s
	e := i + 1
	for e < len(s) && (isIdent(s[e]) || s[e] == '-') {
		e++
	}
	w := s[i:e]
	switch {
	case e < len(s) && s[e] == '=' && w != "" && isIdentWord(w):
		l.add(i, e, Definition)
	case shKeywords[w]:
		l.add(i, e, Keyword)
	case w == "true" || w == "false":
		l.add(i, e, Number)
	}
	return e
}

func isIdentWord(w string) bool {
	for i := 0; i < len(w); i++ {
		if !isIdent(w[i]) {
			return false
		}
	}
	return true
}

// shDollar lexes $name, $1, ${…} and $(…) at s[i] == '$'.
func shDollar(l *lexer, i int) int {
	s := l.s
	if i+1 >= len(s) {
		l.add(i, i+1, Definition)
		return i + 1
	}
	switch s[i+1] {
	case '{':
		k := indexByteFrom(s, i+2, '}')
		if k < 0 {
			k = len(s) - 1
		}
		l.add(i, k+1, Definition)
		return k + 1
	case '(':
		k := indexByteFrom(s, i+2, ')')
		if k < 0 {
			return len(s)
		}
		return k + 1
	case '\'', '"':
		return i + 1
	}
	e := i + 2
	if !isDigit(s[i+1]) {
		for e < len(s) && isIdent(s[e]) {
			e++
		}
	}
	l.add(i, e, Definition)
	return e
}

// shString lexes a quoted string from s[i] (the opening quote, or the start
// of a continuation line when cont is set); $name inside "…" is Definition.
func shString(l *lexer, i int, q byte, cont bool) (int, bool) {
	s := l.s
	seg := i
	j := i
	if !cont {
		j++
	}
	for j < len(s) {
		c := s[j]
		switch {
		case c == '\\' && q != '\'':
			j += 2
			continue
		case c == q:
			l.add(seg, j+1, String)
			return j + 1, true
		case c == '$' && q == '"' && j+1 < len(s) && (isIdentStart(s[j+1]) || s[j+1] == '{'):
			l.add(seg, j, String)
			e := j + 1
			if s[e] == '{' {
				k := indexByteFrom(s, e, '}')
				if k < 0 {
					k = len(s) - 1
				}
				e = k + 1
			} else {
				e = identEnd(s, e, false)
			}
			l.add(j, e, Definition)
			seg, j = e, e
			continue
		}
		j++
	}
	l.add(seg, len(s), String)
	return len(s), false
}
